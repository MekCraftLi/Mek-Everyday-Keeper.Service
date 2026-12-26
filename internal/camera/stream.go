package camera

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/lanprobe"
)

func (s *Service) connectRPC(ctx context.Context, cfg AppConfig) (*RPCClient, string, string, error) {
	port := cfg.Port
	if port <= 0 {
		port = 4242
	}
	timeout := time.Duration(cfg.Transport.ConnectTimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = 8 * time.Second
	}
	lastKnownIP := strings.TrimSpace(s.snapshotStatus().IP)
	candidates := uniqueNonEmpty(append(append([]string{cfg.IPAddress}, cfg.CandidateIPs...), lastKnownIP))
	if len(candidates) == 0 {
		return nil, "", "", fmt.Errorf("camera ip_address is not configured")
	}
	probeCandidates := lanprobe.FilterRemaining(lanprobe.ExpandIPRange(cfg.ProbeRange), candidates)

	if cfg.Transport.Mode == "direct" {
		if s.tunnel != nil {
			s.tunnel.Close()
		}
		var lastErr error
		if len(candidates) == 1 {
			client, err := DialRPC(ctx, net.JoinHostPort(candidates[0], strconv.Itoa(port)), timeout, cfg.AuthKeyHex)
			if err == nil {
				s.persistDiscoveredIP(candidates[0])
				return client, candidates[0], "direct", nil
			}
			lastErr = err
		} else {
			quickTimeout := timeout
			if quickTimeout > 1800*time.Millisecond {
				quickTimeout = 1800 * time.Millisecond
			}
			for _, ip := range lanprobe.ProbeDirect(ctx, candidates, port, quickTimeout) {
				client, err := DialRPC(ctx, net.JoinHostPort(ip, strconv.Itoa(port)), timeout, cfg.AuthKeyHex)
				if err == nil {
					s.persistDiscoveredIP(ip)
					return client, ip, "direct", nil
				}
				lastErr = err
			}
		}
		if len(probeCandidates) > 0 {
			for _, ip := range lanprobe.ProbeDirect(ctx, probeCandidates, port, 1200*time.Millisecond) {
				client, err := DialRPC(ctx, net.JoinHostPort(ip, strconv.Itoa(port)), timeout, cfg.AuthKeyHex)
				if err == nil {
					s.persistDiscoveredIP(ip)
					return client, ip, "direct", nil
				}
				lastErr = err
			}
		}
		if lastErr == nil {
			lastErr = fmt.Errorf("no candidate or probed host accepted tcp/%d", port)
		}
		return nil, "", "", fmt.Errorf("direct connect failed (%s): %w", strings.Join(candidates, ","), lastErr)
	}

	// Try direct L3 reachability first (e.g. via f2p-lan P2P / subnet router)
	// before falling back to ssh_tunnel.
	for _, ip := range candidates {
		if client, derr := DialRPC(ctx, net.JoinHostPort(ip, strconv.Itoa(port)), 1500*time.Millisecond, cfg.AuthKeyHex); derr == nil {
			s.persistDiscoveredIP(ip)
			return client, ip, "direct", nil
		}
	}

	// ssh_tunnel fallback mode via Mek-Host or configured SSH jump hosts.
	targets := uniqueNonEmpty(append([]string{cfg.Transport.SSHTarget}, cfg.Transport.FallbackSSHTargets...))
	if len(targets) == 0 {
		return nil, "", "", fmt.Errorf("ssh_tunnel mode requires transport.ssh_target")
	}

	// Fast path if persistent tunnel is already alive.
	if prevTarget, prevIP, prevPort, alive := s.tunnel.LastTarget(); alive && prevPort == port && prevTarget != "" && prevIP != "" {
		if lh, lp, err := s.tunnel.Ensure(prevTarget, prevIP, port, cfg.Transport.ConnectTimeoutSec); err == nil {
			if client, derr := DialRPC(ctx, net.JoinHostPort(lh, strconv.Itoa(lp)), timeout, cfg.AuthKeyHex); derr == nil {
				s.persistDiscoveredIP(prevIP)
				return client, prevIP, prevTarget, nil
			}
		}
		s.tunnel.Close()
	}

	var errs []string
	anySSHUp := false
	for _, target := range targets {
		sshFailed := false
		for _, ip := range candidates {
			if ctx.Err() != nil {
				return nil, "", "", ctx.Err()
			}
			lh, lp, err := s.tunnel.Ensure(target, ip, port, cfg.Transport.ConnectTimeoutSec)
			if err != nil {
				errs = append(errs, fmt.Sprintf("%s: %v", target, err))
				sshFailed = true
				break // this jump host is unreachable; move to next target
			}
			anySSHUp = true
			client, derr := DialRPC(ctx, net.JoinHostPort(lh, strconv.Itoa(lp)), timeout, cfg.AuthKeyHex)
			if derr == nil {
				s.persistDiscoveredIP(ip)
				return client, ip, target, nil
			}
			errs = append(errs, fmt.Sprintf("%s->%s: %v", target, ip, derr))
			s.tunnel.Close()
		}
		if !sshFailed && anySSHUp {
			break
		}
	}
	if anySSHUp && len(probeCandidates) > 0 {
		for _, target := range targets {
			openIPs, perr := lanprobe.ProbeViaSSH(ctx, target, probeCandidates, port, cfg.Transport.ConnectTimeoutSec, 1500*time.Millisecond)
			if perr != nil {
				continue
			}
			for _, ip := range openIPs {
				lh, lp, err := s.tunnel.Ensure(target, ip, port, cfg.Transport.ConnectTimeoutSec)
				if err != nil {
					errs = append(errs, fmt.Sprintf("%s->%s: %v", target, ip, err))
					s.tunnel.Close()
					continue
				}
				client, derr := DialRPC(ctx, net.JoinHostPort(lh, strconv.Itoa(lp)), timeout, cfg.AuthKeyHex)
				if derr == nil {
					s.persistDiscoveredIP(ip)
					return client, ip, target, nil
				}
				errs = append(errs, fmt.Sprintf("%s->%s: %v", target, ip, derr))
				s.tunnel.Close()
			}
			if len(openIPs) > 0 {
				break
			}
		}
	}
	return nil, "", "", fmt.Errorf("all camera endpoints unreachable: %s", strings.Join(errs, "; "))
}

func (s *Service) persistDiscoveredIP(ip string) {
	ip = strings.TrimSpace(ip)
	if ip == "" {
		return
	}
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	merged := uniqueNonEmpty(append([]string{ip, s.cfg.IPAddress}, s.cfg.CandidateIPs...))
	if len(merged) > 8 {
		merged = merged[:8]
	}
	sameList := len(merged) == len(s.cfg.CandidateIPs)
	if sameList {
		for i := range merged {
			if merged[i] != s.cfg.CandidateIPs[i] {
				sameList = false
				break
			}
		}
	}
	if s.cfg.IPAddress == ip && sameList {
		s.status.IP = ip
		return
	}
	s.cfg.IPAddress = ip
	s.cfg.CandidateIPs = merged
	s.status.IP = ip
	_ = SaveConfig(s.dir, s.cfg)
}

func (s *Service) preemptStream() {
	s.streamMu.Lock()
	cancel := s.streamCancel
	s.streamCancel = nil
	s.streamMu.Unlock()
	if cancel != nil {
		cancel()
	}
}


type cachedStreamFrame struct {
	frame      StreamFrame
	capturedAt int64
	ip         string
	via        string
	fwVer      string
}

func isTransportErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ECONNRESET) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "broken pipe") ||
		strings.Contains(msg, "connection reset") ||
		strings.Contains(msg, "eof") ||
		strings.Contains(msg, "i/o timeout") ||
		strings.Contains(msg, "timed out")
}


type StreamFrame struct {
	JPEG      []byte   `json:"-"`
	Width     int      `json:"width"`
	Height    int      `json:"height"`
	CaptureMs int64    `json:"capture_ms"`
	MeanLuma  *float64 `json:"mean_luma,omitempty"`
	IRUsed    bool     `json:"ir_used"`
	ViaTarget string   `json:"via_target,omitempty"`
	Seq       uint64   `json:"seq"`
}

// Stream continuously captures JPEG frames over a single persistent RPC connection
// until ctx is canceled, onFrame returns an error, or another RPC operation preempts it.
func (s *Service) Stream(ctx context.Context, targetFPS float64, onFrame func(StreamFrame) error) error {
	cfg := s.Config()
	if !cfg.Enabled {
		return fmt.Errorf("camera is disabled")
	}

	// Preempt any prior stream so only one browser tab holds the single-client RPC socket.
	s.preemptStream()

	s.opMu.Lock()
	defer s.opMu.Unlock()

	streamCtx, cancel := context.WithCancel(ctx)
	s.streamMu.Lock()
	s.streamCancel = cancel
	s.streamMu.Unlock()
	defer func() {
		cancel()
		s.streamMu.Lock()
		if s.streamCancel != nil {
			s.streamCancel = nil
		}
		s.latestFrame = nil
		s.streamMu.Unlock()
	}()

	client, ip, via, err := s.connectRPC(streamCtx, cfg)
	if err != nil {
		nowMs := time.Now().UTC().UnixMilli()
		s.stateMu.Lock()
		s.status.Online = false
		s.status.LastProbeAt = nowMs
		s.status.LastError = err.Error()
		s.stateMu.Unlock()
		return err
	}
	defer client.Close()

	// Refresh telemetry (battery, charging, RSSI, heap) on stream start and persist to metrics.
	startTelMs := time.Now().UTC().UnixMilli()
	tel, telErr := s.readTelemetry(streamCtx, client, cfg)
	if telErr != nil {
		if isTransportErr(telErr) {
			s.tunnel.Close()
		}
		return telErr
	}
	fwVer := ""
	if tel.sysInfo != nil {
		fwVer = tel.sysInfo.FirmwareVer
	}
	s.applyTelemetry(cfg, startTelMs, ip, via, tel)
	s.ingestMetrics(context.Background(), cfg.DeviceID, startTelMs, true, tel.sysInfo, tel.charging, tel.batteryMV, tel.irOn, nil, nil, nil)
	lastTelAt := time.Now()

	// Configure IR LED according to policy before streaming.
	nowLocal := time.Now()
	irUsed := false
	switch cfg.IR.Mode {
	case "always_on":
		irUsed = true
	case "always_off":
		irUsed = false
	default: // "auto"
		irUsed = cfg.IR.AutoEnabled && isNightHour(nowLocal.Hour(), cfg.IR.NightStartHour, cfg.IR.NightEndHour)
	}
	if irUsed {
		_ = client.GpioSet(streamCtx, cfg.IR.Pin, 1, 3*time.Second)
		sleepWithContext(streamCtx, time.Duration(cfg.IR.WarmupMs)*time.Millisecond)
	} else if cfg.IR.Mode == "always_off" {
		_ = client.GpioSet(streamCtx, cfg.IR.Pin, 0, 3*time.Second)
	}

	if irUsed && cfg.IR.TurnOffAfterCapture && cfg.IR.Mode != "always_on" {
		defer func() {
			offCtx, offCancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer offCancel()
			_ = client.GpioSet(offCtx, cfg.IR.Pin, 0, 2*time.Second)
			s.stateMu.Lock()
			f := false
			s.status.IROn = &f
			s.stateMu.Unlock()
		}()
	}

	nowMs := time.Now().UTC().UnixMilli()
	s.stateMu.Lock()
	s.status.Online = true
	s.status.IP = ip
	s.status.ViaTarget = via
	s.status.LastProbeAt = nowMs
	s.status.LastError = ""
	s.status.IROn = &irUsed
	s.stateMu.Unlock()

	var minInterval time.Duration
	if targetFPS > 0 {
		minInterval = time.Duration(float64(time.Second) / targetFPS)
	}

	if via == "direct" {
		var intervalMs uint16
		if minInterval > 0 {
			ms := minInterval.Milliseconds()
			if ms > 65535 {
				ms = 65535
			}
			intervalMs = uint16(ms)
		}
		if sid, udpPort, serr := client.CamStreamStart(streamCtx, intervalMs, 30, 4*time.Second); serr == nil && udpPort > 0 {
			uerr, usedUDP := s.streamUDP(streamCtx, client, cfg, ip, via, fwVer, irUsed, sid, udpPort, &lastTelAt, onFrame)
			if usedUDP {
				return uerr
			}
		}
	}

	var seq uint64
	badFrames := 0
	for {
		if streamCtx.Err() != nil {
			return streamCtx.Err()
		}
		t0 := time.Now()
		capRes, capErr := client.CamCapture(streamCtx, 12*time.Second)
		if capErr != nil {
			if strings.Contains(capErr.Error(), "non-JPEG") && badFrames < 3 {
				badFrames++
				continue
			}
			if isTransportErr(capErr) {
				s.tunnel.Close()
			}
			return capErr
		}
		badFrames = 0
		seq++
		w, h, luma := analyzeJPEG(capRes.JPEG)
		if w == 0 {
			w = int(capRes.Width)
		}
		if h == 0 {
			h = int(capRes.Height)
		}
		capMs := time.Since(t0).Milliseconds()
		frame := StreamFrame{
			JPEG:      capRes.JPEG,
			Width:     w,
			Height:    h,
			CaptureMs: capMs,
			MeanLuma:  luma,
			IRUsed:    irUsed,
			ViaTarget: via,
			Seq:       seq,
		}
		s.streamMu.Lock()
		s.latestFrame = &cachedStreamFrame{
			frame:      frame,
			capturedAt: time.Now().UTC().UnixMilli(),
			ip:         ip,
			via:        via,
			fwVer:      fwVer,
		}
		s.streamMu.Unlock()
		if err := onFrame(frame); err != nil {
			return err
		}
		if minInterval > 0 {
			elapsed := time.Since(t0)
			if elapsed < minInterval {
				sleepWithContext(streamCtx, minInterval-elapsed)
			}
		}

		// Sample battery voltage & charging state every 30s on the open RPC connection without interrupting the stream.
		if time.Since(lastTelAt) >= 30*time.Second {
			lastTelAt = time.Now()
			var chg *bool
			var mvPtr *int
			if lv, gerr := client.GpioGet(streamCtx, gpioChargePin, 2*time.Second); gerr == nil {
				b := lv != 0
				chg = &b
			}
			if adc, aerr := client.AdcRead(streamCtx, nil, 2*time.Second); aerr == nil && adc.Valid && adc.MV > 0 {
				mv := int(adc.MV)
				mvPtr = &mv
			}
			if chg != nil || mvPtr != nil {
				sampleMs := time.Now().UTC().UnixMilli()
				s.stateMu.Lock()
				if chg != nil {
					s.status.Charging = chg
				}
				if mvPtr != nil {
					s.status.BatteryMV = mvPtr
					charging := s.status.Charging != nil && *s.status.Charging
					pct := batteryPercentFromMV(*mvPtr, charging)
					s.status.BatteryPct = &pct
				}
				s.status.LastProbeAt = sampleMs
				s.stateMu.Unlock()
				s.ingestMetrics(context.Background(), cfg.DeviceID, sampleMs, true, nil, chg, mvPtr, &irUsed, nil, nil, nil)
			}
		}
	}
}

func (s *Service) streamUDP(
	ctx context.Context,
	client *RPCClient,
	cfg AppConfig,
	ip string,
	via string,
	fwVer string,
	irUsed bool,
	sid uint32,
	udpPort uint16,
	lastTelAt *time.Time,
	onFrame func(StreamFrame) error,
) (error, bool) {
	raddr := &net.UDPAddr{IP: net.ParseIP(ip), Port: int(udpPort)}
	uconn, err := net.DialUDP("udp4", nil, raddr)
	if err != nil {
		return err, false
	}
	defer func() {
		_ = uconn.Close()
		stopCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = client.CamStreamStop(stopCtx, 2*time.Second)
		cancel()
	}()

	var reg [8]byte
	copy(reg[0:4], "BKUS")
	binary.LittleEndian.PutUint32(reg[4:8], sid)
	if _, werr := uconn.Write(reg[:]); werr != nil {
		return werr, false
	}

	var curFrameID uint32
	var frameBuf []byte
	var frameGot int
	var frameStart time.Time
	var seq uint64
	gotAnyFrame := false
	lastKeepalive := time.Now()
	lastFrameAt := time.Now()
	pkt := make([]byte, 1500)

	for {
		if ctx.Err() != nil {
			return ctx.Err(), gotAnyFrame
		}
		if time.Since(lastKeepalive) >= 3*time.Second {
			_, _ = uconn.Write(reg[:])
			lastKeepalive = time.Now()
		}
		if time.Since(*lastTelAt) >= 30*time.Second {
			*lastTelAt = time.Now()
			var chg *bool
			var mvPtr *int
			if lv, gerr := client.GpioGet(ctx, gpioChargePin, 2*time.Second); gerr == nil {
				b := lv != 0
				chg = &b
			}
			if adc, aerr := client.AdcRead(ctx, nil, 2*time.Second); aerr == nil && adc.Valid && adc.MV > 0 {
				mv := int(adc.MV)
				mvPtr = &mv
			}
			if chg != nil || mvPtr != nil {
				sampleMs := time.Now().UTC().UnixMilli()
				s.stateMu.Lock()
				if chg != nil {
					s.status.Charging = chg
				}
				if mvPtr != nil {
					s.status.BatteryMV = mvPtr
					charging := s.status.Charging != nil && *s.status.Charging
					pct := batteryPercentFromMV(*mvPtr, charging)
					s.status.BatteryPct = &pct
				}
				s.status.LastProbeAt = sampleMs
				s.stateMu.Unlock()
				s.ingestMetrics(context.Background(), cfg.DeviceID, sampleMs, true, nil, chg, mvPtr, &irUsed, nil, nil, nil)
			}
		}

		_ = uconn.SetReadDeadline(time.Now().Add(400 * time.Millisecond))
		n, rerr := uconn.Read(pkt)
		if rerr != nil {
			var ne net.Error
			if errors.As(rerr, &ne) && ne.Timeout() {
				if !gotAnyFrame && time.Since(lastFrameAt) > 3500*time.Millisecond {
					return fmt.Errorf("udp stream initial timeout"), false
				}
				if gotAnyFrame && time.Since(lastFrameAt) > 8*time.Second {
					return fmt.Errorf("udp stream stalled"), true
				}
				continue
			}
			return rerr, gotAnyFrame
		}
		if n < 16 || string(pkt[0:4]) != "BKJF" {
			continue
		}
		fid := binary.LittleEndian.Uint32(pkt[4:8])
		tot := int(binary.LittleEndian.Uint16(pkt[8:10]))
		off := int(binary.LittleEndian.Uint16(pkt[10:12]))
		slen := int(binary.LittleEndian.Uint16(pkt[12:14]))
		flags := binary.LittleEndian.Uint16(pkt[14:16])
		if tot <= 0 || tot > 65535 || slen <= 0 || 16+slen > n || off+slen > tot {
			continue
		}
		if fid != curFrameID {
			curFrameID = fid
			frameBuf = make([]byte, tot)
			frameGot = 0
			frameStart = time.Now()
		}
		if len(frameBuf) != tot {
			continue
		}
		copy(frameBuf[off:off+slen], pkt[16:16+slen])
		frameGot += slen

		if frameGot >= tot && (flags&1) != 0 && len(frameBuf) >= 2 && frameBuf[0] == 0xFF && frameBuf[1] == 0xD8 {
			gotAnyFrame = true
			lastFrameAt = time.Now()
			seq++
			w, h, luma := analyzeJPEG(frameBuf)
			capMs := time.Since(frameStart).Milliseconds()
			if capMs <= 0 {
				capMs = 1
			}
			frame := StreamFrame{
				JPEG:      frameBuf,
				Width:     w,
				Height:    h,
				CaptureMs: capMs,
				MeanLuma:  luma,
				IRUsed:    irUsed,
				ViaTarget: via + "+udp",
				Seq:       seq,
			}
			s.streamMu.Lock()
			s.latestFrame = &cachedStreamFrame{
				frame:      frame,
				capturedAt: time.Now().UTC().UnixMilli(),
				ip:         ip,
				via:        via,
				fwVer:      fwVer,
			}
			s.streamMu.Unlock()
			curFrameID = 0
			frameBuf = nil
			if err := onFrame(frame); err != nil {
				return err, true
			}
		}
	}
}

