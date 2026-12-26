package energy

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"sort"
)

func detectUnitPrice(ctx context.Context, readDB *sql.DB) (price float64, isFlat bool, minP float64, maxP float64) {
	price = 0.80
	isFlat = true
	minP, maxP = 0.80, 0.80

	var balSum, pwrSum sql.NullFloat64
	if err := readDB.QueryRowContext(ctx, `
		SELECT SUM(balance_consumed), SUM(power_consumed)
		FROM energy_meter_samples
		WHERE ok = 1 AND is_recharge = 0 AND balance_consumed > 0 AND power_consumed > 0
	`).Scan(&balSum, &pwrSum); err == nil && balSum.Valid && pwrSum.Valid && pwrSum.Float64 > 0.01 {
		price = balSum.Float64 / pwrSum.Float64
		minP, maxP = price, price
	}

	rows, err := readDB.QueryContext(ctx, `
		SELECT CAST(substr(sampled_at, 12, 2) AS INT) AS hr,
		       SUM(balance_consumed) / SUM(power_consumed) AS p
		FROM energy_meter_samples
		WHERE ok = 1 AND is_recharge = 0 AND balance_consumed > 0 AND power_consumed > 0
		GROUP BY hr
	`)
	if err == nil {
		defer rows.Close()
		first := true
		for rows.Next() {
			var hr int
			var p float64
			if rows.Scan(&hr, &p) == nil && p > 0 {
				if first {
					minP, maxP = p, p
					first = false
				} else {
					if p < minP {
						minP = p
					}
					if p > maxP {
						maxP = p
					}
				}
			}
		}
		if !first {
			isFlat = (maxP - minP) < 0.03
		}
	}
	return price, isFlat, minP, maxP
}

func loadAcRowsLite(ctx context.Context, readDB *sql.DB, cutoffTS int64) ([]acRowLite, error) {
	rows, err := readDB.QueryContext(ctx, `
		SELECT ts, COALESCE(power_on, 0), COALESCE(mode, 0), COALESCE(mode_name, ''),
		       target_temp, indoor_temp, outdoor_temp, fan_speed,
		       COALESCE(eco_mode, 0), COALESCE(aux_heating, 0),
		       realtime_power_w, total_energy_kwh
		FROM energy_ac_samples
		WHERE ok = 1 AND ts >= ?1
		ORDER BY ts ASC, id ASC
	`, cutoffTS)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]acRowLite, 0, 4096)
	for rows.Next() {
		var r acRowLite
		if err := rows.Scan(&r.TS, &r.PowerOn, &r.Mode, &r.ModeName, &r.TSet, &r.TIn, &r.TOut, &r.Fan, &r.Eco, &r.Aux, &r.PowerW, &r.TotalKwh); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func fitHeatingOLS(rows []acRowLite, unitPrice float64) (HeatingOLSModel, []TargetCoverage) {
	model := HeatingOLSModel{
		LowLoadThresholdDt: 10.0,
		MinInverterFloorW:  280.0,
		DtBuckets:          make([]DtBucketStat, 0),
	}

	type pt struct {
		dt   float64
		tout float64
		pw   float64
	}
	steadyAll := make([]pt, 0, 2048)
	steadyOLS := make([]pt, 0, 2048)
	cleanOLS := make([]pt, 0, 2048)
	activePowers := make([]float64, 0, 2048)

	// Pre-compute run start timestamp & run duration for each heating sample so long runs exclude initial 30m warm-up.
	runElapsed := make([]int64, len(rows))
	runTotalDur := make([]int64, len(rows))
	for i := 0; i < len(rows); {
		if rows[i].PowerOn == 1 && rows[i].Mode == 4 {
			j := i + 1
			for j < len(rows) && rows[j].PowerOn == 1 && rows[j].Mode == 4 && rows[j].TS-rows[j-1].TS <= 300 {
				j++
			}
			tot := rows[j-1].TS - rows[i].TS
			for k := i; k < j; k++ {
				runElapsed[k] = rows[k].TS - rows[i].TS
				runTotalDur[k] = tot
			}
			i = j
		} else {
			i++
		}
	}

	type tAgg struct {
		n       int
		toutSum float64
		pwSum   float64
	}
	byTarget := map[float64]*tAgg{}

	var excludedWarmup, excludedDefrost int
	for idx, r := range rows {
		if r.PowerOn != 1 || r.Mode != 4 || r.Aux != 0 {
			continue
		}
		if r.PowerW != nil && *r.PowerW >= 50 {
			activePowers = append(activePowers, *r.PowerW)
		}
		if r.TSet == nil || r.TIn == nil || r.TOut == nil || r.PowerW == nil {
			continue
		}
		if math.Abs(*r.TIn-*r.TSet) > 0.5 {
			continue
		}
		dt := *r.TIn - *r.TOut
		p := pt{dt: dt, tout: *r.TOut, pw: *r.PowerW}
		steadyAll = append(steadyAll, p)
		if dt >= 10.0 {
			steadyOLS = append(steadyOLS, p)
			isWarmup := runTotalDur[idx] >= 2700 && runElapsed[idx] < 1800
			isDefrost := *r.PowerW < 100 || *r.PowerW > 1400
			if isWarmup {
				excludedWarmup++
			} else if isDefrost {
				excludedDefrost++
			} else {
				cleanOLS = append(cleanOLS, p)
			}
		}
		tk := roundFloat(*r.TSet, 1)
		ag := byTarget[tk]
		if ag == nil {
			ag = &tAgg{}
			byTarget[tk] = ag
		}
		ag.n++
		ag.toutSum += *r.TOut
		ag.pwSum += *r.PowerW
	}

	// Prefer cleaned steady points (without cold-start ramp & defrost cycles) once sufficient samples exist.
	if len(cleanOLS) >= 30 {
		steadyOLS = cleanOLS
		model.ExcludedWarmupSamples = excludedWarmup
		model.ExcludedDefrostSamples = excludedDefrost
	}

	if len(activePowers) >= 10 {
		sort.Float64s(activePowers)
		idx := int(float64(len(activePowers)) * 0.10)
		if idx < 0 {
			idx = 0
		}
		model.MinInverterFloorW = roundFloat(activePowers[idx], 0)
	}

	cov := make([]TargetCoverage, 0, len(byTarget))
	for tk, ag := range byTarget {
		cov = append(cov, TargetCoverage{
			TargetTempC: tk,
			Samples:     ag.n,
			AvgTout:     roundFloat(ag.toutSum/float64(ag.n), 1),
			AvgPowerW:   roundFloat(ag.pwSum/float64(ag.n), 1),
		})
	}
	sort.Slice(cov, func(i, j int) bool { return cov[i].TargetTempC < cov[j].TargetTempC })

	if len(steadyOLS) >= 10 {
		var sumX, sumY float64
		for _, p := range steadyOLS {
			sumX += p.dt
			sumY += p.pw
		}
		n := float64(len(steadyOLS))
		mx := sumX / n
		my := sumY / n
		var num, den float64
		for _, p := range steadyOLS {
			dx := p.dt - mx
			dy := p.pw - my
			num += dx * dy
			den += dx * dx
		}
		if den > 1e-6 {
			slope := num / den
			intercept := my - slope*mx
			var ssRes, ssTot, absErr float64
			for _, p := range steadyOLS {
				pred := intercept + slope*p.dt
				err := p.pw - pred
				ssRes += err * err
				absErr += math.Abs(err)
				dy := p.pw - my
				ssTot += dy * dy
			}
			r2 := 0.0
			if ssTot > 1e-6 {
				r2 = 1.0 - ssRes/ssTot
			}
			model.Ready = true
			model.InterceptW = roundFloat(intercept, 1)
			model.SlopeWPerC = roundFloat(slope, 2)
			model.RSquared = roundFloat(r2, 3)
			model.RMSEW = roundFloat(math.Sqrt(ssRes/n), 1)
			model.MAEW = roundFloat(absErr/n, 1)
			model.SampleCount = len(steadyOLS)
			model.MarginalRmbPerCHr = roundFloat(slope*unitPrice/1000.0, 4)
			model.Equation = fmt.Sprintf("P_steady(W) = %.1f + %.1f × (T_in - T_out)", model.InterceptW, model.SlopeWPerC)

			// Fit 3-parameter quadratic COP curve P = a + b*dT + c*dT^2 on cleaned points.
			dts := make([]float64, len(steadyOLS))
			pws := make([]float64, len(steadyOLS))
			for i, p := range steadyOLS {
				dts[i] = p.dt
				pws[i] = p.pw
			}
			if qa, qb, qc, qr2, qrmse, ok := fitQuadraticOLS(dts, pws); ok {
				model.QuadInterceptW = roundFloat(qa, 1)
				model.QuadSlopeWPerC = roundFloat(qb, 2)
				model.QuadCurveWPerC2 = roundFloat(qc, 3)
				model.QuadRSquared = roundFloat(qr2, 3)
				model.QuadRMSEW = roundFloat(qrmse, 1)
				model.QuadEquation = fmt.Sprintf("P_quad(W) = %.1f + %.2f·ΔT + %.3f·ΔT²", model.QuadInterceptW, model.QuadSlopeWPerC, model.QuadCurveWPerC2)
			}
		}
	} else {
		// Fallback prior when DB is fresh
		model.InterceptW = -473.0
		model.SlopeWPerC = 59.1
		model.MarginalRmbPerCHr = roundFloat(59.1*unitPrice/1000.0, 4)
		model.Equation = "P_steady(W) = -473.0 + 59.1 × (T_in - T_out) (先验初值)"
	}

	// Build 2°C dT buckets for chart & residual inspection using cleaned points when available
	bucketSrc := steadyOLS
	if len(bucketSrc) < 20 {
		bucketSrc = steadyAll
	}
	bucketMap := map[int][]pt{}
	for _, p := range bucketSrc {
		b := int(math.Round(p.dt/2.0)) * 2
		bucketMap[b] = append(bucketMap[b], p)
	}
	keys := make([]int, 0, len(bucketMap))
	for k := range bucketMap {
		keys = append(keys, k)
	}
	sort.Ints(keys)
	for _, b := range keys {
		pts := bucketMap[b]
		if len(pts) < 10 {
			continue
		}
		var sumDt, sumOut, sumP float64
		pws := make([]float64, len(pts))
		for i, p := range pts {
			sumDt += p.dt
			sumOut += p.tout
			sumP += p.pw
			pws[i] = p.pw
		}
		avgDt := sumDt / float64(len(pts))
		avgOut := sumOut / float64(len(pts))
		meanP := sumP / float64(len(pts))
		medP := medianFloat(pws)
		predP := predictSteadyPowerW(model, avgDt)
		model.DtBuckets = append(model.DtBuckets, DtBucketStat{
			DtCenter:     float64(b),
			AvgDt:        roundFloat(avgDt, 2),
			AvgTout:      roundFloat(avgOut, 1),
			Count:        len(pts),
			MeanPowerW:   roundFloat(meanP, 1),
			MedianPowerW: roundFloat(medP, 1),
			PredictedW:   roundFloat(predP, 1),
			ResidualW:    roundFloat(meanP-predP, 1),
			RmbPerHour:   roundFloat(meanP/1000.0*unitPrice, 3),
		})
	}

	return model, cov
}

func predictSteadyPowerW(m HeatingOLSModel, dt float64) float64 {
	if dt < m.LowLoadThresholdDt {
		// Low-load standby cycling regime (~45-55W average observed when dT < 10C)
		if dt <= 0 {
			return 5.0
		}
		return math.Max(10.0, 5.0+dt*6.0)
	}
	p := m.InterceptW + m.SlopeWPerC*dt
	if p < 50.0 {
		p = 50.0
	}
	return p
}

func fitRCDecayAndCoasting(rows []acRowLite) RCDecayModel {
	out := RCDecayModel{
		TauMedianHours: 23.3,
		TauMeanHours:   23.3,
		Segments:       make([]DecaySegment, 0),
		CoastEpisodes:  make([]CoastEpisode, 0),
	}

	// 1. General OFF cooling-down segments (skip first 60 min after heating to avoid coil heat spike)
	var curSeg []acRowLite
	flushSeg := func() {
		if len(curSeg) < 40 {
			curSeg = nil
			return
		}
		// Skip initial 60 min post-off residual coil spike if indoor_temp peaks inside first 45 min
		startIdx := 0
		if curSeg[len(curSeg)-1].TS-curSeg[0].TS > 3*3600 {
			peakIdx := 0
			for i := 1; i < len(curSeg) && curSeg[i].TS-curSeg[0].TS <= 3600; i++ {
				if *curSeg[i].TIn > *curSeg[peakIdx].TIn {
					peakIdx = i
				}
			}
			if peakIdx > 0 && *curSeg[peakIdx].TIn-*curSeg[0].TIn >= 1.5 {
				startIdx = peakIdx
			}
		}
		seg := curSeg[startIdx:]
		if len(seg) < 20 {
			curSeg = nil
			return
		}
		t0, t1 := seg[0].TS, seg[len(seg)-1].TS
		durH := float64(t1-t0) / 3600.0
		var sumOut float64
		for _, r := range seg {
			sumOut += *r.TOut
		}
		avgOut := sumOut / float64(len(seg))
		dt0 := *seg[0].TIn - avgOut
		dt1 := *seg[len(seg)-1].TIn - avgOut
		if durH >= 1.5 && dt0 > 4.0 && dt1 > 2.0 && dt0 > dt1+0.5 {
			tau := durH / math.Log(dt0/dt1)
			if tau > 1.0 && tau < 100.0 {
				out.Segments = append(out.Segments, DecaySegment{
					StartAt:   FormatLocalTS(t0),
					DurationH: roundFloat(durH, 1),
					TinStart:  roundFloat(*seg[0].TIn, 1),
					TinEnd:    roundFloat(*seg[len(seg)-1].TIn, 1),
					AvgTout:   roundFloat(avgOut, 1),
					TauH:      roundFloat(tau, 2),
				})
			}
		}
		curSeg = nil
	}

	for _, r := range rows {
		isOff := r.PowerOn == 0 && r.PowerW != nil && *r.PowerW < 15 && r.TIn != nil && r.TOut != nil
		if isOff {
			if len(curSeg) > 0 && r.TS-curSeg[len(curSeg)-1].TS > 300 {
				flushSeg()
			}
			curSeg = append(curSeg, r)
		} else {
			flushSeg()
		}
	}
	flushSeg()

	if len(out.Segments) > 0 {
		taus := make([]float64, len(out.Segments))
		var sum float64
		for i, s := range out.Segments {
			taus[i] = s.TauH
			sum += s.TauH
		}
		out.Ready = true
		out.SegmentCount = len(out.Segments)
		out.TauMedianHours = roundFloat(medianFloat(taus), 2)
		out.TauMeanHours = roundFloat(sum/float64(len(taus)), 2)
		if len(out.Segments) > 8 {
			out.Segments = out.Segments[len(out.Segments)-8:]
		}
	}

	// 2. Post-heating coast episodes (transition heating >= 1h -> OFF >= 2h)
	var short2h, long2h, long3h, spikes15 []float64
	for i := 0; i < len(rows); {
		if rows[i].PowerOn == 1 && rows[i].Mode == 4 {
			j := i
			for j < len(rows) && rows[j].PowerOn == 1 && rows[j].Mode == 4 {
				j++
			}
			heatDurH := float64(rows[j-1].TS-rows[i].TS) / 3600.0
			if heatDurH >= 1.0 && j < len(rows) && rows[j].PowerOn == 0 {
				offSeg := make([]acRowLite, 0, 256)
				for k := j; k < len(rows) && rows[k].PowerOn == 0; k++ {
					if len(offSeg) > 0 && rows[k].TS-offSeg[len(offSeg)-1].TS > 300 {
						break
					}
					if rows[k].TIn != nil && rows[k].TOut != nil {
						offSeg = append(offSeg, rows[k])
					}
				}
				if len(offSeg) >= 20 && offSeg[len(offSeg)-1].TS-offSeg[0].TS >= 7200 {
					t0 := offSeg[0].TS
					tin0 := *offSeg[0].TIn
					tout0 := *offSeg[0].TOut
					findAt := func(mins int64) *float64 {
						target := t0 + mins*60
						if offSeg[len(offSeg)-1].TS < target-180 {
							return nil
						}
						bestIdx := 0
						bestDiff := int64(math.MaxInt64)
						for idx, x := range offSeg {
							d := x.TS - target
							if d < 0 {
								d = -d
							}
							if d < bestDiff {
								bestDiff = d
								bestIdx = idx
							}
						}
						if bestDiff <= 240 {
							v := *offSeg[bestIdx].TIn
							return &v
						}
						return nil
					}
					ep := CoastEpisode{
						OffAt:    FormatLocalTS(t0),
						HeatRunH: roundFloat(heatDurH, 1),
						TinOff:   roundFloat(tin0, 1),
						ToutOff:  roundFloat(tout0, 1),
					}
					if v15 := findAt(15); v15 != nil {
						d := roundFloat(*v15-tin0, 1)
						ep.Spike15mC = &d
						spikes15 = append(spikes15, d)
					}
					if v120 := findAt(120); v120 != nil {
						d := roundFloat(*v120-tin0, 1)
						ep.Drop120mC = &d
						if heatDurH < 4.5 {
							short2h = append(short2h, d)
						} else {
							long2h = append(long2h, d)
						}
					}
					if v180 := findAt(180); v180 != nil {
						d := roundFloat(*v180-tin0, 1)
						t180 := roundFloat(*v180, 1)
						ep.Drop180mC = &d
						ep.Tin180mC = &t180
						if heatDurH >= 4.5 {
							long3h = append(long3h, d)
						}
					}
					out.CoastEpisodes = append(out.CoastEpisodes, ep)
				}
			}
			i = j
		} else {
			i++
		}
	}
	if len(short2h) > 0 {
		v := roundFloat(meanFloat(short2h), 2)
		out.ShortHeatDrop2hC = &v
	}
	if len(long2h) > 0 {
		v := roundFloat(meanFloat(long2h), 2)
		out.LongHeatDrop2hC = &v
	}
	if len(long3h) > 0 {
		v := roundFloat(meanFloat(long3h), 2)
		out.LongHeatDrop3hC = &v
	}
	if len(spikes15) > 0 {
		v := roundFloat(meanFloat(spikes15), 2)
		out.AvgPostOffSpike15mC = &v
	}
	if len(out.CoastEpisodes) > 8 {
		out.CoastEpisodes = out.CoastEpisodes[len(out.CoastEpisodes)-8:]
	}

	return out
}

func fitColdStartOverhead(rows []acRowLite, unitPrice float64) ColdStartModel {
	out := ColdStartModel{
		AvgOverheadKwh:  0.40,
		AvgOverheadRmb:  roundFloat(0.40*unitPrice, 2),
		Avg15mTempRiseC: 5.5,
		Episodes:        make([]ColdStartEpisode, 0),
	}

	var p30s, pStds, ovs, r15s []float64
	for i := 0; i < len(rows); {
		if rows[i].PowerOn == 1 && rows[i].Mode == 4 && (i == 0 || rows[i-1].PowerOn == 0) {
			seg := make([]acRowLite, 0, 256)
			j := i
			for j < len(rows) && rows[j].PowerOn == 1 && rows[j].Mode == 4 {
				if len(seg) > 0 && rows[j].TS-seg[len(seg)-1].TS > 300 {
					break
				}
				seg = append(seg, rows[j])
				j++
			}
			durH := 0.0
			if len(seg) >= 2 {
				durH = float64(seg[len(seg)-1].TS-seg[0].TS) / 3600.0
			}
			if durH >= 1.5 && seg[0].TIn != nil && seg[0].TOut != nil && seg[len(seg)-1].TSet != nil && *seg[0].TIn < 17.5 {
				var e30, t30, eRest, tRest float64
				var rise15 float64
				best15Diff := int64(math.MaxInt64)
				for k := 1; k < len(seg); k++ {
					dt := seg[k].TS - seg[k-1].TS
					if dt > 300 {
						dt = 300
					}
					if dt <= 0 {
						continue
					}
					pw := 0.0
					if seg[k].PowerW != nil {
						pw = *seg[k].PowerW
					}
					el := seg[k].TS - seg[0].TS
					if el <= 1800 {
						e30 += pw * float64(dt) / 3600000.0
						t30 += float64(dt) / 3600.0
					} else if el > 3600 {
						eRest += pw * float64(dt) / 3600000.0
						tRest += float64(dt) / 3600.0
					}
					if seg[k].TIn != nil {
						d15 := el - 900
						if d15 < 0 {
							d15 = -d15
						}
						if d15 < best15Diff {
							best15Diff = d15
							rise15 = *seg[k].TIn - *seg[0].TIn
						}
					}
				}
				if t30 > 0.25 && tRest > 0.3 {
					avg30 := e30 / t30 * 1000.0
					avgStd := eRest / tRest * 1000.0
					overhead := math.Max(0, (avg30-avgStd)*0.5/1000.0)
					p30s = append(p30s, avg30)
					pStds = append(pStds, avgStd)
					ovs = append(ovs, overhead)
					r15s = append(r15s, rise15)
					out.Episodes = append(out.Episodes, ColdStartEpisode{
						StartAt:     FormatLocalTS(seg[0].TS),
						DurationH:   roundFloat(durH, 1),
						TinStart:    roundFloat(*seg[0].TIn, 1),
						TargetTemp:  roundFloat(*seg[len(seg)-1].TSet, 1),
						Tout:        roundFloat(*seg[0].TOut, 1),
						AvgPower30m: roundFloat(avg30, 0),
						AvgSteadyW:  roundFloat(avgStd, 0),
						OverheadKwh: roundFloat(overhead, 2),
						Rise15mC:    roundFloat(rise15, 1),
					})
				}
			}
			i = j
		} else {
			i++
		}
	}

	if len(ovs) > 0 {
		out.EpisodeCount = len(ovs)
		out.AvgPower30mW = roundFloat(meanFloat(p30s), 0)
		out.AvgSteadyW = roundFloat(meanFloat(pStds), 0)
		out.AvgOverheadKwh = roundFloat(meanFloat(ovs), 2)
		out.AvgOverheadRmb = roundFloat(out.AvgOverheadKwh*unitPrice, 2)
		out.Avg15mTempRiseC = roundFloat(meanFloat(r15s), 1)
		if len(out.Episodes) > 8 {
			out.Episodes = out.Episodes[len(out.Episodes)-8:]
		}
	}
	return out
}

func pickReferenceOutdoorTemp(rows []acRowLite, nowTS int64) (float64, string) {
	// Prefer latest valid outdoor_temp within 2h; fallback to 24h avg, then 1.0C
	for i := len(rows) - 1; i >= 0; i-- {
		if rows[i].TOut != nil && nowTS-rows[i].TS <= 7200 {
			return *rows[i].TOut, "最新实测室外温"
		}
	}
	var sum float64
	var cnt int
	for i := len(rows) - 1; i >= 0 && nowTS-rows[i].TS <= 86400; i-- {
		if rows[i].TOut != nil {
			sum += *rows[i].TOut
			cnt++
		}
	}
	if cnt > 0 {
		return sum / float64(cnt), "近24h平均室外温"
	}
	return 1.0, "冬季默认参考室外温"
}


func fitQuadraticOLS(xs, ys []float64) (a, b, c, r2, rmse float64, ok bool) {
	if len(xs) < 25 || len(xs) != len(ys) {
		return 0, 0, 0, 0, 0, false
	}
	var m [3][4]float64
	var sumY float64
	for i, x := range xs {
		y := ys[i]
		sumY += y
		x2 := x * x
		x3 := x2 * x
		x4 := x2 * x2
		m[0][0] += 1
		m[0][1] += x
		m[0][2] += x2
		m[1][1] += x2
		m[1][2] += x3
		m[2][2] += x4
		m[0][3] += y
		m[1][3] += x * y
		m[2][3] += x2 * y
	}
	m[1][0], m[2][0], m[2][1] = m[0][1], m[0][2], m[1][2]
	for k := 0; k < 3; k++ {
		m[k][k] += 1e-6
	}
	for col := 0; col < 3; col++ {
		piv := col
		for r := col + 1; r < 3; r++ {
			if math.Abs(m[r][col]) > math.Abs(m[piv][col]) {
				piv = r
			}
		}
		if math.Abs(m[piv][col]) < 1e-9 {
			return 0, 0, 0, 0, 0, false
		}
		m[col], m[piv] = m[piv], m[col]
		div := m[col][col]
		for j := col; j < 4; j++ {
			m[col][j] /= div
		}
		for r := 0; r < 3; r++ {
			if r == col {
				continue
			}
			f := m[r][col]
			for j := col; j < 4; j++ {
				m[r][j] -= f * m[col][j]
			}
		}
	}
	a, b, c = m[0][3], m[1][3], m[2][3]
	n := float64(len(xs))
	my := sumY / n
	var ssRes, ssTot float64
	for i, x := range xs {
		pred := a + b*x + c*x*x
		err := ys[i] - pred
		ssRes += err * err
		dy := ys[i] - my
		ssTot += dy * dy
	}
	if ssTot > 1e-6 {
		r2 = 1.0 - ssRes/ssTot
	}
	rmse = math.Sqrt(ssRes / n)
	return a, b, c, r2, rmse, true
}


func medianFloat(vals []float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	cp := append([]float64(nil), vals...)
	sort.Float64s(cp)
	mid := len(cp) / 2
	if len(cp)%2 == 0 {
		return (cp[mid-1] + cp[mid]) / 2.0
	}
	return cp[mid]
}

func meanFloat(vals []float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	var s float64
	for _, v := range vals {
		s += v
	}
	return s / float64(len(vals))
}

func maxFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

