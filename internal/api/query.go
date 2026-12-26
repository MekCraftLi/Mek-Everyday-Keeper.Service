package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/id"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/journal"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/model"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/query"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/rules"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/assets"
)

func parseTimeRange(r *http.Request) (fromMs, toMs int64, err error) {
	now := time.Now().UTC()
	toMs = now.UnixMilli()
	fromMs = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).UnixMilli()

	if v := strings.TrimSpace(r.URL.Query().Get("from")); v != "" {
		fromMs, err = parseFlexibleTime(v, now)
		if err != nil {
			return 0, 0, fmt.Errorf("invalid from parameter: %w", err)
		}
	}
	if v := strings.TrimSpace(r.URL.Query().Get("to")); v != "" {
		toMs, err = parseFlexibleTime(v, now)
		if err != nil {
			return 0, 0, fmt.Errorf("invalid to parameter: %w", err)
		}
	}
	if toMs < fromMs {
		return 0, 0, fmt.Errorf("to (%d) must be >= from (%d)", toMs, fromMs)
	}
	return fromMs, toMs, nil
}

func parseFlexibleTime(raw string, now time.Time) (int64, error) {
	if strings.EqualFold(raw, "now") {
		return now.UnixMilli(), nil
	}
	if strings.EqualFold(raw, "today") {
		return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).UnixMilli(), nil
	}
	if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
		// Accept seconds (10 digits) or milliseconds (13 digits).
		if n > 0 && n < 10_000_000_000 {
			return n * 1000, nil
		}
		return n, nil
	}
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05",
		"2006-01-02 15:04",
		"2006-01-02",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC().UnixMilli(), nil
		}
	}
	return 0, fmt.Errorf("unrecognized time format %q", raw)
}

func parseDurationParamMs(raw string, defaultMs int64) int64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return defaultMs
	}
	if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
		return n * 1000
	}
	if d, err := time.ParseDuration(raw); err == nil {
		return d.Milliseconds()
	}
	return defaultMs
}

func (s *Server) handleListDevices(w http.ResponseWriter, r *http.Request) {
	devices, err := s.db.ListDevices(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}
	enriched := make([]EnrichedDevice, len(devices))
	for i, d := range devices {
		enriched[i] = EnrichedDevice{
			ID:         d.ID,
			Name:       d.Name,
			OS:         d.OS,
			LastSeenAt: d.LastSeenAt,
		}
	}
	enriched = s.enrichDevicesStatus(r.Context(), enriched, time.Now().UTC().UnixMilli())
	writeJSON(w, http.StatusOK, map[string]any{
		"count":   len(enriched),
		"devices": enriched,
	})
}

func (s *Server) handleQueryOverview(w http.ResponseWriter, r *http.Request) {
	fromMs, toMs, err := parseTimeRange(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_range", err.Error())
		return
	}
	deviceID := strings.TrimSpace(r.URL.Query().Get("device_id"))
	st, err := s.db.QueryOverview(r.Context(), fromMs, toMs, deviceID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"from":     fromMs,
		"to":       toMs,
		"overview": st,
	})
}

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	fromMs, toMs, err := parseTimeRange(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_range", err.Error())
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	items, err := s.db.QuerySessionsRange(r.Context(), fromMs, toMs, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"from":     fromMs,
		"to":       toMs,
		"count":    len(items),
		"sessions": items,
	})
}

func (s *Server) handleQuerySummary(w http.ResponseWriter, r *http.Request) {
	fromMs, toMs, err := parseTimeRange(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_range", err.Error())
		return
	}
	groupBy := r.URL.Query().Get("group_by")
	if groupBy == "" {
		groupBy = "process"
	}
	deviceID := strings.TrimSpace(r.URL.Query().Get("device_id"))

	buckets, err := s.db.QuerySummary(r.Context(), fromMs, toMs, groupBy, deviceID)
	if err != nil {
		writeError(w, http.StatusBadRequest, "query_failed", err.Error())
		return
	}

	var totalMs int64
	for _, b := range buckets {
		totalMs += b.DurationMs
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"from":       fromMs,
		"to":         toMs,
		"group_by":   groupBy,
		"total_ms":   totalMs,
		"bucket_cnt": len(buckets),
		"buckets":    buckets,
	})
}

func (s *Server) handleQueryTimeline(w http.ResponseWriter, r *http.Request) {
	fromMs, toMs, err := parseTimeRange(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_range", err.Error())
		return
	}
	deviceID := strings.TrimSpace(r.URL.Query().Get("device_id"))
	mergeGapMs := parseDurationParamMs(r.URL.Query().Get("merge_gap_sec"), 60_000)
	minDurMs := parseDurationParamMs(r.URL.Query().Get("min_duration_sec"), 5_000)

	rawEvents, err := s.db.QueryWindowEventsRange(r.Context(), fromMs, toMs, deviceID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}

	blocks := query.BuildTimeline(query.ClampEventsToRange(rawEvents, fromMs, toMs), mergeGapMs, minDurMs)
	writeJSON(w, http.StatusOK, map[string]any{
		"from":            fromMs,
		"to":              toMs,
		"raw_event_count": len(rawEvents),
		"block_count":     len(blocks),
		"merge_gap_ms":    mergeGapMs,
		"min_duration_ms": minDurMs,
		"blocks":          blocks,
	})
}

func (s *Server) handleQueryMetrics(w http.ResponseWriter, r *http.Request) {
	metric := strings.TrimSpace(r.URL.Query().Get("metric"))
	if metric == "" {
		writeError(w, http.StatusBadRequest, "missing_metric", "metric query parameter is required")
		return
	}
	fromMs, toMs, err := parseTimeRange(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_range", err.Error())
		return
	}
	deviceID := strings.TrimSpace(r.URL.Query().Get("device_id"))
	stepMs := parseDurationParamMs(r.URL.Query().Get("step"), 60_000)

	buckets, err := s.db.QueryMetricsBucketed(r.Context(), deviceID, metric, fromMs, toMs, stepMs)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"metric":    metric,
		"device_id": deviceID,
		"from":      fromMs,
		"to":        toMs,
		"step_ms":   stepMs,
		"buckets":   buckets,
	})
}

func (s *Server) handleQueryAssets(w http.ResponseWriter, r *http.Request) {
	fromMs, toMs, err := parseTimeRange(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_range", err.Error())
		return
	}
	kind := strings.TrimSpace(r.URL.Query().Get("kind"))
	tier := strings.TrimSpace(r.URL.Query().Get("tier"))
	deviceID := strings.TrimSpace(r.URL.Query().Get("device_id"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	withAnn := r.URL.Query().Get("with_annotations") == "1" || strings.EqualFold(r.URL.Query().Get("with_annotations"), "true")

	items, err := s.db.QueryAssets(r.Context(), kind, tier, deviceID, fromMs, toMs, limit, withAnn)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"from":   fromMs,
		"to":     toMs,
		"count":  len(items),
		"assets": items,
	})
}

func (s *Server) handleGetAsset(w http.ResponseWriter, r *http.Request) {
	assetID := strings.TrimSpace(r.PathValue("id"))
	a, err := s.db.GetAssetByID(r.Context(), assetID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}
	if a == nil {
		writeError(w, http.StatusNotFound, "not_found", "asset not found")
		return
	}

	var fullPath string
	if s.archiver != nil {
		var rErr error
		fullPath, rErr = s.archiver.ResolveReadablePath(r.Context(), a)
		if rErr != nil {
			writeError(w, http.StatusNotFound, "file_missing", rErr.Error())
			return
		}
	} else {
		fullPath = s.assetStore.FullPath(a.FilePath)
		if !s.assetStore.Exists(a.FilePath) {
			writeError(w, http.StatusNotFound, "file_missing", "asset file not available in hot storage")
			return
		}
	}

	wantThumb := r.URL.Query().Get("thumb") == "1" || strings.EqualFold(r.URL.Query().Get("thumb"), "true")
	if wantThumb {
		cacheKey := a.SHA256 + ":360"
		if cached, ok := s.thumbCache.Get(cacheKey); ok {
			w.Header().Set("Content-Type", "image/jpeg")
			w.Header().Set("Cache-Control", "private, max-age=3600")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(cached)
			return
		}
		if thumbBytes, ok := assets.GenerateThumbnail(fullPath, 360); ok {
			s.thumbCache.Put(cacheKey, thumbBytes)
			w.Header().Set("Content-Type", "image/jpeg")
			w.Header().Set("Cache-Control", "private, max-age=3600")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(thumbBytes)
			return
		}
	}

	w.Header().Set("Content-Type", a.MimeType)
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Header().Set("X-Asset-SHA256", a.SHA256)
	http.ServeFile(w, r, fullPath)
}

func (s *Server) handleQueryLinks(w http.ResponseWriter, r *http.Request) {
	targetType := strings.TrimSpace(r.URL.Query().Get("target_type"))
	targetID := strings.TrimSpace(r.URL.Query().Get("target_id"))
	if targetType == "" || targetID == "" {
		writeError(w, http.StatusBadRequest, "missing_params", "target_type and target_id are required")
		return
	}

	incoming, outgoing, err := s.db.QueryLinksBidirectional(r.Context(), targetType, targetID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"target_type": targetType,
		"target_id":   targetID,
		"incoming":    incoming,
		"outgoing":    outgoing,
	})
}

func (s *Server) handleQueryEntities(w http.ResponseWriter, r *http.Request) {
	kind := strings.TrimSpace(r.URL.Query().Get("kind"))
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))

	items, err := s.db.QueryEntities(r.Context(), kind, q, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"count":    len(items),
		"entities": items,
	})
}

type createJournalRequest struct {
	ID         string   `json:"id,omitempty"`
	Title      string   `json:"title,omitempty"`
	BodyMD     string   `json:"body_md"`
	OccurredAt int64    `json:"occurred_at,omitempty"`
	Tags       []string `json:"tags,omitempty"`
}

func (s *Server) handleCreateJournal(w http.ResponseWriter, r *http.Request) {
	var req createJournalRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if strings.TrimSpace(req.BodyMD) == "" {
		writeError(w, http.StatusBadRequest, "missing_body", "body_md is required")
		return
	}
	entryID := req.ID
	if entryID == "" {
		entryID = id.NewULID()
	}
	links := journal.ExtractLinks("journal", entryID, req.BodyMD)
	entry, err := s.db.CreateJournalEntry(r.Context(), model.JournalEntry{
		ID:         entryID,
		Title:      req.Title,
		BodyMD:     req.BodyMD,
		OccurredAt: req.OccurredAt,
		Tags:       req.Tags,
	}, links)
	if err != nil {
		writeError(w, http.StatusBadRequest, "create_failed", err.Error())
		return
	}
	s.bus.Publish("journal", map[string]any{"id": entry.ID, "title": entry.Title, "links": len(links)})
	writeJSON(w, http.StatusOK, map[string]any{
		"entry": entry,
		"links": links,
	})
}

func (s *Server) handleListJournal(w http.ResponseWriter, r *http.Request) {
	fromMs, toMs, err := parseTimeRange(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_range", err.Error())
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	items, err := s.db.QueryJournalEntriesFiltered(r.Context(), fromMs, toMs, q, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"count":   len(items),
		"entries": items,
	})
}

func (s *Server) handleUpdateJournal(w http.ResponseWriter, r *http.Request) {
	entryID := strings.TrimSpace(r.PathValue("id"))
	if entryID == "" {
		writeError(w, http.StatusBadRequest, "missing_id", "journal id is required")
		return
	}
	var req createJournalRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if strings.TrimSpace(req.BodyMD) == "" {
		writeError(w, http.StatusBadRequest, "missing_body", "body_md is required")
		return
	}
	links := journal.ExtractLinks("journal", entryID, req.BodyMD)
	entry, found, err := s.db.UpdateJournalEntry(r.Context(), model.JournalEntry{
		ID:         entryID,
		Title:      req.Title,
		BodyMD:     req.BodyMD,
		OccurredAt: req.OccurredAt,
		Tags:       req.Tags,
	}, links)
	if err != nil {
		writeError(w, http.StatusBadRequest, "update_failed", err.Error())
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, "not_found", "journal entry not found")
		return
	}
	s.bus.Publish("journal", map[string]any{"id": entry.ID, "title": entry.Title, "action": "updated", "links": len(links)})
	writeJSON(w, http.StatusOK, map[string]any{
		"entry": entry,
		"links": links,
	})
}

func (s *Server) handleDeleteJournal(w http.ResponseWriter, r *http.Request) {
	entryID := strings.TrimSpace(r.PathValue("id"))
	if entryID == "" {
		writeError(w, http.StatusBadRequest, "missing_id", "journal id is required")
		return
	}
	deleted, err := s.db.DeleteJournalEntry(r.Context(), entryID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}
	if !deleted {
		writeError(w, http.StatusNotFound, "not_found", "journal entry not found")
		return
	}
	s.bus.Publish("journal", map[string]any{"id": entryID, "action": "deleted"})
	writeJSON(w, http.StatusOK, map[string]any{
		"deleted": true,
		"id":      entryID,
	})
}

func (s *Server) handleCreateAnnotation(w http.ResponseWriter, r *http.Request) {
	var a model.Annotation
	if err := json.NewDecoder(r.Body).Decode(&a); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if a.ID == "" {
		a.ID = id.NewULID()
	}
	created, err := s.db.CreateAnnotation(r.Context(), a)
	if err != nil {
		writeError(w, http.StatusBadRequest, "create_failed", err.Error())
		return
	}
	s.bus.Publish("annotation", created)
	writeJSON(w, http.StatusOK, map[string]any{"annotation": created})
}

func (s *Server) handleSessionStart(w http.ResponseWriter, r *http.Request) {
	var req model.Session
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if req.ID == "" {
		req.ID = id.NewULID()
	}
	created, err := s.db.StartSession(r.Context(), req)
	if err != nil {
		writeError(w, http.StatusBadRequest, "session_failed", err.Error())
		return
	}
	s.bus.Publish("session", map[string]any{"action": "start", "session": created})
	writeJSON(w, http.StatusOK, map[string]any{"session": created})
}

func (s *Server) handleSessionStop(w http.ResponseWriter, r *http.Request) {
	var req struct {
		EndAt int64  `json:"end_at,omitempty"`
		Note  string `json:"note,omitempty"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}
	stopped, err := s.db.StopActiveSession(r.Context(), req.EndAt, req.Note)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "session_failed", err.Error())
		return
	}
	if stopped == nil {
		writeError(w, http.StatusNotFound, "no_active_session", "no active session to stop")
		return
	}
	s.bus.Publish("session", map[string]any{"action": "stop", "session": stopped})
	writeJSON(w, http.StatusOK, map[string]any{"session": stopped})
}

func (s *Server) handleSessionBackfill(w http.ResponseWriter, r *http.Request) {
	var req model.Session
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if req.ID == "" {
		req.ID = id.NewULIDAt(req.StartAt)
	}
	created, err := s.db.BackfillSession(r.Context(), req)
	if err != nil {
		writeError(w, http.StatusBadRequest, "backfill_failed", err.Error())
		return
	}
	s.bus.Publish("session", map[string]any{"action": "backfill", "session": created})
	writeJSON(w, http.StatusOK, map[string]any{"session": created})
}

func (s *Server) handleDeleteSession(w http.ResponseWriter, r *http.Request) {
	sessionID := strings.TrimSpace(r.PathValue("id"))
	if sessionID == "" {
		writeError(w, http.StatusBadRequest, "missing_id", "session id is required")
		return
	}
	deleted, err := s.db.DeleteSession(r.Context(), sessionID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "delete_failed", err.Error())
		return
	}
	if !deleted {
		writeError(w, http.StatusNotFound, "not_found", "session not found")
		return
	}
	s.bus.Publish("session", map[string]any{"action": "delete", "id": sessionID})
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": sessionID})
}

type applyRulesRequest struct {
	From   int64        `json:"from"`
	To     int64        `json:"to"`
	DryRun bool         `json:"dry_run"`
	Rules  []rules.Rule `json:"rules,omitempty"`
}

func (s *Server) handleApplyRules(w http.ResponseWriter, r *http.Request) {
	var req applyRulesRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if req.To <= 0 {
		req.To = time.Now().UTC().UnixMilli()
	}

	eng := s.ruleEngine
	if len(req.Rules) > 0 {
		var err error
		eng, err = rules.NewEngine(req.Rules)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_rules", err.Error())
			return
		}
	}

	events, err := s.db.QueryWindowEventsRange(r.Context(), req.From, req.To, "")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}

	updates := make(map[string][]string)
	for _, ev := range events {
		tags := eng.Evaluate(ev)
		if len(tags) > 0 {
			updates[ev.ID] = tags
		}
	}

	var updated int64
	if !req.DryRun && len(updates) > 0 {
		updated, err = s.db.UpdateWindowEventAutoTags(r.Context(), updates)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "db_error", err.Error())
			return
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"scanned": len(events),
		"matched": len(updates),
		"updated": updated,
		"dry_run": req.DryRun,
	})
}

func (s *Server) handleWatch(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "stream_unsupported", "streaming unsupported")
		return
	}

	filterSet := make(map[string]struct{})
	if raw := strings.TrimSpace(r.URL.Query().Get("events")); raw != "" {
		for _, part := range strings.Split(raw, ",") {
			if p := strings.TrimSpace(part); p != "" {
				filterSet[p] = struct{}{}
			}
		}
	}

	subID, ch := s.bus.Subscribe(64)
	defer s.bus.Unsubscribe(subID)

	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	enc := json.NewEncoder(w)
	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case ev, open := <-ch:
			if !open {
				return
			}
			if len(filterSet) > 0 {
				if _, ok := filterSet[ev.Type]; !ok {
					continue
				}
			}
			if err := enc.Encode(ev); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}
