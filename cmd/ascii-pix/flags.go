package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"ascii-pix/internal/ascii"
	"ascii-pix/internal/media"
)

const defaultAspect = 0.5

type config struct {
	input       string
	output      string
	width       int
	height      int
	aspect      float64
	color       ascii.ColorMode
	contrast    float64
	directional float64
	invert      bool
	charset     string
	fps         float64
	loop        bool
	workers     int
}

func printUsage(w io.Writer) {
	defaults := ascii.DefaultOptions()
	fmt.Fprintf(w, `Usage: ascii-pix [options] FILE

Convert an image or video to ASCII art, matching glyph shapes with
Alex Harri's shape-vector method. Use - as FILE to read from stdin.

Output:
  -w, --width N        width in characters (default: terminal width, or 100)
      --height N       height in rows (default: keep aspect ratio)
  -o, --out FILE       save to FILE; the extension picks the format:
                         .txt                             text
                         .png .jpg                        image
                         .mp4 .mov .mkv .webm .avi .gif   video

Color and look:
  -c                   turn on color (same as --color auto)
      --color MODE     auto, truecolor, ansi256, or none (default: none)
  -i, --invert         invert brightness for light terminal backgrounds
      --contrast N     stroke sharpness; higher is crisper (default: %.1f, 1 = off)
      --edge N         edge sharpening; reduces halos at borders (default: %.1f, 1 = off)
      --chars SET      characters to draw with (default: all printable ASCII)

Video:
      --fps N          playback frame rate (default: source rate, up to 60)
      --loop           loop playback until interrupted

Advanced:
      --aspect N       width-to-height ratio of your terminal font (default: %.1f)
      --workers N      parallel workers (default: number of CPUs)
  -h, --help           show this help

Examples:
  ascii-pix photo.jpg
  ascii-pix -c -w 120 photo.png
  ascii-pix -c clip.mp4
  cat photo.jpg | ascii-pix --color ansi256 -
  ascii-pix -c -o art.mp4 clip.mp4
`, defaults.Contrast, defaults.Directional, defaultAspect)
}

func parseFlags(args []string) (config, error) {
	var cfg config
	var colorMode string
	var colorOn bool
	flags := newFlagSet(&cfg, &colorMode, &colorOn)

	positionals, err := parseArgs(flags, args)
	if err != nil {
		return config{}, err
	}
	if cfg.color, err = resolveColor(colorMode, colorOn); err != nil {
		return config{}, err
	}
	if cfg.input, err = singleInput(positionals, colorOn); err != nil {
		return config{}, err
	}
	if err := validate(cfg); err != nil {
		return config{}, err
	}
	return cfg, nil
}

func newFlagSet(cfg *config, colorMode *string, colorOn *bool) *flag.FlagSet {
	defaults := ascii.DefaultOptions()
	flags := flag.NewFlagSet("ascii-pix", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.Usage = func() {}
	flags.IntVar(&cfg.width, "width", 0, "")
	flags.IntVar(&cfg.width, "w", 0, "")
	flags.IntVar(&cfg.height, "height", 0, "")
	flags.StringVar(&cfg.output, "out", "", "")
	flags.StringVar(&cfg.output, "o", "", "")
	flags.BoolVar(colorOn, "c", false, "")
	flags.StringVar(colorMode, "color", "", "")
	flags.BoolVar(&cfg.invert, "invert", defaults.Invert, "")
	flags.BoolVar(&cfg.invert, "i", defaults.Invert, "")
	flags.Float64Var(&cfg.contrast, "contrast", defaults.Contrast, "")
	flags.Float64Var(&cfg.directional, "edge", defaults.Directional, "")
	flags.StringVar(&cfg.charset, "chars", "", "")
	flags.Float64Var(&cfg.fps, "fps", 0, "")
	flags.BoolVar(&cfg.loop, "loop", false, "")
	flags.Float64Var(&cfg.aspect, "aspect", defaultAspect, "")
	flags.IntVar(&cfg.workers, "workers", defaults.Workers, "")
	return flags
}

func parseArgs(flags *flag.FlagSet, args []string) ([]string, error) {
	var positionals []string
	rem := args
	for len(rem) > 0 {
		if rem[0] == "-" {
			positionals = append(positionals, "-")
			rem = rem[1:]
			continue
		}
		if err := flags.Parse(rem); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				printUsage(os.Stdout)
				return nil, flag.ErrHelp
			}
			return nil, flagError(flags, err)
		}
		rest := flags.Args()
		if len(rest) == 0 {
			break
		}
		if len(rem) > len(rest) && rem[len(rem)-len(rest)-1] == "--" {
			positionals = append(positionals, rest...)
			break
		}
		positionals = append(positionals, rest[0])
		rem = rest[1:]
	}
	return positionals, nil
}

func singleInput(positionals []string, colorOn bool) (string, error) {
	switch {
	case len(positionals) == 0:
		return "", usageErrorf("missing input file")
	case len(positionals) == 1:
		return positionals[0], nil
	}
	if colorOn {
		for _, p := range positionals {
			if isColorMode(p) {
				return "", usageErrorf("-c takes no value; use --color %s", p)
			}
		}
	}
	return "", usageErrorf("too many inputs: %s (expected one file)", strings.Join(positionals, ", "))
}

func validate(cfg config) error {
	if err := ascii.ValidateCharset(cfg.charset); err != nil {
		return usageErrorf("--chars %v", err)
	}
	switch {
	case cfg.width < 0:
		return usageErrorf("--width must be 0 or greater (got %d)", cfg.width)
	case cfg.height < 0:
		return usageErrorf("--height must be 0 or greater (got %d)", cfg.height)
	case !isFiniteFloat(cfg.aspect) || cfg.aspect <= 0:
		return usageErrorf("--aspect must be greater than 0 (got %g)", cfg.aspect)
	case !isFiniteFloat(cfg.contrast) || cfg.contrast < 1.0:
		return usageErrorf("--contrast must be 1.0 or greater (got %g)", cfg.contrast)
	case !isFiniteFloat(cfg.directional) || cfg.directional < 1.0:
		return usageErrorf("--edge must be 1.0 or greater (got %g)", cfg.directional)
	case !isFiniteFloat(cfg.fps) || cfg.fps < 0 || (cfg.fps > 0 && (cfg.fps < 0.01 || cfg.fps > 240)):
		return usageErrorf("--fps must be 0 (source rate) or between 0.01 and 240 (got %g)", cfg.fps)
	case cfg.workers < 0:
		return usageErrorf("--workers must be 0 or greater (got %d)", cfg.workers)
	case cfg.output != "" && !isSupportedOutput(cfg.output):
		ext := strings.ToLower(filepath.Ext(cfg.output))
		if ext == "" {
			return usageErrorf("--out %s needs a supported extension: .txt (text), .png .jpg (image), or .mp4 .mov .mkv .webm .avi .gif (video)", cfg.output)
		}
		return usageErrorf("--out cannot save %s files; use .txt (text), .png .jpg (image), or .mp4 .mov .mkv .webm .avi .gif (video)", ext)
	}
	return nil
}

func isSupportedOutput(path string) bool {
	return media.IsTextExportExt(path) || media.IsImageExportExt(path) || media.IsVideoExportExt(path)
}

var invalidValueRe = regexp.MustCompile(`^invalid (?:boolean )?value (".*") for (?:flag )?-([^:]+): `)

func flagError(flags *flag.FlagSet, err error) error {
	msg := err.Error()
	if name, ok := strings.CutPrefix(msg, "flag provided but not defined: -"); ok {
		return usageErrorf("unknown option %s", optionName(name))
	}
	if name, ok := strings.CutPrefix(msg, "flag needs an argument: -"); ok {
		return usageErrorf("%s needs a value", optionName(name))
	}
	if m := invalidValueRe.FindStringSubmatch(msg); m != nil {
		want := "a valid value"
		if f := flags.Lookup(m[2]); f != nil {
			switch f.Value.(flag.Getter).Get().(type) {
			case int:
				want = "a whole number"
			case float64:
				want = "a number"
			case bool:
				want = "true or false"
			}
		}
		return usageErrorf("invalid %s %s: must be %s", optionName(m[2]), m[1], want)
	}
	return usageErrorf("%s", msg)
}

func optionName(name string) string {
	if len(name) == 1 {
		return "-" + name
	}
	return "--" + name
}

func isColorMode(s string) bool {
	switch s {
	case "auto", "truecolor", "ansi256", "none":
		return true
	}
	return false
}

func resolveColor(mode string, on bool) (ascii.ColorMode, error) {
	if mode == "" && on {
		mode = "auto"
	}
	if mode == "auto" {
		switch os.Getenv("COLORTERM") {
		case "truecolor", "24bit":
			return ascii.ColorTrue, nil
		}
		return ascii.ColorANSI256, nil
	}
	m, err := ascii.ParseColorMode(mode)
	if err != nil {
		hint := ""
		if strings.ContainsAny(mode, "./") {
			hint = "; to just turn color on, use -c"
		}
		return 0, usageErrorf("invalid --color %q: must be auto, truecolor, ansi256, or none%s", mode, hint)
	}
	return m, nil
}

func isFiniteFloat(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}
