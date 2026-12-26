package energy

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

type WeatherObservation struct {
	TempC            float64
	FeelsTempC       *float64
	Humidity         *float64
	WindSpeedMs      *float64
	WindDir          string
	WindPower        string
	PressureHpa      *float64
	Rain1hMm         *float64
	WeatherInfo      string
	Sunrise          string
	Sunset           string
	ForecastNextMinC *float64
	ForecastNextMaxC *float64
	ForecastNextInfo string
	StationID        string
	StationName      string
	Source           string
	ObservedAt       string
	RawJSON          string
	Fresh            bool
}

type weatherCache struct {
	mu        sync.Mutex
	fetchedAt time.Time
	obs       *WeatherObservation
}

var globalWeatherCache weatherCache

func GetOutdoorWeather(ctx context.Context, cfg AppConfig) *WeatherObservation {
	w := cfg.Weather
	if !w.Enabled {
		return nil
	}
	cacheTTL := time.Duration(max(60, w.CacheSeconds)) * time.Second

	globalWeatherCache.mu.Lock()
	if globalWeatherCache.obs != nil && time.Since(globalWeatherCache.fetchedAt) < cacheTTL {
		copyObs := *globalWeatherCache.obs
		copyObs.Fresh = false
		globalWeatherCache.mu.Unlock()
		return &copyObs
	}
	globalWeatherCache.mu.Unlock()

	stationID := strings.TrimSpace(w.StationID)
	if stationID == "" {
		stationID = "NnPsM"
	}
	stationName := strings.TrimSpace(w.StationName)
	if stationName == "" {
		stationName = stationID
	}

	obs := fetchNMC(ctx, stationID, stationName)
	if obs == nil && w.Latitude != 0 && w.Longitude != 0 {
		obs = fetchWttr(ctx, w.Latitude, w.Longitude)
	}
	if obs == nil {
		return nil
	}

	globalWeatherCache.mu.Lock()
	globalWeatherCache.fetchedAt = time.Now()
	obs.Fresh = true
	globalWeatherCache.obs = obs
	globalWeatherCache.mu.Unlock()

	copyObs := *obs
	return &copyObs
}

func cleanNmcStr(v any) string {
	s, _ := v.(string)
	s = strings.TrimSpace(s)
	if s == "" || s == "-" || s == "9999" || s == "9999.0" {
		return ""
	}
	return s
}

func cleanNmcNum(v any, maxValid float64) *float64 {
	p := ParseNumber(v)
	if p == nil || *p >= maxValid {
		return nil
	}
	val := roundFloat(*p, 1)
	return &val
}

func formatNmcStationName(st map[string]any, fallback string) string {
	if st == nil {
		return fallback
	}
	prov := cleanNmcStr(st["province"])
	city := cleanNmcStr(st["city"])
	if city == "" {
		return fallback
	}
	if strings.Contains(prov, "陕西") && city == "长安" {
		return "西安长安"
	}
	if prov != "" && !strings.HasPrefix(city, strings.TrimSuffix(prov, "省")) {
		provShort := strings.TrimSuffix(strings.TrimSuffix(prov, "省"), "市")
		if provShort != "" && provShort != city {
			return provShort + city
		}
	}
	return city
}

func fetchNMC(ctx context.Context, stationID, fallbackName string) *WeatherObservation {
	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, fmt.Sprintf("http://www.nmc.cn/rest/weather?stationid=%s", stationID), nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Do(req)
	if err != nil || resp.StatusCode >= 400 {
		return nil
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		return nil
	}
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil
	}
	realMap, _ := Dig(payload, "data.real").(map[string]any)
	weatherMap, _ := Dig(payload, "data.real.weather").(map[string]any)
	if weatherMap == nil {
		return nil
	}
	tempPtr := ParseNumber(weatherMap["temperature"])
	if tempPtr == nil || *tempPtr >= 9000 {
		return nil
	}

	stationMap, _ := Dig(payload, "data.real.station").(map[string]any)
	stationName := formatNmcStationName(stationMap, fallbackName)
	windMap, _ := Dig(payload, "data.real.wind").(map[string]any)
	sunMap, _ := Dig(payload, "data.real.sunriseSunset").(map[string]any)

	var pressurePtr *float64
	if passed, ok := Dig(payload, "data.passedchart").([]any); ok && len(passed) > 0 {
		if latestPassed, ok := passed[0].(map[string]any); ok {
			pressurePtr = cleanNmcNum(latestPassed["pressure"], 9000)
		}
	}

	var windSpeedPtr *float64
	var windDir, windPower string
	if windMap != nil {
		windSpeedPtr = cleanNmcNum(windMap["speed"], 9000)
		windDir = cleanNmcStr(windMap["direct"])
		windPower = cleanNmcStr(windMap["power"])
	}

	var sunrise, sunset string
	if sunMap != nil {
		if sr := cleanNmcStr(sunMap["sunrise"]); len(sr) >= 16 {
			sunrise = sr[11:16]
		} else {
			sunrise = sr
		}
		if ss := cleanNmcStr(sunMap["sunset"]); len(ss) >= 16 {
			sunset = ss[11:16]
		} else {
			sunset = ss
		}
	}

	// Extract next 24h min/max & weather info from predict.detail
	var nextMinPtr, nextMaxPtr *float64
	var nextInfo string
	if details, ok := Dig(payload, "data.predict.detail").([]any); ok {
		var temps []float64
		var infos []string
		for idx, item := range details {
			if idx >= 2 {
				break
			}
			dm, ok := item.(map[string]any)
			if !ok {
				continue
			}
			for _, partKey := range []string{"day", "night"} {
				part, _ := dm[partKey].(map[string]any)
				if part == nil {
					continue
				}
				wPart, _ := part["weather"].(map[string]any)
				if wPart == nil {
					continue
				}
				if ts := cleanNmcStr(wPart["temperature"]); ts != "" {
					if v, err := strconv.ParseFloat(ts, 64); err == nil && v < 9000 {
						temps = append(temps, v)
					}
				}
				if inf := cleanNmcStr(wPart["info"]); inf != "" {
					infos = append(infos, inf)
				}
			}
		}
		if len(temps) > 0 {
			mn, mx := temps[0], temps[0]
			for _, v := range temps[1:] {
				if v < mn {
					mn = v
				}
				if v > mx {
					mx = v
				}
			}
			mnR, mxR := roundFloat(mn, 1), roundFloat(mx, 1)
			nextMinPtr, nextMaxPtr = &mnR, &mxR
		}
		if len(infos) > 0 {
			nextInfo = infos[0]
			if len(infos) > 1 && infos[1] != infos[0] {
				nextInfo = infos[0] + "转" + infos[1]
			}
		}
	}

	obsAt, _ := realMap["publish_time"].(string)
	compact, _ := json.Marshal(map[string]any{
		"real":    realMap,
		"predict": Dig(payload, "data.predict.detail"),
	})

	return &WeatherObservation{
		TempC:            roundFloat(*tempPtr, 1),
		FeelsTempC:       cleanNmcNum(weatherMap["feelst"], 9000),
		Humidity:         cleanNmcNum(weatherMap["humidity"], 9000),
		WindSpeedMs:      windSpeedPtr,
		WindDir:          windDir,
		WindPower:        windPower,
		PressureHpa:      pressurePtr,
		Rain1hMm:         cleanNmcNum(weatherMap["rain"], 9000),
		WeatherInfo:      cleanNmcStr(weatherMap["info"]),
		Sunrise:          sunrise,
		Sunset:           sunset,
		ForecastNextMinC: nextMinPtr,
		ForecastNextMaxC: nextMaxPtr,
		ForecastNextInfo: nextInfo,
		StationID:        stationID,
		StationName:      stationName,
		Source:           "nmc:" + stationName,
		ObservedAt:       obsAt,
		RawJSON:          string(compact),
	}
}

func fetchWttr(ctx context.Context, lat, lon float64) *WeatherObservation {
	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, fmt.Sprintf("https://wttr.in/%.4f,%.4f?format=j1", lat, lon), nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", "curl/8.0")
	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Do(req)
	if err != nil || resp.StatusCode >= 400 {
		return nil
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		return nil
	}
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil
	}
	cur, _ := Dig(payload, "current_condition.0").(map[string]any)
	if cur == nil {
		return nil
	}
	tempPtr := ParseNumber(cur["temp_C"])
	if tempPtr == nil {
		return nil
	}
	var windPtr *float64
	if ws := ParseNumber(cur["windspeedKmph"]); ws != nil {
		v := roundFloat(*ws/3.6, 1)
		windPtr = &v
	}
	obsAt, _ := cur["localObsDateTime"].(string)
	if obsAt == "" {
		obsAt, _ = cur["observation_time"].(string)
	}
	return &WeatherObservation{
		TempC:       roundFloat(*tempPtr, 1),
		FeelsTempC:  cleanNmcNum(cur["FeelsLikeC"], 9000),
		Humidity:    cleanNmcNum(cur["humidity"], 9000),
		WindSpeedMs: windPtr,
		PressureHpa: cleanNmcNum(cur["pressure"], 9000),
		Source:      "wttr.in",
		ObservedAt:  obsAt,
	}
}
