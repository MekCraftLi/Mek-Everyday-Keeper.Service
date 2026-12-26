package query

import (
	"sort"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/model"
)

// TimelineBlock represents a denoised, merged continuous activity interval suitable for Agents and UI.
type TimelineBlock struct {
	StartAt      int64    `json:"start_at"`
	EndAt        int64    `json:"end_at"`
	DurationMs   int64    `json:"duration_ms"`
	EventCount   int      `json:"event_count"`
	DeviceID     string   `json:"device_id"`
	ProcessName  string   `json:"process_name"`
	Domain       string   `json:"domain,omitempty"`
	Document     string   `json:"document,omitempty"`
	SampleTitle  string   `json:"sample_title,omitempty"`
	IsIdle       bool     `json:"is_idle"`
	InMeeting    bool     `json:"in_meeting"`
	AutoTags     []string `json:"auto_tags,omitempty"`
	FirstEventID string   `json:"first_event_id"`
	LastEventID  string   `json:"last_event_id"`
}

// BuildTimeline merges adjacent window_events with matching context within mergeGapMs
// and filters out sub-threshold noise blocks below minDurationMs.
func BuildTimeline(events []model.WindowEvent, mergeGapMs, minDurationMs int64) []TimelineBlock {
	if len(events) == 0 {
		return []TimelineBlock{}
	}

	sorted := make([]model.WindowEvent, len(events))
	copy(sorted, events)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].StartAt == sorted[j].StartAt {
			return sorted[i].EndAt < sorted[j].EndAt
		}
		return sorted[i].StartAt < sorted[j].StartAt
	})

	merged := make([]TimelineBlock, 0, len(sorted)/2+1)
	for _, ev := range sorted {
		dur := ev.DurationMs
		if dur <= 0 && ev.EndAt > ev.StartAt {
			dur = ev.EndAt - ev.StartAt
		}
		if len(merged) > 0 {
			last := &merged[len(merged)-1]
			gap := ev.StartAt - last.EndAt
			if gap <= mergeGapMs && sameContext(last, &ev) {
				if ev.EndAt > last.EndAt {
					last.EndAt = ev.EndAt
				}
				last.DurationMs += dur
				last.EventCount++
				last.LastEventID = ev.ID
				if last.SampleTitle == "" && ev.WindowTitle != "" {
					last.SampleTitle = ev.WindowTitle
				}
				last.AutoTags = unionTags(last.AutoTags, ev.AutoTags)
				continue
			}
		}

		merged = append(merged, TimelineBlock{
			StartAt:      ev.StartAt,
			EndAt:        ev.EndAt,
			DurationMs:   dur,
			EventCount:   1,
			DeviceID:     ev.DeviceID,
			ProcessName:  ev.ProcessName,
			Domain:       ev.Domain,
			Document:     ev.Document,
			SampleTitle:  ev.WindowTitle,
			IsIdle:       ev.IsIdle,
			InMeeting:    ev.InMeeting,
			AutoTags:     append([]string(nil), ev.AutoTags...),
			FirstEventID: ev.ID,
			LastEventID:  ev.ID,
		})
	}

	if minDurationMs <= 0 {
		return merged
	}

	filtered := make([]TimelineBlock, 0, len(merged))
	for _, b := range merged {
		if b.DurationMs >= minDurationMs || b.InMeeting {
			filtered = append(filtered, b)
		}
	}
	return filtered
}

// ClampEventsToRange trims events that overlap [fromMs, toMs] down to the queried range.
// Window events returned by range queries are not clipped by SQL, so without this a
// cross-midnight block would leak time from an adjacent day/week into the timeline.
func ClampEventsToRange(events []model.WindowEvent, fromMs, toMs int64) []model.WindowEvent {
	if toMs < fromMs {
		return []model.WindowEvent{}
	}
	out := make([]model.WindowEvent, 0, len(events))
	for _, ev := range events {
		start, end := ev.StartAt, ev.EndAt
		if end < start {
			end = start
		}
		if end <= fromMs || start >= toMs {
			continue
		}
		if start < fromMs {
			start = fromMs
		}
		if end > toMs {
			end = toMs
		}
		if start == ev.StartAt && end == ev.EndAt {
			out = append(out, ev)
			continue
		}
		clipped := ev
		clipped.StartAt = start
		clipped.EndAt = end
		origSpan := ev.EndAt - ev.StartAt
		if origSpan > 0 && ev.DurationMs > 0 {
			clipped.DurationMs = ev.DurationMs * (end - start) / origSpan
		} else {
			clipped.DurationMs = end - start
		}
		if clipped.DurationMs <= 0 {
			clipped.DurationMs = end - start
		}
		out = append(out, clipped)
	}
	return out
}

func sameContext(b *TimelineBlock, ev *model.WindowEvent) bool {
	return b.DeviceID == ev.DeviceID &&
		b.ProcessName == ev.ProcessName &&
		b.Domain == ev.Domain &&
		b.Document == ev.Document &&
		b.IsIdle == ev.IsIdle &&
		b.InMeeting == ev.InMeeting
}

func unionTags(a, b []string) []string {
	if len(b) == 0 {
		return a
	}
	set := make(map[string]struct{}, len(a)+len(b))
	out := make([]string, 0, len(a)+len(b))
	for _, s := range a {
		if _, ok := set[s]; !ok {
			set[s] = struct{}{}
			out = append(out, s)
		}
	}
	for _, s := range b {
		if _, ok := set[s]; !ok {
			set[s] = struct{}{}
			out = append(out, s)
		}
	}
	return out
}
