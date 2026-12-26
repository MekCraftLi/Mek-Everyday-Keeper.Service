package energy

import (
	"context"
	"database/sql"
	"fmt"
)

func MigrateFromPowerMeterDB(ctx context.Context, srcPath string, writeDB *sql.DB) (MigrationReport, error) {
	var rep MigrationReport
	srcDB, err := sql.Open("sqlite", fmt.Sprintf("file:%s?mode=ro", srcPath))
	if err != nil {
		return rep, fmt.Errorf("open source meter.db: %w", err)
	}
	defer srcDB.Close()

	tx, err := writeDB.BeginTx(ctx, nil)
	if err != nil {
		return rep, err
	}
	defer func() { _ = tx.Rollback() }()

	// 1. samples -> energy_meter_samples
	var curSamples int64
	_ = tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM energy_meter_samples").Scan(&curSamples)
	if curSamples == 0 {
		rows, err := srcDB.QueryContext(ctx, `
			SELECT id, sampled_at, ts, ok, http_status, error_type, error_message,
			       balance, power, delta_seconds, balance_consumed, power_consumed,
			       balance_rate_per_hour, power_rate_per_hour, is_recharge,
			       recharge_balance, recharge_power, source, raw_json
			FROM samples ORDER BY id ASC`)
		if err != nil {
			return rep, fmt.Errorf("read source samples: %w", err)
		}
		stmt, err := tx.PrepareContext(ctx, `
			INSERT INTO energy_meter_samples (
				id, sampled_at, ts, ok, http_status, error_type, error_message,
				balance, power, delta_seconds, balance_consumed, power_consumed,
				balance_rate_per_hour, power_rate_per_hour, is_recharge,
				recharge_balance, recharge_power, source, raw_json
			) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
		if err != nil {
			rows.Close()
			return rep, err
		}
		for rows.Next() {
			r, serr := scanMeterSample(rows, true)
			if serr != nil {
				stmt.Close()
				rows.Close()
				return rep, serr
			}
			if _, ierr := stmt.ExecContext(ctx, r.ID, r.SampledAt, r.TS, r.OK, r.HTTPStatus, r.ErrorType, r.ErrorMessage,
				r.Balance, r.Power, r.DeltaSeconds, r.BalanceConsumed, r.PowerConsumed,
				r.BalanceRatePerHour, r.PowerRatePerHour, r.IsRecharge,
				r.RechargeBalance, r.RechargePower, r.Source, r.RawJSON); ierr != nil {
				stmt.Close()
				rows.Close()
				return rep, ierr
			}
			rep.MeterSamplesImported++
		}
		stmt.Close()
		rows.Close()
	}

	// 2. ac_samples -> energy_ac_samples
	var curAc int64
	_ = tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM energy_ac_samples").Scan(&curAc)
	if curAc == 0 {
		rows, err := srcDB.QueryContext(ctx, `
			SELECT id, sampled_at, ts, ok, error_type, error_message,
			       device_name, ip_address, power_on, mode, mode_name,
			       target_temp, indoor_temp, outdoor_temp, fan_speed, eco_mode, aux_heating,
			       realtime_power_w, total_energy_kwh, delta_seconds,
			       ac_energy_consumed, ac_rate_per_hour, source, meter_sample_id, raw_json
			FROM ac_samples ORDER BY id ASC`)
		if err != nil {
			return rep, fmt.Errorf("read source ac_samples: %w", err)
		}
		stmt, err := tx.PrepareContext(ctx, `
			INSERT INTO energy_ac_samples (
				id, sampled_at, ts, ok, error_type, error_message,
				device_name, ip_address, power_on, mode, mode_name,
				target_temp, indoor_temp, outdoor_temp, fan_speed, eco_mode, aux_heating,
				realtime_power_w, total_energy_kwh, delta_seconds,
				ac_energy_consumed, ac_rate_per_hour, source, meter_sample_id, raw_json
			) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
		if err != nil {
			rows.Close()
			return rep, err
		}
		for rows.Next() {
			r, serr := scanAcSample(rows, true)
			if serr != nil {
				stmt.Close()
				rows.Close()
				return rep, serr
			}
			if _, ierr := stmt.ExecContext(ctx, r.ID, r.SampledAt, r.TS, r.OK, r.ErrorType, r.ErrorMessage,
				r.DeviceName, r.IPAddress, r.PowerOn, r.Mode, r.ModeName,
				r.TargetTemp, r.IndoorTemp, r.OutdoorTemp, r.FanSpeed, r.EcoMode, r.AuxHeating,
				r.RealtimePowerW, r.TotalEnergyKwh, r.DeltaSeconds,
				r.AcEnergyConsumed, r.AcRatePerHour, r.Source, r.MeterSampleID, r.RawJSON); ierr != nil {
				stmt.Close()
				rows.Close()
				return rep, ierr
			}
			rep.AcSamplesImported++
		}
		stmt.Close()
		rows.Close()
	}

	// 3. alerts -> energy_alerts
	var curAlerts int64
	_ = tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM energy_alerts").Scan(&curAlerts)
	if curAlerts == 0 {
		rows, err := srcDB.QueryContext(ctx, `
			SELECT id, created_at, ts, alert_type, severity, title, message,
			       metric_value, threshold_value, delivered, delivery_detail, sample_id
			FROM alerts ORDER BY id ASC`)
		if err != nil {
			return rep, fmt.Errorf("read source alerts: %w", err)
		}
		stmt, err := tx.PrepareContext(ctx, `
			INSERT INTO energy_alerts (
				id, created_at, ts, alert_type, severity, title, message,
				metric_value, threshold_value, delivered, delivery_detail, sample_id
			) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`)
		if err != nil {
			rows.Close()
			return rep, err
		}
		for rows.Next() {
			var r AlertRecord
			if serr := rows.Scan(&r.ID, &r.CreatedAt, &r.TS, &r.AlertType, &r.Severity, &r.Title, &r.Message,
				&r.MetricValue, &r.ThresholdValue, &r.Delivered, &r.DeliveryDetail, &r.SampleID); serr != nil {
				stmt.Close()
				rows.Close()
				return rep, serr
			}
			if _, ierr := stmt.ExecContext(ctx, r.ID, r.CreatedAt, r.TS, r.AlertType, r.Severity, r.Title, r.Message,
				r.MetricValue, r.ThresholdValue, r.Delivered, r.DeliveryDetail, r.SampleID); ierr != nil {
				stmt.Close()
				rows.Close()
				return rep, ierr
			}
			rep.AlertsImported++
		}
		stmt.Close()
		rows.Close()
	}

	if err := tx.Commit(); err != nil {
		return rep, err
	}
	return rep, nil
}

