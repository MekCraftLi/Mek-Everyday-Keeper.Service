package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/energy"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/query"
)

func (s *Server) handleQueryInsights(w http.ResponseWriter, r *http.Request) {
	fromMs, toMs, err := parseTimeRange(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_range", err.Error())
		return
	}
	deviceID := strings.TrimSpace(r.URL.Query().Get("device_id"))
	tzOffsetMin := 480
	if rawTZ := strings.TrimSpace(r.URL.Query().Get("tz_offset_min")); rawTZ != "" {
		if n, err := strconv.Atoi(rawTZ); err == nil && n >= -720 && n <= 840 {
			tzOffsetMin = n
		}
	}
	trendDays := 7
	if rawDays := strings.TrimSpace(r.URL.Query().Get("days")); rawDays != "" {
		if n, err := strconv.Atoi(rawDays); err == nil && n >= 1 && n <= 30 {
			trendDays = n
		}
	}

	events, err := s.db.QueryWindowEventsRange(r.Context(), fromMs, toMs, deviceID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}
	events = query.ClampEventsToRange(events, fromMs, toMs)

	loc := time.FixedZone("client", tzOffsetMin*60)
	trendFromMs := time.UnixMilli(toMs).In(loc).AddDate(0, 0, -trendDays).UnixMilli()
	if trendFromMs > fromMs {
		trendFromMs = fromMs
	}
	trendEvents, err := s.db.QueryWindowEventsRange(r.Context(), trendFromMs, toMs, deviceID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}
	trendEvents = query.ClampEventsToRange(trendEvents, trendFromMs, toMs)

	devices, _ := s.db.ListDevices(r.Context())
	devOS := make(map[string]string, len(devices))
	for _, d := range devices {
		devOS[d.ID] = d.OS
	}

	entities, _ := s.db.QueryEntities(r.Context(), "app_info", "", 500)
	appMeta := make(map[string]query.AppMetaInfo, len(entities)*2)
	for _, ent := range entities {
		var payload struct {
			AppLabel    string `json:"app_label"`
			IconDataURL string `json:"icon_data_url"`
		}
		if err := json.Unmarshal(ent.DataJSON, &payload); err != nil {
			continue
		}
		info := query.AppMetaInfo{Label: payload.AppLabel, IconURL: payload.IconDataURL}
		lk := strings.ToLower(ent.ExternalKey)
		if ent.DeviceID != "" {
			appMeta[ent.DeviceID+":"+lk] = info
		}
		if _, exists := appMeta[lk]; !exists {
			appMeta[lk] = info
		}
	}

	report := query.BuildInsights(events, trendEvents, devOS, appMeta, tzOffsetMin, toMs, trendDays)

	// Optional ambient room climate & energy context from unified SQLite DB
	var ambient map[string]any
	if s.energySvc != nil {
		now := time.Now().Local()
		cfg := s.energySvc.Config()
		mStats, _ := energy.ComputeDashboardStats(r.Context(), cfg, s.db.Read(), now)
		acStats, _ := energy.ComputeAcStats(r.Context(), s.db.Read(), now.Unix())
		ambient = map[string]any{
			"meter": mStats,
			"ac":    acStats,
		}
	}

	// Count phone pickups if recorded in metric_samples ("usage.pickups")
	var pickupsTotal int64
	if samples, err := s.db.QueryMetricSamplesRange(r.Context(), deviceID, "usage.pickups", fromMs, toMs); err == nil {
		for _, smp := range samples {
			pickupsTotal += int64(smp.Value)
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"from":           fromMs,
		"to":             toMs,
		"device_id":      deviceID,
		"insights":       report,
		"pickups_total":  pickupsTotal,
		"ambient_energy": ambient,
	})
}
