package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/camera"
)

func (s *Server) SetCameraService(svc *camera.Service) {
	s.cameraSvc = svc
}

func (s *Server) handleCameraOverview(w http.ResponseWriter, r *http.Request) {
	if s.cameraSvc == nil {
		writeError(w, http.StatusServiceUnavailable, "camera_unavailable", "camera service not initialized")
		return
	}
	dateISO := strings.TrimSpace(r.URL.Query().Get("date"))
	ov, err := s.cameraSvc.GetOverview(r.Context(), dateISO)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "camera_overview_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, ov)
}

func (s *Server) handleCameraProbe(w http.ResponseWriter, r *http.Request) {
	if s.cameraSvc == nil {
		writeError(w, http.StatusServiceUnavailable, "camera_unavailable", "camera service not initialized")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	st, err := s.cameraSvc.Probe(ctx)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"ok":     false,
			"error":  err.Error(),
			"status": st,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"status": st,
	})
}

func (s *Server) handleCameraCapture(w http.ResponseWriter, r *http.Request) {
	if s.cameraSvc == nil {
		writeError(w, http.StatusServiceUnavailable, "camera_unavailable", "camera service not initialized")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	rec, err := s.cameraSvc.CaptureNow(ctx)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"ok":     false,
			"error":  err.Error(),
			"record": rec,
		})
		return
	}
	s.bus.Publish("asset", map[string]any{"asset_id": rec.AssetID, "kind": camera.AssetKindCameraSnapshot})
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"record": rec,
	})
}

func (s *Server) handleCameraPush(w http.ResponseWriter, r *http.Request) {
	if s.cameraSvc == nil {
		writeError(w, http.StatusServiceUnavailable, "camera_unavailable", "camera service not initialized")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	in := camera.PushInput{
		DeviceID:    strings.TrimSpace(r.Header.Get("X-Camera-Device")),
		FirmwareVer: strings.TrimSpace(r.Header.Get("X-Camera-FW")),
		RemoteIP:    strings.TrimSpace(r.Header.Get("X-Camera-IP")),
		JPEG:        body,
	}
	if in.RemoteIP == "" {
		in.RemoteIP = r.RemoteAddr
	}
	if v, perr := strconv.Atoi(strings.TrimSpace(r.Header.Get("X-Camera-Battery-MV"))); perr == nil && v > 0 {
		in.BatteryMV = &v
	}
	if raw := strings.TrimSpace(r.Header.Get("X-Camera-Charging")); raw != "" {
		b := raw == "1" || strings.EqualFold(raw, "true")
		in.Charging = &b
	}
	if raw := strings.TrimSpace(r.Header.Get("X-Camera-IR-Used")); raw != "" {
		in.IRUsed = raw == "1" || strings.EqualFold(raw, "true")
	}
	if raw := strings.TrimSpace(r.Header.Get("X-Camera-Safe-Mode")); raw != "" {
		b := raw == "1" || strings.EqualFold(raw, "true")
		in.SafeMode = &b
	}
	if v, perr := strconv.Atoi(strings.TrimSpace(r.Header.Get("X-Camera-RSSI"))); perr == nil {
		in.RSSI = &v
	}
	if v, perr := strconv.ParseUint(strings.TrimSpace(r.Header.Get("X-Camera-Free-Heap")), 10, 32); perr == nil {
		u := uint32(v)
		in.FreeHeap = &u
	}
	if v, perr := strconv.ParseInt(strings.TrimSpace(r.Header.Get("X-Camera-Capture-Ms")), 10, 64); perr == nil && v >= 0 {
		in.CaptureMs = v
	}

	rec, err := s.cameraSvc.HandlePush(r.Context(), in)
	if err != nil {
		writeError(w, http.StatusBadRequest, "camera_push_failed", err.Error())
		return
	}
	s.bus.Publish("asset", map[string]any{"asset_id": rec.AssetID, "kind": camera.AssetKindCameraSnapshot})
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"asset_id": rec.AssetID,
	})
}

func (s *Server) handleCameraControl(w http.ResponseWriter, r *http.Request) {
	if s.cameraSvc == nil {
		writeError(w, http.StatusServiceUnavailable, "camera_unavailable", "camera service not initialized")
		return
	}
	var req camera.ControlRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	st, cfg, err := s.cameraSvc.Control(ctx, req)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"ok":     false,
			"error":  err.Error(),
			"status": st,
			"config": cfg,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"status": st,
		"config": cfg,
	})
}

func (s *Server) handleCameraGetConfig(w http.ResponseWriter, r *http.Request) {
	if s.cameraSvc == nil {
		writeError(w, http.StatusServiceUnavailable, "camera_unavailable", "camera service not initialized")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"config": s.cameraSvc.Config().Public(),
	})
}

func (s *Server) handleCameraPutConfig(w http.ResponseWriter, r *http.Request) {
	if s.cameraSvc == nil {
		writeError(w, http.StatusServiceUnavailable, "camera_unavailable", "camera service not initialized")
		return
	}
	var next camera.AppConfig
	if err := json.NewDecoder(r.Body).Decode(&next); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	saved, err := s.cameraSvc.UpdateConfig(next)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "save_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"config": saved.Public(),
	})
}

func (s *Server) handleCameraStream(w http.ResponseWriter, r *http.Request) {
	if s.cameraSvc == nil {
		writeError(w, http.StatusServiceUnavailable, "camera_unavailable", "camera service not initialized")
		return
	}
	targetFPS := 0.0
	if raw := strings.TrimSpace(r.URL.Query().Get("fps")); raw != "" {
		if v, err := strconv.ParseFloat(raw, 64); err == nil && v > 0 && v <= 30 {
			targetFPS = v
		}
	}

	flusher, _ := w.(http.Flusher)
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})
	headersSent := false

	err := s.cameraSvc.Stream(r.Context(), targetFPS, func(fr camera.StreamFrame) error {
		if !headersSent {
			w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary=frame")
			w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
			w.Header().Set("X-Accel-Buffering", "no")
			w.WriteHeader(http.StatusOK)
			headersSent = true
		}
		lumaStr := ""
		if fr.MeanLuma != nil {
			lumaStr = fmt.Sprintf("%.1f", *fr.MeanLuma)
		}
		header := fmt.Sprintf(
			"--frame\r\nContent-Type: image/jpeg\r\nContent-Length: %d\r\nX-Capture-Ms: %d\r\nX-Frame-Seq: %d\r\nX-Mean-Luma: %s\r\nX-IR-On: %t\r\nX-Width: %d\r\nX-Height: %d\r\nX-Via-Target: %s\r\n\r\n",
			len(fr.JPEG), fr.CaptureMs, fr.Seq, lumaStr, fr.IRUsed, fr.Width, fr.Height, fr.ViaTarget,
		)
		if _, werr := w.Write([]byte(header)); werr != nil {
			return werr
		}
		if _, werr := w.Write(fr.JPEG); werr != nil {
			return werr
		}
		if _, werr := w.Write([]byte("\r\n")); werr != nil {
			return werr
		}
		if flusher != nil {
			flusher.Flush()
		}
		return nil
	})
	if err != nil && !headersSent && r.Context().Err() == nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"ok":    false,
			"error": err.Error(),
		})
	}
}

func (s *Server) handleCameraBattery(w http.ResponseWriter, r *http.Request) {
	if s.cameraSvc == nil {
		writeError(w, http.StatusServiceUnavailable, "camera_unavailable", "camera service not initialized")
		return
	}
	hours := 6
	if raw := strings.TrimSpace(r.URL.Query().Get("hours")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 {
			hours = v
		}
	}
	res, err := s.cameraSvc.GetBatteryHistory(r.Context(), hours)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "camera_battery_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleCameraSynthesizeVideo(w http.ResponseWriter, r *http.Request) {
	if s.cameraSvc == nil {
		writeError(w, http.StatusServiceUnavailable, "camera_unavailable", "camera service not initialized")
		return
	}
	var req struct {
		Date    string `json:"date"`
		Cleanup *bool  `json:"cleanup,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if strings.TrimSpace(req.Date) == "" {
		req.Date = time.Now().Format("2006-01-02")
	}
	cleanup := true
	if req.Cleanup != nil {
		cleanup = *req.Cleanup
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	info, err := s.cameraSvc.SynthesizeDayVideo(ctx, req.Date, cleanup)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"ok":    false,
			"error": err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"video": info,
	})
}

func (s *Server) handleCameraVideoFile(w http.ResponseWriter, r *http.Request) {
	if s.cameraSvc == nil {
		writeError(w, http.StatusServiceUnavailable, "camera_unavailable", "camera service not initialized")
		return
	}
	dateISO := strings.TrimSpace(r.URL.Query().Get("date"))
	if dateISO == "" {
		dateISO = time.Now().Format("2006-01-02")
	}
	p, err := s.cameraSvc.VideoPath(dateISO)
	if err != nil {
		writeError(w, http.StatusNotFound, "video_not_found", err.Error())
		return
	}
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeFile(w, r, p)
}
