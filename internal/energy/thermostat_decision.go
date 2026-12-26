package energy

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"time"
)

func ComputeAcThermalModel(ctx context.Context, readDB *sql.DB, cfg AppConfig, policyOverride *ThermostatPolicy, now time.Time) (*AcModelReport, error) {
	policy := NormalizeThermostatPolicy(cfg.Thermostat)
	if policyOverride != nil {
		policy = NormalizeThermostatPolicy(*policyOverride)
	}
	nowLocal := now.Local()
	nowTS := nowLocal.Unix()
	cutoffTS := nowTS - int64(policy.LookbackDays)*86400

	unitPrice, isFlat, pMin, pMax := detectUnitPrice(ctx, readDB)

	rows, err := loadAcRowsLite(ctx, readDB, cutoffTS)
	if err != nil {
		return nil, err
	}

	var minTS, maxTS int64
	var heatCnt, coolCnt int
	for i, r := range rows {
		if i == 0 || r.TS < minTS {
			minTS = r.TS
		}
		if i == 0 || r.TS > maxTS {
			maxTS = r.TS
		}
		if r.PowerOn == 1 && r.Mode == 4 {
			heatCnt++
		} else if r.PowerOn == 1 && r.Mode == 2 {
			coolCnt++
		}
	}
	spanDays := 0.0
	if maxTS > minTS {
		spanDays = roundFloat(float64(maxTS-minTS)/86400.0, 1)
	}

	heatingOLS, targetCov := fitHeatingOLS(rows, unitPrice)
	rcDecay := fitRCDecayAndCoasting(rows)
	coldStart := fitColdStartOverhead(rows, unitPrice)

	refTout, refToutSrc := pickReferenceOutdoorTemp(rows, nowTS)
	thermalModel := AcThermalModel{
		HeatingOLS: heatingOLS,
		RCDecay:    rcDecay,
		ColdStart:  coldStart,
		RefToutC:   roundFloat(refTout, 1),
		RefToutSrc: refToutSrc,
	}

	activity := computeActivityProfile(ctx, readDB, rows, nowLocal)
	weatherDiag := computeWeatherDiagnostics(ctx, readDB, cfg, cutoffTS)
	internalHeat := computeInternalHeatStats(ctx, readDB, rows, cutoffTS)
	defrostStats := detectDefrostEvents(rows)
	feedbackStats := computeThermalFeedbackStats(ctx, readDB, cutoffTS, nowTS)

	live := computeLiveDebugState(ctx, readDB, rows, thermalModel, policy, nowLocal)
	if feedbackStats != nil {
		live.ActiveVentilation = feedbackStats.ActiveVentilation
		for _, fb := range feedbackStats.Recent {
			if fb.Kind != "vent" {
				live.LatestComfortKind = fb.Kind
				break
			}
		}
	}
	decision := evaluateAutoDecision(live, thermalModel, activity, policy, nowLocal)

	optHours := policy.MaxContinuousHeatHours
	fullWorkHours := math.Max(optHours+policy.CoastBeforeEndHours, activity.MedianDailyWorkHours)
	if fullWorkHours <= 0 {
		fullWorkHours = 9.0
	}
	setpointMatrix := buildSetpointMatrix(thermalModel, policy, unitPrice, optHours, fullWorkHours)
	runtimeScenarios := buildRuntimeScenarios(thermalModel, policy, unitPrice, fullWorkHours)
	latestRaw := GetLatestAcRawAttributes(ctx, readDB)
	diagnostics := buildModelDiagnostics(heatingOLS, rcDecay, coldStart, targetCov, coolCnt, latestRaw, weatherDiag, internalHeat, defrostStats)
	plan := buildDataCollectionPlan(diagnostics, heatingOLS, rcDecay, coolCnt, weatherDiag, internalHeat, defrostStats, feedbackStats)

	return &AcModelReport{
		Meta: AcModelMeta{
			ModelVersion:       thermostatModelVersion,
			ComputedAt:         nowLocal.Format("2006-01-02T15:04:05-07:00"),
			ComputedTS:         nowTS,
			LookbackDays:       policy.LookbackDays,
			AcSamplesTotal:     len(rows),
			HeatingSamples:     heatCnt,
			CoolingSamples:     coolCnt,
			SteadySamples:      heatingOLS.SampleCount,
			DataSpanDays:       spanDays,
			UnitPriceRmbPerKwh: roundFloat(unitPrice, 3),
			IsFlatTariff:       isFlat,
			HourlyPriceMin:     roundFloat(pMin, 3),
			HourlyPriceMax:     roundFloat(pMax, 3),
		},
		Policy:             policy,
		LiveState:          live,
		Decision:           decision,
		ThermalModel:       thermalModel,
		ActivityProfile:    activity,
		SetpointMatrix:     setpointMatrix,
		RuntimeScenarios:   runtimeScenarios,
		Diagnostics:        diagnostics,
		DataCollectionPlan: plan,
		Weather:            weatherDiag,
		InternalHeat:       internalHeat,
		Defrost:            defrostStats,
		Feedback:           feedbackStats,
	}, nil
}


func computeActivityProfile(ctx context.Context, readDB *sql.DB, acRows []acRowLite, nowLocal time.Time) AcActivityProfile {
	out := AcActivityProfile{
		PeakWindowLabel: "19:00–04:00",
		Hourly:          make([]HourlyActivityPoint, 24),
	}
	for h := 0; h < 24; h++ {
		out.Hourly[h] = HourlyActivityPoint{Hour: h}
	}

	// Query desktop window_events over last 14 days
	lookbackStartMs := nowLocal.AddDate(0, 0, -14).UnixMilli()
	winRows, err := readDB.QueryContext(ctx, `
		SELECT we.start_at, we.end_at
		FROM window_events we
		LEFT JOIN devices d ON d.id = we.device_id
		WHERE we.is_idle = 0
		  AND we.start_at >= ?1
		  AND COALESCE(d.os, 'windows') != 'android'
		ORDER BY we.start_at ASC
	`, lookbackStartMs)

	slotSet := map[int64]struct{}{}
	switchesByHr := [24]int{}
	if err == nil {
		defer winRows.Close()
		for winRows.Next() {
			var sMs, eMs int64
			if winRows.Scan(&sMs, &eMs) != nil {
				continue
			}
			s := sMs / 1000
			e := eMs / 1000
			if e < s {
				e = s
			}
			if e > s+1800 {
				e = s + 1800
			}
			h := time.Unix(s, 0).In(nowLocal.Location()).Hour()
			switchesByHr[h]++
			for sl := (s / 300) * 300; sl <= e; sl += 300 {
				slotSet[sl] = struct{}{}
			}
		}
	}

	hrSlots := [24]int{}
	daySlots := map[string]int{}
	for sl := range slotSet {
		t := time.Unix(sl, 0).In(nowLocal.Location())
		hrSlots[t.Hour()]++
		wday := t.Add(-9 * time.Hour).Format("2006-01-02")
		daySlots[wday]++
	}

	dayHours := make([]float64, 0, len(daySlots))
	for _, cnt := range daySlots {
		h := float64(cnt) * 5.0 / 60.0
		if h >= 1.0 {
			dayHours = append(dayHours, h)
		}
	}
	daysDiv := float64(len(dayHours))
	if daysDiv < 1 {
		daysDiv = 1
	}
	if len(dayHours) > 0 {
		out.WakingDaysAnalyzed = len(dayHours)
		out.MedianDailyWorkHours = roundFloat(medianFloat(dayHours), 1)
		out.MeanDailyWorkHours = roundFloat(meanFloat(dayHours), 1)
	}

	// AC hourly ON % and avg outdoor_temp over recent 10 days (or all acRows)
	recentCutoff := nowLocal.AddDate(0, 0, -10).Unix()
	var acOnSec, acTotSec [24]float64
	var toutSum [24]float64
	var toutCnt [24]int
	for i, r := range acRows {
		h := time.Unix(r.TS, 0).In(nowLocal.Location()).Hour()
		dt := 39.0
		if i > 0 {
			d := float64(r.TS - acRows[i-1].TS)
			if d > 0 && d <= 300 {
				dt = d
			}
		}
		acTotSec[h] += dt
		if r.PowerOn == 1 && r.Mode == 4 {
			acOnSec[h] += dt
		}
		if r.TS >= recentCutoff && r.TOut != nil {
			toutSum[h] += *r.TOut
			toutCnt[h]++
		}
	}

	for h := 0; h < 24; h++ {
		pt := HourlyActivityPoint{
			Hour:            h,
			PcActiveMinDay:  roundFloat(float64(hrSlots[h])*5.0/daysDiv, 1),
			PcSwitchesTotal: switchesByHr[h],
		}
		if acTotSec[h] > 0 {
			pt.AcOnPct = roundFloat(acOnSec[h]/acTotSec[h]*100.0, 1)
		}
		if toutCnt[h] > 0 {
			v := roundFloat(toutSum[h]/float64(toutCnt[h]), 1)
			pt.AvgOutdoorTempC = &v
		}
		out.Hourly[h] = pt
	}

	// Detect peak contiguous 9-hour window dynamically
	bestStart := 19
	bestSum := -1.0
	for st := 0; st < 24; st++ {
		s := 0.0
		for k := 0; k < 9; k++ {
			s += out.Hourly[(st+k)%24].PcActiveMinDay
		}
		if s > bestSum {
			bestSum = s
			bestStart = st
		}
	}
	if bestSum > 0 {
		out.PeakWindowLabel = fmt.Sprintf("%02d:00–%02d:00", bestStart, (bestStart+9)%24)
	}

	return out
}

func computeLiveDebugState(ctx context.Context, readDB *sql.DB, rows []acRowLite, tm AcThermalModel, policy ThermostatPolicy, nowLocal time.Time) AcLiveDebugState {
	nowTS := nowLocal.Unix()
	st := AcLiveDebugState{
		ModeName:             "未知",
		OutdoorSource:        "ac_sensor",
		OperatingRegime:      "unknown",
		OperatingRegimeLabel: "暂无数据",
	}

	if len(rows) > 0 {
		last := rows[len(rows)-1]
		st.SampledAt = FormatLocalTS(last.TS)
		st.SampleAgeSec = max(int64(0), nowTS-last.TS)
		st.PowerOn = last.PowerOn == 1
		st.Mode = last.Mode
		st.ModeName = last.ModeName
		if st.ModeName == "" {
			if !st.PowerOn {
				st.ModeName = "关闭"
			} else {
				st.ModeName = fmt.Sprintf("模式%d", last.Mode)
			}
		}
		st.TargetTemp = last.TSet
		st.IndoorTemp = last.TIn
		st.OutdoorTemp = last.TOut
		st.ActualPowerW = last.PowerW
		st.FanSpeed = last.Fan
		st.AuxHeating = last.Aux != 0
		st.EcoMode = last.Eco != 0

		if last.TIn != nil && last.TOut != nil {
			d := roundFloat(*last.TIn-*last.TOut, 1)
			st.DeltaT = &d
		}

		// Compute current continuous run duration & kWh (if ON) or minutes since last heating OFF
		if st.PowerOn && last.Mode == 4 {
			idx := len(rows) - 1
			var runKwh float64
			for idx > 0 && rows[idx-1].PowerOn == 1 && rows[idx-1].Mode == 4 && rows[idx].TS-rows[idx-1].TS <= 600 {
				dt := float64(rows[idx].TS - rows[idx-1].TS)
				if rows[idx].PowerW != nil {
					runKwh += (*rows[idx].PowerW) * dt / 3600000.0
				}
				idx--
			}
			runH := float64(last.TS-rows[idx].TS) / 3600.0
			st.CurrentRunHours = roundFloat(runH, 2)
			st.CurrentRunStartAt = FormatLocalTS(rows[idx].TS)
			st.CurrentRunKwh = roundFloat(runKwh, 2)
			st.ThermalChargePct = roundFloat(math.Min(100, runH/math.Max(1.0, policy.MaxContinuousHeatHours)*100.0), 1)
		} else {
			// Find last heating sample
			lastHeatIdx := -1
			for i := len(rows) - 1; i >= 0; i-- {
				if rows[i].PowerOn == 1 && rows[i].Mode == 4 {
					lastHeatIdx = i
					break
				}
			}
			if lastHeatIdx >= 0 {
				offMin := float64(last.TS-rows[lastHeatIdx].TS) / 60.0
				vMin := roundFloat(offMin, 1)
				st.MinutesSinceLastOff = &vMin

				// Length of that last heating run
				sIdx := lastHeatIdx
				for sIdx > 0 && rows[sIdx-1].PowerOn == 1 && rows[sIdx-1].Mode == 4 && rows[sIdx].TS-rows[sIdx-1].TS <= 600 {
					sIdx--
				}
				lh := roundFloat(float64(rows[lastHeatIdx].TS-rows[sIdx].TS)/3600.0, 2)
				st.LastHeatRunHours = &lh

				// Detect post-off coil residual heat spike on AC internal sensor
				if offMin <= 65 && last.TIn != nil && rows[lastHeatIdx].TIn != nil {
					jump := *last.TIn - *rows[lastHeatIdx].TIn
					if jump >= 1.5 {
						st.SensorPostOffSpike = true
						st.SensorSpikeNote = fmt.Sprintf("关机后 %.0f 分钟内机身传感器跳升 +%.1f°C（余热聚集效应，真实室温接近 %.1f°C）", offMin, jump, *rows[lastHeatIdx].TIn)
					}
				}
			}
		}

		// Model prediction & residual
		if st.PowerOn && last.Mode == 4 && last.TIn != nil && last.TOut != nil {
			dt := *last.TIn - *last.TOut
			pred := roundFloat(predictSteadyPowerW(tm.HeatingOLS, dt), 1)
			st.PredictedSteadyW = &pred
			if last.PowerW != nil {
				res := roundFloat(*last.PowerW-pred, 1)
				st.PowerResidualW = &res
			}
		}

		// Operating regime classification
		if !st.PowerOn {
			st.OperatingRegime = "off"
			st.OperatingRegimeLabel = "关机待机"
		} else if last.Mode == 4 {
			pw := 0.0
			if last.PowerW != nil {
				pw = *last.PowerW
			}
			if pw < 50 {
				st.OperatingRegime = "standby_cycling"
				st.OperatingRegimeLabel = "达到设定/间歇停机"
			} else if st.CurrentRunHours < 0.6 && pw > 1000 {
				st.OperatingRegime = "cold_start_ramp"
				st.OperatingRegimeLabel = "冷启动高功率升温"
			} else if last.Aux != 0 || pw >= 1350 {
				st.OperatingRegime = "high_load_or_defrost"
				st.OperatingRegimeLabel = "高负载/辅热或化霜后回升"
			} else {
				st.OperatingRegime = "steady_heating"
				st.OperatingRegimeLabel = "变频稳态制热"
			}
		} else if last.Mode == 2 {
			st.OperatingRegime = "cooling"
			st.OperatingRegimeLabel = "制冷运行"
		} else {
			st.OperatingRegime = "other"
			st.OperatingRegimeLabel = st.ModeName
		}
	}

	// Query live PC desktop activity (today's waking day since 09:00 + current continuous burst)
	wakingStart := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 9, 0, 0, 0, nowLocal.Location())
	if nowLocal.Hour() < 9 {
		wakingStart = wakingStart.AddDate(0, 0, -1)
	}
	pcRows, err := readDB.QueryContext(ctx, `
		SELECT we.start_at, we.end_at, COALESCE(we.process_name, '')
		FROM window_events we
		LEFT JOIN devices d ON d.id = we.device_id
		WHERE we.is_idle = 0
		  AND we.end_at >= ?1
		  AND COALESCE(d.os, 'windows') != 'android'
		ORDER BY we.start_at ASC
	`, wakingStart.UnixMilli())
	if err == nil {
		defer pcRows.Close()
		type ev struct {
			s, e int64
			proc string
		}
		evs := make([]ev, 0, 512)
		slots := map[int64]struct{}{}
		for pcRows.Next() {
			var sMs, eMs int64
			var proc string
			if pcRows.Scan(&sMs, &eMs, &proc) != nil {
				continue
			}
			s := sMs / 1000
			e := eMs / 1000
			if e < s {
				e = s
			}
			if e > s+1800 {
				e = s + 1800
			}
			evs = append(evs, ev{s: s, e: e, proc: proc})
			for sl := (s / 300) * 300; sl <= e; sl += 300 {
				slots[sl] = struct{}{}
			}
		}
		st.PcTodayActiveHours = roundFloat(float64(len(slots))*5.0/60.0, 2)
		if len(evs) > 0 {
			lastEv := evs[len(evs)-1]
			st.PcLastActiveAt = FormatLocalTS(lastEv.e)
			st.PcLastProcess = lastEv.proc
			if nowTS-lastEv.e <= 300 {
				st.PcActiveNow = true
				// Walk backward merging gaps <= 15 min
				burstStart := lastEv.s
				curStart := lastEv.s
				for i := len(evs) - 2; i >= 0; i-- {
					if curStart-evs[i].e <= 900 {
						if evs[i].s < burstStart {
							burstStart = evs[i].s
						}
						curStart = evs[i].s
					} else {
						break
					}
				}
				st.PcContinuousMin = roundFloat(float64(lastEv.e-burstStart)/60.0, 1)
			}
		}
	}

	return st
}

func formatHourFloat(h float64) string {
	totalMin := int(math.Round(h * 60))
	totalMin = ((totalMin % 1440) + 1440) % 1440
	return fmt.Sprintf("%02d:%02d", totalMin/60, totalMin%60)
}

func isInWorkWindow(nowHour, startH, endH float64) bool {
	if startH <= endH {
		return nowHour >= startH && nowHour < endH
	}
	// Overnight wrap (e.g. 18.5 -> 4.5)
	return nowHour >= startH || nowHour < endH
}

func hoursUntilWorkEnd(nowHour, endH float64) float64 {
	diff := endH - nowHour
	if diff < 0 {
		diff += 24.0
	}
	return diff
}

func evaluateAutoDecision(live AcLiveDebugState, tm AcThermalModel, activity AcActivityProfile, policy ThermostatPolicy, nowLocal time.Time) AcAutoDecision {
	nowHour := float64(nowLocal.Hour()) + float64(nowLocal.Minute())/60.0
	inWindow := isInWorkWindow(nowHour, policy.WorkWindowStartHour, policy.PlannedWorkEndHour)
	hrsToEnd := hoursUntilWorkEnd(nowHour, policy.PlannedWorkEndHour)
	inCoastZone := inWindow && hrsToEnd <= policy.CoastBeforeEndHours

	coastCutoff := policy.PlannedWorkEndHour - policy.CoastBeforeEndHours
	if coastCutoff < 0 {
		coastCutoff += 24.0
	}

	targetRec := policy.TargetTempComfortC
	extremeCold := live.OutdoorTemp != nil && *live.OutdoorTemp <= policy.ExtremeColdOutdoorTempC
	if extremeCold {
		targetRec = policy.TargetTempEcoC
	}

	// Rule Trace
	rules := make([]RuleTraceItem, 0, 7)

	// R1: Work time window
	rules = append(rules, RuleTraceItem{
		ID:        "R1",
		Name:      "夜间主力工作窗口",
		Status:    boolStatus(inWindow, "pass", "info"),
		Passed:    inWindow,
		Actual:    formatHourFloat(nowHour),
		Threshold: fmt.Sprintf("%s – %s", formatHourFloat(policy.WorkWindowStartHour), formatHourFloat(policy.PlannedWorkEndHour)),
		Detail:    ternaryStr(inWindow, "处于主力夜间工作时段，允许自动制热调度", "处于白天非主力时段，默认不因短时电脑操作冷启动空调"),
	})

	// R2: Desktop active presence
	pcEnough := live.PcActiveNow && live.PcContinuousMin >= float64(policy.TriggerPcActiveMinutes)
	rules = append(rules, RuleTraceItem{
		ID:        "R2",
		Name:      "桌面持续活跃判定",
		Status:    boolStatus(pcEnough, "pass", "info"),
		Passed:    pcEnough,
		Actual:    ternaryStr(live.PcActiveNow, fmt.Sprintf("活跃中 %.0f 分钟（今日累计 %.1fh）", live.PcContinuousMin, live.PcTodayActiveHours), fmt.Sprintf("当前非活跃（今日累计 %.1fh）", live.PcTodayActiveHours)),
		Threshold: fmt.Sprintf("连续活跃 ≥ %d 分钟", policy.TriggerPcActiveMinutes),
		Detail:    ternaryStr(pcEnough, "确认人在室内连续工作，避免离开/短暂看屏误开机", "尚未满足连续工作门槛，抑制冷启动"),
	})

	// R3: Indoor temp trigger
	lowTemp := live.IndoorTemp != nil && *live.IndoorTemp < policy.TriggerIndoorTempC && !live.SensorPostOffSpike
	tinStr := "--"
	if live.IndoorTemp != nil {
		tinStr = fmt.Sprintf("%.1f°C", *live.IndoorTemp)
	}
	rules = append(rules, RuleTraceItem{
		ID:        "R3",
		Name:      "室内低温开机阈值",
		Status:    boolStatus(lowTemp, "pass", "info"),
		Passed:    lowTemp,
		Actual:    tinStr,
		Threshold: fmt.Sprintf("< %.1f°C", policy.TriggerIndoorTempC),
		Detail:    ternaryStr(live.SensorPostOffSpike, "检测到关机后机身余热跳升，已屏蔽传感器虚高读数", ternaryStr(lowTemp, "室温低于舒适下限，触发制热需求", "当前室温尚可或高于触发线")),
	})

	// R4: Thermal charge & coasting cutoff
	runBudgetExceeded := live.PowerOn && live.Mode == 4 && live.CurrentRunHours >= policy.MaxContinuousHeatHours
	shouldCoast := live.PowerOn && live.Mode == 4 && (runBudgetExceeded || inCoastZone)
	rules = append(rules, RuleTraceItem{
		ID:        "R4",
		Name:      "蓄热满额 / 余温滑行关机",
		Status:    ternaryStr(shouldCoast, "warn", "pass"),
		Passed:    !shouldCoast,
		Actual:    fmt.Sprintf("已连开 %.2fh · 距收工 %.1fh", live.CurrentRunHours, hrsToEnd),
		Threshold: fmt.Sprintf("连开上限 %.1fh 或 收工前 %.1fh (%s)", policy.MaxContinuousHeatHours, policy.CoastBeforeEndHours, formatHourFloat(coastCutoff)),
		Detail:    ternaryStr(shouldCoast, fmt.Sprintf("房间已蓄热或进入收工前 %.1fh 滑行带（τ≈%.1fh），建议关机靠余温覆盖剩余工时", policy.CoastBeforeEndHours, tm.RCDecay.TauMedianHours), "仍在正常蓄热区间内"),
	})

	// R5: Extreme cold COP protection
	toutStr := "--"
	if live.OutdoorTemp != nil {
		toutStr = fmt.Sprintf("%.1f°C", *live.OutdoorTemp)
	}
	rules = append(rules, RuleTraceItem{
		ID:        "R5",
		Name:      "低温低 COP 经济降档",
		Status:    ternaryStr(extremeCold, "warn", "pass"),
		Passed:    !extremeCold,
		Actual:    fmt.Sprintf("室外 %s", toutStr),
		Threshold: fmt.Sprintf("≤ %.1f°C 启用经济档 %.1f°C", policy.ExtremeColdOutdoorTempC, policy.TargetTempEcoC),
		Detail:    ternaryStr(extremeCold, fmt.Sprintf("室外严寒导致 COP 衰减，目标温度自动从 %.1f°C 压低至 %.1f°C，预计每小时省 ~60–100W", policy.TargetTempComfortC, policy.TargetTempEcoC), fmt.Sprintf("室外工况良好，可采用常规舒适档 %.1f°C", policy.TargetTempComfortC)),
	})

	// R6: Anti-short-cycling cooldown
	inCooldown := !live.PowerOn && live.MinutesSinceLastOff != nil && *live.MinutesSinceLastOff < float64(policy.MinOffCooldownMinutes)
	offStr := "无近期关机"
	if live.MinutesSinceLastOff != nil {
		offStr = fmt.Sprintf("关机后 %.0f 分钟", *live.MinutesSinceLastOff)
	}
	rules = append(rules, RuleTraceItem{
		ID:        "R6",
		Name:      "防碎片化启停冷却保护",
		Status:    ternaryStr(inCooldown, "block", "pass"),
		Passed:    !inCooldown,
		Actual:    offStr,
		Threshold: fmt.Sprintf("停机间隔 ≥ %d 分钟", policy.MinOffCooldownMinutes),
		Detail:    ternaryStr(inCooldown, fmt.Sprintf("刚关机不久且存在余温，拒绝短时重启以避开 %.2f 度冷启动溢价", tm.ColdStart.AvgOverheadKwh), "冷却间隔满足要求，无冷启动浪费风险"),
	})

	// R7: Sensor post-off residual heat spike filter
	rules = append(rules, RuleTraceItem{
		ID:        "R7",
		Name:      "内机传感器余热漂移滤波",
		Status:    ternaryStr(live.SensorPostOffSpike, "warn", "pass"),
		Passed:    !live.SensorPostOffSpike,
		Actual:    ternaryStr(live.SensorPostOffSpike, "检测到余热跳升", "读数正常"),
		Threshold: "停机 65 分钟内温升 < +1.5°C",
		Detail:    ternaryStr(live.SensorPostOffSpike, live.SensorSpikeNote, "未观察到停机余热失真，室温读数可用于决策"),
	})

	// Final state-machine verdict
	dec := AcAutoDecision{
		Mode:                   ternaryStr(policy.DryRun, "shadow_dry_run", "active_control"),
		RecommendedTargetTemp:  &targetRec,
		RecommendedDailyHours:  policy.MaxContinuousHeatHours,
		RecommendedWindowLabel: fmt.Sprintf("%s – %s", formatHourFloat(policy.WorkWindowStartHour), formatHourFloat(coastCutoff)),
		CoastCutoffLabel:       formatHourFloat(coastCutoff),
		RuleTrace:              rules,
	}

	switch {
	case !policy.Enabled:
		dec.Action = "HOLD_MANUAL"
		dec.ActionLabel = "策略已暂停（手动模式）"
		dec.Severity = "info"
		dec.ReasonSummary = "自动化策略开关处于关闭状态，仅采集遥测与在线拟合模型。"
	case live.PowerOn && live.Mode == 4 && shouldCoast:
		dec.Action = "COAST_TURN_OFF"
		dec.ActionLabel = "建议提前关机 · 进入余温滑行"
		dec.Severity = "warn"
		dec.ReasonSummary = fmt.Sprintf("本次已连续制热 %.2f 小时（距收工 %.1f 小时），墙体蓄热已基本到位；结合 τ≈%.1fh 保温特性，现在关机可靠余温覆盖剩余 2 小时工作并节省约 %.2f 度电。", live.CurrentRunHours, hrsToEnd, tm.RCDecay.TauMedianHours, predictSteadyPowerW(tm.HeatingOLS, maxFloat(12, targetRec-tm.RefToutC))*2.0/1000.0)
	case live.PowerOn && live.Mode == 4 && live.TargetTemp != nil && *live.TargetTemp > targetRec+0.6:
		dec.Action = "LOWER_SETPOINT"
		dec.ActionLabel = fmt.Sprintf("建议下调设定至 %.1f°C", targetRec)
		dec.Severity = "warn"
		diffC := *live.TargetTemp - targetRec
		saveW := diffC * tm.HeatingOLS.SlopeWPerC
		dec.ReasonSummary = fmt.Sprintf("当前设定 %.1f°C 高于当前室外工况推荐档 %.1f°C（高出 %.1f°C），下调后预计稳态功耗下降约 %.0f W。", *live.TargetTemp, targetRec, diffC, saveW)
	case live.PowerOn && live.Mode == 4:
		dec.Action = "KEEP_HEATING"
		dec.ActionLabel = fmt.Sprintf("保持制热 · 目标 %.1f°C", targetRec)
		dec.Severity = "ok"
		dec.ReasonSummary = fmt.Sprintf("当前处于主力工作蓄热期（已开 %.2f / %.1f 小时），维持 %.1f°C 稳态运行；预计至 %s 切入余温滑行。", live.CurrentRunHours, policy.MaxContinuousHeatHours, targetRec, formatHourFloat(coastCutoff))
	case !live.PowerOn && inWindow && !inCoastZone && pcEnough && lowTemp && !inCooldown && !live.ActiveVentilation:
		dec.Action = "TURN_ON_HEAT"
		dec.ActionLabel = fmt.Sprintf("建议开启制热 · %.1f°C", targetRec)
		dec.Severity = "action"
		dec.ReasonSummary = fmt.Sprintf("夜间主力工作时段内桌面已持续活跃 %.0f 分钟，且室内降至 %.1f°C（< %.1f°C），建议单次连续开启制热至 %s。", live.PcContinuousMin, *live.IndoorTemp, policy.TriggerIndoorTempC, formatHourFloat(coastCutoff))
	default:
		dec.Action = "STAY_OFF"
		dec.ActionLabel = "维持关机（最经济）"
		dec.Severity = "ok"
		if live.ActiveVentilation {
			dec.ReasonSummary = "近 20 分钟内人工标注了「开窗通风」，暂停触发升温/冷启动建议，避免热量直接散失。"
		} else if !inWindow {
			dec.ReasonSummary = fmt.Sprintf("当前 %s 处于白天非主力工时（主力窗口 %s–%s），保持关机可避免低效碎片化冷启动。", formatHourFloat(nowHour), formatHourFloat(policy.WorkWindowStartHour), formatHourFloat(policy.PlannedWorkEndHour))
		} else if inCoastZone {
			dec.ReasonSummary = fmt.Sprintf("已进入收工前 %.1f 小时滑行窗口，不再重新冷启动空调，依靠余温收尾。", policy.CoastBeforeEndHours)
		} else if inCooldown {
			dec.ReasonSummary = fmt.Sprintf("距离上次关机仅 %.0f 分钟（< %d 分钟冷却保护），保持关机以利用墙体余温。", *live.MinutesSinceLastOff, policy.MinOffCooldownMinutes)
		} else if !pcEnough {
			dec.ReasonSummary = "夜间窗口已开启，但桌面尚未达到连续活跃门槛，等待确认在岗后再启动制热。"
		} else {
			dec.ReasonSummary = fmt.Sprintf("当前室温 %s 高于触发阈值 %.1f°C，暂无需开启空调。", tinStr, policy.TriggerIndoorTempC)
		}
	}

	return dec
}

func buildSetpointMatrix(tm AcThermalModel, policy ThermostatPolicy, unitPrice, optHours, fullHours float64) []SetpointOption {
	candidates := []float64{18.5, 19.0, 19.5, 20.0, 20.5, 21.0, 21.5, 22.0, 22.5, 23.0}
	out := make([]SetpointOption, 0, len(candidates))
	overhead := tm.ColdStart.AvgOverheadKwh
	if overhead <= 0 {
		overhead = 0.40
	}

	recTarget := policy.TargetTempComfortC
	if tm.RefToutC <= policy.ExtremeColdOutdoorTempC {
		recTarget = policy.TargetTempEcoC
	}

	var baseMonthRmb float64
	for idx, tset := range candidates {
		dt := tset - tm.RefToutC
		predW := predictSteadyPowerW(tm.HeatingOLS, dt)
		rmbHr := predW / 1000.0 * unitPrice
		dailyKwh := predW/1000.0*optHours + overhead
		dailyRmb := dailyKwh * unitPrice
		monthRmb := dailyRmb * 30.0
		fullRmb := (predW/1000.0*fullHours + overhead) * unitPrice
		if idx == 0 {
			baseMonthRmb = monthRmb
		}
		regime := "高效变频区"
		if dt < 10 {
			regime = "低载间歇区"
		} else if dt >= 24 {
			regime = "低COP高载区"
		} else if dt >= 21 {
			regime = "中高负荷区"
		}
		out = append(out, SetpointOption{
			TargetTempC:        tset,
			DeltaT:             roundFloat(dt, 1),
			PredictedSteadyW:   roundFloat(predW, 0),
			RmbPerHour:         roundFloat(rmbHr, 3),
			DailyKwhOptimal:    roundFloat(dailyKwh, 2),
			DailyRmbOptimal:    roundFloat(dailyRmb, 2),
			MonthlyRmbOptimal:  roundFloat(monthRmb, 1),
			DailyRmbFullWork:   roundFloat(fullRmb, 2),
			DeltaVsEcoMonthRmb: roundFloat(monthRmb-baseMonthRmb, 1),
			CopRegime:          regime,
			Recommended:        math.Abs(tset-recTarget) < 0.01,
		})
	}
	return out
}

func buildRuntimeScenarios(tm AcThermalModel, policy ThermostatPolicy, unitPrice, fullWorkHours float64) []RuntimeScenario {
	recTarget := policy.TargetTempComfortC
	if tm.RefToutC <= policy.ExtremeColdOutdoorTempC {
		recTarget = policy.TargetTempEcoC
	}
	dt := recTarget - tm.RefToutC
	predW := predictSteadyPowerW(tm.HeatingOLS, dt)
	overhead := tm.ColdStart.AvgOverheadKwh
	if overhead <= 0 {
		overhead = 0.40
	}

	type spec struct {
		label string
		hrs   float64
		rec   bool
		note  string
	}
	specs := []spec{
		{"极限省电", 5.5, false, "最后 3h+ 靠余温，后半程略偏凉"},
		{"推荐经济档", policy.MaxContinuousHeatHours, true, "蓄热充分，提前 2h 关机滑行仍维持 ~18.5–20°C"},
		{"偏暖舒适档", policy.MaxContinuousHeatHours + 1.0, false, "收工前 1–1.5h 关机，温度余量更宽"},
		{"全程恒温", roundFloat(fullWorkHours, 1), false, "覆盖全部工时，未利用余温滑行"},
		{"半日维持", 12.0, false, "覆盖工作+部分白天，性价比下降"},
		{"24h 不断电", 24.0, false, "固定电价下无峰谷套利，耗电为推荐档 3 倍+"},
	}

	out := make([]RuntimeScenario, 0, len(specs))
	for _, s := range specs {
		ov := overhead
		if s.hrs >= 24.0 {
			ov = 0
		}
		kwh := predW/1000.0*s.hrs + ov
		rmb := kwh * unitPrice
		coast := math.Max(0, fullWorkHours-s.hrs)
		out = append(out, RuntimeScenario{
			Label:       s.label,
			Hours:       s.hrs,
			CoastHours:  roundFloat(coast, 1),
			DailyKwh:    roundFloat(kwh, 2),
			DailyRmb:    roundFloat(rmb, 2),
			MonthlyRmb:  roundFloat(rmb*30.0, 1),
			Recommended: s.rec,
			Note:        s.note,
		})
	}
	return out
}


func boolStatus(ok bool, t, f string) string {
	if ok {
		return t
	}
	return f
}

func ternaryStr(cond bool, a, b string) string {
	if cond {
		return a
	}
	return b
}
