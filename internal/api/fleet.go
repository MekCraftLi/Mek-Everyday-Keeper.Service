package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/fleet"
)

func (s *Server) SetFleetService(svc *fleet.Service) {
	s.fleetSvc = svc
}

func (s *Server) registerFleetRoutes() {
	// Unified Spec Maintainer & Multi-Node Fleet Control Plane
	s.mux.HandleFunc("GET /api/v1/fleet/overview", s.handleFleetOverview)
	s.mux.HandleFunc("GET /api/v1/fleet/nodes", s.handleFleetListNodes)
	s.mux.HandleFunc("PUT /api/v1/fleet/nodes/{id}", s.handleFleetUpsertNode)
	s.mux.HandleFunc("DELETE /api/v1/fleet/nodes/{id}", s.handleFleetDeleteNode)
	s.mux.HandleFunc("POST /api/v1/fleet/nodes/{id}/probe", s.handleFleetProbeNode)
	s.mux.HandleFunc("POST /api/v1/fleet/nodes/{id}/sync", s.handleFleetSyncNode)
	s.mux.HandleFunc("GET /api/v1/fleet/discovery", s.handleFleetDiscovery)

	s.mux.HandleFunc("GET /api/v1/fleet/services", s.handleFleetListServices)
	s.mux.HandleFunc("PUT /api/v1/fleet/services", s.handleFleetSaveServices)
	s.mux.HandleFunc("PUT /api/v1/fleet/services/{id}", s.handleFleetUpsertService)
	s.mux.HandleFunc("POST /api/v1/fleet/services/{id}/action", s.handleFleetServiceAction)
	s.mux.HandleFunc("GET /api/v1/fleet/services/{id}/logs", s.handleFleetServiceLogs)

	s.mux.HandleFunc("GET /api/v1/fleet/domains", s.handleFleetGetDomains)
	s.mux.HandleFunc("PUT /api/v1/fleet/domains", s.handleFleetSaveDomains)
	s.mux.HandleFunc("POST /api/v1/fleet/domains/sync", s.handleFleetSyncDomains)
	s.mux.HandleFunc("POST /api/v1/fleet/net/control", s.handleFleetNetControl)

	s.mux.HandleFunc("GET /api/v1/fleet/toolchains", s.handleFleetGetToolchains)
	s.mux.HandleFunc("PUT /api/v1/fleet/toolchains", s.handleFleetSaveToolchains)
	s.mux.HandleFunc("GET /api/v1/fleet/projects", s.handleFleetGetProjects)
	s.mux.HandleFunc("PUT /api/v1/fleet/projects", s.handleFleetSaveProjects)

	s.mux.HandleFunc("GET /api/v1/fleet/manifest", s.handleFleetGetManifest)
	s.mux.HandleFunc("POST /api/v1/fleet/manifest/render", s.handleFleetRenderManifest)
	s.mux.HandleFunc("GET /api/v1/fleet/audit", s.handleFleetAudit)
	s.mux.HandleFunc("GET /api/v1/fleet/watchdog", s.handleFleetWatchdog)

	// Unified 3-Tier Public Storage Gateway
	s.mux.HandleFunc("GET /api/v1/storage/overview", s.handleStorageOverview)
	s.mux.HandleFunc("GET /api/v1/storage/list", s.handleStorageList)
	s.mux.HandleFunc("POST /api/v1/storage/put", s.handleStoragePut)
	s.mux.HandleFunc("POST /api/v1/storage/fetch", s.handleStorageFetch)
	s.mux.HandleFunc("POST /api/v1/storage/backup", s.handleStorageBackup)
	s.mux.HandleFunc("POST /api/v1/storage/hygiene", s.handleStorageHygiene)
}

func (s *Server) requireFleet(w http.ResponseWriter) bool {
	if s.fleetSvc == nil {
		writeError(w, http.StatusServiceUnavailable, "fleet_unavailable", "fleet control plane is not initialized")
		return false
	}
	return true
}

func writeFleetError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, fleet.ErrForbidden):
		writeError(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, fleet.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, fleet.ErrInvalid):
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "fleet_error", err.Error())
	}
}

func actorFromRequest(r *http.Request) string {
	if a := strings.TrimSpace(r.Header.Get("X-Mek-Actor")); a != "" {
		return a
	}
	return "api"
}

func (s *Server) handleFleetOverview(w http.ResponseWriter, r *http.Request) {
	if !s.requireFleet(w) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	ov, err := s.fleetSvc.Overview(ctx)
	if err != nil {
		writeFleetError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ov)
}

func (s *Server) handleFleetListNodes(w http.ResponseWriter, r *http.Request) {
	if !s.requireFleet(w) {
		return
	}
	nodes, err := s.fleetSvc.ListNodesLive(r.Context())
	if err != nil {
		writeFleetError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"nodes": nodes})
}

func (s *Server) handleFleetUpsertNode(w http.ResponseWriter, r *http.Request) {
	if !s.requireFleet(w) {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	var n fleet.NodeSpec
	if err := json.NewDecoder(r.Body).Decode(&n); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if n.ID == "" {
		n.ID = id
	}
	if id != "" && n.ID != id {
		writeError(w, http.StatusBadRequest, "id_mismatch", "path id and payload id must match")
		return
	}
	saved, err := s.fleetSvc.UpsertNode(r.Context(), actorFromRequest(r), n)
	if err != nil {
		writeFleetError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "node": saved})
}

func (s *Server) handleFleetDeleteNode(w http.ResponseWriter, r *http.Request) {
	if !s.requireFleet(w) {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if err := s.fleetSvc.DeleteNode(r.Context(), actorFromRequest(r), id); err != nil {
		writeFleetError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": id})
}

func (s *Server) handleFleetProbeNode(w http.ResponseWriter, r *http.Request) {
	if !s.requireFleet(w) {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	live, err := s.fleetSvc.ProbeNode(ctx, id)
	if err != nil {
		writeFleetError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "node": live})
}

func (s *Server) handleFleetSyncNode(w http.ResponseWriter, r *http.Request) {
	if !s.requireFleet(w) {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	res, err := s.fleetSvc.SyncNodeSpec(ctx, id)
	if err != nil {
		writeFleetError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": res})
}

func (s *Server) handleFleetDiscovery(w http.ResponseWriter, r *http.Request) {
	if !s.requireFleet(w) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	devs, err := s.fleetSvc.Discover(ctx)
	if err != nil {
		writeFleetError(w, err)
		return
	}
	unmanaged := 0
	for _, d := range devs {
		if !d.Managed {
			unmanaged++
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"devices":   devs,
		"total":     len(devs),
		"unmanaged": unmanaged,
	})
}

func (s *Server) handleFleetListServices(w http.ResponseWriter, r *http.Request) {
	if !s.requireFleet(w) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	svcs, err := s.fleetSvc.ListServices(ctx)
	if err != nil {
		writeFleetError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"services": svcs})
}

func (s *Server) handleFleetSaveServices(w http.ResponseWriter, r *http.Request) {
	if !s.requireFleet(w) {
		return
	}
	var f fleet.ServicesFile
	if err := json.NewDecoder(r.Body).Decode(&f); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	saved, err := s.fleetSvc.SaveServices(r.Context(), actorFromRequest(r), f)
	if err != nil {
		writeFleetError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "services": saved})
}

func (s *Server) handleFleetUpsertService(w http.ResponseWriter, r *http.Request) {
	if !s.requireFleet(w) {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	var svc fleet.ServiceSpec
	if err := json.NewDecoder(r.Body).Decode(&svc); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if svc.ID == "" {
		svc.ID = id
	}
	if err := s.fleetSvc.SaveService(r.Context(), svc); err != nil {
		writeFleetError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "service": svc})
}

func (s *Server) handleFleetServiceAction(w http.ResponseWriter, r *http.Request) {
	if !s.requireFleet(w) {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	var body struct {
		Action  string `json:"action"`
		Confirm bool   `json:"confirm"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	res, err := s.fleetSvc.ControlService(ctx, actorFromRequest(r), id, body.Action, body.Confirm)
	if err != nil {
		writeFleetError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": res})
}

func (s *Server) handleFleetServiceLogs(w http.ResponseWriter, r *http.Request) {
	if !s.requireFleet(w) {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	lines := 80
	if raw := strings.TrimSpace(r.URL.Query().Get("lines")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			lines = n
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	logs, err := s.fleetSvc.GetServiceLogs(ctx, id, lines)
	if err != nil {
		writeFleetError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "lines": lines, "logs": logs})
}

func (s *Server) handleFleetGetDomains(w http.ResponseWriter, r *http.Request) {
	if !s.requireFleet(w) {
		return
	}
	df, err := s.fleetSvc.ListDomains(r.Context())
	if err != nil {
		writeFleetError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, df)
}

func (s *Server) handleFleetSaveDomains(w http.ResponseWriter, r *http.Request) {
	if !s.requireFleet(w) {
		return
	}
	var df fleet.DomainsFile
	if err := json.NewDecoder(r.Body).Decode(&df); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	saved, err := s.fleetSvc.SaveDomains(r.Context(), actorFromRequest(r), df)
	if err != nil {
		writeFleetError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "domains": saved})
}

func (s *Server) handleFleetSyncDomains(w http.ResponseWriter, r *http.Request) {
	if !s.requireFleet(w) {
		return
	}
	var body struct {
		Apply bool `json:"apply"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	var (
		res fleet.DomainSyncResult
		err error
	)
	if body.Apply {
		res, err = s.fleetSvc.ApplyDomainSync(ctx, actorFromRequest(r))
	} else {
		res, err = s.fleetSvc.PlanDomainSync(ctx)
	}
	if err != nil {
		writeFleetError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleFleetNetControl(w http.ResponseWriter, r *http.Request) {
	if !s.requireFleet(w) {
		return
	}
	var body struct {
		Action string `json:"action"`
		LinkID string `json:"link_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	res, err := s.fleetSvc.ControlMekNet(ctx, actorFromRequest(r), body.Action, body.LinkID)
	if err != nil {
		writeFleetError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": res})
}

func (s *Server) handleFleetGetToolchains(w http.ResponseWriter, r *http.Request) {
	if !s.requireFleet(w) {
		return
	}
	tf, err := s.fleetSvc.ListToolchains(r.Context())
	if err != nil {
		writeFleetError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, tf)
}

func (s *Server) handleFleetSaveToolchains(w http.ResponseWriter, r *http.Request) {
	if !s.requireFleet(w) {
		return
	}
	var tf fleet.ToolchainsFile
	if err := json.NewDecoder(r.Body).Decode(&tf); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	saved, err := s.fleetSvc.SaveToolchains(r.Context(), actorFromRequest(r), tf)
	if err != nil {
		writeFleetError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "toolchains": saved})
}

func (s *Server) handleFleetGetProjects(w http.ResponseWriter, r *http.Request) {
	if !s.requireFleet(w) {
		return
	}
	pf, err := s.fleetSvc.ListProjects(r.Context())
	if err != nil {
		writeFleetError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, pf)
}

func (s *Server) handleFleetSaveProjects(w http.ResponseWriter, r *http.Request) {
	if !s.requireFleet(w) {
		return
	}
	var pf fleet.ProjectsFile
	if err := json.NewDecoder(r.Body).Decode(&pf); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	saved, err := s.fleetSvc.SaveProjects(r.Context(), actorFromRequest(r), pf)
	if err != nil {
		writeFleetError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "projects": saved})
}

func (s *Server) handleFleetGetManifest(w http.ResponseWriter, r *http.Request) {
	if !s.requireFleet(w) {
		return
	}
	path := s.fleetSvc.Config().ManifestPath
	raw, err := os.ReadFile(path)
	if err != nil {
		md, rerr := s.fleetSvc.RenderManifest()
		if rerr != nil {
			writeFleetError(w, rerr)
			return
		}
		raw = []byte(md)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path":     path,
		"markdown": string(raw),
	})
}

func (s *Server) handleFleetRenderManifest(w http.ResponseWriter, r *http.Request) {
	if !s.requireFleet(w) {
		return
	}
	md, err := s.fleetSvc.RenderManifest()
	if err != nil {
		writeFleetError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"path":     s.fleetSvc.Config().ManifestPath,
		"bytes":    len(md),
		"markdown": md,
	})
}

func (s *Server) handleFleetAudit(w http.ResponseWriter, r *http.Request) {
	if !s.requireFleet(w) {
		return
	}
	limit := 50
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	events, err := s.fleetSvc.Store().ReadAudit(limit)
	if err != nil {
		writeFleetError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events})
}

func (s *Server) handleFleetWatchdog(w http.ResponseWriter, r *http.Request) {
	if !s.requireFleet(w) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"watchdogs": s.fleetSvc.WatchdogStatus()})
}

// --- Unified 3-Tier Public Storage Gateway Handlers ---

func (s *Server) handleStorageOverview(w http.ResponseWriter, r *http.Request) {
	if !s.requireFleet(w) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	ov, err := s.fleetSvc.StorageOverview(ctx)
	if err != nil {
		writeFleetError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ov)
}

func (s *Server) handleStorageList(w http.ResponseWriter, r *http.Request) {
	if !s.requireFleet(w) {
		return
	}
	tier := 0
	if raw := strings.TrimSpace(r.URL.Query().Get("tier")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_tier", "tier must be 0, 1, or 2")
			return
		}
		tier = n
	}
	ns := strings.TrimSpace(r.URL.Query().Get("namespace"))
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	objs, err := s.fleetSvc.StorageList(ctx, tier, ns)
	if err != nil {
		writeFleetError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"tier":      tier,
		"namespace": ns,
		"objects":   objs,
	})
}

func (s *Server) handleStoragePut(w http.ResponseWriter, r *http.Request) {
	if !s.requireFleet(w) {
		return
	}
	var body struct {
		Tier          int    `json:"tier"`
		Namespace     string `json:"namespace"`
		Name          string `json:"name"`
		SourcePath    string `json:"source_path"`
		ContentBase64 string `json:"content_base64"`
		VerifySHA256  bool   `json:"verify_sha256"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	req := fleet.StoragePutRequest{
		Tier:         body.Tier,
		Namespace:    body.Namespace,
		Name:         body.Name,
		SourcePath:   body.SourcePath,
		VerifySHA256: body.VerifySHA256,
	}
	if body.ContentBase64 != "" {
		raw, err := base64.StdEncoding.DecodeString(body.ContentBase64)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_base64", err.Error())
			return
		}
		req.Data = raw
	}
	ctx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
	defer cancel()
	res, err := s.fleetSvc.StoragePut(ctx, actorFromRequest(r), req)
	if err != nil {
		writeFleetError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleStorageFetch(w http.ResponseWriter, r *http.Request) {
	if !s.requireFleet(w) {
		return
	}
	var req fleet.StorageFetchRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
	defer cancel()
	res, err := s.fleetSvc.StorageFetch(ctx, actorFromRequest(r), req)
	if err != nil {
		writeFleetError(w, err)
		return
	}
	// Do not serialize raw binary body inside JSON if written to DestPath.
	if req.DestPath != "" {
		res.Data = nil
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleStorageBackup(w http.ResponseWriter, r *http.Request) {
	if !s.requireFleet(w) {
		return
	}
	var body struct {
		JobID string `json:"job_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if strings.TrimSpace(body.JobID) == "" {
		body.JobID = "hub-control-plane"
	}
	ctx, cancel := context.WithTimeout(r.Context(), 180*time.Second)
	defer cancel()
	res, err := s.fleetSvc.RunBackupJob(ctx, actorFromRequest(r), body.JobID)
	if err != nil {
		writeFleetError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleStorageHygiene(w http.ResponseWriter, r *http.Request) {
	if !s.requireFleet(w) {
		return
	}
	var body struct {
		DryRun bool `json:"dry_run"`
	}
	body.DryRun = true
	_ = json.NewDecoder(r.Body).Decode(&body)
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	res, err := s.fleetSvc.RunHygiene(ctx, actorFromRequest(r), body.DryRun)
	if err != nil {
		writeFleetError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
