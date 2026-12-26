package energy

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
)

func buildModelDiagnostics(
	ols HeatingOLSModel,
	rc RCDecayModel,
	cs ColdStartModel,
	cov []TargetCoverage,
	coolSamples int,
	latestRaw map[string]any,
	weather *WeatherDiagnostics,
	internalHeat *InternalHeatStats,
	defrost *DefrostStats,
) AcModelDiagnostics {
	score := 30
	if ols.Ready && ols.SampleCount >= 500 {
		score += 25
	} else if ols.Ready {
		score += 12
	}
	if ols.RSquared >= 0.45 {
		score += 15
	} else if ols.RSquared >= 0.25 {
		score += 8
	}
	if rc.Ready && rc.SegmentCount >= 5 {
		score += 15
	} else if rc.Ready {
		score += 8
	}
	if cs.EpisodeCount >= 3 {
		score += 10
	}
	if coolSamples >= 200 {
		score += 5
	}
	if score > 100 {
		score = 100
	}

	lvl := "初步可用"
	if score >= 80 {
		lvl = "高置信度（冬季制热）"
	} else if score >= 60 {
		lvl = "中置信度（持续校准中）"
	}

	// Check which useful physical sensors are null/missing in latestRaw
	wantSensors := []string{
		"compressor_frequency",
		"compressor_current",
		"indoor_coil_temperature",
		"outdoor_coil_temperature",
		"discharge_pipe_temperature",
		"pmv",
	}
	missing := make([]string, 0)
	for _, k := range wantSensors {
		if latestRaw == nil || latestRaw[k] == nil {
			missing = append(missing, k)
		}
	}

	biases := []string{
		"美的内机温度传感器位于吊顶回风口，停机后 15–60 分钟会出现 +5~+7°C 余热虚高，导致即时温差与真实人体高度室温存在偏差。",
		"已过滤前 30 分钟冷启冲峰与疑似化霜周期并附加二次曲线对照，但在极寒低 COP 区仍需叠加室外湿度/化霜与风速参数进一步拟合。",
	}
	if internalHeat != nil && internalHeat.PairedIntervals > 0 {
		biases = append(biases, fmt.Sprintf("全屋电表减去空调的隐性内热源 Q_internal 中位数约 %.0fW（均值 %.0fW，%d 个配对区间），将在 2R2C 升级时正式纳入能量平衡方程。", internalHeat.MedianInternalW, internalHeat.MeanInternalW, internalHeat.PairedIntervals))
	} else {
		biases = append(biases, "尚未扣除室内 PC 主机/家电散热量 Q_internal（主机高负载可贡献 150–350W 隐性制热）。")
	}
	if weather != nil && weather.AcSensorVsNmcBiasC != nil {
		biases = append(biases, fmt.Sprintf("空调外机直报温度与西安长安气象站同步均值偏差为 %+.1f°C（%d 次并存采样），开关机切换数据源时存在该系统偏置。", *weather.AcSensorVsNmcBiasC, weather.PairedOffsetSamples))
	}
	if defrost != nil && defrost.EventCount > 0 {
		biases = append(biases, fmt.Sprintf("近 %d 天自动识别 %d 次疑似化霜周期（平均 %.1f 分钟，回升峰值 %.0fW），已在稳态回归中自动剔除。", 30, defrost.EventCount, defrost.AvgDurationMin, defrost.AvgPeakReboundW))
	}
	if coolSamples == 0 {
		biases = append(biases, "数据库暂无夏季制冷样本，制冷工况模型需待夏季开启后自动拟合。")
	}

	return AcModelDiagnostics{
		ConfidenceScore:       score,
		ConfidenceLevel:       lvl,
		MissingRawSensors:     missing,
		TargetTempCoverage:    cov,
		KnownBiases:           biases,
		NextCalibrationTarget: "引入独立桌面/床头 BLE 温湿度计构建 2R2C 模型，并利用连续累积的气象站湿度/风速与体感反馈完善非线性 COP 与效用曲线。",
	}
}

func buildDataCollectionPlan(
	diag AcModelDiagnostics,
	ols HeatingOLSModel,
	rc RCDecayModel,
	coolSamples int,
	weather *WeatherDiagnostics,
	internalHeat *InternalHeatStats,
	defrost *DefrostStats,
	feedback *ThermalFeedbackStats,
) []DataCollectionItem {
	spikeTxt := "已观测到显著停机虚高"
	if rc.AvgPostOffSpike15mC != nil {
		spikeTxt = fmt.Sprintf("实测停机 15m 传感器平均虚高 +%.1f°C", *rc.AvgPostOffSpike15mC)
	}
	weatherStatus := "weather.go 已纠正为「西安长安 (NnPsM)」并开始每 10 分钟落库湿度/风速/气压/24h预报（当前暂积 0 条）"
	if weather != nil && weather.TotalWeatherSamples > 0 {
		weatherStatus = fmt.Sprintf("已落库 %d 条西安长安气象实况与预报（%d 条与外机并存校准）", weather.TotalWeatherSamples, weather.PairedOffsetSamples)
	}
	internalStatus := "正在等待电表区间样本与空调样本对齐以测算 P_meter - P_ac"
	if internalHeat != nil && internalHeat.PairedIntervals > 0 {
		internalStatus = fmt.Sprintf("已配对 %d 个区间：全屋均值 %.0fW - 空调均值 %.0fW → 非空调内热源中位数 %.0fW", internalHeat.PairedIntervals, internalHeat.AvgTotalMeterW, internalHeat.AvgAcPowerW, internalHeat.MedianInternalW)
	}
	fbStatus := "已在热力学页面开放一键体感/通风打点（目前累计 0 条）"
	if feedback != nil && feedback.TotalCount > 0 {
		fbStatus = fmt.Sprintf("已收集 %d 条反馈（偏冷 %d · 舒适 %d · 偏热 %d · 通风 %d）", feedback.TotalCount, feedback.ColdCount, feedback.ComfortCount, feedback.WarmCount, feedback.VentCount)
	}
	defrostStatus := fmt.Sprintf("制冷模式样本 %d 条；稳态过滤已剔除冷启 %d 条 + 异常波形 %d 条；识别化霜事件 %d 次", coolSamples, ols.ExcludedWarmupSamples, ols.ExcludedDefrostSamples, func() int {
		if defrost != nil {
			return defrost.EventCount
		}
		return 0
	}())

	return []DataCollectionItem{
		{
			Priority:      "P0",
			Title:         "独立桌面/人体高度温湿度传感器（BLE 温湿度计）",
			CurrentStatus: fmt.Sprintf("仅依赖空调机身传感器；%s；无室内湿度（待硬件接入）", spikeTxt),
			WhyNeeded:     "消除空调出风/停机余热引起的 +5~7°C 读数失真，获得真实桌面体感温度与室内相对湿度（计算真实 PMV 与结露/干燥风险）。",
			HowToCollect:  "放置 1 个米家/青萍 BLE 温湿度计在工位附近，通过本机蓝牙或 Android 端定期上报至 metric_samples（如 room.temp_c / room.humidity_pct）。",
			ModelUpgrade:  "构建 2R2C 双节点模型（空气节点 T_air + 墙体蓄热节点 T_wall），精确预测关机滑行期间的真实桌面温降曲线。",
		},
		{
			Priority:      "P0",
			Title:         "扩展室外气象要素与外机温差同步校准（已自动采集）",
			CurrentStatus: weatherStatus,
			WhyNeeded:     "室外高湿+零下会触发外机频繁化霜；大风增大冷风渗透；同时记录外机传感器与气象站的同步偏差。",
			HowToCollect:  "服务端已改为每 10 分钟持久落库西安长安站温湿度、风速、气压及次日预报至 energy_weather_samples。",
			ModelUpgrade:  "校准开关机切换温度源的跳变，并为非线性 COP(T_out, RH_out, Wind) 与寒潮前瞻预热提供输入。",
		},
		{
			Priority:      "P1",
			Title:         "室内内热源估算 Q_internal（已自动测算）",
			CurrentStatus: internalStatus,
			WhyNeeded:     "全屋电表功率减去空调实时功率基本全部转化为室内热量（主机+显示器常驻 150–350W），会直接改变室温平衡点与 τ 拟合值。",
			HowToCollect:  "服务端自动将 energy_meter_samples 区间功耗与 energy_ac_samples 功率对齐剥离计算。",
			ModelUpgrade:  "从热平衡方程中剥离 Q_internal 干扰，得到更纯净的建筑热阻 R 与热容 C。",
		},
		{
			Priority:      "P1",
			Title:         "多温度档位探索与二次/极寒非线性回归（持续校准中）",
			CurrentStatus: fmt.Sprintf("清洗后稳态样本 %d 条（OLS R²=%.3f, RMSE=%.0fW；二次拟合 RMSE=%.0fW）", ols.SampleCount, ols.RSquared, ols.RMSEW, ols.QuadRMSEW),
			WhyNeeded:     "增加 20.0–21.0°C 且室外 -3~2°C 区间样本能更精准刻画变频压缩机的非线性效率曲线。",
			HowToCollect:  "在 20.0°C、20.5°C、21.0°C 档位各连续稳态运行数晚，系统自动剔除冷启/化霜并滚动重算一次与二次回归。",
			ModelUpgrade:  "将线性模型平稳演进为二次非线性 P(ΔT) 曲线，精确捕捉极寒 COP 衰减拐点。",
		},
		{
			Priority:      "P1",
			Title:         "人工体感标注与开窗通风标记（已开放采集）",
			CurrentStatus: fbStatus,
			WhyNeeded:     "单靠固定温度无法定义个性化舒适度惩罚系数 λ；开窗通风会让模型误判保温变差。",
			HowToCollect:  "在「屋子 → 热力学」点击偏冷/刚好/偏热/开窗通风，即时写入 energy_thermal_feedback。",
			ModelUpgrade:  "标注通风窗口自动暂停调高建议，并积累个人效用函数 J = 电费 + λ·(T_in - T_ideal)² 的校准依据。",
		},
		{
			Priority:      "P2",
			Title:         "化霜事件自动识别与跨季节（制冷/除湿）模型扩展",
			CurrentStatus: defrostStatus,
			WhyNeeded:     "零下制热时压缩机周期性化霜会拉大功率残差；夏季制冷需引入潜热与高温散热模型。",
			HowToCollect:  "服务端已按 30s 功率波形（稳态 >350W 后骤降 <120W 持续 2–15 分钟再回升 >950W）自动识别化霜周期并隔离稳态拟合。",
			ModelUpgrade:  "分离稳态制热与化霜周期方程，夏季开启制冷后自动激活制冷模型拟合。",
		},
	}
}


func computeWeatherDiagnostics(ctx context.Context, readDB *sql.DB, cfg AppConfig, cutoffTS int64) *WeatherDiagnostics {
	out := &WeatherDiagnostics{
		StationName: cfg.Weather.StationName,
	}
	var total int
	if err := readDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM energy_weather_samples WHERE ts >= ?1`, cutoffTS).Scan(&total); err != nil {
		return out
	}
	out.TotalWeatherSamples = total

	var sa, src, stName, wd, wp, wInfo, sr, ss, fInfo sql.NullString
	var tc, feels, hum, ws, pres, fMin, fMax sql.NullFloat64
	err := readDB.QueryRowContext(ctx, `
		SELECT sampled_at, source, station_name, temp_c, feels_temp_c, humidity_pct,
		       wind_speed_ms, wind_dir, wind_power, pressure_hpa, weather_info,
		       sunrise, sunset, forecast_next_min_c, forecast_next_max_c, forecast_next_info
		FROM energy_weather_samples
		ORDER BY ts DESC, id DESC LIMIT 1
	`).Scan(&sa, &src, &stName, &tc, &feels, &hum, &ws, &wd, &wp, &pres, &wInfo, &sr, &ss, &fMin, &fMax, &fInfo)
	if err == nil {
		out.SampledAt = sa.String
		out.Source = src.String
		if stName.Valid && stName.String != "" {
			out.StationName = stName.String
		}
		if tc.Valid {
			v := roundFloat(tc.Float64, 1)
			out.OutdoorTempC = &v
		}
		if feels.Valid {
			v := roundFloat(feels.Float64, 1)
			out.FeelsTempC = &v
		}
		if hum.Valid {
			v := roundFloat(hum.Float64, 1)
			out.HumidityPct = &v
		}
		if ws.Valid {
			v := roundFloat(ws.Float64, 1)
			out.WindSpeedMs = &v
		}
		out.WindDir = wd.String
		out.WindPower = wp.String
		if pres.Valid {
			v := roundFloat(pres.Float64, 1)
			out.PressureHpa = &v
		}
		out.WeatherInfo = wInfo.String
		out.Sunrise = sr.String
		out.Sunset = ss.String
		if fMin.Valid {
			v := roundFloat(fMin.Float64, 1)
			out.ForecastNextMinC = &v
		}
		if fMax.Valid {
			v := roundFloat(fMax.Float64, 1)
			out.ForecastNextMaxC = &v
		}
		out.ForecastNextInfo = fInfo.String
	}

	rows, err := readDB.QueryContext(ctx, `
		SELECT ac_outdoor_temp_c - temp_c
		FROM energy_weather_samples
		WHERE ts >= ?1 AND ac_outdoor_temp_c IS NOT NULL AND temp_c IS NOT NULL
	`, cutoffTS)
	if err == nil {
		defer rows.Close()
		var diffs []float64
		for rows.Next() {
			var d float64
			if rows.Scan(&d) == nil {
				diffs = append(diffs, d)
			}
		}
		if len(diffs) > 0 {
			out.PairedOffsetSamples = len(diffs)
			b := roundFloat(medianFloat(diffs), 2)
			out.AcSensorVsNmcBiasC = &b
		}
	}
	return out
}

func computeInternalHeatStats(ctx context.Context, readDB *sql.DB, acRows []acRowLite, cutoffTS int64) *InternalHeatStats {
	rows, err := readDB.QueryContext(ctx, `
		SELECT ts, delta_seconds, power_rate_per_hour
		FROM energy_meter_samples
		WHERE ok = 1 AND is_recharge = 0 AND ts >= ?1
		  AND delta_seconds IS NOT NULL AND delta_seconds BETWEEN 300 AND 7200
		  AND power_rate_per_hour IS NOT NULL
		ORDER BY ts ASC
	`, cutoffTS)
	if err != nil || len(acRows) == 0 {
		return nil
	}
	defer rows.Close()

	var totals, acs, others []float64
	acIdx := 0
	for rows.Next() {
		var endTS, deltaSec int64
		var kw float64
		if rows.Scan(&endTS, &deltaSec, &kw) != nil {
			continue
		}
		startTS := endTS - deltaSec
		for acIdx < len(acRows) && acRows[acIdx].TS < startTS {
			acIdx++
		}
		var pSum float64
		var pCnt int
		j := acIdx
		for j < len(acRows) && acRows[j].TS <= endTS {
			if acRows[j].PowerW != nil {
				pSum += *acRows[j].PowerW
				pCnt++
			}
			j++
		}
		if pCnt < 2 {
			continue
		}
		meterW := kw * 1000.0
		acW := pSum / float64(pCnt)
		otherW := meterW - acW
		if otherW < -50 || meterW <= 0 || meterW > 8000 {
			continue
		}
		if otherW < 0 {
			otherW = 0
		}
		totals = append(totals, meterW)
		acs = append(acs, acW)
		others = append(others, otherW)
	}
	if len(others) == 0 {
		return nil
	}
	sorted := append([]float64(nil), others...)
	sort.Float64s(sorted)
	p90Idx := int(float64(len(sorted)) * 0.90)
	if p90Idx >= len(sorted) {
		p90Idx = len(sorted) - 1
	}
	return &InternalHeatStats{
		PairedIntervals: len(others),
		AvgTotalMeterW:  roundFloat(meanFloat(totals), 0),
		AvgAcPowerW:     roundFloat(meanFloat(acs), 0),
		MedianInternalW: roundFloat(medianFloat(others), 0),
		MeanInternalW:   roundFloat(meanFloat(others), 0),
		P90InternalW:    roundFloat(sorted[p90Idx], 0),
		Note:            "由全屋电表区间均值 P_meter 减去同期空调功率 P_ac 自动估算",
	}
}

func detectDefrostEvents(rows []acRowLite) *DefrostStats {
	out := &DefrostStats{RecentEvents: make([]DefrostEvent, 0)}
	var durs, peaks []float64
	for i := 1; i < len(rows); {
		if rows[i].PowerOn == 1 && rows[i].Mode == 4 && rows[i].PowerW != nil && *rows[i].PowerW < 120 {
			// Check pre-dip power (>350W within last 5m)
			preOK := false
			for k := i - 1; k >= 0 && rows[i].TS-rows[k].TS <= 300; k-- {
				if rows[k].PowerOn == 1 && rows[k].Mode == 4 && rows[k].PowerW != nil && *rows[k].PowerW > 350 {
					preOK = true
					break
				}
			}
			j := i + 1
			minW := *rows[i].PowerW
			for j < len(rows) && rows[j].PowerOn == 1 && rows[j].Mode == 4 && rows[j].PowerW != nil && *rows[j].PowerW < 120 && rows[j].TS-rows[j-1].TS <= 300 {
				if *rows[j].PowerW < minW {
					minW = *rows[j].PowerW
				}
				j++
			}
			durSec := rows[j-1].TS - rows[i].TS
			if preOK && durSec >= 120 && durSec <= 900 && j < len(rows) {
				peakW := 0.0
				for k := j; k < len(rows) && rows[k].TS-rows[j-1].TS <= 600; k++ {
					if rows[k].PowerOn == 1 && rows[k].PowerW != nil && *rows[k].PowerW > peakW {
						peakW = *rows[k].PowerW
					}
				}
				if peakW >= 950 {
					dm := roundFloat(float64(durSec)/60.0, 1)
					durs = append(durs, dm)
					peaks = append(peaks, peakW)
					out.RecentEvents = append(out.RecentEvents, DefrostEvent{
						StartAt:      FormatLocalTS(rows[i].TS),
						DurationMin:  dm,
						MinPowerW:    roundFloat(minW, 0),
						PeakReboundW: roundFloat(peakW, 0),
					})
				}
			}
			i = j
		} else {
			i++
		}
	}
	if len(durs) > 0 {
		out.EventCount = len(durs)
		out.AvgDurationMin = roundFloat(meanFloat(durs), 1)
		out.AvgPeakReboundW = roundFloat(meanFloat(peaks), 0)
		if len(out.RecentEvents) > 5 {
			out.RecentEvents = out.RecentEvents[len(out.RecentEvents)-5:]
		}
	}
	return out
}

func computeThermalFeedbackStats(ctx context.Context, readDB *sql.DB, cutoffTS, nowTS int64) *ThermalFeedbackStats {
	out := &ThermalFeedbackStats{Recent: make([]ThermalFeedbackRecord, 0)}
	rows, err := readDB.QueryContext(ctx, `
		SELECT id, created_at, ts, kind, indoor_temp, outdoor_temp, target_temp, note
		FROM energy_thermal_feedback
		WHERE ts >= ?1
		ORDER BY ts DESC, id DESC
		LIMIT 30
	`, cutoffTS)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var r ThermalFeedbackRecord
		if rows.Scan(&r.ID, &r.CreatedAt, &r.TS, &r.Kind, &r.IndoorTemp, &r.OutdoorTemp, &r.TargetTemp, &r.Note) != nil {
			continue
		}
		out.TotalCount++
		switch r.Kind {
		case "cold":
			out.ColdCount++
		case "comfort":
			out.ComfortCount++
		case "warm":
			out.WarmCount++
		case "vent":
			out.VentCount++
			if nowTS-r.TS <= 1200 {
				out.ActiveVentilation = true
			}
		}
		if len(out.Recent) < 8 {
			out.Recent = append(out.Recent, r)
		}
	}
	return out
}

