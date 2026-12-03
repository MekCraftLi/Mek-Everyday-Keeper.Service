package energy

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/sqlite"
	_ "modernc.org/sqlite"
)

func TestDigAndParseNumber(t *testing.T) {
	data := map[string]any{
		"data": []any{
			map[string]any{"balance": "123.45元", "power": 56.7},
		},
	}
	bal := ParseNumber(Dig(data, "data.0.balance"))
	if bal == nil || *bal != 123.45 {
		t.Fatalf("expected 123.45, got %v", bal)
	}
	pwr := ParseNumber(Dig(data, "data.0.power"))
	if pwr == nil || *pwr != 56.7 {
		t.Fatalf("expected 56.7, got %v", pwr)
	}
	if Dig(data, "data.1.power") != nil {
		t.Fatalf("expected nil for missing index")
	}
}

func TestComputeDeltaMetricsNormalAndRecharge(t *testing.T) {
	bal0, pwr0 := 100.0, 50.0
	prev := &MeterSampleRecord{TS: 1000, Balance: &bal0, Power: &pwr0}

	bal1, pwr1 := 98.0, 46.0
	m := ComputeDeltaMetrics(prev, 4600, &bal1, &pwr1, 300)
	if m.IsRecharge != 0 || *m.DeltaSeconds != 3600 || *m.BalanceConsumed != 2.0 || *m.PowerConsumed != 4.0 || *m.BalanceRatePerHour != 2.0 || *m.PowerRatePerHour != 4.0 {
		t.Fatalf("unexpected normal delta: %+v", m)
	}

	bal2, pwr2 := 150.0, 120.0
	r := ComputeDeltaMetrics(prev, 4600, &bal2, &pwr2, 300)
	if r.IsRecharge != 1 || *r.RechargeBalance != 50.0 || *r.RechargePower != 70.0 {
		t.Fatalf("unexpected recharge delta: %+v", r)
	}
}

func TestDownsampleAcRowsPreservesSpikes(t *testing.T) {
	rows := make([]AcSampleRecord, 0, 1000)
	for i := 0; i < 1000; i++ {
		w := 5.0
		if i == 333 {
			w = 950.0
		}
		rows = append(rows, AcSampleRecord{ID: int64(i + 1), TS: int64(1000 + i*30), RealtimePowerW: &w})
	}
	ds := DownsampleAcRows(rows, 100)
	if len(ds) > 100 {
		t.Fatalf("expected <=100 points, got %d", len(ds))
	}
	foundPeak := false
	for _, r := range ds {
		if r.RealtimePowerW != nil && *r.RealtimePowerW == 950.0 {
			foundPeak = true
			break
		}
	}
	if !foundPeak {
		t.Fatalf("expected downsampled points to preserve 950W spike")
	}
}

func TestMigrateFromLegacyPowerMeterDB(t *testing.T) {
	dir := t.TempDir()
	srcPath := filepath.Join(dir, "meter.db")
	srcDB, err := sql.Open("sqlite", srcPath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = srcDB.Exec(`
		CREATE TABLE samples (id INTEGER PRIMARY KEY, sampled_at TEXT, ts INTEGER, ok INTEGER, http_status INTEGER, error_type TEXT, error_message TEXT, balance REAL, power REAL, delta_seconds INTEGER, balance_consumed REAL, power_consumed REAL, balance_rate_per_hour REAL, power_rate_per_hour REAL, is_recharge INTEGER, recharge_balance REAL, recharge_power REAL, source TEXT, raw_json TEXT);
		CREATE TABLE alerts (id INTEGER PRIMARY KEY, created_at TEXT, ts INTEGER, alert_type TEXT, severity TEXT, title TEXT, message TEXT, metric_value REAL, threshold_value REAL, delivered INTEGER, delivery_detail TEXT, sample_id INTEGER);
		CREATE TABLE ac_samples (id INTEGER PRIMARY KEY, sampled_at TEXT, ts INTEGER, ok INTEGER, error_type TEXT, error_message TEXT, device_name TEXT, ip_address TEXT, power_on INTEGER, mode INTEGER, mode_name TEXT, target_temp REAL, indoor_temp REAL, outdoor_temp REAL, fan_speed INTEGER, eco_mode INTEGER, aux_heating INTEGER, realtime_power_w REAL, total_energy_kwh REAL, delta_seconds INTEGER, ac_energy_consumed REAL, ac_rate_per_hour REAL, source TEXT, meter_sample_id INTEGER, raw_json TEXT);
		INSERT INTO samples (id, sampled_at, ts, ok, balance, power, is_recharge, source) VALUES (1, '2026-12-03T14:00:00+08:00', 1796277600, 1, 28.08, 35.1, 0, 'timer');
		INSERT INTO ac_samples (id, sampled_at, ts, ok, device_name, indoor_temp, realtime_power_w, total_energy_kwh, source) VALUES (10, '2026-12-03T14:01:00+08:00', 1796277660, 1, '壁挂式空调', 18.0, 5.0, 25.29, 'daemon');
		INSERT INTO alerts (id, created_at, ts, alert_type, severity, title, message, delivered) VALUES (1, '2026-12-03T14:00:00+08:00', 1796277600, 'test', 'info', 't', 'm', 1);
	`)
	if err != nil {
		t.Fatal(err)
	}
	_ = srcDB.Close()

	db, err := sqlite.Open(filepath.Join(dir, "keeper.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	rep, err := MigrateFromPowerMeterDB(context.Background(), srcPath, db.Write())
	if err != nil {
		t.Fatal(err)
	}
	if rep.MeterSamplesImported != 1 || rep.AcSamplesImported != 1 || rep.AlertsImported != 1 {
		t.Fatalf("unexpected migration report: %+v", rep)
	}

	// Second call must be idempotent.
	rep2, err := MigrateFromPowerMeterDB(context.Background(), srcPath, db.Write())
	if err != nil {
		t.Fatal(err)
	}
	if rep2.MeterSamplesImported != 0 || rep2.AcSamplesImported != 0 || rep2.AlertsImported != 0 {
		t.Fatalf("expected idempotent second run, got %+v", rep2)
	}
}
