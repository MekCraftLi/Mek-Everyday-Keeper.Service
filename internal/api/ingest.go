package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/model"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/assets"
)

type ingestEventsRequest struct {
	Device       *model.Device       `json:"device,omitempty"`
	WindowEvents []model.WindowEvent `json:"window_events,omitempty"`
	Sessions     []model.Session     `json:"sessions,omitempty"`
}

func (s *Server) handleIngestEvents(w http.ResponseWriter, r *http.Request) {
	var req ingestEventsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	acceptedEvents, acceptedSessions, err := s.db.IngestEvents(r.Context(), req.Device, req.WindowEvents, req.Sessions)
	if err != nil {
		writeError(w, http.StatusBadRequest, "ingest_failed", err.Error())
		return
	}
	if acceptedEvents > 0 {
		s.bus.Publish("window", map[string]any{"accepted": acceptedEvents})
	}
	if acceptedSessions > 0 {
		s.bus.Publish("session", map[string]any{"accepted": acceptedSessions})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":            "ok",
		"received_events":   len(req.WindowEvents),
		"accepted_events":   acceptedEvents,
		"received_sessions": len(req.Sessions),
		"accepted_sessions": acceptedSessions,
	})
}

type ingestMetricsRequest struct {
	DeviceID string               `json:"device_id,omitempty"`
	Samples  []model.MetricSample `json:"samples"`
}

func (s *Server) handleIngestMetrics(w http.ResponseWriter, r *http.Request) {
	var req ingestMetricsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	const minValidEpochMs int64 = 946684800000 // 2000-01-01T00:00:00Z
	maxValidEpochMs := time.Now().UTC().Add(24 * time.Hour).UnixMilli()
	validSamples := make([]model.MetricSample, 0, len(req.Samples))
	rejected := 0
	for _, s := range req.Samples {
		if s.DeviceID == "" {
			s.DeviceID = req.DeviceID
		}
		if s.TS < minValidEpochMs || s.TS > maxValidEpochMs {
			rejected++
			continue
		}
		validSamples = append(validSamples, s)
	}

	accepted, err := s.db.IngestMetrics(r.Context(), validSamples)
	if err != nil {
		writeError(w, http.StatusBadRequest, "ingest_failed", err.Error())
		return
	}
	if s.cameraSvc != nil && len(validSamples) > 0 {
		s.cameraSvc.NoteMetricSamples(validSamples)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "ok",
		"received": len(req.Samples),
		"accepted": accepted,
		"rejected": rejected,
	})
}

func (s *Server) handleHeadAsset(w http.ResponseWriter, r *http.Request) {
	sha := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("sha256")))
	if sha == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	existing, err := s.db.FindAssetBySHA256(r.Context(), sha)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if existing == nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}

	w.Header().Set("X-Asset-Exists", "true")
	w.Header().Set("X-Asset-ID", existing.ID)
	w.Header().Set("X-Asset-Tier", existing.StorageTier)
	w.WriteHeader(http.StatusOK)
}

func (s *Server) handlePutAsset(w http.ResponseWriter, r *http.Request) {
	assetID := strings.TrimSpace(r.PathValue("id"))
	if assetID == "" || strings.ContainsAny(assetID, `/\..`) {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid asset id")
		return
	}

	deviceID := strings.TrimSpace(r.Header.Get("X-Device-Id"))
	kind := strings.TrimSpace(r.Header.Get("X-Asset-Kind"))
	if deviceID == "" || kind == "" {
		writeError(w, http.StatusBadRequest, "missing_headers", "X-Device-Id and X-Asset-Kind headers are required")
		return
	}

	mimeType := strings.TrimSpace(r.Header.Get("Content-Type"))
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}

	capturedAt := parseInt64Header(r, "X-Captured-At")
	if capturedAt <= 0 {
		capturedAt = time.Now().UTC().UnixMilli()
	}

	expectedSHA := strings.ToLower(strings.TrimSpace(r.Header.Get("X-Sha256")))
	width := parseOptIntHeader(r, "X-Width")
	height := parseOptIntHeader(r, "X-Height")
	durationMs := parseOptInt64Header(r, "X-Duration-Ms")
	phash := strings.TrimSpace(r.Header.Get("X-Phash"))
	windowEventID := strings.TrimSpace(r.Header.Get("X-Window-Event-Id"))
	var metadata json.RawMessage
	if rawMeta := strings.TrimSpace(r.Header.Get("X-Metadata")); rawMeta != "" {
		if !json.Valid([]byte(rawMeta)) {
			writeError(w, http.StatusBadRequest, "invalid_metadata", "X-Metadata must be valid JSON")
			return
		}
		metadata = json.RawMessage(rawMeta)
	}

	// Idempotent check if this ULID already exists.
	if existingByID, err := s.db.GetAssetByID(r.Context(), assetID); err != nil {
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	} else if existingByID != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"status":       "ok",
			"id":           existingByID.ID,
			"sha256":       existingByID.SHA256,
			"file_path":    existingByID.FilePath,
			"deduplicated": true,
			"created":      false,
		})
		return
	}

	// Fast-path CAS instant-link (zero-body dedup after HEAD check).
	if expectedSHA != "" && (r.ContentLength == 0 || strings.EqualFold(r.Header.Get("X-Instant-Dedup"), "true")) {
		existing, err := s.db.FindAssetBySHA256(r.Context(), expectedSHA)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "db_error", err.Error())
			return
		}
		if existing != nil && (existing.StorageTier != "hot" || s.assetStore.Exists(existing.FilePath)) {
			newAsset := model.Asset{
				ID:               assetID,
				Kind:             kind,
				DeviceID:         deviceID,
				SHA256:           existing.SHA256,
				MimeType:         mimeType,
				SizeBytes:        existing.SizeBytes,
				CompressedSize:   existing.CompressedSize,
				Width:            width,
				Height:           height,
				DurationMs:       durationMs,
				FilePath:         existing.FilePath,
				Phash:            phash,
				WindowEventID:    windowEventID,
				StorageTier:      existing.StorageTier,
				CompressionCodec: existing.CompressionCodec,
				ArchiveURI:       existing.ArchiveURI,
				CapturedAt:       capturedAt,
				Metadata:         metadata,
			}
			created, err := s.db.InsertAsset(r.Context(), newAsset)
			if err != nil {
				writeError(w, http.StatusInternalServerError, "db_error", err.Error())
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"status":       "ok",
				"id":           newAsset.ID,
				"sha256":       newAsset.SHA256,
				"file_path":    newAsset.FilePath,
				"size_bytes":   newAsset.SizeBytes,
				"deduplicated": true,
				"created":      created,
			})
			return
		}
	}

	// Stream payload into CAS store.
	writeRes, err := s.assetStore.WriteStream(
		r.Body,
		assetID,
		mimeType,
		capturedAt,
		expectedSHA,
		func(sha256Hex string) (string, error) {
			existing, findErr := s.db.FindAssetBySHA256(r.Context(), sha256Hex)
			if findErr != nil || existing == nil {
				return "", findErr
			}
			return existing.FilePath, nil
		},
	)
	if err != nil {
		if errors.Is(err, assets.ErrHashMismatch) || errors.Is(err, assets.ErrEmptyPayload) {
			writeError(w, http.StatusBadRequest, "invalid_payload", err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}

	newAsset := model.Asset{
		ID:               assetID,
		Kind:             kind,
		DeviceID:         deviceID,
		SHA256:           writeRes.SHA256,
		MimeType:         mimeType,
		SizeBytes:        writeRes.SizeBytes,
		Width:            width,
		Height:           height,
		DurationMs:       durationMs,
		FilePath:         writeRes.RelPath,
		Phash:            phash,
		WindowEventID:    windowEventID,
		StorageTier:      "hot",
		CompressionCodec: "none",
		CapturedAt:       capturedAt,
		Metadata:         metadata,
	}

	created, err := s.db.InsertAsset(r.Context(), newAsset)
	if err != nil {
		if !writeRes.Deduplicated {
			_ = os.Remove(s.assetStore.FullPath(writeRes.RelPath))
		}
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}

	if created {
		s.bus.Publish("asset", map[string]any{"id": newAsset.ID, "kind": newAsset.Kind, "sha256": newAsset.SHA256})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":       "ok",
		"id":           newAsset.ID,
		"sha256":       newAsset.SHA256,
		"file_path":    newAsset.FilePath,
		"size_bytes":   newAsset.SizeBytes,
		"deduplicated": writeRes.Deduplicated,
		"created":      created,
	})
}

type ingestEntitiesRequest struct {
	DeviceID string         `json:"device_id,omitempty"`
	Entities []model.Entity `json:"entities"`
}

func (s *Server) handleIngestEntities(w http.ResponseWriter, r *http.Request) {
	var req ingestEntitiesRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	for i := range req.Entities {
		if req.Entities[i].DeviceID == "" {
			req.Entities[i].DeviceID = req.DeviceID
		}
	}

	upserted, err := s.db.IngestEntities(r.Context(), req.Entities)
	if err != nil {
		writeError(w, http.StatusBadRequest, "ingest_failed", err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "ok",
		"received": len(req.Entities),
		"upserted": upserted,
	})
}

func parseInt64Header(r *http.Request, key string) int64 {
	v := strings.TrimSpace(r.Header.Get(key))
	if v == "" {
		return 0
	}
	n, _ := strconv.ParseInt(v, 10, 64)
	return n
}

func parseOptIntHeader(r *http.Request, key string) *int {
	v := strings.TrimSpace(r.Header.Get(key))
	if v == "" {
		return nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return nil
	}
	return &n
}

func parseOptInt64Header(r *http.Request, key string) *int64 {
	v := strings.TrimSpace(r.Header.Get(key))
	if v == "" {
		return nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return nil
	}
	return &n
}
