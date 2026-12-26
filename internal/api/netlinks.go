package api

import (
	"net/http"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/netlinks"
)

func (s *Server) handleNetLinksOverview(w http.ResponseWriter, r *http.Request) {
	resp := netlinks.DefaultStore().GetOverview(r.Context(), netlinks.DataDir(), time.Now())
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleNetLinksSeries(w http.ResponseWriter, r *http.Request) {
	resp := netlinks.DefaultStore().GetSeries(r.Context(), netlinks.DataDir(), r.URL.Query().Get("range"), time.Now())
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleNetLinksBenchmarks(w http.ResponseWriter, r *http.Request) {
	limit := queryInt(r, "limit", 30)
	resp := netlinks.DefaultStore().GetBenchmarks(r.Context(), netlinks.DataDir(), limit)
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleNetLinksEvents(w http.ResponseWriter, r *http.Request) {
	limit := queryInt(r, "limit", 50)
	resp := netlinks.DefaultStore().GetEvents(r.Context(), netlinks.DataDir(), limit)
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleNetLinksDiagnostics(w http.ResponseWriter, r *http.Request) {
	resp := netlinks.GetDiagnostics(netlinks.DataDir())
	writeJSON(w, http.StatusOK, resp)
}
