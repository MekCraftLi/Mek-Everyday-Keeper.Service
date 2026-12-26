package routers

import (
	"context"
	"math"
	"path/filepath"
	"testing"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/sqlite"
)

const sampleProbeOpenWrt8 = `STAT 74670 0 97556 25902354 68 25127 37533 0
MEM MemTotal: 496676
MEM MemFree: 333784
MEM MemAvailable: 327060
MEM Buffers: 0
MEM Cached: 30916
LOAD 0.03 0.04 0.00 1/121
UP 65482.02
TEMP 55906
CONN 222
DF 71448 3236 5%
NET lo 629310 629310
NET eth2 1000000 2000000
NET f2p-lan 500000 750000
`

const sampleProbeMR3000D = `STAT 166015 0 131015 14618542 1 0 26338 0
MEM MemTotal: 230768
MEM MemFree: 98564
MEM Buffers: 10000
MEM Cached: 31684
LOAD 1.63 1.67 1.49 1/75
UP 75119.35
TEMP 48
CONN 319
DF 33280 3208 10%
NET eth3 25512499712 2224655457
NET f2p-lan 3734940571 161354819
`

func TestParseProbeOutput(t *testing.T) {
	p1, err := ParseProbeOutput(sampleProbeOpenWrt8)
	if err != nil {
		t.Fatalf("ParseProbeOutput OpenWrt8 failed: %v", err)
	}
	if !p1.HasCPU || p1.CPUTotal != 26137308 || p1.CPUIdle != 25902422 {
		t.Fatalf("unexpected CPU stats: %+v", p1)
	}
	if !p1.HasMem || p1.MemTotalKB != 496676 || p1.MemUsedKB != (496676-327060) {
		t.Fatalf("unexpected Mem stats: %+v", p1)
	}
	if !p1.HasLoad || math.Abs(p1.Load1-0.03) > 1e-6 {
		t.Fatalf("unexpected load: %+v", p1)
	}
	if !p1.HasTemp || math.Abs(p1.TempC-55.906) > 1e-3 {
		t.Fatalf("unexpected temp: %+v", p1)
	}
	if !p1.HasConntrack || p1.Conntrack != 222 {
		t.Fatalf("unexpected conntrack: %+v", p1)
	}
	if !p1.HasDisk || math.Abs(p1.DiskPct-5) > 1e-6 {
		t.Fatalf("unexpected disk: %+v", p1)
	}
	if p1.NetDevs["eth2"].RxBytes != 1000000 || p1.NetDevs["f2p-lan"].TxBytes != 750000 {
		t.Fatalf("unexpected net devs: %+v", p1.NetDevs)
	}

	// Fallback when MemAvailable is absent & TEMP already in °C.
	p2, err := ParseProbeOutput(sampleProbeMR3000D)
	if err != nil {
		t.Fatalf("ParseProbeOutput MR3000D failed: %v", err)
	}
	wantUsed := uint64(230768 - (98564 + 10000 + 31684))
	if !p2.HasMem || p2.MemUsedKB != wantUsed {
		t.Fatalf("expected fallback MemUsedKB=%d, got %d", wantUsed, p2.MemUsedKB)
	}
	if !p2.HasTemp || math.Abs(p2.TempC-48.0) > 1e-6 {
		t.Fatalf("expected TempC=48, got %v", p2.TempC)
	}
}

func TestServiceDeltaAndPersistence(t *testing.T) {
	dir := t.TempDir()
	db, err := sqlite.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	svc := NewService(db, filepath.Join(dir, "routers"))
	cfg := DefaultConfig()
	cfg.Routers = cfg.Routers[:1] // OpenWrt8 only for focused test
	if _, err := svc.UpdateConfig(cfg); err != nil {
		t.Fatalf("update config: %v", err)
	}

	pollIdx := 0
	svc.SetProbeFunc(func(_ context.Context, target RouterTarget) (string, error) {
		pollIdx++
		if pollIdx == 1 {
			return sampleProbeOpenWrt8, nil
		}
		// Advance CPU by +1000 total (750 idle => 25.0% active), eth2 RX +1250000B / TX +250000B over 10s
		return `STAT 74920 0 97556 25903104 68 25127 37533 0
MEM MemTotal: 496676
MEM MemAvailable: 248338
LOAD 0.25 0.15 0.10 1/121
UP 65492.02
TEMP 57200
CONN 250
DF 71448 3572 5%
NET eth2 2250000 2250000
NET f2p-lan 625000 1000000
`, nil
	})

	ctx := context.Background()
	target := cfg.Routers[0]
	svc.probeOne(ctx, target, 1798100000000)
	svc.probeOne(ctx, target, 1798100010000) // +10s

	ov := svc.Overview()
	if len(ov.Routers) != 1 {
		t.Fatalf("expected 1 router, got %d", len(ov.Routers))
	}
	rt := ov.Routers[0]
	if !rt.Online {
		t.Fatalf("expected router online, err=%s", rt.LastError)
	}
	if rt.CPUPct == nil || math.Abs(*rt.CPUPct-25.0) > 0.1 {
		t.Fatalf("expected cpu ~25.0%%, got %v", rt.CPUPct)
	}
	// 1250000 B * 8 / 10s = 1000000 bps (1 Mbps)
	if rt.WANRxBps == nil || math.Abs(*rt.WANRxBps-1000000) > 1 {
		t.Fatalf("expected WANRxBps=1000000, got %v", rt.WANRxBps)
	}
	if rt.TunnelTxBps == nil || math.Abs(*rt.TunnelTxBps-200000) > 1 {
		t.Fatalf("expected TunnelTxBps=200000, got %v", rt.TunnelTxBps)
	}

	// Verify persistence in SQLite metric_samples & devices
	devs, err := db.ListDevices(ctx)
	if err != nil || len(devs) != 1 || devs[0].OS != DeviceOS {
		t.Fatalf("unexpected devices in db: %+v err=%v", devs, err)
	}
	samples, err := db.QueryMetricSamplesRange(ctx, target.ID, "cpu.usage_pct", 1798099999000, 1798100020000)
	if err != nil || len(samples) != 1 || math.Abs(samples[0].Value-25.0) > 0.1 {
		t.Fatalf("expected persisted cpu.usage_pct=25.0, got %+v err=%v", samples, err)
	}
}
