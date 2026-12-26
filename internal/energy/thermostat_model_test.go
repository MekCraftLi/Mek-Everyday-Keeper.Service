package energy

import (
	"context"
	"database/sql"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/sqlite"
)

func TestComputeAcThermalModelEmptyDB(t *testing.T) {
	dir := t.TempDir()
	db, err := sqlite.Open(filepath.Join(dir, "keeper.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	cfg := DefaultAppConfig()
	now := time.Date(2026, 12, 16, 21, 30, 0, 0, time.FixedZone("CST", 8*3600))
	rep, err := ComputeAcThermalModel(context.Background(), db.Read(), cfg, nil, now)
	if err != nil {
		t.Fatalf("ComputeAcThermalModel on empty db failed: %v", err)
	}
	if rep.Meta.ModelVersion == "" || len(rep.Decision.RuleTrace) != 7 || len(rep.SetpointMatrix) == 0 || len(rep.RuntimeScenarios) == 0 || len(rep.DataCollectionPlan) == 0 {
		t.Fatalf("unexpected empty report sections: %+v", rep.Meta)
	}
	if rep.Decision.Action != "STAY_OFF" {
		t.Fatalf("expected STAY_OFF on empty db, got %s", rep.Decision.Action)
	}
}

func TestComputeAcThermalModelSyntheticFittingAndDecision(t *testing.T) {
	dir := t.TempDir()
	db, err := sqlite.Open(filepath.Join(dir, "keeper.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	tz := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 12, 16, 22, 0, 0, 0, tz)
	nowTS := now.Unix()

	// Seed flat 0.80 RMB/kWh meter samples
	_, err = db.Write().Exec(`
		INSERT INTO energy_meter_samples (sampled_at, ts, ok, balance, power, delta_seconds, balance_consumed, power_consumed, is_recharge, source)
		VALUES ('2026-12-16T20:00:00+08:00', ?, 1, 50.0, 62.5, 3600, 1.6, 2.0, 0, 'timer')
	`, nowTS-7200)
	if err != nil {
		t.Fatal(err)
	}

	// Seed steady heating points following P = -400 + 60 * dT across dT = 12..24
	baseTS := nowTS - 12*3600
	for i := 0; i < 60; i++ {
		dt := 12.0 + float64(i%13)
		tout := 2.0
		tin := tout + dt
		tset := tin
		pw := -400.0 + 60.0*dt
		ts := baseTS + int64(i*60)
		_, err = db.Write().Exec(`
			INSERT INTO energy_ac_samples (sampled_at, ts, ok, power_on, mode, mode_name, target_temp, indoor_temp, outdoor_temp, aux_heating, realtime_power_w, source)
			VALUES (?, ?, 1, 1, 4, '制热', ?, ?, ?, 0, ?, 'daemon')
		`, FormatLocalTS(ts), ts, tset, tin, tout, pw)
		if err != nil {
			t.Fatal(err)
		}
	}

	// Seed a 4h cooling-down OFF segment with tau = 20h ending 10 min ago, final indoor_temp = 16.0C, outdoor = 1.0C
	offStart := nowTS - 4*3600 - 600
	for i := 0; i <= 60; i++ {
		ts := offStart + int64(i*240)
		elapsedH := float64(i*240) / 3600.0
		tin := 1.0 + 18.5*math.Exp(-elapsedH/20.0)
		if i == 60 {
			tin = 16.0
		}
		_, err = db.Write().Exec(`
			INSERT INTO energy_ac_samples (sampled_at, ts, ok, power_on, mode, mode_name, target_temp, indoor_temp, outdoor_temp, aux_heating, realtime_power_w, source)
			VALUES (?, ?, 1, 0, 4, '关闭', 19.5, ?, 1.0, 0, 4.0, 'daemon')
		`, FormatLocalTS(ts), ts, tin)
		if err != nil {
			t.Fatal(err)
		}
	}

	// Seed desktop device + 25 min continuous active window events ending 30s ago
	_, err = db.Write().Exec(`INSERT INTO devices (id, name, os, last_seen_at) VALUES ('win-main', 'Mek-Host', 'windows', ?)`, nowTS*1000)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 25; i++ {
		sMs := (nowTS - int64((25-i)*60)) * 1000
		eMs := sMs + 58000
		_, err = db.Write().Exec(`
			INSERT INTO window_events (id, device_id, start_at, end_at, duration_ms, process_name, is_idle)
			VALUES (?, 'win-main', ?, ?, 58000, 'WindowsTerminal.exe', 0)
		`, "ev-"+string(rune('a'+i)), sMs, eMs)
		if err != nil {
			t.Fatal(err)
		}
	}

	cfg := DefaultAppConfig()
	rep, err := ComputeAcThermalModel(context.Background(), db.Read(), cfg, nil, now)
	if err != nil {
		t.Fatalf("ComputeAcThermalModel failed: %v", err)
	}

	if !rep.ThermalModel.HeatingOLS.Ready {
		t.Fatalf("expected HeatingOLS.Ready=true")
	}
	if math.Abs(rep.ThermalModel.HeatingOLS.SlopeWPerC-60.0) > 1.0 {
		t.Fatalf("expected slope ~60.0, got %.2f", rep.ThermalModel.HeatingOLS.SlopeWPerC)
	}
	if rep.ThermalModel.HeatingOLS.RSquared < 0.99 {
		t.Fatalf("expected R2 > 0.99 on synthetic linear data, got %.3f", rep.ThermalModel.HeatingOLS.RSquared)
	}
	if !rep.ThermalModel.RCDecay.Ready || rep.ThermalModel.RCDecay.TauMedianHours < 10 || rep.ThermalModel.RCDecay.TauMedianHours > 35 {
		t.Fatalf("unexpected RC decay tau: %+v", rep.ThermalModel.RCDecay)
	}
	if !rep.LiveState.PcActiveNow || rep.LiveState.PcContinuousMin < 20 {
		t.Fatalf("expected active PC >=20m, got active=%v min=%.1f", rep.LiveState.PcActiveNow, rep.LiveState.PcContinuousMin)
	}
	if rep.Decision.Action != "TURN_ON_HEAT" {
		t.Fatalf("expected TURN_ON_HEAT at 22:00 with active PC and Tin=16.0C, got %s (%s)", rep.Decision.Action, rep.Decision.ReasonSummary)
	}
}

func TestComputeAcThermalModelAgainstLiveDB(t *testing.T) {
	p := os.Getenv("KEEPER_LIVE_DB")
	if p == "" {
		t.Skip("set KEEPER_LIVE_DB to run against real keeper.db")
	}
	db, err := sql.Open("sqlite", "file:"+p+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	t0 := time.Now()
	rep, err := ComputeAcThermalModel(context.Background(), db, DefaultAppConfig(), nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("elapsed=%v samples=%d steady=%d", time.Since(t0), rep.Meta.AcSamplesTotal, rep.Meta.SteadySamples)
	t.Logf("OLS=%s R2=%.3f RMSE=%.1f MAE=%.1f buckets=%d excludedWarmup=%d excludedDefrost=%d", rep.ThermalModel.HeatingOLS.Equation, rep.ThermalModel.HeatingOLS.RSquared, rep.ThermalModel.HeatingOLS.RMSEW, rep.ThermalModel.HeatingOLS.MAEW, len(rep.ThermalModel.HeatingOLS.DtBuckets), rep.ThermalModel.HeatingOLS.ExcludedWarmupSamples, rep.ThermalModel.HeatingOLS.ExcludedDefrostSamples)
	if rep.ThermalModel.HeatingOLS.QuadEquation != "" {
		t.Logf("Quad=%s R2=%.3f RMSE=%.1f", rep.ThermalModel.HeatingOLS.QuadEquation, rep.ThermalModel.HeatingOLS.QuadRSquared, rep.ThermalModel.HeatingOLS.QuadRMSEW)
	}
	if rep.InternalHeat != nil {
		t.Logf("InternalHeat paired=%d meter=%.0fW ac=%.0fW medianOther=%.0fW p90=%.0fW", rep.InternalHeat.PairedIntervals, rep.InternalHeat.AvgTotalMeterW, rep.InternalHeat.AvgAcPowerW, rep.InternalHeat.MedianInternalW, rep.InternalHeat.P90InternalW)
	}
	if rep.Defrost != nil {
		t.Logf("Defrost count=%d avgMin=%.1f avgPeak=%.0fW", rep.Defrost.EventCount, rep.Defrost.AvgDurationMin, rep.Defrost.AvgPeakReboundW)
	}
	t.Logf("RC tau_med=%.2fh segs=%d coast_eps=%d spike15m=%v", rep.ThermalModel.RCDecay.TauMedianHours, rep.ThermalModel.RCDecay.SegmentCount, len(rep.ThermalModel.RCDecay.CoastEpisodes), rep.ThermalModel.RCDecay.AvgPostOffSpike15mC)
	t.Logf("ColdStart eps=%d p30=%.0fW steady=%.0fW ov=%.2fkWh", rep.ThermalModel.ColdStart.EpisodeCount, rep.ThermalModel.ColdStart.AvgPower30mW, rep.ThermalModel.ColdStart.AvgSteadyW, rep.ThermalModel.ColdStart.AvgOverheadKwh)
	t.Logf("Activity days=%d med=%.1fh mean=%.1fh peak=%s", rep.ActivityProfile.WakingDaysAnalyzed, rep.ActivityProfile.MedianDailyWorkHours, rep.ActivityProfile.MeanDailyWorkHours, rep.ActivityProfile.PeakWindowLabel)
	t.Logf("Live powerOn=%v regime=%s runH=%.2f pcNow=%v pcMin=%.1f predW=%v resW=%v", rep.LiveState.PowerOn, rep.LiveState.OperatingRegime, rep.LiveState.CurrentRunHours, rep.LiveState.PcActiveNow, rep.LiveState.PcContinuousMin, rep.LiveState.PredictedSteadyW, rep.LiveState.PowerResidualW)
	t.Logf("Decision action=%s label=%s reason=%s", rep.Decision.Action, rep.Decision.ActionLabel, rep.Decision.ReasonSummary)
}
