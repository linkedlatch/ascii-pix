package main

import (
	"flag"
	"fmt"
	"io"
	"os"
)

const defaultAspect = 0.5

type config struct {
	input   string
	output  string
	width   int
	height  int
	aspect  float64
	charset string
}

func printUsage(w io.Writer) {
	fmt.Fprintf(w, `Usage: ascii-pix [options] FILE

Convert an image to monochrome ASCII art by matching each cell's brightness
to a character's ink coverage. Use - as FILE for stdin.

Options:
  -W, --width N        width in characters (default: terminal width, or 100)
  -H, --height N       height in rows (default: keep aspect ratio)
  -o, --out FILE       save to FILE; .png and .jpg save an image, anything
                       else saves text
      --chars SET      characters to draw with (default: all printable ASCII)
      --aspect N       width-to-height ratio of your terminal font (default: %.1f)
  -h, --help           show this help

Examples:
  ascii-pix photo.jpg
  ascii-pix -W 120 photo.png
  cat photo.jpg | ascii-pix -
  ascii-pix -W 120 -o art.png photo.png
`, defaultAspect)
}

func parseFlags(args []string) (config, error) {
	var cfg config
	flags := newFlagSet(&cfg)

	positionals := parseArgs(flags, args)
	if len(positionals) != 1 {
		flags.Usage()
		os.Exit(2)
	}
	cfg.input = positionals[0]
	return cfg, nil
}

func newFlagSet(cfg *config) *flag.FlagSet {
	flags := flag.NewFlagSet("ascii-pix", flag.ExitOnError)
	flags.Usage = func() { printUsage(flags.Output()) }
	flags.IntVar(&cfg.width, "width", 0, "")
	flags.IntVar(&cfg.width, "W", 0, "")
	flags.IntVar(&cfg.height, "height", 0, "")
	flags.IntVar(&cfg.height, "H", 0, "")
	flags.StringVar(&cfg.output, "out", "", "")
	flags.StringVar(&cfg.output, "o", "", "")
	flags.StringVar(&cfg.charset, "chars", "", "")
	flags.Float64Var(&cfg.aspect, "aspect", defaultAspect, "")
	return flags
}

func parseArgs(flags *flag.FlagSet, args []string) []string {
	var positionals []string
	rem := args
	for len(rem) > 0 {
		if rem[0] == "-" {
			positionals = append(positionals, "-")
			rem = rem[1:]
			continue
		}
		_ = flags.Parse(rem)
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
	return positionals
}
