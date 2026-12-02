package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/archive"
)

func (s *Server) handleRestoreAsset(w http.ResponseWriter, r *http.Request) {
	if s.archiver == nil {
		writeError(w, http.StatusServiceUnavailable, "archive_disabled", "archive manager not configured")
		return
	}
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
	if err := s.archiver.RestoreAssetToHot(r.Context(), a); err != nil {
		writeError(w, http.StatusInternalServerError, "restore_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":       "ok",
		"id":           a.ID,
		"storage_tier": "hot",
		"file_path":    a.FilePath,
	})
}

func (s *Server) handleArchiveStatus(w http.ResponseWriter, r *http.Request) {
	if s.archiver == nil {
		writeError(w, http.StatusServiceUnavailable, "archive_disabled", "archive manager not configured")
		return
	}
	st, err := s.archiver.Status(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "archive_status_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleArchiveRun(w http.ResponseWriter, r *http.Request) {
	if s.archiver == nil {
		writeError(w, http.StatusServiceUnavailable, "archive_disabled", "archive manager not configured")
		return
	}
	var req archive.RunRequest
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}
	report, err := s.archiver.Run(r.Context(), req)
	if err != nil {
		writeError(w, http.StatusConflict, "archive_run_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, report)
}
