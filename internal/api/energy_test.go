package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/config"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/energy"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/sqlite"
)

func TestEnergyAcModelEndpointAndEmbeddedAcPage(t *testing.T) {
	dir := t.TempDir()
	db, err := sqlite.Open(filepath.Join(dir, "keeper.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	cfg := config.Default()
	cfg.Server.AuthToken = "test-tok"
	srv := NewServer(cfg, db, nil)
	es := energy.NewService(db, filepath.Join(dir, "energy"))
	srv.SetEnergyService(es)
	h := srv.Handler()

	// 1. Embedded index.html includes Graphite Ledger shell & home/lab thermal route
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `data-route="home/lab"`) || !strings.Contains(rec.Body.String(), `id="view-root"`) {
		t.Fatalf("expected index.html with home/lab route, status=%d", rec.Code)
	}

	// 2. Embedded /js/views/home-lab.js serves 200
	req = httptest.NewRequest(http.MethodGet, "/js/views/home-lab.js", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "export function renderHomeLabView") {
		t.Fatalf("expected /js/views/home-lab.js 200, got %d", rec.Code)
	}

	// 3. GET /api/v1/energy/ac/model with simulator query overrides
	req = httptest.NewRequest(http.MethodGet, "/api/v1/energy/ac/model?target_comfort=21.5&max_heat_hours=7.0", nil)
	req.Header.Set("Authorization", "Bearer test-tok")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for ac/model, got %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Policy   energy.ThermostatPolicy     `json:"policy"`
		Decision energy.AcAutoDecision       `json:"decision"`
		Plan     []energy.DataCollectionItem `json:"data_collection_plan"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode ac/model response: %v", err)
	}
	if body.Policy.TargetTempComfortC != 21.5 || body.Policy.MaxContinuousHeatHours != 7.0 {
		t.Fatalf("expected simulator overrides applied, got %+v", body.Policy)
	}
	if len(body.Decision.RuleTrace) != 7 || len(body.Plan) == 0 {
		t.Fatalf("expected 7 rules and non-empty data_collection_plan, got rules=%d plan=%d", len(body.Decision.RuleTrace), len(body.Plan))
	}

	// 4. PUT /api/v1/energy/config persists thermostat policy
	patchBytes := []byte(`{"thermostat":{"max_continuous_heat_hours":7.5,"target_temp_eco_c":19.0}}`)
	req = httptest.NewRequest(http.MethodPut, "/api/v1/energy/config", bytes.NewReader(patchBytes))
	req.Header.Set("Authorization", "Bearer test-tok")
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for PUT config, got %d: %s", rec.Code, rec.Body.String())
	}
	if got := es.Config().Thermostat; got.MaxContinuousHeatHours != 7.5 || got.TargetTempEcoC != 19.0 {
		t.Fatalf("expected persisted thermostat policy, got %+v", got)
	}
}
