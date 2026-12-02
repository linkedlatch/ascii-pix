package media

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

const maxStderrBytes = 16 * 1024

func ffmpegLocalPath(path string) string {
	return "file:" + path
}

type missingBinaryError struct {
	name   string
	reason string
}

func (e *missingBinaryError) Error() string {
	return fmt.Sprintf("%q not found in PATH (%s)\nInstall ffmpeg and ensure it is available on your PATH: https://ffmpeg.org/download.html",
		e.name, e.reason)
}

func requireBinary(name, reason string) (string, error) {
	p, err := exec.LookPath(name)
	if err != nil {
		return "", &missingBinaryError{name: name, reason: reason}
	}
	return p, nil
}

type limitedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
	max int
}

func newLimitedBuffer(max int) *limitedBuffer {
	return &limitedBuffer{max: max}
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	rem := l.max - l.buf.Len()
	if rem > 0 {
		if len(p) > rem {
			l.buf.Write(p[:rem])
		} else {
			l.buf.Write(p)
		}
	}
	return len(p), nil
}

func (l *limitedBuffer) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Len()
}

func (l *limitedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

type VideoInfo struct {
	Width        int
	Height       int
	FPS          float64
	IsStillImage bool
}

type ffprobeOutput struct {
	Streams []struct {
		Width             int    `json:"width"`
		Height            int    `json:"height"`
		SampleAspectRatio string `json:"sample_aspect_ratio"`
		AvgFrameRate      string `json:"avg_frame_rate"`
		RFrameRate        string `json:"r_frame_rate"`
		NbFrames          string `json:"nb_frames"`
		SideDataList      []struct {
			Rotation int `json:"rotation"`
		} `json:"side_data_list"`
	} `json:"streams"`
	Format struct {
		FormatName string `json:"format_name"`
	} `json:"format"`
}

func ProbeVideo(ctx context.Context, path string) (VideoInfo, error) {
	ffprobePath, err := requireBinary("ffprobe", "required for video and extended image formats")
	if err != nil {
		return VideoInfo{}, err
	}

	cmd := exec.CommandContext(ctx, ffprobePath,
		"-v", "error",
		"-select_streams", "v:0",
		"-show_entries", "stream=width,height,sample_aspect_ratio,avg_frame_rate,r_frame_rate,nb_frames:stream_side_data=rotation:format=format_name",
		"-of", "json",
		ffmpegLocalPath(path),
	)
	var stdout bytes.Buffer
	stderr := newLimitedBuffer(maxStderrBytes)
	cmd.Stdout = &stdout
	cmd.Stderr = stderr

	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return VideoInfo{}, ctx.Err()
		}
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return VideoInfo{}, fmt.Errorf("ffprobe %s: %s", path, msg)
		}
		return VideoInfo{}, fmt.Errorf("ffprobe %s: %w", path, err)
	}

	var parsed ffprobeOutput
	if err := json.Unmarshal(stdout.Bytes(), &parsed); err != nil {
		return VideoInfo{}, fmt.Errorf("parse ffprobe output: %w", err)
	}
	if len(parsed.Streams) == 0 {
		return VideoInfo{}, fmt.Errorf("no video stream found in %s", path)
	}

	s := parsed.Streams[0]
	w, h := s.Width, s.Height
	if w <= 0 || h <= 0 {
		return VideoInfo{}, fmt.Errorf("invalid video dimensions %dx%d", w, h)
	}

	if sar := parseRatio(s.SampleAspectRatio, ":"); sar > 0 && math.Abs(sar-1.0) > 1e-3 {
		if scaled := int(math.Round(float64(w) * sar)); scaled > 0 {
			w = scaled
		}
	}

	for _, sd := range s.SideDataList {
		rot := sd.Rotation % 180
		if rot == 90 || rot == -90 {
			w, h = h, w
			break
		}
	}

	fps := parseRatio(s.AvgFrameRate, "/")
	if fps <= 0 || fps > 240 {
		fps = parseRatio(s.RFrameRate, "/")
	}
	if fps <= 0 || fps > 240 {
		fps = 24.0
	}

	still := isStillFormat(parsed.Format.FormatName) || strings.TrimSpace(s.NbFrames) == "1"

	return VideoInfo{
		Width:        w,
		Height:       h,
		FPS:          fps,
		IsStillImage: still,
	}, nil
}

func isStillFormat(formatName string) bool {
	for _, part := range strings.Split(formatName, ",") {
		p := strings.TrimSpace(part)
		if p == "image2" || strings.HasSuffix(p, "_pipe") {
			return true
		}
	}
	return false
}

func parseRatio(s, sep string) float64 {
	numStr, denStr, ok := strings.Cut(strings.TrimSpace(s), sep)
	if !ok {
		v, _ := strconv.ParseFloat(strings.TrimSpace(s), 64)
		return v
	}
	num, err1 := strconv.ParseFloat(numStr, 64)
	den, err2 := strconv.ParseFloat(denStr, 64)
	if err1 != nil || err2 != nil || den == 0 {
		return 0
	}
	return num / den
}

type VideoStreamOptions struct {
	TargetFPS float64
	StartSec  float64
	WhiteBG   bool
}

type VideoStream struct {
	cmd       *exec.Cmd
	cancel    context.CancelFunc
	stdout    io.ReadCloser
	stderr    *limitedBuffer
	frameSize int
	closed    bool
}

func OpenVideoStream(ctx context.Context, path string, dstW, dstH int, opts VideoStreamOptions) (*VideoStream, error) {
	if dstW <= 0 || dstH <= 0 {
		return nil, fmt.Errorf("invalid target frame dimensions %dx%d", dstW, dstH)
	}
	ffmpegPath, err := requireBinary("ffmpeg", "required for video playback")
	if err != nil {
		return nil, err
	}

	args := []string{"-hide_banner", "-v", "error"}
	if opts.StartSec > 0 {
		args = append(args, "-ss", fmt.Sprintf("%.6f", opts.StartSec))
	}
	args = append(args, "-i", ffmpegLocalPath(path), "-an", "-sn", "-dn")

	chain := make([]string, 0, 3)
	if opts.TargetFPS > 0 {
		chain = append(chain, fmt.Sprintf("fps=%.6g", opts.TargetFPS))
	}
	chain = append(chain, fmt.Sprintf("scale=%d:%d:flags=area", dstW, dstH), "format=rgba")

	bgColor := "black"
	if opts.WhiteBG {
		bgColor = "white"
	}
	fc := fmt.Sprintf("[0:v]%s,split[a][b];[a]drawbox=color=%s@1:t=fill[bg];[bg][b]overlay=format=auto,format=rgb24",
		strings.Join(chain, ","), bgColor)
	args = append(args, "-filter_complex", fc, "-f", "rawvideo", "pipe:1")

	streamCtx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(streamCtx, ffmpegPath, args...)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("create ffmpeg stdout pipe: %w", err)
	}

	vs := &VideoStream{
		cmd:       cmd,
		cancel:    cancel,
		stdout:    stdout,
		stderr:    newLimitedBuffer(maxStderrBytes),
		frameSize: dstW * dstH * 3,
	}
	cmd.Stderr = vs.stderr

	if err := cmd.Start(); err != nil {
		cancel()
		return nil, fmt.Errorf("start ffmpeg: %w", err)
	}
	return vs, nil
}

func (s *VideoStream) FrameSize() int {
	return s.frameSize
}

func (s *VideoStream) ReadFrame(dst []byte) error {
	if len(dst) < s.frameSize {
		return fmt.Errorf("frame buffer too small: got %d, need %d", len(dst), s.frameSize)
	}
	_, err := io.ReadFull(s.stdout, dst[:s.frameSize])
	if err == nil {
		return nil
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		waitErr := s.finish()
		if waitErr != nil && (!errors.Is(err, io.EOF) || s.stderr.Len() > 0) {
			return waitErr
		}
		return io.EOF
	}
	return err
}

func (s *VideoStream) finish() error {
	if s.closed {
		return nil
	}
	s.closed = true
	_ = s.stdout.Close()
	err := s.cmd.Wait()
	s.cancel()
	if err != nil && s.stderr.Len() > 0 {
		return fmt.Errorf("ffmpeg: %s", strings.TrimSpace(s.stderr.String()))
	}
	return err
}

func (s *VideoStream) Close() error {
	if s.closed {
		return nil
	}
	s.closed = true
	s.cancel()
	_ = s.stdout.Close()
	err := s.cmd.Wait()
	if err != nil && s.stderr.Len() > 0 {
		return fmt.Errorf("ffmpeg: %s", strings.TrimSpace(s.stderr.String()))
	}
	return nil
}

type VideoWriter struct {
	cmd       *exec.Cmd
	cancel    context.CancelFunc
	stdin     io.WriteCloser
	stderr    *limitedBuffer
	frameSize int
	closed    bool
}

func OpenVideoWriter(ctx context.Context, outPath, audioSourcePath string, width, height int, fps float64) (*VideoWriter, error) {
	if width <= 0 || height <= 0 || fps <= 0 {
		return nil, fmt.Errorf("invalid video export parameters %dx%d @ %.2f fps", width, height, fps)
	}
	ffmpegPath, err := requireBinary("ffmpeg", "required for video export")
	if err != nil {
		return nil, err
	}

	ext := strings.ToLower(filepath.Ext(outPath))
	args := []string{
		"-hide_banner",
		"-v", "error",
		"-y",
		"-f", "rawvideo",
		"-pix_fmt", "rgb24",
		"-s", fmt.Sprintf("%dx%d", width, height),
		"-r", fmt.Sprintf("%.6g", fps),
		"-i", "pipe:0",
	}

	withAudio := audioSourcePath != "" && ext != ".gif"
	if withAudio {
		args = append(args, "-i", ffmpegLocalPath(audioSourcePath), "-map", "0:v:0", "-map", "1:a?")
	}

	if ext == ".gif" {
		args = append(args, "-vf", "split[s0][s1];[s0]palettegen[p];[s1][p]paletteuse")
	} else {
		args = append(args, "-pix_fmt", "yuv420p")
		if ext == ".mp4" || ext == ".mov" {
			args = append(args, "-movflags", "+faststart")
		}
		if withAudio {
			args = append(args, "-shortest")
		}
	}

	args = append(args, ffmpegLocalPath(outPath))

	writeCtx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(writeCtx, ffmpegPath, args...)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("create ffmpeg stdin pipe: %w", err)
	}

	vw := &VideoWriter{
		cmd:       cmd,
		cancel:    cancel,
		stdin:     stdin,
		stderr:    newLimitedBuffer(maxStderrBytes),
		frameSize: width * height * 3,
	}
	cmd.Stderr = vw.stderr

	if err := cmd.Start(); err != nil {
		cancel()
		return nil, fmt.Errorf("start ffmpeg encoder: %w", err)
	}
	return vw, nil
}

func (w *VideoWriter) WriteFrame(rgb []byte) error {
	if len(rgb) < w.frameSize {
		return fmt.Errorf("video frame buffer too short: got %d, need %d", len(rgb), w.frameSize)
	}
	_, err := w.stdin.Write(rgb[:w.frameSize])
	if err == nil {
		return nil
	}
	if !w.closed {
		w.closed = true
		_ = w.stdin.Close()
		_ = w.cmd.Wait()
		w.cancel()
	}
	if w.stderr.Len() > 0 {
		return fmt.Errorf("ffmpeg encoder: %s", strings.TrimSpace(w.stderr.String()))
	}
	return err
}

func (w *VideoWriter) Close() error {
	if w.closed {
		return nil
	}
	w.closed = true
	_ = w.stdin.Close()
	err := w.cmd.Wait()
	w.cancel()
	if err != nil && w.stderr.Len() > 0 {
		return fmt.Errorf("ffmpeg encoder: %s", strings.TrimSpace(w.stderr.String()))
	}
	return err
}

func (w *VideoWriter) Abort() {
	if w.closed {
		return
	}
	w.closed = true
	w.cancel()
	_ = w.stdin.Close()
	_ = w.cmd.Wait()
}
