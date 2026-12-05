package media

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os/exec"
	"strconv"
	"strings"
)

func ffmpegLocalPath(path string) string {
	return "file:" + path
}

type Info struct {
	Width  int
	Height int
}

type sideData struct {
	Rotation int `json:"rotation"`
}

type ffprobeOutput struct {
	Streams []struct {
		Width             int        `json:"width"`
		Height            int        `json:"height"`
		SampleAspectRatio string     `json:"sample_aspect_ratio"`
		SideDataList      []sideData `json:"side_data_list"`
	} `json:"streams"`
	Frames []struct {
		Width        int        `json:"width"`
		Height       int        `json:"height"`
		SideDataList []sideData `json:"side_data_list"`
	} `json:"frames"`
}

func Probe(ctx context.Context, path string) (Info, error) {
	out, err := exec.CommandContext(ctx, "ffprobe",
		"-v", "error",
		"-select_streams", "v:0",
		"-read_intervals", "%+#1",
		"-show_frames",
		"-show_entries", "stream=width,height,sample_aspect_ratio:stream_side_data=rotation:frame=width,height:frame_side_data=rotation",
		"-of", "json",
		ffmpegLocalPath(path),
	).Output()
	if err != nil {
		return Info{}, cmdError("ffprobe", path, err)
	}

	var parsed ffprobeOutput
	if err := json.Unmarshal(out, &parsed); err != nil {
		return Info{}, fmt.Errorf("parse ffprobe output for %s: %w", path, err)
	}
	if len(parsed.Streams) == 0 || len(parsed.Frames) == 0 {
		return Info{}, fmt.Errorf("no video stream in %s", path)
	}

	s := parsed.Streams[0]
	f := parsed.Frames[0]
	w, h := s.Width, s.Height
	if w <= 0 || h <= 0 {
		w, h = f.Width, f.Height
	}
	if w <= 0 || h <= 0 {
		return Info{}, fmt.Errorf("invalid dimensions %dx%d in %s", w, h, path)
	}
	if sar := parseRatio(s.SampleAspectRatio, ":"); sar > 0 {
		w = max(int(math.Round(float64(w)*sar)), 1)
	}
	if hasQuarterTurn(s.SideDataList, f.SideDataList) {
		w, h = h, w
	}

	return Info{Width: w, Height: h}, nil
}

func hasQuarterTurn(lists ...[]sideData) bool {
	for _, list := range lists {
		for _, sd := range list {
			if rot := sd.Rotation % 180; rot == 90 || rot == -90 {
				return true
			}
		}
	}
	return false
}

func parseRatio(s, sep string) float64 {
	numStr, denStr, ok := strings.Cut(s, sep)
	num, err := strconv.ParseFloat(numStr, 64)
	if err != nil || num <= 0 || math.IsNaN(num) || math.IsInf(num, 0) {
		return 0
	}
	if !ok {
		return num
	}
	den, err := strconv.ParseFloat(denStr, 64)
	if err != nil || den <= 0 || math.IsNaN(den) || math.IsInf(den, 0) {
		return 0
	}
	return num / den
}

func cmdError(name, path string, err error) error {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if msg := strings.TrimSpace(string(exitErr.Stderr)); msg != "" {
			return fmt.Errorf("%s %s: %s: %w", name, path, msg, err)
		}
	}
	return fmt.Errorf("%s %s: %w", name, path, err)
}

func DecodeFrame(ctx context.Context, path string, dstW, dstH int) ([]byte, error) {
	if dstW <= 0 || dstH <= 0 {
		return nil, fmt.Errorf("invalid frame size %dx%d", dstW, dstH)
	}
	fc := fmt.Sprintf("[0:v]scale=%d:%d:flags=area,format=rgba,split[a][b];[a]drawbox=color=black@1:t=fill[bg];[bg][b]overlay=format=auto,format=rgb24", dstW, dstH)
	args := []string{"-hide_banner", "-v", "error", "-i", ffmpegLocalPath(path), "-an", "-sn", "-dn",
		"-filter_complex", fc, "-frames:v", "1", "-f", "rawvideo", "pipe:1"}
	out, err := exec.CommandContext(ctx, "ffmpeg", args...).Output()
	if err != nil {
		return nil, cmdError("ffmpeg decode", path, err)
	}
	want := dstW * dstH * 3
	if len(out) != want {
		return nil, fmt.Errorf("ffmpeg decode %s: got %d bytes, want %d", path, len(out), want)
	}
	return out, nil
}
