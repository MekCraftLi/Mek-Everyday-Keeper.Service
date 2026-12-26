package api

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/routers"
)

func (s *Server) SetRoutersService(svc *routers.Service) {
	s.routersSvc = svc
}

func (s *Server) handleRoutersOverview(w http.ResponseWriter, r *http.Request) {
	if s.fleetSvc != nil {
		writeJSON(w, http.StatusOK, s.fleetSvc.RouterOverview())
		return
	}
	if s.routersSvc == nil {
		writeJSON(w, http.StatusOK, routers.OverviewResponse{
			Enabled: false,
			Routers: []routers.RouterLiveState{},
		})
		return
	}
	writeJSON(w, http.StatusOK, s.routersSvc.Overview())
}

func (s *Server) handleRoutersProbe(w http.ResponseWriter, r *http.Request) {
	if s.fleetSvc != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		if nodes, err := s.fleetSvc.Store().ListNodes(ctx); err == nil {
			for _, n := range nodes {
				if n.Role == "router" && n.Management == "managed" && n.Touch != "never" {
					_, _ = s.fleetSvc.ProbeNode(ctx, n.ID)
				}
			}
		}
		writeJSON(w, http.StatusOK, s.fleetSvc.RouterOverview())
		return
	}
	if s.routersSvc == nil {
		writeError(w, http.StatusServiceUnavailable, "routers_unavailable", "routers service not initialized")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	ov, err := s.routersSvc.ProbeAll(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "routers_probe_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, ov)
}

func (s *Server) handleRoutersGetConfig(w http.ResponseWriter, r *http.Request) {
	if s.routersSvc == nil {
		writeError(w, http.StatusServiceUnavailable, "routers_unavailable", "routers service not initialized")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"config": s.routersSvc.Config(),
	})
}

func (s *Server) handleRoutersPutConfig(w http.ResponseWriter, r *http.Request) {
	if s.routersSvc == nil {
		writeError(w, http.StatusServiceUnavailable, "routers_unavailable", "routers service not initialized")
		return
	}
	var next routers.AppConfig
	if err := json.NewDecoder(r.Body).Decode(&next); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	updated, err := s.routersSvc.UpdateConfig(next)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "routers_config_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"config": updated,
	})
}
