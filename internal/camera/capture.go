package camera

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image/jpeg"
	"math"
	"net"
	"strings"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/id"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/model"
)

func (s *Service) Probe(ctx context.Context) (LiveStatus, error) {
	if s.isStreamActive() {
		return s.snapshotStatus(), nil
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()

	cfg := s.Config()
	if !cfg.Enabled {
		return s.snapshotStatus(), fmt.Errorf("camera is disabled")
	}
	client, ip, via, err := s.connectRPC(ctx, cfg)
	nowMs := time.Now().UTC().UnixMilli()
	if err != nil {
		s.stateMu.Lock()
		s.status.Online = false
		s.status.LastProbeAt = nowMs
		s.status.LastError = err.Error()
		st := s.status
		s.stateMu.Unlock()
		s.ingestMetrics(ctx, cfg.DeviceID, nowMs, false, nil, nil, nil, nil, nil, nil, nil)
		return st, err
	}
	defer client.Close()

	tel, telErr := s.readTelemetry(ctx, client, cfg)
	if telErr != nil {
		if isTransportErr(telErr) {
			s.tunnel.Close()
		}
		s.stateMu.Lock()
		s.status.Online = false
		s.status.LastProbeAt = nowMs
		s.status.LastError = telErr.Error()
		st := s.status
		s.stateMu.Unlock()
		s.ingestMetrics(ctx, cfg.DeviceID, nowMs, false, nil, nil, nil, nil, nil, nil, nil)
		return st, telErr
	}
	s.applyTelemetry(cfg, nowMs, ip, via, tel)
	s.ingestMetrics(ctx, cfg.DeviceID, nowMs, true, tel.sysInfo, tel.charging, tel.batteryMV, tel.irOn, nil, nil, nil)
	return s.snapshotStatus(), nil
}


func (s *Service) CaptureNow(ctx context.Context) (AttemptRecord, error) {
	return s.captureInternal(ctx, "manual", 1)
}

func (s *Service) captureInternal(ctx context.Context, trigger string, attempt int) (AttemptRecord, error) {
	cfg := s.Config()
	now := time.Now()
	nowMs := now.UTC().UnixMilli()
	rec := AttemptRecord{
		TS:       nowMs,
		SlotHour: now.Format("2006-01-02 15"),
		Trigger:  trigger,
		Attempts: attempt,
	}

	if !cfg.Enabled {
		rec.Error = "camera is disabled"
		return rec, fmt.Errorf("%s", rec.Error)
	}

	// If a live stream is already running and produced a fresh frame (<10s),
	// reuse it for scheduled captures instead of killing the live stream.
	if trigger != "manual" && s.isStreamActive() {
		s.streamMu.Lock()
		cached := s.latestFrame
		s.streamMu.Unlock()
		if cached != nil && len(cached.frame.JPEG) > 0 && nowMs-cached.capturedAt < 10000 {
			st := s.snapshotStatus()
			rec.IP = cached.ip
			rec.ViaTarget = cached.via
			rec.FirmwareVer = cached.fwVer
			rec.RSSI = st.RSSI
			rec.BatteryMV = st.BatteryMV
			rec.Charging = st.Charging
			res := &CaptureResult{
				JPEG:     cached.frame.JPEG,
				Width:    cached.frame.Width,
				Height:   cached.frame.Height,
				CRCOK:    true,
				Duration: time.Duration(cached.frame.CaptureMs) * time.Millisecond,
			}
			tel := telemetrySnapshot{
				charging:  st.Charging,
				batteryMV: st.BatteryMV,
			}
			return s.storeCapturedFrame(ctx, cfg, rec, trigger, cached.ip, cached.via, tel, res, cached.frame.MeanLuma, cached.frame.IRUsed, "stream_reuse")
		}
	}

	s.preemptStream()
	s.opMu.Lock()
	s.stateMu.Lock()
	s.status.Busy = true
	s.stateMu.Unlock()
	defer func() {
		s.stateMu.Lock()
		s.status.Busy = false
		s.stateMu.Unlock()
		s.opMu.Unlock()
	}()

	client, ip, via, err := s.connectRPC(ctx, cfg)
	if err != nil {
		rec.Error = err.Error()
		s.stateMu.Lock()
		s.status.Online = false
		s.status.LastProbeAt = nowMs
		s.status.LastError = err.Error()
		s.stateMu.Unlock()
		s.ingestMetrics(ctx, cfg.DeviceID, nowMs, false, nil, nil, nil, nil, nil, nil, nil)
		if trigger == "manual" {
			s.appendHistory(rec)
		}
		return rec, err
	}
	defer client.Close()

	rec.IP = ip
	rec.ViaTarget = via
	tel, telErr := s.readTelemetry(ctx, client, cfg)
	if telErr != nil {
		if isTransportErr(telErr) {
			s.tunnel.Close()
		}
		rec.Error = telErr.Error()
		s.stateMu.Lock()
		s.status.Online = false
		s.status.LastError = telErr.Error()
		s.stateMu.Unlock()
		if trigger == "manual" {
			s.appendHistory(rec)
		}
		return rec, telErr
	}
	if tel.sysInfo != nil {
		rec.FirmwareVer = tel.sysInfo.FirmwareVer
		rssi := tel.sysInfo.RSSI
		rec.RSSI = &rssi
		heap := tel.sysInfo.FreeHeap
		rec.FreeHeap = &heap
	}
	rec.Charging = tel.charging
	rec.BatteryMV = tel.batteryMV

	// Determine automatic / configured IR control on GPIO7.
	irTurnedOnByUs := false
	irUsed := false
	irReason := "off"
	localHour := now.Hour()

	switch cfg.IR.Mode {
	case "always_on":
		if err := client.GpioSet(ctx, cfg.IR.Pin, 1, 3*time.Second); err == nil {
			irUsed = true
			irReason = "always_on"
			b := true
			tel.irOn = &b
			sleepWithContext(ctx, time.Duration(cfg.IR.WarmupMs)*time.Millisecond)
		}
	case "always_off":
		if tel.irOn == nil || *tel.irOn {
			_ = client.GpioSet(ctx, cfg.IR.Pin, 0, 3*time.Second)
		}
		irUsed = false
		irReason = "always_off"
		b := false
		tel.irOn = &b
	default: // "auto"
		if cfg.IR.AutoEnabled && isNightHour(localHour, cfg.IR.NightStartHour, cfg.IR.NightEndHour) {
			if err := client.GpioSet(ctx, cfg.IR.Pin, 1, 3*time.Second); err == nil {
				irTurnedOnByUs = true
				irUsed = true
				irReason = "night_schedule"
				b := true
				tel.irOn = &b
				sleepWithContext(ctx, time.Duration(cfg.IR.WarmupMs)*time.Millisecond)
			}
		} else {
			if tel.irOn != nil && *tel.irOn {
				_ = client.GpioSet(ctx, cfg.IR.Pin, 0, 3*time.Second)
			}
			b := false
			tel.irOn = &b
			irReason = "daylight"
		}
	}

	defer func() {
		if irTurnedOnByUs && cfg.IR.TurnOffAfterCapture && cfg.IR.Mode != "always_on" {
			_ = client.GpioSet(context.Background(), cfg.IR.Pin, 0, 3*time.Second)
			s.stateMu.Lock()
			b := false
			s.status.IROn = &b
			s.stateMu.Unlock()
		}
	}()

	capTimeout := time.Duration(cfg.Schedule.TimeoutSec) * time.Second
	if capTimeout <= 0 {
		capTimeout = 15 * time.Second
	}
	res, err := client.CamCapture(ctx, capTimeout)
	if err != nil {
		if isTransportErr(err) {
			s.tunnel.Close()
		}
		rec.Error = err.Error()
		s.applyTelemetry(cfg, nowMs, ip, via, tel)
		s.stateMu.Lock()
		s.status.LastError = err.Error()
		s.stateMu.Unlock()
		if trigger == "manual" {
			s.appendHistory(rec)
		}
		return rec, err
	}

	w, h, luma := analyzeJPEG(res.JPEG)
	if w > 0 && h > 0 {
		res.Width = w
		res.Height = h
	}

	// Smart auto-IR fallback: if daytime shot is too dark, enable IR and recapture once.
	if cfg.IR.Mode == "auto" && cfg.IR.AutoEnabled && !irUsed && luma != nil && *luma < cfg.IR.DarkLumaThreshold {
		if err := client.GpioSet(ctx, cfg.IR.Pin, 1, 3*time.Second); err == nil {
			irTurnedOnByUs = true
			sleepWithContext(ctx, time.Duration(cfg.IR.WarmupMs)*time.Millisecond)
			if res2, err2 := client.CamCapture(ctx, capTimeout); err2 == nil {
				res = res2
				w2, h2, luma2 := analyzeJPEG(res.JPEG)
				if w2 > 0 && h2 > 0 {
					res.Width = w2
					res.Height = h2
				}
				luma = luma2
				irUsed = true
				irReason = "dark_luma"
				b := true
				tel.irOn = &b
			}
		}
	}

	return s.storeCapturedFrame(ctx, cfg, rec, trigger, ip, via, tel, res, luma, irUsed, irReason)
}

func (s *Service) storeCapturedFrame(
	ctx context.Context,
	cfg AppConfig,
	rec AttemptRecord,
	trigger string,
	ip string,
	via string,
	tel telemetrySnapshot,
	res *CaptureResult,
	luma *float64,
	irUsed bool,
	irReason string,
) (AttemptRecord, error) {
	// Store JPEG in MEK asset store + SQLite assets table.
	capturedAtMs := time.Now().UTC().UnixMilli()
	assetID := id.NewULIDAt(capturedAtMs)
	metaMap := map[string]any{
		"trigger":      trigger,
		"slot_hour":    rec.SlotHour,
		"ir_used":      irUsed,
		"ir_reason":    irReason,
		"capture_ms":   res.Duration.Milliseconds(),
		"crc_ok":       res.CRCOK,
		"ip":           ip,
		"via_target":   via,
		"firmware_ver": rec.FirmwareVer,
	}
	if luma != nil {
		metaMap["mean_luma"] = math.Round(*luma*10) / 10
	}
	if rec.RSSI != nil {
		metaMap["rssi"] = *rec.RSSI
	}
	if rec.BatteryMV != nil {
		metaMap["battery_mv"] = *rec.BatteryMV
	}
	if rec.Charging != nil {
		metaMap["charging"] = *rec.Charging
	}
	metaJSON, _ := json.Marshal(metaMap)

	writeRes, err := s.assetStore.WriteStream(
		bytes.NewReader(res.JPEG),
		assetID,
		"image/jpeg",
		capturedAtMs,
		"",
		func(sha256Hex string) (string, error) {
			existing, findErr := s.db.FindAssetBySHA256(ctx, sha256Hex)
			if findErr != nil || existing == nil {
				return "", findErr
			}
			return existing.FilePath, nil
		},
	)
	if err != nil {
		rec.Error = fmt.Sprintf("store snapshot: %v", err)
		return rec, fmt.Errorf("%s", rec.Error)
	}

	wVal, hVal := res.Width, res.Height
	newAsset := model.Asset{
		ID:               assetID,
		Kind:             AssetKindCameraSnapshot,
		DeviceID:         cfg.DeviceID,
		SHA256:           writeRes.SHA256,
		MimeType:         "image/jpeg",
		SizeBytes:        writeRes.SizeBytes,
		Width:            &wVal,
		Height:           &hVal,
		FilePath:         writeRes.RelPath,
		StorageTier:      "hot",
		CompressionCodec: "none",
		CapturedAt:       capturedAtMs,
		Metadata:         json.RawMessage(metaJSON),
	}
	if _, err := s.db.InsertAsset(ctx, newAsset); err != nil {
		rec.Error = fmt.Sprintf("insert asset: %v", err)
		return rec, fmt.Errorf("%s", rec.Error)
	}

	rec.TS = capturedAtMs
	rec.Success = true
	rec.AssetID = assetID
	rec.SizeBytes = writeRes.SizeBytes
	rec.Width = res.Width
	rec.Height = res.Height
	rec.CaptureMs = res.Duration.Milliseconds()
	rec.MeanLuma = luma
	rec.IRUsed = irUsed
	rec.IRReason = irReason
	rec.CRCOK = res.CRCOK

	s.applyTelemetry(cfg, capturedAtMs, ip, via, tel)
	s.stateMu.Lock()
	s.status.LastCaptureAt = capturedAtMs
	s.status.LastAssetID = assetID
	s.status.LastError = ""
	s.stateMu.Unlock()

	capMsVal := float64(rec.CaptureMs)
	sizeVal := float64(rec.SizeBytes)
	irMetric := irUsed
	s.ingestMetrics(ctx, cfg.DeviceID, capturedAtMs, true, tel.sysInfo, tel.charging, tel.batteryMV, &irMetric, &capMsVal, &sizeVal, luma)
	s.appendHistory(rec)

	return rec, nil
}

func (s *Service) Control(ctx context.Context, req ControlRequest) (LiveStatus, PublicConfig, error) {
	// First apply config updates if any.
	cfgChanged := false
	s.stateMu.Lock()
	cfg := s.cfg
	if req.HourlyEnabled != nil {
		cfg.Schedule.HourlyEnabled = *req.HourlyEnabled
		cfgChanged = true
	}
	if req.IntervalMinutes != nil && *req.IntervalMinutes > 0 && *req.IntervalMinutes <= 1440 {
		cfg.Schedule.IntervalMinutes = *req.IntervalMinutes
		cfgChanged = true
	}
	if req.AutoArchiveH264 != nil {
		cfg.Schedule.AutoArchiveH264 = *req.AutoArchiveH264
		cfgChanged = true
	}
	if req.IRMode != nil {
		m := strings.ToLower(strings.TrimSpace(*req.IRMode))
		if m == "auto" || m == "always_on" || m == "always_off" {
			cfg.IR.Mode = m
			cfgChanged = true
		}
	}
	if req.IRAutoEnabled != nil {
		cfg.IR.AutoEnabled = *req.IRAutoEnabled
		cfgChanged = true
	}
	if req.TurnOffAfterCapture != nil {
		cfg.IR.TurnOffAfterCapture = *req.TurnOffAfterCapture
		cfgChanged = true
	}
	if req.NightStartHour != nil && *req.NightStartHour >= 0 && *req.NightStartHour <= 23 {
		cfg.IR.NightStartHour = *req.NightStartHour
		cfgChanged = true
	}
	if req.NightEndHour != nil && *req.NightEndHour >= 0 && *req.NightEndHour <= 23 {
		cfg.IR.NightEndHour = *req.NightEndHour
		cfgChanged = true
	}
	if req.DarkLumaThreshold != nil && *req.DarkLumaThreshold >= 0 && *req.DarkLumaThreshold <= 200 {
		cfg.IR.DarkLumaThreshold = *req.DarkLumaThreshold
		cfgChanged = true
	}
	if cfgChanged {
		cfg.Normalize()
		if err := SaveConfig(s.dir, cfg); err != nil {
			s.stateMu.Unlock()
			return s.snapshotStatus(), cfg.Public(), err
		}
		s.cfg = cfg
		if cfg.Enabled && cfg.Schedule.HourlyEnabled {
			s.status.NextHourlyAt = nextScheduledTime(time.Now(), cfg.Schedule.IntervalMinutes, cfg.Schedule.OffsetSeconds).UnixMilli()
		} else {
			s.status.NextHourlyAt = 0
		}
	}
	s.stateMu.Unlock()

	// Then apply immediate hardware GPIO commands if requested.
	if req.IRLevel != nil || req.LEDLevel != nil {
		s.preemptStream()
		s.opMu.Lock()
		defer s.opMu.Unlock()
		client, ip, via, err := s.connectRPC(ctx, cfg)
		if err != nil {
			return s.snapshotStatus(), cfg.Public(), err
		}
		defer client.Close()
		if req.IRLevel != nil {
			lvl := uint8(0)
			if *req.IRLevel {
				lvl = 1
			}
			if err := client.GpioSet(ctx, cfg.IR.Pin, lvl, 4*time.Second); err != nil {
				return s.snapshotStatus(), cfg.Public(), err
			}
			s.stateMu.Lock()
			b := *req.IRLevel
			s.status.IROn = &b
			s.stateMu.Unlock()
		}
		if req.LEDLevel != nil {
			lvl := uint8(0)
			if *req.LEDLevel {
				lvl = 1
			}
			if err := client.GpioSet(ctx, cfg.LED.Pin, lvl, 4*time.Second); err != nil {
				return s.snapshotStatus(), cfg.Public(), err
			}
			s.stateMu.Lock()
			b := *req.LEDLevel
			s.status.LEDOn = &b
			s.stateMu.Unlock()
		}
		if tel, telErr := s.readTelemetry(ctx, client, cfg); telErr == nil {
			s.applyTelemetry(cfg, time.Now().UTC().UnixMilli(), ip, via, tel)
		} else if isTransportErr(telErr) {
			s.tunnel.Close()
		}
	}

	return s.snapshotStatus(), cfg.Public(), nil
}

type PushInput struct {
	DeviceID    string
	FirmwareVer string
	RemoteIP    string
	JPEG        []byte
	BatteryMV   *int
	Charging    *bool
	IRUsed      bool
	SafeMode    *bool
	RSSI        *int
	FreeHeap    *uint32
	CaptureMs   int64
}

func (s *Service) HandlePush(ctx context.Context, in PushInput) (AttemptRecord, error) {
	if len(in.JPEG) < 64 {
		return AttemptRecord{}, fmt.Errorf("empty or invalid jpeg payload")
	}
	cfg := s.Config()
	now := time.Now()
	nowMs := now.UTC().UnixMilli()
	slotHour := now.Format("2006-01-02 15")

	w, h, luma := analyzeJPEG(in.JPEG)
	if w <= 0 {
		w = 640
	}
	if h <= 0 {
		h = 480
	}

	var si *SysInfo
	if in.FirmwareVer != "" || in.RSSI != nil || in.FreeHeap != nil {
		si = &SysInfo{
			FirmwareVer: in.FirmwareVer,
		}
		if in.RSSI != nil {
			si.RSSI = *in.RSSI
		}
		if in.FreeHeap != nil {
			si.FreeHeap = *in.FreeHeap
		}
	}
	tel := telemetrySnapshot{
		sysInfo:   si,
		charging:  in.Charging,
		batteryMV: in.BatteryMV,
	}
	rec := AttemptRecord{
		TS:          nowMs,
		SlotHour:    slotHour,
		Trigger:     "hourly",
		Attempts:    1,
		FirmwareVer: in.FirmwareVer,
		RSSI:        in.RSSI,
		FreeHeap:    in.FreeHeap,
		BatteryMV:   in.BatteryMV,
		Charging:    in.Charging,
	}
	if in.IRUsed {
		b := true
		tel.irOn = &b
	}
	res := &CaptureResult{
		JPEG:     in.JPEG,
		Width:    w,
		Height:   h,
		CRCOK:    true,
		Duration: time.Duration(in.CaptureMs) * time.Millisecond,
	}

	irReason := "daylight"
	if in.IRUsed {
		irReason = "auto_push"
	}

	remoteIP := strings.TrimSpace(in.RemoteIP)
	if host, _, splitErr := net.SplitHostPort(remoteIP); splitErr == nil {
		remoteIP = host
	}
	if parsed := net.ParseIP(remoteIP); parsed != nil {
		remoteIP = parsed.String()
	}

	outRec, err := s.storeCapturedFrame(ctx, cfg, rec, "hourly", remoteIP, "push", tel, res, luma, in.IRUsed, irReason)
	if err != nil {
		return outRec, err
	}

	if parsed := net.ParseIP(remoteIP); parsed != nil && !parsed.IsLoopback() && !parsed.IsUnspecified() {
		s.persistDiscoveredIP(parsed.String())
	}

	s.stateMu.Lock()
	s.lastPushAt = now
	s.status.Online = true
	s.status.LastProbeAt = nowMs
	s.status.LastError = ""
	if remoteIP != "" {
		s.status.IP = remoteIP
	}
	s.status.ViaTarget = "push"
	if in.SafeMode != nil {
		b := *in.SafeMode
		s.status.SafeMode = &b
	}
	s.stateMu.Unlock()

	return outRec, nil
}


func analyzeJPEG(raw []byte) (int, int, *float64) {
	img, err := jpeg.Decode(bytes.NewReader(raw))
	if err != nil {
		return 0, 0, nil
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return w, h, nil
	}
	stepX := max(1, w/64)
	stepY := max(1, h/48)
	var sum float64
	var cnt int
	for y := b.Min.Y; y < b.Max.Y; y += stepY {
		for x := b.Min.X; x < b.Max.X; x += stepX {
			r, g, bl, _ := img.At(x, y).RGBA()
			// Convert 16-bit [0..65535] RGB to 8-bit Rec.601 luma [0..255].
			rf := float64(r >> 8)
			gf := float64(g >> 8)
			bf := float64(bl >> 8)
			sum += 0.299*rf + 0.587*gf + 0.114*bf
			cnt++
		}
	}
	if cnt == 0 {
		return w, h, nil
	}
	mean := math.Round((sum/float64(cnt))*10) / 10
	return w, h, &mean
}

