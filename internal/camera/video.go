package camera

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/fileutil"
)

var validDateISORe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

type VideoArchiveInfo struct {
	Date           string  `json:"date"`
	FileName       string  `json:"file_name"`
	SizeBytes      int64   `json:"size_bytes"`
	FrameCount     int     `json:"frame_count"`
	DurationSec    float64 `json:"duration_sec"`
	FPS            float64 `json:"fps"`
	RawBytes       int64   `json:"raw_bytes"`
	CleanedJPEGs   bool    `json:"cleaned_jpegs"`
	Codec          string  `json:"codec"`
	UpdatedAt      int64   `json:"updated_at"`
	FirstCaptureMs int64   `json:"first_capture_ms,omitempty"`
	LastCaptureMs  int64   `json:"last_capture_ms,omitempty"`
}

func (s *Service) videosDir() string {
	return filepath.Join(s.dir, "videos")
}

func (s *Service) VideoPath(dateISO string) (string, error) {
	dateISO = strings.TrimSpace(dateISO)
	if !validDateISORe.MatchString(dateISO) {
		return "", fmt.Errorf("invalid date format: %q (want YYYY-MM-DD)", dateISO)
	}
	p := filepath.Join(s.videosDir(), dateISO+".mp4")
	info, err := os.Stat(p)
	if err != nil || info.IsDir() {
		return "", os.ErrNotExist
	}
	return p, nil
}

func (s *Service) GetVideoInfo(dateISO string) *VideoArchiveInfo {
	if !validDateISORe.MatchString(strings.TrimSpace(dateISO)) {
		return nil
	}
	mp4Path := filepath.Join(s.videosDir(), dateISO+".mp4")
	st, err := os.Stat(mp4Path)
	if err != nil || st.IsDir() {
		return nil
	}
	info := VideoArchiveInfo{
		Date:      dateISO,
		FileName:  dateISO + ".mp4",
		SizeBytes: st.Size(),
		Codec:     "h264",
		UpdatedAt: st.ModTime().UTC().UnixMilli(),
	}
	metaPath := filepath.Join(s.videosDir(), dateISO+".json")
	if raw, rerr := os.ReadFile(metaPath); rerr == nil {
		var saved VideoArchiveInfo
		if json.Unmarshal(raw, &saved) == nil {
			saved.SizeBytes = st.Size()
			saved.FileName = dateISO + ".mp4"
			if saved.Codec == "" {
				saved.Codec = "h264"
			}
			return &saved
		}
	}
	return &info
}

func (s *Service) ListVideos() []VideoArchiveInfo {
	entries, err := os.ReadDir(s.videosDir())
	if err != nil {
		return nil
	}
	var out []VideoArchiveInfo
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".mp4") {
			continue
		}
		dateISO := strings.TrimSuffix(e.Name(), ".mp4")
		if info := s.GetVideoInfo(dateISO); info != nil {
			out = append(out, *info)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Date > out[j].Date
	})
	return out
}

// SynthesizeDayVideo encodes all camera snapshots for dateISO into an H.264 MP4.
// If an H.264 archive already exists for dateISO (incremental same-day run), the new frames
// are encoded and concatenated onto the existing MP4 before optional JPEG cleanup.
func (s *Service) SynthesizeDayVideo(ctx context.Context, dateISO string, cleanupJPEGs bool) (VideoArchiveInfo, error) {
	dateISO = strings.TrimSpace(dateISO)
	if !validDateISORe.MatchString(dateISO) {
		return VideoArchiveInfo{}, fmt.Errorf("invalid date format: %q", dateISO)
	}
	if s.db == nil || s.assetStore == nil {
		return VideoArchiveInfo{}, fmt.Errorf("storage not initialized")
	}

	s.videoMu.Lock()
	defer s.videoMu.Unlock()

	cfg := s.Config()
	loc := time.Now().Location()
	dayStart, err := time.ParseInLocation("2006-01-02", dateISO, loc)
	if err != nil {
		return VideoArchiveInfo{}, err
	}
	dayEnd := dayStart.Add(24*time.Hour - time.Millisecond)

	assets, err := s.db.QueryAssetsAllChronological(ctx, AssetKindCameraSnapshot, "", cfg.DeviceID, dayStart.UTC().UnixMilli(), dayEnd.UTC().UnixMilli(), false)
	if err != nil {
		return VideoArchiveInfo{}, err
	}
	if len(assets) == 0 {
		return VideoArchiveInfo{}, fmt.Errorf("当日 (%s) 暂无可合成的 JPEG 照片", dateISO)
	}

	tmpDir, err := os.MkdirTemp("", "cam-h264-*")
	if err != nil {
		return VideoArchiveInfo{}, err
	}
	defer os.RemoveAll(tmpDir)

	var validAssets []string
	var rawBytes int64
	var firstCaptureMs, lastCaptureMs int64
	frameIdx := 0
	for _, a := range assets {
		srcPath := s.assetStore.FullPath(a.FilePath)
		if _, serr := os.Stat(srcPath); serr != nil {
			continue
		}
		frameIdx++
		dstPath := filepath.Join(tmpDir, fmt.Sprintf("frame_%05d.jpg", frameIdx))
		if cerr := copyFile(srcPath, dstPath); cerr != nil {
			continue
		}
		validAssets = append(validAssets, a.ID)
		rawBytes += a.SizeBytes
		if firstCaptureMs == 0 || a.CapturedAt < firstCaptureMs {
			firstCaptureMs = a.CapturedAt
		}
		if a.CapturedAt > lastCaptureMs {
			lastCaptureMs = a.CapturedAt
		}
	}
	if frameIdx == 0 {
		return VideoArchiveInfo{}, fmt.Errorf("未找到有效的 JPEG 源文件")
	}

	fps := cfg.Schedule.VideoFPS
	if fps <= 0 {
		fps = 6
	}

	partMP4 := filepath.Join(tmpDir, "part.mp4")
	args := []string{
		"-y",
		"-framerate", fmt.Sprintf("%.2f", fps),
		"-i", filepath.Join(tmpDir, "frame_%05d.jpg"),
		"-vf", "scale=trunc(iw/2)*2:trunc(ih/2)*2,setsar=1",
		"-c:v", "libx264",
		"-preset", "medium",
		"-crf", "25",
		"-pix_fmt", "yuv420p",
		"-movflags", "+faststart",
		partMP4,
	}
	cmd := exec.CommandContext(ctx, "ffmpeg", args...)
	if out, ferr := cmd.CombinedOutput(); ferr != nil {
		return VideoArchiveInfo{}, fmt.Errorf("ffmpeg 编码失败: %v (%s)", ferr, strings.TrimSpace(string(out)))
	}

	if err := os.MkdirAll(s.videosDir(), 0o755); err != nil {
		return VideoArchiveInfo{}, err
	}
	finalMP4 := filepath.Join(s.videosDir(), dateISO+".mp4")
	prevInfo := s.GetVideoInfo(dateISO)

	outMP4 := partMP4
	totalFrames := frameIdx
	totalRaw := rawBytes
	if prevInfo != nil {
		concatList := filepath.Join(tmpDir, "concat.txt")
		escPath := func(p string) string { return strings.ReplaceAll(p, "'", "'\\''") }
		firstMP4, secondMP4 := finalMP4, partMP4
		if prevInfo.FirstCaptureMs > 0 && lastCaptureMs > 0 && lastCaptureMs < prevInfo.FirstCaptureMs {
			// Early unarchived frames precede an existing tail clip; keep chronological order.
			firstMP4, secondMP4 = partMP4, finalMP4
		}
		listBody := fmt.Sprintf("file '%s'\nfile '%s'\n", escPath(firstMP4), escPath(secondMP4))
		if werr := os.WriteFile(concatList, []byte(listBody), 0o600); werr == nil {
			mergedMP4 := filepath.Join(tmpDir, "merged.mp4")
			mcmd := exec.CommandContext(ctx, "ffmpeg", "-y", "-f", "concat", "-safe", "0", "-i", concatList, "-c", "copy", "-movflags", "+faststart", mergedMP4)
			if _, merr := mcmd.CombinedOutput(); merr == nil {
				outMP4 = mergedMP4
				totalFrames += prevInfo.FrameCount
				totalRaw += prevInfo.RawBytes
				if prevInfo.FirstCaptureMs > 0 && (firstCaptureMs == 0 || prevInfo.FirstCaptureMs < firstCaptureMs) {
					firstCaptureMs = prevInfo.FirstCaptureMs
				}
				if prevInfo.LastCaptureMs > lastCaptureMs {
					lastCaptureMs = prevInfo.LastCaptureMs
				}
			}
		}
	}

	tmpFinal := finalMP4 + ".tmp"
	if err := copyFile(outMP4, tmpFinal); err != nil {
		return VideoArchiveInfo{}, err
	}
	if err := os.Rename(tmpFinal, finalMP4); err != nil {
		_ = os.Remove(tmpFinal)
		return VideoArchiveInfo{}, err
	}

	if cleanupJPEGs {
		for _, id := range validAssets {
			fp, orphan, derr := s.db.DeleteAssetByID(ctx, id)
			if derr == nil && orphan && fp != "" {
				full := s.assetStore.FullPath(fp)
				_ = os.Remove(full)
				_ = os.Remove(full + ".thumb.jpg")
			}
		}
		s.stateMu.Lock()
		if s.status.LastAssetID != "" {
			for _, id := range validAssets {
				if id == s.status.LastAssetID {
					s.status.LastAssetID = ""
					break
				}
			}
		}
		s.stateMu.Unlock()
	}

	st, _ := os.Stat(finalMP4)
	var sizeBytes int64
	if st != nil {
		sizeBytes = st.Size()
	}
	info := VideoArchiveInfo{
		Date:           dateISO,
		FileName:       dateISO + ".mp4",
		SizeBytes:      sizeBytes,
		FrameCount:     totalFrames,
		DurationSec:    float64(totalFrames) / fps,
		FPS:            fps,
		RawBytes:       totalRaw,
		CleanedJPEGs:   cleanupJPEGs,
		Codec:          "h264",
		UpdatedAt:      time.Now().UTC().UnixMilli(),
		FirstCaptureMs: firstCaptureMs,
		LastCaptureMs:  lastCaptureMs,
	}
	_ = fileutil.WriteJSONAtomic(filepath.Join(s.videosDir(), dateISO+".json"), info, 0o600)
	return info, nil
}

func copyFile(src, dst string) error {
	return fileutil.CopyFileAtomic(src, dst, 0o600)
}
