package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"

	"golang.org/x/term"

	"ascii-pix/internal/ascii"
	"ascii-pix/internal/media"
)

func main() {
	os.Exit(exitCode(run(os.Args[1:]), os.Stderr))
}

func run(args []string) error {
	cfg, err := parseFlags(args)
	if err != nil {
		return err
	}

	ctx, stop := signalContext()
	defer stop()

	err = convert(ctx, cfg)
	var serr *signalError
	if errors.As(context.Cause(ctx), &serr) {
		return serr
	}
	return err
}

func signalContext() (context.Context, func()) {
	ctx, cancel := context.WithCancelCause(context.Background())
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, shutdownSignals()...)
	go func() {
		select {
		case sig := <-sigCh:
			signal.Stop(sigCh)
			cancel(&signalError{sig})
		case <-ctx.Done():
		}
	}()
	return ctx, func() {
		signal.Stop(sigCh)
		cancel(nil)
	}
}

func convert(ctx context.Context, cfg config) (retErr error) {
	if cfg.input == "-" {
		tmpPath, cleanup, err := spoolStdin()
		if err != nil {
			return err
		}
		defer cleanup()
		cfg.input = tmpPath
		defer func() {
			if retErr != nil {
				retErr = errors.New(strings.ReplaceAll(cleanPathError(retErr).Error(), tmpPath, "stdin"))
			}
		}()
	} else if cfg.output != "" {
		if err := ensureDistinctOutput(cfg.input, cfg.output); err != nil {
			return err
		}
	}

	kind, err := media.DetectKind(ctx, cfg.input)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}

	renderer := ascii.NewRenderer(ascii.Options{
		Color:       cfg.color,
		Charset:     cfg.charset,
		Contrast:    cfg.contrast,
		Directional: cfg.directional,
		Invert:      cfg.invert,
		Workers:     cfg.workers,
	})

	var runErr error
	if kind == media.KindImage {
		runErr = runImage(ctx, cfg, renderer)
	} else {
		runErr = runVideo(ctx, cfg, renderer)
	}
	if isBrokenPipe(runErr) {
		return nil
	}
	return runErr
}

func spoolStdin() (string, func(), error) {
	if term.IsTerminal(int(os.Stdin.Fd())) {
		return "", nil, errors.New("stdin is a terminal; pipe an image or video into '-'")
	}
	return spoolReader(os.Stdin)
}

func spoolReader(r io.Reader) (string, func(), error) {
	f, err := os.CreateTemp("", "ascii-pix-stdin-*")
	if err != nil {
		return "", nil, fmt.Errorf("create temp file for stdin: %w", err)
	}
	tmpPath := f.Name()
	n, err := io.Copy(f, r)
	if err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return "", nil, fmt.Errorf("read stdin: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", nil, fmt.Errorf("close stdin temp file: %w", err)
	}
	if n == 0 {
		_ = os.Remove(tmpPath)
		return "", nil, errors.New("stdin: no data received")
	}
	return tmpPath, func() { _ = os.Remove(tmpPath) }, nil
}

func ensureDistinctOutput(inputPath, outputPath string) error {
	inInfo, err := os.Stat(inputPath)
	if err != nil {
		return nil
	}
	outInfo, err := os.Stat(outputPath)
	if err != nil {
		return nil
	}
	if os.SameFile(inInfo, outInfo) {
		return usageErrorf("--out %s is the same file as the input", outputPath)
	}
	return nil
}

func runImage(ctx context.Context, cfg config, renderer *ascii.Renderer) (retErr error) {
	if cfg.output != "" && media.IsVideoExportExt(cfg.output) {
		return fmt.Errorf("cannot save a still image as video (%s); use .png or .jpg", cfg.output)
	}
	if ignored := videoOnlyOptions(cfg); len(ignored) > 0 {
		fmt.Fprintf(os.Stderr, "ascii-pix: warning: ignoring %s for a still image\n", strings.Join(ignored, ", "))
	}

	img, err := media.DecodeImage(ctx, cfg.input)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}

	bounds := img.Bounds()
	reqCols := cfg.width
	if reqCols <= 0 && cfg.height <= 0 {
		reqCols = defaultCols(cfg.output)
	}

	cols, rows, err := ascii.OutputGrid(bounds.Dx(), bounds.Dy(), reqCols, cfg.height, 0, cfg.aspect)
	if err != nil {
		return sizeHint(err)
	}

	bg := ascii.RGB{R: 0, G: 0, B: 0}
	if cfg.invert {
		bg = ascii.RGB{R: 255, G: 255, B: 255}
	}
	frame := ascii.ResampleImage(img, cols*ascii.CellSubW, rows*ascii.CellSubH, bg)

	if cfg.output != "" && media.IsImageExportExt(cfg.output) {
		outImg, err := renderer.RenderImage(frame)
		if err != nil {
			return err
		}
		return media.SaveImage(cfg.output, outImg)
	}

	var buf bytes.Buffer
	if err := renderer.Render(frame, &buf); err != nil {
		return err
	}

	out, cleanup, err := openOutput(cfg.output)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := cleanup(); cerr != nil && retErr == nil {
			retErr = cerr
		}
	}()

	_, err = out.Write(buf.Bytes())
	return err
}

func videoOnlyOptions(cfg config) []string {
	var names []string
	if cfg.fps > 0 {
		names = append(names, "--fps")
	}
	if cfg.loop {
		names = append(names, "--loop")
	}
	return names
}

func runVideo(ctx context.Context, cfg config, renderer *ascii.Renderer) (retErr error) {
	info, err := media.ProbeVideo(ctx, cfg.input)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}

	playFPS := info.FPS
	if cfg.fps > 0 {
		playFPS = cfg.fps
	} else if playFPS > 60 {
		playFPS = 60
	}

	if cfg.output != "" && media.IsImageExportExt(cfg.output) {
		return exportVideoSnapshot(ctx, cfg, info, playFPS, renderer)
	}
	if cfg.output != "" && media.IsVideoExportExt(cfg.output) {
		return exportVideoFile(ctx, cfg, info, playFPS, renderer)
	}

	isTTY := cfg.output == "" && term.IsTerminal(int(os.Stdout.Fd()))
	cols, rows, err := videoGrid(cfg, info, isTTY)
	if err != nil {
		return err
	}
	dstW := cols * ascii.CellSubW
	dstH := rows * ascii.CellSubH
	frameInterval := time.Duration(float64(time.Second) / playFPS)

	out, cleanup, err := openOutput(cfg.output)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := cleanup(); cerr != nil && retErr == nil {
			retErr = cerr
		}
	}()

	var sigs *termSignals
	if isTTY {
		sigs = watchTerminalSignals()
		defer sigs.stop()
		_, _ = io.WriteString(out, "\x1b[?1049h\x1b[?25l\x1b[2J")
		defer func() {
			_, _ = io.WriteString(out, "\x1b[0m\x1b[?25h\x1b[?1049l")
		}()
	}

	rawBuf := make([]byte, dstW*dstH*3)
	var renderBuf bytes.Buffer
	var screenBuf bytes.Buffer
	totalRendered := 0

	for {
		if ctx.Err() != nil {
			return nil
		}

		stream, err := media.OpenVideoStream(ctx, cfg.input, dstW, dstH, media.VideoStreamOptions{
			TargetFPS: playFPS,
			WhiteBG:   cfg.invert,
		})
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}

		passStart := time.Now()
		passFrames := 0
		drawnInPass := 0

		for {
			if ctx.Err() != nil {
				_ = stream.Close()
				return nil
			}

			if isTTY && sigs != nil {
				select {
				case <-sigs.tstp:
					pausedAt := time.Now()
					_, _ = io.WriteString(out, "\x1b[0m\x1b[?25h\x1b[?1049l")
					if !sigs.suspendAndResume(ctx) {
						_ = stream.Close()
						return nil
					}
					_, _ = io.WriteString(out, "\x1b[?1049h\x1b[?25l\x1b[2J")
					passStart = passStart.Add(time.Since(pausedAt))
				default:
				}

				resized := false
				for {
					select {
					case <-sigs.winch:
						resized = true
					default:
						goto doneDrainWinch
					}
				}
			doneDrainWinch:
				if resized && (cfg.width <= 0 || cfg.height <= 0) {
					if newCols, newRows, gErr := videoGrid(cfg, info, true); gErr == nil && (newCols != cols || newRows != rows) {
						_ = stream.Close()
						cols, rows = newCols, newRows
						dstW, dstH = cols*ascii.CellSubW, rows*ascii.CellSubH
						rawBuf = make([]byte, dstW*dstH*3)
						_, _ = io.WriteString(out, "\x1b[2J")
						stream, err = media.OpenVideoStream(ctx, cfg.input, dstW, dstH, media.VideoStreamOptions{
							TargetFPS: playFPS,
							StartSec:  float64(passFrames) / playFPS,
							WhiteBG:   cfg.invert,
						})
						if err != nil {
							if ctx.Err() != nil {
								return nil
							}
							return err
						}
						passStart = time.Now().Add(-time.Duration(passFrames) * frameInterval)
					}
				}
			}

			err := stream.ReadFrame(rawBuf)
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				_ = stream.Close()
				if ctx.Err() != nil {
					return nil
				}
				return err
			}

			if isTTY {
				passFrames++
				totalRendered++

				deadline := passStart.Add(time.Duration(passFrames) * frameInterval)
				if drawnInPass > 0 && time.Now().After(deadline.Add(frameInterval)) {
					continue
				}

				renderBuf.Reset()
				frame := ascii.Frame{Width: dstW, Height: dstH, RGB: rawBuf}
				if err := renderer.Render(frame, &renderBuf); err != nil {
					_ = stream.Close()
					return err
				}

				screenBuf.Reset()
				screenBuf.WriteString("\x1b[?2026h\x1b[H")
				data := renderBuf.Bytes()
				if len(data) > 0 && data[len(data)-1] == '\n' {
					data = data[:len(data)-1]
				}
				screenBuf.Write(data)
				screenBuf.WriteString("\x1b[?2026l")

				if _, err := out.Write(screenBuf.Bytes()); err != nil {
					_ = stream.Close()
					return err
				}
				drawnInPass++

				if wait := time.Until(deadline); wait > 0 {
					if !sleepContext(ctx, wait, sigs, out, &passStart) {
						_ = stream.Close()
						return nil
					}
				}
			} else {
				renderBuf.Reset()
				frame := ascii.Frame{Width: dstW, Height: dstH, RGB: rawBuf}
				if err := renderer.Render(frame, &renderBuf); err != nil {
					_ = stream.Close()
					return err
				}
				if totalRendered > 0 {
					if _, err := out.Write([]byte{'\n'}); err != nil {
						_ = stream.Close()
						return err
					}
				}
				if _, err := out.Write(renderBuf.Bytes()); err != nil {
					_ = stream.Close()
					return err
				}
				passFrames++
				totalRendered++
			}
		}

		_ = stream.Close()
		if ctx.Err() != nil || !cfg.loop || passFrames == 0 {
			break
		}
	}

	return nil
}

func videoGrid(cfg config, info media.VideoInfo, isTTY bool) (cols, rows int, err error) {
	reqCols := cfg.width
	maxRows := 0
	if isTTY {
		if tw, th, tErr := term.GetSize(int(os.Stdout.Fd())); tErr == nil && tw > 0 && th > 0 {
			if reqCols <= 0 && cfg.height <= 0 {
				reqCols = tw
			}
			if cfg.height <= 0 {
				maxRows = th
			}
		}
	}
	if reqCols <= 0 && cfg.height <= 0 {
		reqCols = 100
	}
	cols, rows, err = ascii.OutputGrid(info.Width, info.Height, reqCols, cfg.height, maxRows, cfg.aspect)
	return cols, rows, sizeHint(err)
}

func exportVideoSnapshot(ctx context.Context, cfg config, info media.VideoInfo, playFPS float64, renderer *ascii.Renderer) error {
	cols, rows, err := videoGrid(cfg, info, false)
	if err != nil {
		return err
	}
	dstW, dstH := cols*ascii.CellSubW, rows*ascii.CellSubH
	stream, err := media.OpenVideoStream(ctx, cfg.input, dstW, dstH, media.VideoStreamOptions{
		TargetFPS: playFPS,
		WhiteBG:   cfg.invert,
	})
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	defer stream.Close()

	rawBuf := make([]byte, dstW*dstH*3)
	if err := stream.ReadFrame(rawBuf); err != nil {
		if ctx.Err() != nil {
			return nil
		}
		if errors.Is(err, io.EOF) {
			return errors.New("no decodable video frames")
		}
		return err
	}
	outImg, err := renderer.RenderImage(ascii.Frame{Width: dstW, Height: dstH, RGB: rawBuf})
	if err != nil {
		return err
	}
	return media.SaveImage(cfg.output, outImg)
}

func exportVideoFile(ctx context.Context, cfg config, info media.VideoInfo, playFPS float64, renderer *ascii.Renderer) error {
	cols, rows, err := videoGrid(cfg, info, false)
	if err != nil {
		return err
	}
	dstW, dstH := cols*ascii.CellSubW, rows*ascii.CellSubH
	outW, outH := ascii.RasterDimensions(cols, rows, true)

	stream, err := media.OpenVideoStream(ctx, cfg.input, dstW, dstH, media.VideoStreamOptions{
		TargetFPS: playFPS,
		WhiteBG:   cfg.invert,
	})
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	defer stream.Close()

	writer, err := media.OpenVideoWriter(ctx, cfg.output, cfg.input, outW, outH, playFPS)
	if err != nil {
		return err
	}

	rawBuf := make([]byte, dstW*dstH*3)
	rasterBuf := make([]byte, outW*outH*3)

	for {
		if ctx.Err() != nil {
			writer.Abort()
			_ = os.Remove(cfg.output)
			return nil
		}

		err := stream.ReadFrame(rawBuf)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			writer.Abort()
			_ = os.Remove(cfg.output)
			if ctx.Err() != nil {
				return nil
			}
			return err
		}

		if err := renderer.RenderRGB24(ascii.Frame{Width: dstW, Height: dstH, RGB: rawBuf}, rasterBuf, outW, outH); err != nil {
			writer.Abort()
			_ = os.Remove(cfg.output)
			return err
		}
		if err := writer.WriteFrame(rasterBuf); err != nil {
			writer.Abort()
			_ = os.Remove(cfg.output)
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
	}

	if ctx.Err() != nil {
		writer.Abort()
		_ = os.Remove(cfg.output)
		return nil
	}
	if err := writer.Close(); err != nil {
		_ = os.Remove(cfg.output)
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	return nil
}

func defaultCols(outputPath string) int {
	if outputPath == "" && term.IsTerminal(int(os.Stdout.Fd())) {
		if tw, _, err := term.GetSize(int(os.Stdout.Fd())); err == nil && tw > 0 {
			return tw
		}
	}
	return 100
}

func openOutput(path string) (io.Writer, func() error, error) {
	if path == "" {
		return os.Stdout, func() error { return nil }, nil
	}
	f, err := os.Create(path)
	if err != nil {
		return nil, nil, err
	}
	return f, f.Close, nil
}

func sleepContext(ctx context.Context, d time.Duration, sigs *termSignals, out io.Writer, passStart *time.Time) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	var tstpCh <-chan os.Signal
	var winchCh <-chan os.Signal
	if sigs != nil {
		tstpCh = sigs.tstp
		winchCh = sigs.winch
	}
	select {
	case <-ctx.Done():
		return false
	case <-tstpCh:
		pausedAt := time.Now()
		_, _ = io.WriteString(out, "\x1b[0m\x1b[?25h\x1b[?1049l")
		if !sigs.suspendAndResume(ctx) {
			return false
		}
		_, _ = io.WriteString(out, "\x1b[?1049h\x1b[?25l\x1b[2J")
		*passStart = passStart.Add(time.Since(pausedAt))
		return true
	case <-winchCh:
		sigs.requeueWinch()
		return true
	case <-timer.C:
		return true
	}
}
