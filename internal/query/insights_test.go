package query

import (
	"testing"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/model"
)

func TestBuildInsightsClassifiesFocusOverlapAndTrend(t *testing.T) {
	base := time.Date(2026, 12, 3, 14, 0, 0, 0, time.FixedZone("CST", 8*3600)).UnixMilli()
	events := []model.WindowEvent{
		{
			ID: "e1", DeviceID: "win-main", ProcessName: "Code.exe", WindowTitle: "main.go - VSCode",
			StartAt: base, EndAt: base + 20*60_000, DurationMs: 20 * 60_000,
		},
		{
			ID: "e2", DeviceID: "win-main", ProcessName: "msedge.exe", WindowTitle: "Docs",
			StartAt: base + 20*60_000, EndAt: base + 25*60_000, DurationMs: 5 * 60_000,
		},
		{
			ID: "e3", DeviceID: "android-rmx3700", ProcessName: "tv.danmaku.bili", WindowTitle: "哔哩哔哩",
			StartAt: base + 15*60_000, EndAt: base + 25*60_000, DurationMs: 10 * 60_000,
		},
	}

	devOS := map[string]string{"win-main": "windows", "android-rmx3700": "android"}
	appMeta := map[string]AppMetaInfo{
		"android-rmx3700:tv.danmaku.bili": {Label: "哔哩哔哩", IconURL: "data:image/png;base64,AA=="},
	}

	rep := BuildInsights(events, events, devOS, appMeta, 480, base+30*60_000, 7)

	if rep.Focus.DesktopActiveMs != 25*60_000 || rep.Focus.MobileActiveMs != 10*60_000 {
		t.Fatalf("unexpected desktop/mobile active ms: %+v", rep.Focus)
	}
	if rep.Focus.OverlapMs != 10*60_000 {
		t.Fatalf("expected 10m overlap, got %d", rep.Focus.OverlapMs)
	}
	if rep.Focus.DeepFocusMs != 20*60_000 {
		t.Fatalf("expected 20m deep focus, got %d", rep.Focus.DeepFocusMs)
	}
	if rep.Focus.ContextSwitches != 1 {
		t.Fatalf("expected 1 switch, got %d", rep.Focus.ContextSwitches)
	}
	if rep.Focus.LongestStreak == nil || rep.Focus.LongestStreak.ProcessName != "Code.exe" {
		t.Fatalf("unexpected longest streak: %+v", rep.Focus.LongestStreak)
	}
	if len(rep.Categories) != 3 {
		t.Fatalf("expected 3 categories (coding/media/browsing), got %+v", rep.Categories)
	}
	if rep.Hourly[14].DesktopMs != 25*60_000 || rep.Hourly[14].MobileMs != 10*60_000 {
		t.Fatalf("unexpected hour 14 bucket: %+v", rep.Hourly[14])
	}
	if len(rep.DailyTrend) != 7 || rep.DailyTrend[6].TotalMs != 35*60_000 {
		t.Fatalf("unexpected daily trend: %+v", rep.DailyTrend)
	}
}
