package energy

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"time"
)

func InsertMeterSample(ctx context.Context, writeDB *sql.DB, rec *MeterSampleRecord) (int64, error) {
	res, err := writeDB.ExecContext(ctx, `
		INSERT INTO energy_meter_samples (
			sampled_at, ts, ok, http_status, error_type, error_message,
			balance, power, delta_seconds, balance_consumed, power_consumed,
			balance_rate_per_hour, power_rate_per_hour, is_recharge,
			recharge_balance, recharge_power, source, raw_json
		) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		rec.SampledAt, rec.TS, rec.OK, rec.HTTPStatus, rec.ErrorType, rec.ErrorMessage,
		rec.Balance, rec.Power, rec.DeltaSeconds, rec.BalanceConsumed, rec.PowerConsumed,
		rec.BalanceRatePerHour, rec.PowerRatePerHour, rec.IsRecharge,
		rec.RechargeBalance, rec.RechargePower, rec.Source, rec.RawJSON,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func InsertAcSample(ctx context.Context, writeDB *sql.DB, rec *AcSampleRecord) (int64, error) {
	res, err := writeDB.ExecContext(ctx, `
		INSERT INTO energy_ac_samples (
			sampled_at, ts, ok, error_type, error_message,
			device_name, ip_address, power_on, mode, mode_name,
			target_temp, indoor_temp, outdoor_temp, fan_speed, eco_mode, aux_heating,
			realtime_power_w, total_energy_kwh, delta_seconds,
			ac_energy_consumed, ac_rate_per_hour, source, meter_sample_id, raw_json
		) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		rec.SampledAt, rec.TS, rec.OK, rec.ErrorType, rec.ErrorMessage,
		rec.DeviceName, rec.IPAddress, rec.PowerOn, rec.Mode, rec.ModeName,
		rec.TargetTemp, rec.IndoorTemp, rec.OutdoorTemp, rec.FanSpeed, rec.EcoMode, rec.AuxHeating,
		rec.RealtimePowerW, rec.TotalEnergyKwh, rec.DeltaSeconds,
		rec.AcEnergyConsumed, rec.AcRatePerHour, rec.Source, rec.MeterSampleID, rec.RawJSON,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func InsertAlert(ctx context.Context, writeDB *sql.DB, rec *AlertRecord) (int64, error) {
	res, err := writeDB.ExecContext(ctx, `
		INSERT INTO energy_alerts (
			created_at, ts, alert_type, severity, title, message,
			metric_value, threshold_value, delivered, delivery_detail, sample_id
		) VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		rec.CreatedAt, rec.TS, rec.AlertType, rec.Severity, rec.Title, rec.Message,
		rec.MetricValue, rec.ThresholdValue, rec.Delivered, rec.DeliveryDetail, rec.SampleID,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func scanMeterSample(scanner interface{ Scan(...any) error }, withRaw bool) (*MeterSampleRecord, error) {
	var r MeterSampleRecord
	var err error
	if withRaw {
		err = scanner.Scan(
			&r.ID, &r.SampledAt, &r.TS, &r.OK, &r.HTTPStatus, &r.ErrorType, &r.ErrorMessage,
			&r.Balance, &r.Power, &r.DeltaSeconds, &r.BalanceConsumed, &r.PowerConsumed,
			&r.BalanceRatePerHour, &r.PowerRatePerHour, &r.IsRecharge, &r.RechargeBalance,
			&r.RechargePower, &r.Source, &r.RawJSON,
		)
	} else {
		err = scanner.Scan(
			&r.ID, &r.SampledAt, &r.TS, &r.OK, &r.HTTPStatus, &r.ErrorType, &r.ErrorMessage,
			&r.Balance, &r.Power, &r.DeltaSeconds, &r.BalanceConsumed, &r.PowerConsumed,
			&r.BalanceRatePerHour, &r.PowerRatePerHour, &r.IsRecharge, &r.RechargeBalance,
			&r.RechargePower, &r.Source,
		)
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

const meterColsNoRaw = `id, sampled_at, ts, ok, http_status, error_type, error_message,
	balance, power, delta_seconds, balance_consumed, power_consumed,
	balance_rate_per_hour, power_rate_per_hour, is_recharge, recharge_balance, recharge_power, source`

func GetLastMeterSample(ctx context.Context, readDB *sql.DB, okOnly bool) (*MeterSampleRecord, error) {
	where := ""
	if okOnly {
		where = "WHERE ok = 1"
	}
	row := readDB.QueryRowContext(ctx, fmt.Sprintf("SELECT %s, raw_json FROM energy_meter_samples %s ORDER BY ts DESC, id DESC LIMIT 1", meterColsNoRaw, where))
	rec, err := scanMeterSample(row, true)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return rec, err
}

func CountConsecutiveMeterErrors(ctx context.Context, readDB *sql.DB) int64 {
	rows, err := readDB.QueryContext(ctx, "SELECT ok FROM energy_meter_samples ORDER BY ts DESC, id DESC LIMIT 50")
	if err != nil {
		return 0
	}
	defer rows.Close()
	var cnt int64
	for rows.Next() {
		var ok int
		if rows.Scan(&ok) != nil || ok != 0 {
			break
		}
		cnt++
	}
	return cnt
}

func GetLastAlertTS(ctx context.Context, readDB *sql.DB, alertType string) (int64, bool) {
	var ts int64
	err := readDB.QueryRowContext(ctx, "SELECT ts FROM energy_alerts WHERE alert_type = ?1 AND delivered = 1 ORDER BY ts DESC, id DESC LIMIT 1", alertType).Scan(&ts)
	if err != nil {
		return 0, false
	}
	return ts, true
}

func scanAcSample(scanner interface{ Scan(...any) error }, withRaw bool) (*AcSampleRecord, error) {
	var r AcSampleRecord
	var err error
	if withRaw {
		err = scanner.Scan(
			&r.ID, &r.SampledAt, &r.TS, &r.OK, &r.ErrorType, &r.ErrorMessage,
			&r.DeviceName, &r.IPAddress, &r.PowerOn, &r.Mode, &r.ModeName,
			&r.TargetTemp, &r.IndoorTemp, &r.OutdoorTemp, &r.FanSpeed, &r.EcoMode, &r.AuxHeating,
			&r.RealtimePowerW, &r.TotalEnergyKwh, &r.DeltaSeconds, &r.AcEnergyConsumed,
			&r.AcRatePerHour, &r.Source, &r.MeterSampleID, &r.RawJSON,
		)
	} else {
		err = scanner.Scan(
			&r.ID, &r.SampledAt, &r.TS, &r.OK, &r.ErrorType, &r.ErrorMessage,
			&r.DeviceName, &r.IPAddress, &r.PowerOn, &r.Mode, &r.ModeName,
			&r.TargetTemp, &r.IndoorTemp, &r.OutdoorTemp, &r.FanSpeed, &r.EcoMode, &r.AuxHeating,
			&r.RealtimePowerW, &r.TotalEnergyKwh, &r.DeltaSeconds, &r.AcEnergyConsumed,
			&r.AcRatePerHour, &r.Source,
		)
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

const acColsWithRaw = `id, sampled_at, ts, ok, error_type, error_message, device_name, ip_address,
	power_on, mode, mode_name, target_temp, indoor_temp, outdoor_temp, fan_speed, eco_mode, aux_heating,
	realtime_power_w, total_energy_kwh, delta_seconds, ac_energy_consumed, ac_rate_per_hour, source, meter_sample_id, raw_json`

const acColsNoRaw = `id, sampled_at, ts, ok, error_type, error_message, device_name, ip_address,
	power_on, mode, mode_name, target_temp, indoor_temp, outdoor_temp, fan_speed, eco_mode, aux_heating,
	realtime_power_w, total_energy_kwh, delta_seconds, ac_energy_consumed, ac_rate_per_hour, source`

func GetLastAcSample(ctx context.Context, readDB *sql.DB, where string) (*AcSampleRecord, error) {
	row := readDB.QueryRowContext(ctx, fmt.Sprintf("SELECT %s FROM energy_ac_samples %s ORDER BY ts DESC, id DESC LIMIT 1", acColsWithRaw, where))
	rec, err := scanAcSample(row, true)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return rec, err
}

func QueryMeterSamples(ctx context.Context, readDB *sql.DB, rangeKey string, recentLimit int) ([]MeterSampleRecord, error) {
	var rows *sql.Rows
	var err error
	if recentLimit > 0 {
		rows, err = readDB.QueryContext(ctx, fmt.Sprintf("SELECT %s FROM energy_meter_samples ORDER BY ts DESC, id DESC LIMIT ?1", meterColsNoRaw), recentLimit)
	} else {
		span := rangeSeconds(rangeKey)
		if span <= 0 {
			rows, err = readDB.QueryContext(ctx, fmt.Sprintf("SELECT %s FROM energy_meter_samples WHERE ok = 1 ORDER BY ts ASC, id ASC", meterColsNoRaw))
		} else {
			cutoff := time.Now().Unix() - span
			rows, err = readDB.QueryContext(ctx, fmt.Sprintf("SELECT %s FROM energy_meter_samples WHERE ok = 1 AND ts >= ?1 ORDER BY ts ASC, id ASC", meterColsNoRaw), cutoff)
		}
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]MeterSampleRecord, 0)
	for rows.Next() {
		r, serr := scanMeterSample(rows, false)
		if serr != nil {
			return nil, serr
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

func QueryAllMeterSamplesExport(ctx context.Context, readDB *sql.DB) ([]MeterSampleRecord, error) {
	rows, err := readDB.QueryContext(ctx, fmt.Sprintf("SELECT %s FROM energy_meter_samples ORDER BY ts ASC, id ASC", meterColsNoRaw))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]MeterSampleRecord, 0)
	for rows.Next() {
		r, serr := scanMeterSample(rows, false)
		if serr != nil {
			return nil, serr
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

func QueryRecentAlerts(ctx context.Context, readDB *sql.DB, limit int) ([]AlertRecord, error) {
	rows, err := readDB.QueryContext(ctx, `
		SELECT id, created_at, ts, alert_type, severity, title, message,
		       metric_value, threshold_value, delivered, delivery_detail, sample_id
		FROM energy_alerts ORDER BY ts DESC, id DESC LIMIT ?1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AlertRecord, 0)
	for rows.Next() {
		var r AlertRecord
		if serr := rows.Scan(&r.ID, &r.CreatedAt, &r.TS, &r.AlertType, &r.Severity, &r.Title, &r.Message,
			&r.MetricValue, &r.ThresholdValue, &r.Delivered, &r.DeliveryDetail, &r.SampleID); serr != nil {
			return nil, serr
		}
		out = append(out, r)
	}
	return out, rows.Err()
}


func QueryAcSamples(ctx context.Context, readDB *sql.DB, rangeKey string, recentLimit int, maxPoints int) ([]AcSampleRecord, error) {
	var rows *sql.Rows
	var err error
	if recentLimit > 0 {
		rows, err = readDB.QueryContext(ctx, fmt.Sprintf("SELECT %s FROM energy_ac_samples ORDER BY ts DESC, id DESC LIMIT ?1", acColsNoRaw), recentLimit)
	} else {
		span := rangeSeconds(rangeKey)
		if span <= 0 {
			rows, err = readDB.QueryContext(ctx, fmt.Sprintf("SELECT %s FROM energy_ac_samples WHERE ok = 1 ORDER BY ts ASC, id ASC", acColsNoRaw))
		} else {
			cutoff := time.Now().Unix() - span
			rows, err = readDB.QueryContext(ctx, fmt.Sprintf("SELECT %s FROM energy_ac_samples WHERE ok = 1 AND ts >= ?1 ORDER BY ts ASC, id ASC", acColsNoRaw), cutoff)
		}
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AcSampleRecord, 0)
	for rows.Next() {
		r, serr := scanAcSample(rows, false)
		if serr != nil {
			return nil, serr
		}
		out = append(out, *r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if maxPoints > 0 {
		out = DownsampleAcRows(out, maxPoints)
	}
	return out, nil
}

func QueryAllAcSamplesExport(ctx context.Context, readDB *sql.DB) ([]AcSampleRecord, error) {
	rows, err := readDB.QueryContext(ctx, fmt.Sprintf("SELECT %s FROM energy_ac_samples ORDER BY ts ASC, id ASC", acColsNoRaw))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AcSampleRecord, 0)
	for rows.Next() {
		r, serr := scanAcSample(rows, false)
		if serr != nil {
			return nil, serr
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}


func ComputeDailySummary(ctx context.Context, readDB *sql.DB, days int, nowTS int64) ([]DailySummaryItem, error) {
	cutoff := nowTS - int64(days)*86400
	rows, err := readDB.QueryContext(ctx, `
		SELECT sampled_at, balance, power, balance_consumed, power_consumed,
		       balance_rate_per_hour, power_rate_per_hour, is_recharge, recharge_balance, recharge_power
		FROM energy_meter_samples WHERE ok = 1 AND ts >= ?1 ORDER BY ts ASC, id ASC`, cutoff)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type bucket struct {
		samples         int
		balSum, pwrSum  float64
		hasBal, hasPwr  bool
		rechBal, rechPw float64
		peakBR, peakPR  *float64
		endBal, endPwr  *float64
	}
	byDay := map[string]*bucket{}
	for rows.Next() {
		var sampledAt string
		var bal, pwr, bc, pc, br, pr, rb, rp *float64
		var isRech int
		if serr := rows.Scan(&sampledAt, &bal, &pwr, &bc, &pc, &br, &pr, &isRech, &rb, &rp); serr != nil {
			return nil, serr
		}
		day := sampledAt
		if len(day) >= 10 {
			day = day[:10]
		}
		b := byDay[day]
		if b == nil {
			b = &bucket{}
			byDay[day] = b
		}
		b.samples++
		if bal != nil {
			b.endBal = bal
		}
		if pwr != nil {
			b.endPwr = pwr
		}
		if isRech != 0 {
			if rb != nil {
				b.rechBal += *rb
			}
			if rp != nil {
				b.rechPw += *rp
			}
		} else {
			if bc != nil && *bc >= 0 {
				b.balSum += *bc
				b.hasBal = true
			}
			if pc != nil && *pc >= 0 {
				b.pwrSum += *pc
				b.hasPwr = true
			}
			if br != nil && (b.peakBR == nil || *br > *b.peakBR) {
				v := *br
				b.peakBR = &v
			}
			if pr != nil && (b.peakPR == nil || *pr > *b.peakPR) {
				v := *pr
				b.peakPR = &v
			}
		}
	}

	keys := make([]string, 0, len(byDay))
	for k := range byDay {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	out := make([]DailySummaryItem, 0, len(keys))
	for _, day := range keys {
		b := byDay[day]
		item := DailySummaryItem{
			Date:            day,
			Samples:         b.samples,
			RechargeBalance: roundFloat(b.rechBal, 2),
			RechargePower:   roundFloat(b.rechPw, 2),
		}
		if b.hasBal {
			v := roundFloat(b.balSum, 2)
			item.BalanceConsumed = &v
		}
		if b.hasPwr {
			v := roundFloat(b.pwrSum, 2)
			item.PowerConsumed = &v
		}
		if b.peakBR != nil {
			v := roundFloat(*b.peakBR, 3)
			item.PeakBalanceRate = &v
		}
		if b.peakPR != nil {
			v := roundFloat(*b.peakPR, 3)
			item.PeakPowerRate = &v
		}
		if b.endBal != nil {
			v := roundFloat(*b.endBal, 2)
			item.EndBalance = &v
		}
		if b.endPwr != nil {
			v := roundFloat(*b.endPwr, 2)
			item.EndPower = &v
		}
		out = append(out, item)
	}
	return out, nil
}


func aggregateMeterWindow(ctx context.Context, readDB *sql.DB, cutoff int64) windowAgg {
	rows, err := readDB.QueryContext(ctx, `
		SELECT delta_seconds, balance_consumed, power_consumed,
		       balance_rate_per_hour, power_rate_per_hour, is_recharge
		FROM energy_meter_samples WHERE ok = 1 AND ts >= ?1`, cutoff)
	if err != nil {
		return windowAgg{}
	}
	defer rows.Close()
	var agg windowAgg
	for rows.Next() {
		var ds *int64
		var bc, pc, br, pr *float64
		var isRech int
		if rows.Scan(&ds, &bc, &pc, &br, &pr, &isRech) != nil || isRech != 0 {
			continue
		}
		d := int64(0)
		if ds != nil {
			d = *ds
		}
		if bc != nil && *bc >= 0 && d > 0 {
			agg.balSum += *bc
			agg.balSec += d
		}
		if pc != nil && *pc >= 0 && d > 0 {
			agg.pwrSum += *pc
			agg.pwrSec += d
		}
		if br != nil && (agg.peakBR == nil || *br > *agg.peakBR) {
			v := *br
			agg.peakBR = &v
		}
		if pr != nil && (agg.peakPR == nil || *pr > *agg.peakPR) {
			v := *pr
			agg.peakPR = &v
		}
	}
	return agg
}

func ComputeDashboardStats(ctx context.Context, cfg AppConfig, readDB *sql.DB, now time.Time) (map[string]any, error) {
	nowTS := now.Unix()
	latestOK, _ := GetLastMeterSample(ctx, readDB, true)
	latestAny, _ := GetLastMeterSample(ctx, readDB, false)
	consecErr := CountConsecutiveMeterErrors(ctx, readDB)

	var totalSamples, totalAlerts int64
	_ = readDB.QueryRowContext(ctx, "SELECT COUNT(*) FROM energy_meter_samples WHERE ok = 1").Scan(&totalSamples)
	_ = readDB.QueryRowContext(ctx, "SELECT COUNT(*) FROM energy_alerts WHERE alert_type != 'test'").Scan(&totalAlerts)

	agg24h := aggregateMeterWindow(ctx, readDB, nowTS-86400)
	agg7d := aggregateMeterWindow(ctx, readDB, nowTS-7*86400)
	agg30d := aggregateMeterWindow(ctx, readDB, nowTS-30*86400)

	var latestRateAt *string
	var latestBR, latestPR *float64
	var tmpAt string
	if err := readDB.QueryRowContext(ctx, `
		SELECT sampled_at, balance_rate_per_hour, power_rate_per_hour
		FROM energy_meter_samples
		WHERE ok = 1 AND is_recharge = 0
		  AND (balance_rate_per_hour IS NOT NULL OR power_rate_per_hour IS NOT NULL)
		ORDER BY ts DESC, id DESC LIMIT 1`).Scan(&tmpAt, &latestBR, &latestPR); err == nil {
		latestRateAt = &tmpAt
	}

	var curBal, curPwr *float64
	if latestOK != nil {
		if latestOK.Balance != nil {
			v := roundFloat(*latestOK.Balance, 2)
			curBal = &v
		}
		if latestOK.Power != nil {
			v := roundFloat(*latestOK.Power, 2)
			curPwr = &v
		}
	}

	dayRate := func(sum float64, sec int64) *float64 {
		if sec >= 1800 {
			v := roundFloat(sum/(float64(sec)/86400.0), 2)
			return &v
		}
		return nil
	}
	avgBalDay := dayRate(agg7d.balSum, agg7d.balSec)
	if avgBalDay == nil {
		avgBalDay = dayRate(agg24h.balSum, agg24h.balSec)
	}
	avgPwrDay := dayRate(agg7d.pwrSum, agg7d.pwrSec)
	if avgPwrDay == nil {
		avgPwrDay = dayRate(agg24h.pwrSum, agg24h.pwrSec)
	}
	avg30dBalDay := dayRate(agg30d.balSum, agg30d.balSec)
	if avg30dBalDay == nil {
		avg30dBalDay = avgBalDay
	}
	avg30dPwrDay := dayRate(agg30d.pwrSum, agg30d.pwrSec)
	if avg30dPwrDay == nil {
		avg30dPwrDay = avgPwrDay
	}
	avg30dDaysCovered := roundFloat(float64(agg30d.balSec)/86400.0, 1)

	var estDays *float64
	if curBal != nil && avgBalDay != nil && *curBal > 0 && *avgBalDay > 0.01 {
		v := roundFloat(*curBal / *avgBalDay, 1)
		estDays = &v
	} else if curPwr != nil && avgPwrDay != nil && *curPwr > 0 && *avgPwrDay > 0.01 {
		v := roundFloat(*curPwr / *avgPwrDay, 1)
		estDays = &v
	}

	meterMeta := map[string]any{}
	if latestOK != nil && latestOK.RawJSON != nil {
		var raw map[string]any
		if json.Unmarshal([]byte(*latestOK.RawJSON), &raw) == nil {
			if item, ok := Dig(raw, "data.0").(map[string]any); ok {
				meterMeta = map[string]any{
					"price":              item["price"],
					"day_usage_kwh":      item["dayUsageQuantity"],
					"month_usage_kwh":    item["monthUsageQuantity"],
					"meter_reading":      item["meterReading"],
					"meter_reading_time": firstNonNil(item["meterReadingTime"], item["deviceLastUpdateTime"]),
					"cut_threshold_kwh":  item["cutThreshold"],
					"online_state":       item["onlineState"],
					"relay_state":        item["relayState"],
					"device_model":       item["deviceModel"],
				}
			}
		}
	}

	var lastAttemptOK *bool
	var lastAttemptAt, lastErrType, lastErrMsg any
	if latestAny != nil {
		okBool := latestAny.OK != 0
		lastAttemptOK = &okBool
		lastAttemptAt = latestAny.SampledAt
		if !okBool {
			lastErrType = latestAny.ErrorType
			lastErrMsg = latestAny.ErrorMessage
		}
	}
	var lastOkAt, lastOkTS any
	if latestOK != nil {
		lastOkAt = latestOK.SampledAt
		lastOkTS = latestOK.TS
	}

	nextSlot := NextScheduledSlot(now, cfg.Sampling.IntervalMinutes)
	out := map[string]any{
		"total_samples":         totalSamples,
		"total_alerts":          totalAlerts,
		"consecutive_errors":    consecErr,
		"current_balance":       curBal,
		"current_power":         curPwr,
		"last_ok_at":            lastOkAt,
		"last_ok_ts":            lastOkTS,
		"last_attempt_at":       lastAttemptAt,
		"last_attempt_ok":       lastAttemptOK,
		"last_error_type":       lastErrType,
		"last_error_message":    lastErrMsg,
		"latest_balance_rate":   roundOpt(latestBR, 3),
		"latest_power_rate":     roundOpt(latestPR, 3),
		"latest_rate_at":        latestRateAt,
		"consumed_24h_balance":  optSum(agg24h.balSum, agg24h.balSec),
		"consumed_24h_power":    optSum(agg24h.pwrSum, agg24h.pwrSec),
		"peak_24h_balance_rate": roundOpt(agg24h.peakBR, 3),
		"peak_24h_power_rate":   roundOpt(agg24h.peakPR, 3),
		"avg_daily_balance":     avgBalDay,
		"avg_daily_power":       avgPwrDay,
		"avg_30d_daily_balance": avg30dBalDay,
		"avg_30d_daily_power":   avg30dPwrDay,
		"consumed_30d_balance":  optSum(agg30d.balSum, agg30d.balSec),
		"consumed_30d_power":    optSum(agg30d.pwrSum, agg30d.pwrSec),
		"avg_30d_days_covered":  avg30dDaysCovered,
		"estimated_days_left":   estDays,
		"next_sample_at":        nextSlot.Format("2006-01-02T15:04:05-07:00"),
		"next_sample_ts":        nextSlot.Unix(),
		"meter_meta":            meterMeta,
	}
	return out, nil
}

func ComputeAcStats(ctx context.Context, readDB *sql.DB, nowTS int64) (map[string]any, error) {
	latestOK, _ := GetLastAcSample(ctx, readDB, "WHERE ok = 1")
	latestAny, _ := GetLastAcSample(ctx, readDB, "")

	var totalOK int64
	_ = readDB.QueryRowContext(ctx, "SELECT COUNT(*) FROM energy_ac_samples WHERE ok = 1").Scan(&totalOK)

	rows, err := readDB.QueryContext(ctx, "SELECT realtime_power_w, ac_energy_consumed FROM energy_ac_samples WHERE ok = 1 AND ts >= ?1", nowTS-86400)
	var pwrSum, energy24h float64
	var pwrCnt int
	var hasEnergy24h bool
	var peakPwr *float64
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var p, e *float64
			if rows.Scan(&p, &e) == nil {
				if p != nil {
					pwrSum += *p
					pwrCnt++
					if peakPwr == nil || *p > *peakPwr {
						v := *p
						peakPwr = &v
					}
				}
				if e != nil {
					hasEnergy24h = true
					if *e >= 0 {
						energy24h += *e
					}
				}
			}
		}
	}

	var avg24W *float64
	if pwrCnt > 0 {
		v := roundFloat(pwrSum/float64(pwrCnt), 1)
		avg24W = &v
	}
	var consumed24 *float64
	if hasEnergy24h {
		v := roundFloat(energy24h, 2)
		consumed24 = &v
	}

	var lastAttemptOK *bool
	var lastAttemptAt, lastErrType, lastErrMsg any
	if latestAny != nil {
		b := latestAny.OK != 0
		lastAttemptOK = &b
		lastAttemptAt = latestAny.SampledAt
		if !b {
			lastErrType = latestAny.ErrorType
			lastErrMsg = latestAny.ErrorMessage
		}
	}

	boolPtr := func(p *int) any {
		if p == nil {
			return nil
		}
		return *p != 0
	}

	out := map[string]any{
		"total_samples":      totalOK,
		"last_attempt_at":    lastAttemptAt,
		"last_attempt_ok":    lastAttemptOK,
		"last_error_type":    lastErrType,
		"last_error_message": lastErrMsg,
		"avg_24h_power_w":    avg24W,
		"peak_24h_power_w":   roundOpt(peakPwr, 1),
		"consumed_24h_kwh":   consumed24,
	}
	if latestOK != nil {
		out["last_ok_at"] = latestOK.SampledAt
		out["last_ok_ts"] = latestOK.TS
		out["device_name"] = latestOK.DeviceName
		out["ip_address"] = latestOK.IPAddress
		out["power_on"] = boolPtr(latestOK.PowerOn)
		out["mode"] = latestOK.Mode
		out["mode_name"] = latestOK.ModeName
		out["target_temp"] = latestOK.TargetTemp
		out["indoor_temp"] = latestOK.IndoorTemp
		out["outdoor_temp"] = latestOK.OutdoorTemp
		out["fan_speed"] = latestOK.FanSpeed
		out["eco_mode"] = boolPtr(latestOK.EcoMode)
		out["aux_heating"] = boolPtr(latestOK.AuxHeating)
		out["realtime_power_w"] = latestOK.RealtimePowerW
		out["total_energy_kwh"] = latestOK.TotalEnergyKwh
		out["latest_ac_rate"] = latestOK.AcRatePerHour
	}
	return out, nil
}

func GetLatestAcRawAttributes(ctx context.Context, readDB *sql.DB) map[string]any {
	latest, err := GetLastAcSample(ctx, readDB, "WHERE ok = 1")
	if err != nil || latest == nil || latest.RawJSON == nil {
		return nil
	}
	var obj map[string]any
	if json.Unmarshal([]byte(*latest.RawJSON), &obj) == nil {
		return obj
	}
	return nil
}


func InsertWeatherSample(ctx context.Context, db *sql.DB, r *WeatherSampleRecord) (int64, error) {
	res, err := db.ExecContext(ctx, `
		INSERT INTO energy_weather_samples (
			sampled_at, ts, source, station_id, station_name,
			temp_c, feels_temp_c, humidity_pct, wind_speed_ms, wind_dir, wind_power,
			pressure_hpa, rain_1h_mm, weather_info, sunrise, sunset,
			forecast_next_min_c, forecast_next_max_c, forecast_next_info,
			ac_outdoor_temp_c, raw_json
		) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
	`,
		r.SampledAt, r.TS, r.Source, r.StationID, r.StationName,
		r.TempC, r.FeelsTempC, r.HumidityPct, r.WindSpeedMs, r.WindDir, r.WindPower,
		r.PressureHpa, r.Rain1hMm, r.WeatherInfo, r.Sunrise, r.Sunset,
		r.ForecastNextMinC, r.ForecastNextMaxC, r.ForecastNextInfo,
		r.AcOutdoorTempC, r.RawJSON,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}


func InsertThermalFeedback(ctx context.Context, db *sql.DB, r *ThermalFeedbackRecord) (int64, error) {
	res, err := db.ExecContext(ctx, `
		INSERT INTO energy_thermal_feedback (
			created_at, ts, kind, indoor_temp, outdoor_temp, target_temp, note
		) VALUES (?,?,?,?,?,?,?)
	`, r.CreatedAt, r.TS, r.Kind, r.IndoorTemp, r.OutdoorTemp, r.TargetTemp, r.Note)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}
