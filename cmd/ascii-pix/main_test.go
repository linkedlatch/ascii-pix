package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"ascii-pix/internal/ascii"
	"ascii-pix/internal/media"
)

func TestParseFlagsShortAndLongNames(t *testing.T) {
	cases := []struct {
		args []string
		want config
	}{
		{[]string{"-w", "80", "-o", "out.txt", "-i", "a.png"}, config{width: 80, output: "out.txt", invert: true}},
		{[]string{"--width", "80", "--out", "out.txt", "--invert", "a.png"}, config{width: 80, output: "out.txt", invert: true}},
		{[]string{"-width", "80", "a.png", "--width=40"}, config{width: 40}},
		{[]string{"--width", "20", "-w", "60", "a.png"}, config{width: 60}},
	}
	for _, c := range cases {
		cfg, err := parseFlags(c.args)
		if err != nil {
			t.Errorf("parseFlags(%v): %v", c.args, err)
			continue
		}
		if cfg.input != "a.png" || cfg.width != c.want.width || cfg.output != c.want.output || cfg.invert != c.want.invert {
			t.Errorf("parseFlags(%v) = %+v, want width=%d out=%q invert=%v", c.args, cfg, c.want.width, c.want.output, c.want.invert)
		}
	}
}

func TestParseFlagsColor(t *testing.T) {
	cases := []struct {
		colorterm string
		args      []string
		want      ascii.ColorMode
	}{
		{"truecolor", []string{"a.png"}, ascii.ColorNone},
		{"truecolor", []string{"-c", "a.png"}, ascii.ColorTrue},
		{"24bit", []string{"-c", "a.png"}, ascii.ColorTrue},
		{"", []string{"-c", "a.png"}, ascii.ColorANSI256},
		{"", []string{"--color", "auto", "a.png"}, ascii.ColorANSI256},
		{"", []string{"--color", "truecolor", "a.png"}, ascii.ColorTrue},
		{"", []string{"--color=ansi256", "a.png"}, ascii.ColorANSI256},
		{"truecolor", []string{"-c", "--color", "ansi256", "a.png"}, ascii.ColorANSI256},
		{"truecolor", []string{"--color", "none", "-c", "a.png"}, ascii.ColorNone},
	}
	for _, c := range cases {
		t.Setenv("COLORTERM", c.colorterm)
		cfg, err := parseFlags(c.args)
		if err != nil {
			t.Errorf("COLORTERM=%q parseFlags(%v): %v", c.colorterm, c.args, err)
			continue
		}
		if cfg.color != c.want {
			t.Errorf("COLORTERM=%q parseFlags(%v) color = %v, want %v", c.colorterm, c.args, cfg.color, c.want)
		}
	}
}

func TestParseFlagsUsageMessages(t *testing.T) {
	cases := []struct {
		args []string
		want string
	}{
		{nil, "missing input file"},
		{[]string{"a.png", "b.png"}, "too many inputs: a.png, b.png (expected one file)"},
		{[]string{"--bogus", "a.png"}, "unknown option --bogus"},
		{[]string{"-x", "a.png"}, "unknown option -x"},
		{[]string{"a.png", "--width"}, "--width needs a value"},
		{[]string{"--width", "abc", "a.png"}, `invalid --width "abc": must be a whole number`},
		{[]string{"--fps", "fast", "a.mp4"}, `invalid --fps "fast": must be a number`},
		{[]string{"-i=maybe", "a.png"}, `invalid -i "maybe": must be true or false`},
		{[]string{"--width", "-3", "a.png"}, "--width must be 0 or greater (got -3)"},
		{[]string{"--contrast", "0.5", "a.png"}, "--contrast must be 1.0 or greater (got 0.5)"},
		{[]string{"--color", "rgb", "a.png"}, `invalid --color "rgb": must be auto, truecolor, ansi256, or none`},
		{[]string{"--color", "a.png"}, `invalid --color "a.png": must be auto, truecolor, ansi256, or none; to just turn color on, use -c`},
		{[]string{"-c", "ansi256", "a.png"}, "-c takes no value; use --color ansi256"},
		{[]string{"--out", "art.webp", "a.png"}, "--out cannot save .webp files"},
		{[]string{"--out", "art.ans", "a.png"}, "--out cannot save .ans files"},
		{[]string{"--out", "art", "a.png"}, "--out art needs a supported extension"},
		{[]string{"--max-frames", "5", "a.mp4"}, "unknown option --max-frames"},
		{[]string{"--chars", "é", "a.png"}, "--chars must contain only printable ASCII characters"},
	}
	for _, c := range cases {
		_, err := parseFlags(c.args)
		var uerr *usageError
		if !errors.As(err, &uerr) {
			t.Errorf("parseFlags(%v) = %v, want usage error", c.args, err)
			continue
		}
		if !strings.HasPrefix(err.Error(), c.want) {
			t.Errorf("parseFlags(%v) = %q, want prefix %q", c.args, err, c.want)
		}
	}
}

func TestParseFlagsAcceptsTextAndExportOutputs(t *testing.T) {
	for _, out := range []string{"art.txt", "art.TXT", "art.png", "art.JPG", "art.mp4", "art.mov", "art.mkv", "art.webm", "art.avi", "art.gif"} {
		if _, err := parseFlags([]string{"--out", out, "a.png"}); err != nil {
			t.Errorf("parseFlags(--out %s): %v", out, err)
		}
	}
}

func TestExitCode(t *testing.T) {
	cases := []struct {
		err      error
		wantCode int
		wantMsg  string
	}{
		{nil, 0, ""},
		{flag.ErrHelp, 0, ""},
		{usageErrorf("missing input file"), 2, "ascii-pix: missing input file\nRun 'ascii-pix --help' for usage.\n"},
		{&signalError{os.Interrupt}, 130, ""},
		{&signalError{syscall.SIGTERM}, 143, ""},
		{errors.New("boom"), 1, "ascii-pix: boom\n"},
		{&fs.PathError{Op: "stat", Path: "nope.jpg", Err: fs.ErrNotExist}, 1, "ascii-pix: nope.jpg: file does not exist\n"},
		{fmt.Errorf("%w: 9x9 characters (limit 1)", ascii.ErrOutputTooLarge), 1, "ascii-pix: output too large: 9x9 characters (limit 1)\n"},
	}
	for _, c := range cases {
		var buf bytes.Buffer
		if code := exitCode(c.err, &buf); code != c.wantCode || buf.String() != c.wantMsg {
			t.Errorf("exitCode(%v) = %d, %q; want %d, %q", c.err, code, buf.String(), c.wantCode, c.wantMsg)
		}
	}
}

func TestSizeHint(t *testing.T) {
	err := sizeHint(fmt.Errorf("%w: 9x9 characters (limit %d)", ascii.ErrOutputTooLarge, ascii.MaxGridCells))
	want := fmt.Sprintf("output too large: 9x9 characters (limit %d); use a smaller --width or --height", ascii.MaxGridCells)
	if err.Error() != want {
		t.Errorf("sizeHint = %q, want %q", err, want)
	}
	if other := errors.New("other"); sizeHint(other) != other {
		t.Errorf("sizeHint changed an unrelated error")
	}
}

func TestVideoOnlyOptions(t *testing.T) {
	if got := videoOnlyOptions(config{}); len(got) != 0 {
		t.Errorf("videoOnlyOptions(default) = %v, want none", got)
	}
	got := strings.Join(videoOnlyOptions(config{fps: 5, loop: true}), ", ")
	if got != "--fps, --loop" {
		t.Errorf("videoOnlyOptions = %q", got)
	}
}

func TestSpoolReaderRejectsEmptyInput(t *testing.T) {
	if _, _, err := spoolReader(strings.NewReader("")); err == nil || err.Error() != "stdin: no data received" {
		t.Errorf("spoolReader(empty) = %v, want \"stdin: no data received\"", err)
	}
}

func TestConvertReportsStdinNotTempPath(t *testing.T) {
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not installed")
	}
	inPath := filepath.Join(t.TempDir(), "in")
	if err := os.WriteFile(inPath, []byte("not media"), 0o644); err != nil {
		t.Fatal(err)
	}
	in, err := os.Open(inPath)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	stdin := os.Stdin
	os.Stdin = in
	defer func() { os.Stdin = stdin }()

	err = convert(context.Background(), config{input: "-", aspect: defaultAspect})
	if err == nil || err.Error() != "stdin: not a supported image or video" {
		t.Errorf("convert(stdin) = %v, want \"stdin: not a supported image or video\"", err)
	}
}

func TestParseFlagsInterspersed(t *testing.T) {
	cfg, err := parseFlags([]string{"photo.jpg", "-width", "120", "-color", "truecolor", "-invert"})
	if err != nil {
		t.Fatalf("parseFlags failed: %v", err)
	}
	if cfg.input != "photo.jpg" || cfg.width != 120 || cfg.color != ascii.ColorTrue || !cfg.invert {
		t.Fatalf("unexpected cfg: %+v", cfg)
	}

	cfg2, err := parseFlags([]string{"-width", "80", "clip.mp4", "-fps", "24", "-loop"})
	if err != nil {
		t.Fatalf("parseFlags mixed failed: %v", err)
	}
	if cfg2.input != "clip.mp4" || cfg2.width != 80 || cfg2.fps != 24 || !cfg2.loop {
		t.Fatalf("unexpected cfg2: %+v", cfg2)
	}

	cfg3, err := parseFlags([]string{"-width", "60", "--", "-weird.png"})
	if err != nil {
		t.Fatalf("parseFlags with -- failed: %v", err)
	}
	if cfg3.input != "-weird.png" || cfg3.width != 60 {
		t.Fatalf("unexpected cfg3: %+v", cfg3)
	}

	cfg4, err := parseFlags([]string{"-", "-width", "70", "-color", "ansi256"})
	if err != nil {
		t.Fatalf("parseFlags with leading - failed: %v", err)
	}
	if cfg4.input != "-" || cfg4.width != 70 || cfg4.color != ascii.ColorANSI256 {
		t.Fatalf("unexpected cfg4: %+v", cfg4)
	}

	cfg5, err := parseFlags([]string{"-width", "50", "-"})
	if err != nil {
		t.Fatalf("parseFlags with trailing - failed: %v", err)
	}
	if cfg5.input != "-" || cfg5.width != 50 {
		t.Fatalf("unexpected cfg5: %+v", cfg5)
	}
}

func TestParseFlagsRejectsInvalidValues(t *testing.T) {
	cases := [][]string{
		{"-aspect", "NaN", "a.png"},
		{"-aspect", "Inf", "a.png"},
		{"-contrast", "NaN", "a.png"},
		{"-edge", "NaN", "a.png"},
		{"-fps", "NaN", "a.mp4"},
		{"-fps", "1e-300", "a.mp4"},
		{"-fps", "500", "a.mp4"},
		{"-width", "-1", "a.png"},
		{"-height", "-5", "a.png"},
		{"-workers", "-2", "a.png"},
		{"-chars", "한글", "a.png"},
		{"-chars", "abc\ndef", "a.png"},
		{"-color", "256", "a.png"},
		{"-color", "rgb", "a.png"},
		{"-color", "off", "a.png"},
		{"a.png", "b.png"},
	}
	for _, args := range cases {
		if _, err := parseFlags(args); err == nil {
			t.Errorf("parseFlags(%v) succeeded, want error", args)
		}
	}
}

func TestSpoolReaderAndEnsureDistinctOutput(t *testing.T) {
	tmpPath, cleanup, err := spoolReader(strings.NewReader("sample-bytes"))
	if err != nil {
		t.Fatalf("spoolReader: %v", err)
	}
	got, err := os.ReadFile(tmpPath)
	if err != nil {
		cleanup()
		t.Fatalf("read spooled file: %v", err)
	}
	if string(got) != "sample-bytes" {
		cleanup()
		t.Fatalf("spooled content = %q, want %q", string(got), "sample-bytes")
	}
	if err := ensureDistinctOutput(tmpPath, tmpPath); err == nil {
		cleanup()
		t.Errorf("ensureDistinctOutput(same file) succeeded, want error")
	}
	if err := ensureDistinctOutput(tmpPath, tmpPath+".other"); err != nil {
		cleanup()
		t.Errorf("ensureDistinctOutput(distinct) failed: %v", err)
	}
	cleanup()
	if _, err := os.Stat(tmpPath); !os.IsNotExist(err) {
		t.Errorf("cleanup did not remove %s", tmpPath)
	}
}

func TestExportVideoCancelCleansPartialFile(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not installed")
	}

	dir := t.TempDir()
	inPath := filepath.Join(dir, "in.mp4")
	outPath := filepath.Join(dir, "out.mp4")

	gen := exec.Command("ffmpeg",
		"-hide_banner", "-v", "error",
		"-f", "lavfi", "-i", "testsrc2=size=160x90:rate=30:duration=3",
		"-pix_fmt", "yuv420p",
		inPath,
	)
	if out, err := gen.CombinedOutput(); err != nil {
		t.Fatalf("generate mp4: %v (%s)", err, string(out))
	}

	info, err := media.ProbeVideo(context.Background(), inPath)
	if err != nil {
		t.Fatalf("ProbeVideo: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()

	cfg := config{
		input:  inPath,
		output: outPath,
		width:  60,
		aspect: 0.5,
		color:  ascii.ColorTrue,
	}
	renderer := ascii.NewRenderer(ascii.DefaultOptions())

	if err := exportVideoFile(ctx, cfg, info, info.FPS, renderer); err != nil {
		t.Fatalf("cancelled exportVideoFile returned error: %v", err)
	}
	if _, err := os.Stat(outPath); !os.IsNotExist(err) {
		t.Errorf("partial output file %s was left behind after cancellation", outPath)
	}
}
