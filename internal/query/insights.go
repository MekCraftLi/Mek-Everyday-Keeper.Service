package query

import (
	"math"
	"sort"
	"strings"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/model"
)

type CategoryDef struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Color string `json:"color"`
}

var categoryCatalog = map[string]CategoryDef{
	"coding":   {Key: "coding", Label: "开发工程", Color: "#6366f1"},
	"media":    {Key: "media", Label: "影音娱乐", Color: "#f59e0b"},
	"social":   {Key: "social", Label: "社交通讯", Color: "#10b981"},
	"reading":  {Key: "reading", Label: "阅读资讯", Color: "#06b6d4"},
	"browsing": {Key: "browsing", Label: "网页浏览", Color: "#3b82f6"},
	"gaming":   {Key: "gaming", Label: "游戏互动", Color: "#ec4899"},
	"utility":  {Key: "utility", Label: "工具与系统", Color: "#64748b"},
	"other":    {Key: "other", Label: "其他应用", Color: "#94a3b8"},
}

func CategoryByKey(key string) CategoryDef {
	if c, ok := categoryCatalog[key]; ok {
		return c
	}
	return categoryCatalog["other"]
}

func ClassifyActivity(processName, title, domain, doc string) CategoryDef {
	hay := strings.ToLower(strings.Join([]string{processName, title, domain, doc}, " "))
	containsAny := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(hay, w) {
				return true
			}
		}
		return false
	}

	switch {
	case containsAny("code.exe", "vscode", "windowsterminal", "wt.exe", "vivado", "notepad++", "idea64", "goland", "pycharm", "clion", "cursor", "antigravity", "termux", "github", "gitlab", "powershell", "devenv", "android studio", "learnharness", "docker", "podman"):
		return categoryCatalog["coding"]
	case containsAny("danmaku.bili", "bilibili", "哔哩哔哩", "youtube", "potplayer", "vlc", "spotify", "music", "douyin", "tiktok", "iqiyi", "youku", "netflix", "twitch", "mpv"):
		return categoryCatalog["media"]
	case containsAny("tencent.mm", "weixin", "wechat", "微信", "mobileqq", "qq.exe", "telegram", "discord", "feishu", "lark", "dingtalk", "slack", "whatsapp", "tim.exe"):
		return categoryCatalog["social"]
	case containsAny("jiaohua_browser", "jmcomic", "weread", "kindle", "obsidian", "notion", "typora", "zhihu", "reddit", "arxiv", "sumatra", "zotero"):
		return categoryCatalog["reading"]
	case containsAny("game.exe", "steam", "epicgames", "exitlust", "mtool", "genshin", "starrail", "minecraft", "yuanshen"):
		return categoryCatalog["gaming"]
	case containsAny("msedge", "chrome", "firefox", "brave", "arc.exe", "emmx", "safari", "via", "quark", "browser"):
		return categoryCatalog["browsing"]
	case containsAny("explorer.exe", "taskmgr", "snippingtool", "searchhost", "settings", "clash", "tailscale", "everydaykeeper", "wallet", "permission", "appdetail", "ota", "launcher", "systemui", "calculator", "electron.exe", "rewards"):
		return categoryCatalog["utility"]
	default:
		return categoryCatalog["other"]
	}
}

type AppMetaInfo struct {
	Label   string
	IconURL string
}

type CategorySummary struct {
	Key        string  `json:"key"`
	Label      string  `json:"label"`
	Color      string  `json:"color"`
	DurationMs int64   `json:"duration_ms"`
	SharePct   float64 `json:"share_pct"`
	EventCount int     `json:"event_count"`
	AppCount   int     `json:"app_count"`
}

type AppInsightItem struct {
	ProcessName   string  `json:"process_name"`
	AppLabel      string  `json:"app_label"`
	Category      string  `json:"category"`
	CategoryLabel string  `json:"category_label"`
	CategoryColor string  `json:"category_color"`
	DeviceID      string  `json:"device_id"`
	OS            string  `json:"os"`
	DurationMs    int64   `json:"duration_ms"`
	SharePct      float64 `json:"share_pct"`
	EventCount    int     `json:"event_count"`
	IconDataURL   string  `json:"icon_data_url,omitempty"`
}

type FocusStreak struct {
	ProcessName string `json:"process_name"`
	AppLabel    string `json:"app_label"`
	Category    string `json:"category"`
	DeviceID    string `json:"device_id"`
	OS          string `json:"os"`
	DurationMs  int64  `json:"duration_ms"`
	StartAt     int64  `json:"start_at"`
	EndAt       int64  `json:"end_at"`
}

type FocusStats struct {
	TotalActiveMs   int64        `json:"total_active_ms"`
	DesktopActiveMs int64        `json:"desktop_active_ms"`
	MobileActiveMs  int64        `json:"mobile_active_ms"`
	OverlapMs       int64        `json:"overlap_ms"`
	IdleMs          int64        `json:"idle_ms"`
	MeetingMs       int64        `json:"meeting_ms"`
	DeepFocusMs     int64        `json:"deep_focus_ms"`
	DeepFocusPct    float64      `json:"deep_focus_pct"`
	ContextSwitches int          `json:"context_switches"`
	SwitchesPerHour float64      `json:"switches_per_hour"`
	FirstActiveAt   int64        `json:"first_active_at,omitempty"`
	LastActiveAt    int64        `json:"last_active_at,omitempty"`
	LongestStreak   *FocusStreak `json:"longest_streak,omitempty"`
}

type HourlyDeviceBucket struct {
	Hour      int   `json:"hour"`
	DesktopMs int64 `json:"desktop_ms"`
	MobileMs  int64 `json:"mobile_ms"`
	TotalMs   int64 `json:"total_ms"`
	Switches  int   `json:"switches"`
}

type DailyTrendBucket struct {
	Date        string `json:"date"`
	DesktopMs   int64  `json:"desktop_ms"`
	MobileMs    int64  `json:"mobile_ms"`
	TotalMs     int64  `json:"total_ms"`
	Switches    int    `json:"switches"`
	TopCategory string `json:"top_category,omitempty"`
}

type InsightsReport struct {
	Focus      FocusStats           `json:"focus"`
	Categories []CategorySummary    `json:"categories"`
	TopApps    []AppInsightItem     `json:"top_apps"`
	Hourly     []HourlyDeviceBucket `json:"hourly"`
	DailyTrend []DailyTrendBucket   `json:"daily_trend"`
}

type timeInterval struct {
	s, e int64
}

func mergeIntervals(in []timeInterval) []timeInterval {
	if len(in) <= 1 {
		return in
	}
	sort.Slice(in, func(i, j int) bool { return in[i].s < in[j].s })
	out := []timeInterval{in[0]}
	for _, iv := range in[1:] {
		last := &out[len(out)-1]
		if iv.s <= last.e {
			if iv.e > last.e {
				last.e = iv.e
			}
		} else {
			out = append(out, iv)
		}
	}
	return out
}

func computeOverlapMs(a, b []timeInterval) int64 {
	ma := mergeIntervals(a)
	mb := mergeIntervals(b)
	i, j := 0, 0
	var total int64
	for i < len(ma) && j < len(mb) {
		lo := ma[i].s
		if mb[j].s > lo {
			lo = mb[j].s
		}
		hi := ma[i].e
		if mb[j].e < hi {
			hi = mb[j].e
		}
		if hi > lo {
			total += hi - lo
		}
		if ma[i].e < mb[j].e {
			i++
		} else {
			j++
		}
	}
	return total
}

func resolveAppMeta(deviceID, proc, sampleTitle string, meta map[string]AppMetaInfo) AppMetaInfo {
	lk := strings.ToLower(proc)
	if m, ok := meta[deviceID+":"+lk]; ok {
		if m.Label == "" {
			m.Label = fallbackAppLabel(proc, sampleTitle)
		}
		return m
	}
	if m, ok := meta[lk]; ok {
		if m.Label == "" {
			m.Label = fallbackAppLabel(proc, sampleTitle)
		}
		return m
	}
	return AppMetaInfo{Label: fallbackAppLabel(proc, sampleTitle)}
}

func fallbackAppLabel(proc, sampleTitle string) string {
	if strings.Contains(proc, ".") && !strings.HasSuffix(strings.ToLower(proc), ".exe") && strings.TrimSpace(sampleTitle) != "" {
		return strings.TrimSpace(sampleTitle)
	}
	return proc
}

func isAndroidOS(deviceID string, deviceOS map[string]string) bool {
	if osName, ok := deviceOS[deviceID]; ok {
		return strings.EqualFold(osName, "android")
	}
	return strings.HasPrefix(strings.ToLower(deviceID), "android")
}

// BuildInsights computes rich semantic categories, focus & fragmentation stats,
// dual-device overlap, hourly rhythm, and top apps for the selected range.
func BuildInsights(
	events []model.WindowEvent,
	trendEvents []model.WindowEvent,
	deviceOS map[string]string,
	appMeta map[string]AppMetaInfo,
	tzOffsetMin int,
	trendEndMs int64,
	trendDays int,
) InsightsReport {
	loc := time.FixedZone("client", tzOffsetMin*60)
	hourly := make([]HourlyDeviceBucket, 24)
	for h := 0; h < 24; h++ {
		hourly[h].Hour = h
	}

	var focus FocusStats
	var desktopIVs, mobileIVs []timeInterval

	type appKey struct {
		deviceID string
		proc     string
	}
	type appAccum struct {
		key        appKey
		label      string
		iconURL    string
		cat        CategoryDef
		os         string
		durationMs int64
		eventCount int
	}
	appMap := make(map[appKey]*appAccum)

	type catAccum struct {
		def        CategoryDef
		durationMs int64
		eventCount int
		apps       map[string]struct{}
	}
	catMap := make(map[string]*catAccum)

	// Per-device raw events sorted to count context switches cleanly and merge focus blocks.
	byDevice := make(map[string][]model.WindowEvent)
	for _, ev := range events {
		byDevice[ev.DeviceID] = append(byDevice[ev.DeviceID], ev)
	}

	const deepFocusThresholdMs = 15 * 60 * 1000

	for devID, devEvents := range byDevice {
		isMob := isAndroidOS(devID, deviceOS)
		osStr := deviceOS[devID]
		if osStr == "" {
			if isMob {
				osStr = "android"
			} else {
				osStr = "windows"
			}
		}

		blocks := BuildTimeline(devEvents, 60_000, 1000)
		var prevProc string
		for _, b := range blocks {
			if b.IsIdle {
				focus.IdleMs += b.DurationMs
				prevProc = ""
				continue
			}

			if focus.FirstActiveAt == 0 || b.StartAt < focus.FirstActiveAt {
				focus.FirstActiveAt = b.StartAt
			}
			if b.EndAt > focus.LastActiveAt {
				focus.LastActiveAt = b.EndAt
			}

			focus.TotalActiveMs += b.DurationMs
			if isMob {
				focus.MobileActiveMs += b.DurationMs
				mobileIVs = append(mobileIVs, timeInterval{b.StartAt, b.EndAt})
			} else {
				focus.DesktopActiveMs += b.DurationMs
				desktopIVs = append(desktopIVs, timeInterval{b.StartAt, b.EndAt})
			}
			if b.InMeeting {
				focus.MeetingMs += b.DurationMs
			}

			if b.DurationMs >= deepFocusThresholdMs {
				focus.DeepFocusMs += b.DurationMs
			}

			meta := resolveAppMeta(devID, b.ProcessName, b.SampleTitle, appMeta)
			cat := ClassifyActivity(b.ProcessName, meta.Label+" "+b.SampleTitle, b.Domain, b.Document)

			if focus.LongestStreak == nil || b.DurationMs > focus.LongestStreak.DurationMs {
				focus.LongestStreak = &FocusStreak{
					ProcessName: b.ProcessName,
					AppLabel:    meta.Label,
					Category:    cat.Label,
					DeviceID:    devID,
					OS:          osStr,
					DurationMs:  b.DurationMs,
					StartAt:     b.StartAt,
					EndAt:       b.EndAt,
				}
			}

			if prevProc != "" && !strings.EqualFold(prevProc, b.ProcessName) {
				focus.ContextSwitches++
				hr := time.UnixMilli(b.StartAt).In(loc).Hour()
				hourly[hr].Switches++
			}
			prevProc = b.ProcessName

			// Distribute block duration accurately across local clock hours
			cur := b.StartAt
			rem := b.DurationMs
			if b.EndAt > b.StartAt && rem > 0 {
				for cur < b.EndAt && rem > 0 {
					lt := time.UnixMilli(cur).In(loc)
					nextHour := time.Date(lt.Year(), lt.Month(), lt.Day(), lt.Hour()+1, 0, 0, 0, loc).UnixMilli()
					segEnd := b.EndAt
					if nextHour < segEnd {
						segEnd = nextHour
					}
					segDur := segEnd - cur
					if segDur > rem {
						segDur = rem
					}
					if segDur > 0 {
						h := lt.Hour()
						if isMob {
							hourly[h].MobileMs += segDur
						} else {
							hourly[h].DesktopMs += segDur
						}
						hourly[h].TotalMs += segDur
						rem -= segDur
					}
					cur = segEnd
				}
			}

			ak := appKey{deviceID: devID, proc: b.ProcessName}
			aa, ok := appMap[ak]
			if !ok {
				aa = &appAccum{
					key:     ak,
					label:   meta.Label,
					iconURL: meta.IconURL,
					cat:     cat,
					os:      osStr,
				}
				appMap[ak] = aa
			}
			aa.durationMs += b.DurationMs
			aa.eventCount += b.EventCount

			ca, ok := catMap[cat.Key]
			if !ok {
				ca = &catAccum{def: cat, apps: make(map[string]struct{})}
				catMap[cat.Key] = ca
			}
			ca.durationMs += b.DurationMs
			ca.eventCount += b.EventCount
			ca.apps[devID+":"+strings.ToLower(b.ProcessName)] = struct{}{}
		}
	}

	focus.OverlapMs = computeOverlapMs(desktopIVs, mobileIVs)
	if focus.TotalActiveMs > 0 {
		focus.DeepFocusPct = math.Round((float64(focus.DeepFocusMs)/float64(focus.TotalActiveMs))*1000) / 10
		hours := float64(focus.TotalActiveMs) / 3_600_000.0
		if hours > 0.05 {
			focus.SwitchesPerHour = math.Round((float64(focus.ContextSwitches)/hours)*10) / 10
		}
	}

	categories := make([]CategorySummary, 0, len(catMap))
	for _, ca := range catMap {
		share := 0.0
		if focus.TotalActiveMs > 0 {
			share = math.Round((float64(ca.durationMs)/float64(focus.TotalActiveMs))*1000) / 10
		}
		categories = append(categories, CategorySummary{
			Key:        ca.def.Key,
			Label:      ca.def.Label,
			Color:      ca.def.Color,
			DurationMs: ca.durationMs,
			SharePct:   share,
			EventCount: ca.eventCount,
			AppCount:   len(ca.apps),
		})
	}
	sort.Slice(categories, func(i, j int) bool { return categories[i].DurationMs > categories[j].DurationMs })

	topApps := make([]AppInsightItem, 0, len(appMap))
	for _, aa := range appMap {
		share := 0.0
		if focus.TotalActiveMs > 0 {
			share = math.Round((float64(aa.durationMs)/float64(focus.TotalActiveMs))*1000) / 10
		}
		topApps = append(topApps, AppInsightItem{
			ProcessName:   aa.key.proc,
			AppLabel:      aa.label,
			Category:      aa.cat.Key,
			CategoryLabel: aa.cat.Label,
			CategoryColor: aa.cat.Color,
			DeviceID:      aa.key.deviceID,
			OS:            aa.os,
			DurationMs:    aa.durationMs,
			SharePct:      share,
			EventCount:    aa.eventCount,
			IconDataURL:   aa.iconURL,
		})
	}
	sort.Slice(topApps, func(i, j int) bool { return topApps[i].DurationMs > topApps[j].DurationMs })
	if len(topApps) > 20 {
		topApps = topApps[:20]
	}

	dailyTrend := buildDailyTrend(trendEvents, deviceOS, loc, trendEndMs, trendDays)

	return InsightsReport{
		Focus:      focus,
		Categories: categories,
		TopApps:    topApps,
		Hourly:     hourly,
		DailyTrend: dailyTrend,
	}
}

func buildDailyTrend(events []model.WindowEvent, deviceOS map[string]string, loc *time.Location, endMs int64, days int) []DailyTrendBucket {
	if days <= 0 {
		days = 7
	}
	if days > 30 {
		days = 30
	}
	endLocal := time.UnixMilli(endMs).In(loc)
	endDay := time.Date(endLocal.Year(), endLocal.Month(), endLocal.Day(), 0, 0, 0, 0, loc)

	index := make(map[string]int, days)
	catByDay := make([]map[string]int64, days)
	out := make([]DailyTrendBucket, days)
	for i := 0; i < days; i++ {
		d := endDay.AddDate(0, 0, -(days - 1 - i))
		key := d.Format("2006-01-02")
		out[i] = DailyTrendBucket{Date: key}
		index[key] = i
		catByDay[i] = make(map[string]int64)
	}

	byDevice := make(map[string][]model.WindowEvent)
	for _, ev := range events {
		byDevice[ev.DeviceID] = append(byDevice[ev.DeviceID], ev)
	}

	for devID, devEvents := range byDevice {
		isMob := isAndroidOS(devID, deviceOS)
		blocks := BuildTimeline(devEvents, 60_000, 1000)
		var prevProc string
		for _, b := range blocks {
			if b.IsIdle {
				prevProc = ""
				continue
			}
			dayKey := time.UnixMilli(b.StartAt).In(loc).Format("2006-01-02")
			idx, ok := index[dayKey]
			if !ok {
				continue
			}
			if prevProc != "" && !strings.EqualFold(prevProc, b.ProcessName) {
				out[idx].Switches++
			}
			prevProc = b.ProcessName

			total := b.DurationMs
			if total <= 0 {
				total = b.EndAt - b.StartAt
			}
			if total <= 0 {
				continue
			}
			end := b.EndAt
			if end < b.StartAt+total {
				end = b.StartAt + total
			}
			cat := ClassifyActivity(b.ProcessName, b.SampleTitle, b.Domain, b.Document)

			// Split duration at local midnight so blocks spanning days land in the right buckets.
			cur := b.StartAt
			rem := total
			for cur < end && rem > 0 {
				lt := time.UnixMilli(cur).In(loc)
				nextDay := time.Date(lt.Year(), lt.Month(), lt.Day()+1, 0, 0, 0, 0, loc).UnixMilli()
				segEnd := end
				if nextDay < segEnd {
					segEnd = nextDay
				}
				segDur := segEnd - cur
				if segDur > rem {
					segDur = rem
				}
				if segDur <= 0 {
					break
				}
				if bIdx, bOK := index[lt.Format("2006-01-02")]; bOK {
					if isMob {
						out[bIdx].MobileMs += segDur
					} else {
						out[bIdx].DesktopMs += segDur
					}
					out[bIdx].TotalMs += segDur
					catByDay[bIdx][cat.Label] += segDur
				}
				rem -= segDur
				cur = segEnd
			}
		}
	}

	for i := range out {
		var bestCat string
		var bestDur int64
		for k, v := range catByDay[i] {
			if v > bestDur {
				bestDur = v
				bestCat = k
			}
		}
		out[i].TopCategory = bestCat
	}
	return out
}
