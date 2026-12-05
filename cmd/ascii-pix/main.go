package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"golang.org/x/term"

	"ascii-pix/internal/ascii"
	"ascii-pix/internal/media"
)

const rasterAspect = float64(ascii.RasterGlyphW) / float64(ascii.RasterGlyphH)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "ascii-pix:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	cfg, err := parseFlags(args)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return convert(ctx, cfg)
}

func convert(ctx context.Context, cfg config) error {
	if cfg.input == "-" {
		tmpPath, err := spoolReader(os.Stdin)
		if err != nil {
			return err
		}
		defer os.Remove(tmpPath)
		cfg.input = tmpPath
	}

	info, err := media.Probe(ctx, cfg.input)
	if err != nil {
		return err
	}

	return runImage(ctx, cfg, info, ascii.NewRenderer(ascii.Options{Charset: cfg.charset}))
}

func spoolReader(r io.Reader) (string, error) {
	f, err := os.CreateTemp("", "ascii-pix-stdin-*")
	if err != nil {
		return "", err
	}
	_, err = io.Copy(f, r)
	if err = errors.Join(err, f.Close()); err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

func runImage(ctx context.Context, cfg config, info media.Info, renderer *ascii.Renderer) error {
	exportImage := cfg.output != "" && media.IsImageExportExt(cfg.output)
	if exportImage {
		cfg.aspect = rasterAspect
	}

	reqCols := cfg.width
	if reqCols <= 0 && cfg.height <= 0 && cfg.output == "" {
		reqCols = terminalCols()
	}
	cols, rows := ascii.OutputGrid(info.Width, info.Height, reqCols, cfg.height, 0, cfg.aspect)
	w, h := cols*ascii.CellSubW, rows*ascii.CellSubH

	rgb, err := media.DecodeFrame(ctx, cfg.input, w, h)
	if err != nil {
		return err
	}
	frame := ascii.Frame{Width: w, Height: h, RGB: rgb}

	if exportImage {
		return media.SaveImage(cfg.output, renderer.RenderImage(frame))
	}
	return writeOutput(cfg.output, func(out io.Writer) error {
		return renderer.Render(out, frame)
	})
}

func terminalCols() int {
	if tw, _, err := term.GetSize(int(os.Stdout.Fd())); err == nil {
		return tw
	}
	return 0
}

func writeOutput(path string, fn func(io.Writer) error) error {
	if path == "" {
		return fn(os.Stdout)
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	return errors.Join(fn(f), f.Close())
}
