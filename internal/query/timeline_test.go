package query

import (
	"fmt"
	"testing"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/model"
)

func TestBuildTimelineMerges1000FragmentsFast(t *testing.T) {
	const count = 1200
	base := int64(1700000000000)
	events := make([]model.WindowEvent, 0, count+2)

	// 1200 consecutive 2s slices in Code.exe with 1s gaps -> should merge into 1 single block!
	for i := 0; i < count; i++ {
		start := base + int64(i)*3000
		events = append(events, model.WindowEvent{
			ID:          fmt.Sprintf("01JCODE%06d", i),
			DeviceID:    "win-main",
			StartAt:     start,
			EndAt:       start + 2000,
			DurationMs:  2000,
			ProcessName: "Code.exe",
			Document:    "mek-everyday-keeper",
			WindowTitle: "main.go - Visual Studio Code",
			AutoTags:    []string{"dev"},
		})
	}
	// A 1s Alt-Tab noise flash -> should be filtered when minDurationMs = 5000.
	events = append(events, model.WindowEvent{
		ID:          "01JNOISE0001",
		DeviceID:    "win-main",
		StartAt:     base + int64(count)*3000 + 100000,
		EndAt:       base + int64(count)*3000 + 101000,
		DurationMs:  1000,
		ProcessName: "explorer.exe",
	})
	// A short 2s meeting slice -> preserved because InMeeting == true.
	events = append(events, model.WindowEvent{
		ID:          "01JMEET00001",
		DeviceID:    "win-main",
		StartAt:     base + int64(count)*3000 + 200000,
		EndAt:       base + int64(count)*3000 + 202000,
		DurationMs:  2000,
		ProcessName: "Teams.exe",
		InMeeting:   true,
	})

	startRun := time.Now()
	blocks := BuildTimeline(events, 60_000, 5_000)
	elapsed := time.Since(startRun)

	if elapsed > 50*time.Millisecond {
		t.Fatalf("BuildTimeline took too long: %v", elapsed)
	}
	if len(blocks) != 2 {
		t.Fatalf("expected 2 denoised blocks (merged Code.exe + Teams meeting), got %d: %+v", len(blocks), blocks)
	}
	if blocks[0].ProcessName != "Code.exe" || blocks[0].EventCount != count || blocks[0].DurationMs != int64(count)*2000 {
		t.Fatalf("unexpected merged block 0: %+v", blocks[0])
	}
	if blocks[1].ProcessName != "Teams.exe" || !blocks[1].InMeeting {
		t.Fatalf("unexpected meeting block 1: %+v", blocks[1])
	}
}
