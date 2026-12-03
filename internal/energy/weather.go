package energy

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

type WeatherObservation struct {
	TempC      float64
	Humidity   *float64
	Source     string
	ObservedAt string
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
	globalWeatherCache.obs = obs
	globalWeatherCache.mu.Unlock()

	copyObs := *obs
	return &copyObs
}

func fetchNMC(ctx context.Context, stationID, stationName string) *WeatherObservation {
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
	var humPtr *float64
	if h := ParseNumber(weatherMap["humidity"]); h != nil && *h < 9000 {
		v := roundFloat(*h, 1)
		humPtr = &v
	}
	obsAt, _ := realMap["publish_time"].(string)
	return &WeatherObservation{
		TempC:      roundFloat(*tempPtr, 1),
		Humidity:   humPtr,
		Source:     "nmc:" + stationName,
		ObservedAt: obsAt,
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
	var humPtr *float64
	if h := ParseNumber(cur["humidity"]); h != nil {
		v := roundFloat(*h, 1)
		humPtr = &v
	}
	obsAt, _ := cur["localObsDateTime"].(string)
	if obsAt == "" {
		obsAt, _ = cur["observation_time"].(string)
	}
	return &WeatherObservation{
		TempC:      roundFloat(*tempPtr, 1),
		Humidity:   humPtr,
		Source:     "wttr.in",
		ObservedAt: obsAt,
	}
}
