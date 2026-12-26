package camera

import (
	"bytes"
	"context"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"net"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/model"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/sqlite"
)

func TestDefaultAppConfigUsesDirectP2P(t *testing.T) {
	cfg := DefaultAppConfig()
	if cfg.IPAddress != "192.168.2.143" {
		t.Fatalf("IPAddress = %q, want 192.168.2.143", cfg.IPAddress)
	}
	if !reflect.DeepEqual(cfg.CandidateIPs, []string{"192.168.2.143"}) {
		t.Fatalf("CandidateIPs = %v, want [192.168.2.143]", cfg.CandidateIPs)
	}
	if cfg.ProbeRange != "192.168.2.140-192.168.2.149" {
		t.Fatalf("ProbeRange = %q, want 192.168.2.140-192.168.2.149", cfg.ProbeRange)
	}
	if cfg.Transport.Mode != "direct" {
		t.Fatalf("Transport.Mode = %q, want direct", cfg.Transport.Mode)
	}
	if cfg.Transport.SSHTarget != "" {
		t.Fatalf("Transport.SSHTarget = %q, want empty", cfg.Transport.SSHTarget)
	}
}

func TestPersistDiscoveredIPPreservesCandidates(t *testing.T) {
	s := &Service{
		dir: t.TempDir(),
		cfg: DefaultAppConfig(),
	}
	s.persistDiscoveredIP("192.168.2.215")
	cfg := s.Config()
	if cfg.IPAddress != "192.168.2.215" {
		t.Fatalf("IPAddress = %q, want 192.168.2.215", cfg.IPAddress)
	}
	if !reflect.DeepEqual(cfg.CandidateIPs, []string{"192.168.2.215", "192.168.2.143"}) {
		t.Fatalf("CandidateIPs = %v, want [192.168.2.215 192.168.2.143]", cfg.CandidateIPs)
	}
}

func TestEncodeDecodeFrameAndAuth(t *testing.T) {
	key := []byte("0123456789abcdef")
	payload := []byte{0x07, 0x01}
	pkt := encodeFrame(rpcTypeReq, CmdGpioSet, 42, payload, false, key, 0x11223344)

	var dec streamDecoder
	// Prepend garbage bytes to verify resync.
	frames := dec.feed(append([]byte{0x00, 0xFF, 'B', 0x00}, pkt...))
	if len(frames) != 1 {
		t.Fatalf("expected 1 frame, got %d", len(frames))
	}
	f := frames[0]
	if f.Type != rpcTypeReq || f.Cmd != CmdGpioSet || f.Seq != 42 || !bytes.Equal(f.Payload, payload) {
		t.Fatalf("unexpected decoded frame: %+v", f)
	}
}

func TestIsNightHour(t *testing.T) {
	cases := []struct {
		h, start, end int
		want          bool
	}{
		{20, 19, 7, true},
		{0, 19, 7, true},
		{6, 19, 7, true},
		{7, 19, 7, false},
		{12, 19, 7, false},
		{18, 19, 7, false},
		{19, 19, 7, true},
		{10, 8, 12, true},
		{12, 8, 12, false},
	}
	for _, tc := range cases {
		if got := isNightHour(tc.h, tc.start, tc.end); got != tc.want {
			t.Errorf("isNightHour(%d,%d,%d)=%v want %v", tc.h, tc.start, tc.end, got, tc.want)
		}
	}
}

func TestNextScheduledTime(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 12, 21, 3, 15, 0, 0, loc)
	next := nextScheduledTime(now, 60, 2)
	want := time.Date(2026, 12, 21, 4, 0, 2, 0, loc)
	if !next.Equal(want) {
		t.Fatalf("next=%v want=%v", next, want)
	}

	next10 := nextScheduledTime(now, 10, 2)
	want10 := time.Date(2026, 12, 21, 3, 20, 2, 0, loc)
	if !next10.Equal(want10) {
		t.Fatalf("next10=%v want=%v", next10, want10)
	}

	atSlot := time.Date(2026, 12, 21, 3, 20, 2, 0, loc)
	next10b := nextScheduledTime(atSlot, 10, 2)
	want10b := time.Date(2026, 12, 21, 3, 30, 2, 0, loc)
	if !next10b.Equal(want10b) {
		t.Fatalf("next10b=%v want=%v", next10b, want10b)
	}
}

func TestRPCCaptureOverPipe(t *testing.T) {
	// Generate a valid small JPEG.
	img := image.NewRGBA(image.Rect(0, 0, 32, 24))
	for y := 0; y < 24; y++ {
		for x := 0; x < 32; x++ {
			img.Set(x, y, color.RGBA{R: 120, G: 120, B: 120, A: 255})
		}
	}
	var jb bytes.Buffer
	if err := jpeg.Encode(&jb, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatalf("jpeg encode: %v", err)
	}
	jpegBytes := jb.Bytes()
	jpegCRC := crc32.ChecksumIEEE(jpegBytes)

	serverConn, clientConn := net.Pipe()
	defer serverConn.Close()
	defer clientConn.Close()

	go func() {
		var dec streamDecoder
		buf := make([]byte, 1024)
		for {
			n, err := serverConn.Read(buf)
			if err != nil {
				return
			}
			for _, f := range dec.feed(buf[:n]) {
				if f.Cmd == CmdCamCapture {
					// Send chunks
					const chunkSz = 256
					for off := 0; off < len(jpegBytes); off += chunkSz {
						end := off + chunkSz
						if end > len(jpegBytes) {
							end = len(jpegBytes)
						}
						part := jpegBytes[off:end]
						chdr := make([]byte, 16+len(part))
						binary.LittleEndian.PutUint32(chdr[0:4], 1)
						binary.LittleEndian.PutUint32(chdr[4:8], uint32(len(jpegBytes)))
						binary.LittleEndian.PutUint32(chdr[8:12], uint32(off))
						binary.LittleEndian.PutUint16(chdr[12:14], uint16(len(part)))
						copy(chdr[16:], part)
						_, _ = serverConn.Write(encodeFrame(rpcTypeChunk, CmdCamCapture, f.Seq, chdr, false, nil, 0))
					}
					// Send RESP
					resp := make([]byte, 28)
					binary.LittleEndian.PutUint32(resp[0:4], 1)
					binary.LittleEndian.PutUint32(resp[4:8], uint32(len(jpegBytes)))
					binary.LittleEndian.PutUint32(resp[8:12], 32)
					binary.LittleEndian.PutUint32(resp[12:16], 24)
					binary.LittleEndian.PutUint32(resp[16:20], 1)
					binary.LittleEndian.PutUint32(resp[24:28], jpegCRC)
					_, _ = serverConn.Write(encodeFrame(rpcTypeResp, CmdCamCapture, f.Seq, resp, false, nil, 0))
					// Send EVT_TRANSFER_DONE
					evt := make([]byte, 12)
					binary.LittleEndian.PutUint32(evt[0:4], 1)
					binary.LittleEndian.PutUint32(evt[4:8], uint32(len(jpegBytes)))
					binary.LittleEndian.PutUint32(evt[8:12], jpegCRC)
					_, _ = serverConn.Write(encodeFrame(rpcTypeEvent, EvtTransferDone, 0, evt, false, nil, 0))
				}
			}
		}
	}()

	cli := &RPCClient{conn: clientConn, seq: 1}
	res, err := cli.CamCapture(context.Background(), 5*time.Second)
	if err != nil {
		t.Fatalf("CamCapture error: %v", err)
	}
	if !res.CRCOK || !bytes.Equal(res.JPEG, jpegBytes) {
		t.Fatalf("capture mismatch: crc_ok=%v len=%d want=%d", res.CRCOK, len(res.JPEG), len(jpegBytes))
	}
	w, h, luma := analyzeJPEG(res.JPEG)
	if w != 32 || h != 24 || luma == nil || *luma < 110 || *luma > 130 {
		t.Fatalf("unexpected analyzeJPEG: %dx%d luma=%v", w, h, luma)
	}
}

func TestNoteMetricSamplesUpdatesBatteryStatus(t *testing.T) {
	s := &Service{cfg: DefaultAppConfig()}
	var charging bool
	s.applyTelemetry(s.cfg, 1000, "192.168.2.143", "push", telemetrySnapshot{charging: &charging})
	s.NoteMetricSamples([]model.MetricSample{
		{DeviceID: s.cfg.DeviceID, Metric: "camera.battery_mv", TS: 1000, Value: 2796},
		{DeviceID: s.cfg.DeviceID, Metric: "camera.charging", TS: 1000, Value: 0},
		{DeviceID: s.cfg.DeviceID, Metric: "camera.battery_mv", TS: 2000, Value: 2608},
		{DeviceID: s.cfg.DeviceID, Metric: "camera.charging", TS: 2000, Value: 0},
	})
	st := s.snapshotStatus()
	if st.BatteryMV == nil || *st.BatteryMV != 2608 {
		t.Fatalf("BatteryMV = %v, want 2608", st.BatteryMV)
	}
	if st.BatteryPct == nil || *st.BatteryPct != 60 {
		t.Fatalf("BatteryPct = %v, want 60", st.BatteryPct)
	}
	// Charging toggle without a new voltage sample should recompute percent.
	s.NoteMetricSamples([]model.MetricSample{
		{DeviceID: s.cfg.DeviceID, Metric: "camera.charging", TS: 3000, Value: 1},
	})
	st = s.snapshotStatus()
	if st.BatteryPct == nil || *st.BatteryPct == 60 {
		t.Fatalf("BatteryPct was not recomputed on charging change: %v", st.BatteryPct)
	}
}

func TestBatteryPercentFromMV(t *testing.T) {
	cases := []struct {
		mv       int
		charging bool
		want     int
	}{
		{1500, false, 0},
		{1612, false, 0},
		{2502, false, 20},
		{2582, false, 50},
		{2740, false, 100},
		{2800, false, 100},
		{2760, true, 5},
		{2805, true, 15},
		{2924, true, 100},
		{2950, true, 100},
	}
	for _, tc := range cases {
		if got := batteryPercentFromMV(tc.mv, tc.charging); got != tc.want {
			t.Fatalf("batteryPercentFromMV(%d, %v) = %d, want %d", tc.mv, tc.charging, got, tc.want)
		}
	}
}

func TestGetOverviewReturnsAllDaySnapshotsAndVideoQueryFullRange(t *testing.T) {
	db, err := sqlite.Open(filepath.Join(t.TempDir(), "cam_overview.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()

	cfg := DefaultAppConfig()
	s := &Service{
		dir: t.TempDir(),
		db:  db,
		cfg: cfg,
	}

	ctx := context.Background()
	now := time.Now()
	loc := now.Location()
	dateISO := now.Format("2006-01-02")
	dayStart, _ := time.ParseInLocation("2006-01-02", dateISO, loc)

	// Insert 30 snapshots (> 20) spanning 00:00 to 23:30.
	const total = 30
	for i := 0; i < total; i++ {
		capAt := dayStart.Add(time.Duration(i*45) * time.Minute).UTC().UnixMilli()
		if _, err := db.InsertAsset(ctx, model.Asset{
			ID:         time.UnixMilli(capAt).UTC().Format("20060102150405") + "-" + string(rune('A'+i%26)) + string(rune('a'+i/26)),
			Kind:       AssetKindCameraSnapshot,
			DeviceID:   cfg.DeviceID,
			SHA256:     time.UnixMilli(capAt).UTC().Format("sha-20060102150405") + "-" + string(rune('a'+i%26)),
			MimeType:   "image/jpeg",
			SizeBytes:  20480,
			FilePath:   "2026/12/25/test.jpg",
			CapturedAt: capAt,
		}); err != nil {
			t.Fatalf("InsertAsset %d: %v", i, err)
		}
	}

	ov, err := s.GetOverview(ctx, dateISO)
	if err != nil {
		t.Fatalf("GetOverview: %v", err)
	}
	if len(ov.DaySnapshots) != total {
		t.Fatalf("len(DaySnapshots) = %d, want %d", len(ov.DaySnapshots), total)
	}
	allAsc, err := db.QueryAssetsAllChronological(ctx, AssetKindCameraSnapshot, "", cfg.DeviceID, dayStart.UTC().UnixMilli(), dayStart.Add(24*time.Hour-time.Millisecond).UTC().UnixMilli(), false)
	if err != nil {
		t.Fatalf("QueryAssetsAllChronological: %v", err)
	}
	if len(allAsc) != total {
		t.Fatalf("len(allAsc) = %d, want %d", len(allAsc), total)
	}
	if allAsc[0].CapturedAt >= allAsc[len(allAsc)-1].CapturedAt {
		t.Fatalf("expected ascending capture order: first=%d last=%d", allAsc[0].CapturedAt, allAsc[len(allAsc)-1].CapturedAt)
	}
}
