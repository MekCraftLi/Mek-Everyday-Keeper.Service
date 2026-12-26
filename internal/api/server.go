package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/archive"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/camera"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/config"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/energy"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/events"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/fleet"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/manga"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/model"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/routers"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/rules"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/assets"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/sqlite"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/version"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/web"
)

type Server struct {
	cfg            config.Config
	db             *sqlite.DB
	assetStore     *assets.Store
	archiver       *archive.Manager
	energySvc      *energy.Service
	cameraSvc      *camera.Service
	routersSvc     *routers.Service
	fleetSvc       *fleet.Service
	mangaSvc       *manga.Service
	thumbCache     *assets.ThumbCache
	ruleEngine     *rules.Engine
	bus            *events.Bus
	tailscaledSock string
	startedAt      time.Time
	mux            *http.ServeMux

	statusMu        sync.Mutex
	statusRefreshMu sync.Mutex
	statusCounts    model.StatusCounts
	statusCached    bool
	statusCacheAt   time.Time
}

func NewServer(cfg config.Config, db *sqlite.DB, assetStore *assets.Store) *Server {
	thumbLimit := int64(cfg.Storage.ThumbCacheMaxMB) * 1024 * 1024
	if thumbLimit <= 0 {
		thumbLimit = 64 * 1024 * 1024
	}
	eng, _ := rules.NewEngine(nil)
	s := &Server{
		cfg:        cfg,
		db:         db,
		assetStore: assetStore,
		thumbCache: assets.NewThumbCache(thumbLimit),
		ruleEngine: eng,
		bus:        events.NewBus(),
		startedAt:  time.Now().UTC(),
		mux:        http.NewServeMux(),
	}
	s.registerRoutes()
	return s
}

func (s *Server) SetArchiver(m *archive.Manager) {
	s.archiver = m
}

func (s *Server) SetRuleEngine(eng *rules.Engine) {
	s.ruleEngine = eng
}

func (s *Server) Bus() *events.Bus {
	return s.bus
}

func (s *Server) registerRoutes() {
	s.mux.HandleFunc("GET /api/v1/status", s.handleStatus)
	s.mux.HandleFunc("GET /api/v1/net/probe", s.handleNetProbeGet)
	s.mux.HandleFunc("POST /api/v1/net/probe", s.handleNetProbePost)

	// Mek-Net multi-link observability endpoints
	s.mux.HandleFunc("GET /api/v1/net/links/overview", s.handleNetLinksOverview)
	s.mux.HandleFunc("GET /api/v1/net/links/series", s.handleNetLinksSeries)
	s.mux.HandleFunc("GET /api/v1/net/links/benchmarks", s.handleNetLinksBenchmarks)
	s.mux.HandleFunc("GET /api/v1/net/links/events", s.handleNetLinksEvents)
	s.mux.HandleFunc("GET /api/v1/net/links/diagnostics", s.handleNetLinksDiagnostics)
	s.mux.HandleFunc("POST /api/v1/ingest/events", s.handleIngestEvents)
	s.mux.HandleFunc("POST /api/v1/ingest/metrics", s.handleIngestMetrics)
	s.mux.HandleFunc("HEAD /api/v1/ingest/assets", s.handleHeadAsset)
	s.mux.HandleFunc("PUT /api/v1/ingest/assets/{id}", s.handlePutAsset)
	s.mux.HandleFunc("POST /api/v1/ingest/entities", s.handleIngestEntities)

	// Query, journal, annotations, sessions, rules, assets & watch
	s.mux.HandleFunc("GET /api/v1/devices", s.handleListDevices)
	s.mux.HandleFunc("GET /api/v1/query/insights", s.handleQueryInsights)
	s.mux.HandleFunc("GET /api/v1/query/overview", s.handleQueryOverview)
	s.mux.HandleFunc("GET /api/v1/query/summary", s.handleQuerySummary)
	s.mux.HandleFunc("GET /api/v1/query/timeline", s.handleQueryTimeline)
	s.mux.HandleFunc("GET /api/v1/query/metrics", s.handleQueryMetrics)
	s.mux.HandleFunc("GET /api/v1/query/assets", s.handleQueryAssets)
	s.mux.HandleFunc("GET /api/v1/query/links", s.handleQueryLinks)
	s.mux.HandleFunc("GET /api/v1/query/entities", s.handleQueryEntities)
	s.mux.HandleFunc("GET /api/v1/assets/{id}", s.handleGetAsset)
	s.mux.HandleFunc("POST /api/v1/assets/{id}/restore", s.handleRestoreAsset)
	s.mux.HandleFunc("GET /api/v1/archive/status", s.handleArchiveStatus)
	s.mux.HandleFunc("POST /api/v1/archive/run", s.handleArchiveRun)
	s.mux.HandleFunc("POST /api/v1/journal", s.handleCreateJournal)
	s.mux.HandleFunc("GET /api/v1/journal", s.handleListJournal)
	s.mux.HandleFunc("PUT /api/v1/journal/{id}", s.handleUpdateJournal)
	s.mux.HandleFunc("DELETE /api/v1/journal/{id}", s.handleDeleteJournal)
	s.mux.HandleFunc("POST /api/v1/annotations", s.handleCreateAnnotation)
	s.mux.HandleFunc("GET /api/v1/sessions", s.handleListSessions)
	s.mux.HandleFunc("POST /api/v1/sessions/start", s.handleSessionStart)
	s.mux.HandleFunc("POST /api/v1/sessions/stop", s.handleSessionStop)
	s.mux.HandleFunc("POST /api/v1/sessions/backfill", s.handleSessionBackfill)
	s.mux.HandleFunc("DELETE /api/v1/sessions/{id}", s.handleDeleteSession)
	s.mux.HandleFunc("POST /api/v1/rules/apply", s.handleApplyRules)
	s.mux.HandleFunc("GET /api/v1/watch", s.handleWatch)

	// Unified Electricity Meter & Midea AC endpoints
	s.mux.HandleFunc("GET /api/v1/energy/overview", s.handleEnergyOverview)
	s.mux.HandleFunc("GET /api/v1/energy/ac/detail", s.handleEnergyAcDetail)
	s.mux.HandleFunc("GET /api/v1/energy/ac/model", s.handleEnergyAcModel)
	s.mux.HandleFunc("POST /api/v1/energy/ac/feedback", s.handleEnergyAcFeedback)
	s.mux.HandleFunc("POST /api/v1/energy/sample", s.handleEnergySample)
	s.mux.HandleFunc("POST /api/v1/energy/ac/sample", s.handleEnergyAcSample)
	s.mux.HandleFunc("POST /api/v1/energy/test-notify", s.handleEnergyTestNotify)
	s.mux.HandleFunc("GET /api/v1/energy/config", s.handleEnergyGetConfig)
	s.mux.HandleFunc("PUT /api/v1/energy/config", s.handleEnergyPutConfig)
	s.mux.HandleFunc("POST /api/v1/energy/config", s.handleEnergyPutConfig)
	s.mux.HandleFunc("GET /api/v1/energy/export.csv", s.handleEnergyExportCSV)
	s.mux.HandleFunc("GET /api/v1/energy/ac/export.csv", s.handleEnergyAcExportCSV)

	// BK7252NL Wi-Fi Camera hourly snapshot & IR control endpoints
	s.mux.HandleFunc("GET /api/v1/camera/overview", s.handleCameraOverview)
	s.mux.HandleFunc("GET /api/v1/camera/battery", s.handleCameraBattery)
	s.mux.HandleFunc("GET /api/v1/camera/stream", s.handleCameraStream)
	s.mux.HandleFunc("POST /api/v1/camera/video", s.handleCameraSynthesizeVideo)
	s.mux.HandleFunc("GET /api/v1/camera/video.mp4", s.handleCameraVideoFile)
	s.mux.HandleFunc("POST /api/v1/camera/probe", s.handleCameraProbe)
	s.mux.HandleFunc("POST /api/v1/camera/capture", s.handleCameraCapture)
	s.mux.HandleFunc("POST /api/v1/camera/push", s.handleCameraPush)
	s.mux.HandleFunc("POST /api/v1/camera/control", s.handleCameraControl)
	s.mux.HandleFunc("GET /api/v1/camera/config", s.handleCameraGetConfig)
	s.mux.HandleFunc("PUT /api/v1/camera/config", s.handleCameraPutConfig)

	// OpenWrt / Linux Router resource telemetry endpoints
	s.mux.HandleFunc("GET /api/v1/routers/overview", s.handleRoutersOverview)
	s.mux.HandleFunc("POST /api/v1/routers/probe", s.handleRoutersProbe)
	s.mux.HandleFunc("GET /api/v1/routers/config", s.handleRoutersGetConfig)
	s.mux.HandleFunc("PUT /api/v1/routers/config", s.handleRoutersPutConfig)

	// Extensible multi-source Manga proxy & local library endpoints
	s.registerMangaRoutes()

	// Unified Fleet Spec Maintainer & Public 3-Tier Storage Gateway endpoints
	s.registerFleetRoutes()
}

func (s *Server) Handler() http.Handler {
	apiHandler := AuthMiddleware(s.cfg.Server.AuthToken, BodyLimitAndGzipMiddleware(s.cfg.Server.MaxBodyBytes, s.mux))
	webHandler := web.Handler()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			apiHandler.ServeHTTP(w, r)
			return
		}
		webHandler.ServeHTTP(w, r)
	})
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	const statusCacheTTL = 60 * time.Second
	now := time.Now()
	s.statusMu.Lock()
	cached := s.statusCached && now.Sub(s.statusCacheAt) < statusCacheTTL
	counts := s.statusCounts
	s.statusMu.Unlock()

	if !cached {
		s.statusRefreshMu.Lock()
		// Double-check after acquiring refresh lock to prevent concurrent full-table scans.
		now = time.Now()
		s.statusMu.Lock()
		cached = s.statusCached && now.Sub(s.statusCacheAt) < statusCacheTTL
		counts = s.statusCounts
		s.statusMu.Unlock()

		if !cached {
			fresh, err := s.db.GetStatusCounts(r.Context())
			if err != nil {
				s.statusRefreshMu.Unlock()
				writeError(w, http.StatusInternalServerError, "db_error", err.Error())
				return
			}
			s.statusMu.Lock()
			s.statusCounts = fresh
			s.statusCached = true
			s.statusCacheAt = time.Now()
			counts = fresh
			s.statusMu.Unlock()
		}
		s.statusRefreshMu.Unlock()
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
