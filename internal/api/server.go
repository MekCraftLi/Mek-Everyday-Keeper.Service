package api

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/config"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/assets"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/sqlite"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/version"
)

type Server struct {
	cfg        config.Config
	db         *sqlite.DB
	assetStore *assets.Store
	startedAt  time.Time
	mux        *http.ServeMux
}

func NewServer(cfg config.Config, db *sqlite.DB, assetStore *assets.Store) *Server {
	s := &Server{
		cfg:        cfg,
		db:         db,
		assetStore: assetStore,
		startedAt:  time.Now().UTC(),
		mux:        http.NewServeMux(),
	}
	s.registerRoutes()
	return s
}

func (s *Server) registerRoutes() {
	s.mux.HandleFunc("GET /api/v1/status", s.handleStatus)
	s.mux.HandleFunc("POST /api/v1/ingest/events", s.handleIngestEvents)
	s.mux.HandleFunc("POST /api/v1/ingest/metrics", s.handleIngestMetrics)
	s.mux.HandleFunc("HEAD /api/v1/ingest/assets", s.handleHeadAsset)
	s.mux.HandleFunc("PUT /api/v1/ingest/assets/{id}", s.handlePutAsset)
	s.mux.HandleFunc("POST /api/v1/ingest/entities", s.handleIngestEntities)
}

func (s *Server) Handler() http.Handler {
	h := BodyLimitAndGzipMiddleware(s.cfg.Server.MaxBodyBytes, s.mux)
	return AuthMiddleware(s.cfg.Server.AuthToken, h)
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	counts, err := s.db.GetStatusCounts(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":         "ok",
		"service":        version.ServiceName,
		"version":        version.Version,
		"uptime_sec":     int64(time.Since(s.startedAt).Seconds()),
		"server_time_ms": time.Now().UTC().UnixMilli(),
		"counts":         counts,
	})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]string{
			"code":    code,
			"message": message,
		},
	})
}
