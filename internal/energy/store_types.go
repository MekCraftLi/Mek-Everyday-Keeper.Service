package energy

import (
	"math"
	"time"
)

const rechargeEps = 0.01

type MeterSampleRecord struct {
	ID                 int64    `json:"id"`
	SampledAt          string   `json:"sampled_at"`
	TS                 int64    `json:"ts"`
	OK                 int      `json:"ok"`
	HTTPStatus         *int     `json:"http_status"`
	ErrorType          *string  `json:"error_type"`
	ErrorMessage       *string  `json:"error_message"`
	Balance            *float64 `json:"balance"`
	Power              *float64 `json:"power"`
	DeltaSeconds       *int64   `json:"delta_seconds"`
	BalanceConsumed    *float64 `json:"balance_consumed"`
	PowerConsumed      *float64 `json:"power_consumed"`
	BalanceRatePerHour *float64 `json:"balance_rate_per_hour"`
	PowerRatePerHour   *float64 `json:"power_rate_per_hour"`
	IsRecharge         int      `json:"is_recharge"`
	RechargeBalance    *float64 `json:"recharge_balance"`
	RechargePower      *float64 `json:"recharge_power"`
	Source             string   `json:"source"`
	RawJSON            *string  `json:"raw_json,omitempty"`
}

type AcSampleRecord struct {
	ID               int64    `json:"id"`
	SampledAt        string   `json:"sampled_at"`
	TS               int64    `json:"ts"`
	OK               int      `json:"ok"`
	ErrorType        *string  `json:"error_type,omitempty"`
	ErrorMessage     *string  `json:"error_message,omitempty"`
	DeviceName       *string  `json:"device_name"`
	IPAddress        *string  `json:"ip_address"`
	PowerOn          *int     `json:"power_on"`
	Mode             *int64   `json:"mode"`
	ModeName         *string  `json:"mode_name"`
	TargetTemp       *float64 `json:"target_temp"`
	IndoorTemp       *float64 `json:"indoor_temp"`
	OutdoorTemp      *float64 `json:"outdoor_temp"`
	FanSpeed         *int64   `json:"fan_speed"`
	EcoMode          *int     `json:"eco_mode"`
	AuxHeating       *int     `json:"aux_heating"`
	RealtimePowerW   *float64 `json:"realtime_power_w"`
	TotalEnergyKwh   *float64 `json:"total_energy_kwh"`
	DeltaSeconds     *int64   `json:"delta_seconds"`
	AcEnergyConsumed *float64 `json:"ac_energy_consumed"`
	AcRatePerHour    *float64 `json:"ac_rate_per_hour"`
	Source           string   `json:"source"`
	MeterSampleID    *int64   `json:"meter_sample_id,omitempty"`
	RawJSON          *string  `json:"raw_json,omitempty"`
}

type AlertRecord struct {
	ID             int64    `json:"id"`
	CreatedAt      string   `json:"created_at"`
	TS             int64    `json:"ts"`
	AlertType      string   `json:"alert_type"`
	Severity       string   `json:"severity"`
	Title          string   `json:"title"`
	Message        string   `json:"message"`
	MetricValue    *float64 `json:"metric_value"`
	ThresholdValue *float64 `json:"threshold_value"`
	Delivered      int      `json:"delivered"`
	DeliveryDetail *string  `json:"delivery_detail"`
	SampleID       *int64   `json:"sample_id"`
}

type DeltaMetrics struct {
	DeltaSeconds       *int64
	BalanceConsumed    *float64
	PowerConsumed      *float64
	BalanceRatePerHour *float64
	PowerRatePerHour   *float64
	IsRecharge         int
	RechargeBalance    *float64
	RechargePower      *float64
}

func ComputeDeltaMetrics(prev *MeterSampleRecord, currTS int64, currBal, currPwr *float64, minRateSec int64) DeltaMetrics {
	var out DeltaMetrics
	if prev == nil {
		return out
	}
	ds := currTS - prev.TS
	if ds <= 0 {
		return out
	}
	out.DeltaSeconds = &ds

	var balDiff, pwrDiff *float64
	if prev.Balance != nil && currBal != nil {
		d := *prev.Balance - *currBal
		balDiff = &d
	}
	if prev.Power != nil && currPwr != nil {
		d := *prev.Power - *currPwr
		pwrDiff = &d
	}

	balRecharged := balDiff != nil && *balDiff < -rechargeEps
	pwrRecharged := pwrDiff != nil && *pwrDiff < -rechargeEps
	if balRecharged || pwrRecharged {
		out.IsRecharge = 1
		if balRecharged {
			v := roundFloat(-*balDiff, 4)
			out.RechargeBalance = &v
		}
		if pwrRecharged {
			v := roundFloat(-*pwrDiff, 4)
			out.RechargePower = &v
		}
		return out
	}

	if balDiff != nil {
		v := roundFloat(math.Max(0, *balDiff), 4)
		out.BalanceConsumed = &v
	}
	if pwrDiff != nil {
		v := roundFloat(math.Max(0, *pwrDiff), 4)
		out.PowerConsumed = &v
	}
	if ds >= minRateSec {
		hrs := float64(ds) / 3600.0
		if out.BalanceConsumed != nil {
			v := roundFloat(*out.BalanceConsumed/hrs, 4)
			out.BalanceRatePerHour = &v
		}
		if out.PowerConsumed != nil {
			v := roundFloat(*out.PowerConsumed/hrs, 4)
			out.PowerRatePerHour = &v
		}
	}
	return out
}

type AcDeltaMetrics struct {
	DeltaSeconds     *int64
	AcEnergyConsumed *float64
	AcRatePerHour    *float64
}

func ComputeAcDeltaMetrics(prev *AcSampleRecord, currTS int64, currKwh *float64, minRateSec int64) AcDeltaMetrics {
	var out AcDeltaMetrics
	if prev == nil {
		return out
	}
	ds := currTS - prev.TS
	if ds <= 0 {
		return out
	}
	out.DeltaSeconds = &ds
	if prev.TotalEnergyKwh != nil && currKwh != nil {
		diff := *currKwh - *prev.TotalEnergyKwh
		if diff >= -0.005 {
			c := roundFloat(math.Max(0, diff), 4)
			out.AcEnergyConsumed = &c
			if ds >= minRateSec {
				r := roundFloat(c/(float64(ds)/3600.0), 4)
				out.AcRatePerHour = &r
			}
		}
	}
	return out
}

func NormalizeRange(r string) string {
	switch r {
	case "6h", "24h", "7d", "30d", "all":
		return r
	default:
		return "7d"
	}
}

func rangeSeconds(key string) int64 {
	switch key {
	case "6h":
		return 6 * 3600
	case "24h":
		return 24 * 3600
	case "7d":
		return 7 * 86400
	case "30d":
		return 30 * 86400
	case "all":
		return 0
	default:
		return 7 * 86400
	}
}

func NextScheduledSlot(now time.Time, intervalMin int) time.Time {
	if intervalMin <= 0 {
		intervalMin = 30
	}
	step := int64(intervalMin * 60)
	ts := now.Unix()
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).Unix()
	elapsed := max(int64(0), ts-midnight)
	nextOffset := ((elapsed / step) + 1) * step
	return time.Unix(midnight+nextOffset, 0).In(now.Location())
}

func FormatLocalTS(ts int64) string {
	return time.Unix(ts, 0).Local().Format("2006-01-02T15:04:05-07:00")
}


func DownsampleAcRows(items []AcSampleRecord, maxPoints int) []AcSampleRecord {
	if len(items) <= maxPoints || maxPoints < 4 {
		return items
	}
	out := make([]AcSampleRecord, 0, maxPoints)
	out = append(out, items[0])
	middle := items[1 : len(items)-1]
	buckets := (maxPoints - 2) / 2
	mLen := len(middle)
	for b := 0; b < buckets; b++ {
		start := (b * mLen) / buckets
		end := ((b + 1) * mLen) / buckets
		chunk := middle[start:end]
		if len(chunk) == 0 {
			continue
		}
		minIdx, maxIdx := 0, 0
		minP, maxP := math.Inf(1), math.Inf(-1)
		for i, r := range chunk {
			p := 0.0
			if r.RealtimePowerW != nil {
				p = *r.RealtimePowerW
			}
			if p < minP {
				minP = p
				minIdx = i
			}
			if p > maxP {
				maxP = p
				maxIdx = i
			}
		}
		if minIdx == maxIdx {
			out = append(out, chunk[minIdx])
		} else if minIdx < maxIdx {
			out = append(out, chunk[minIdx], chunk[maxIdx])
		} else {
			out = append(out, chunk[maxIdx], chunk[minIdx])
		}
	}
	out = append(out, items[len(items)-1])
	return out
}


type DailySummaryItem struct {
	Date            string   `json:"date"`
	Samples         int      `json:"samples"`
	BalanceConsumed *float64 `json:"balance_consumed"`
	PowerConsumed   *float64 `json:"power_consumed"`
	RechargeBalance float64  `json:"recharge_balance"`
	RechargePower   float64  `json:"recharge_power"`
	PeakBalanceRate *float64 `json:"peak_balance_rate"`
	PeakPowerRate   *float64 `json:"peak_power_rate"`
	EndBalance      *float64 `json:"end_balance"`
	EndPower        *float64 `json:"end_power"`
}


type windowAgg struct {
	balSum, pwrSum float64
	balSec, pwrSec int64
	peakBR, peakPR *float64
}


type MigrationReport struct {
	MeterSamplesImported int64 `json:"meter_samples_imported"`
	AcSamplesImported    int64 `json:"ac_samples_imported"`
	AlertsImported       int64 `json:"alerts_imported"`
}

// MigrateFromPowerMeterDB copies historical samples, ac_samples, and alerts
// from a legacy power-meter meter.db into keeper.db idempotently (skipping if target already populated
// unless existing rows match by timestamp/id).

func firstNonNil(a, b any) any {
	if a != nil {
		return a
	}
	return b
}

func roundOpt(v *float64, decimals int) *float64 {
	if v == nil {
		return nil
	}
	res := roundFloat(*v, decimals)
	return &res
}

func optSum(sum float64, sec int64) *float64 {
	if sec > 0 {
		v := roundFloat(sum, 2)
		return &v
	}
	return nil
}

type WeatherSampleRecord struct {
	ID               int64    `json:"id"`
	SampledAt        string   `json:"sampled_at"`
	TS               int64    `json:"ts"`
	Source           string   `json:"source"`
	StationID        *string  `json:"station_id,omitempty"`
	StationName      *string  `json:"station_name,omitempty"`
	TempC            *float64 `json:"temp_c"`
	FeelsTempC       *float64 `json:"feels_temp_c,omitempty"`
	HumidityPct      *float64 `json:"humidity_pct,omitempty"`
	WindSpeedMs      *float64 `json:"wind_speed_ms,omitempty"`
	WindDir          *string  `json:"wind_dir,omitempty"`
	WindPower        *string  `json:"wind_power,omitempty"`
	PressureHpa      *float64 `json:"pressure_hpa,omitempty"`
	Rain1hMm         *float64 `json:"rain_1h_mm,omitempty"`
	WeatherInfo      *string  `json:"weather_info,omitempty"`
	Sunrise          *string  `json:"sunrise,omitempty"`
	Sunset           *string  `json:"sunset,omitempty"`
	ForecastNextMinC *float64 `json:"forecast_next_min_c,omitempty"`
	ForecastNextMaxC *float64 `json:"forecast_next_max_c,omitempty"`
	ForecastNextInfo *string  `json:"forecast_next_info,omitempty"`
	AcOutdoorTempC   *float64 `json:"ac_outdoor_temp_c,omitempty"`
	RawJSON          *string  `json:"raw_json,omitempty"`
}


type ThermalFeedbackRecord struct {
	ID          int64    `json:"id"`
	CreatedAt   string   `json:"created_at"`
	TS          int64    `json:"ts"`
	Kind        string   `json:"kind"`
	IndoorTemp  *float64 `json:"indoor_temp,omitempty"`
	OutdoorTemp *float64 `json:"outdoor_temp,omitempty"`
	TargetTemp  *float64 `json:"target_temp,omitempty"`
	Note        *string  `json:"note,omitempty"`
}

