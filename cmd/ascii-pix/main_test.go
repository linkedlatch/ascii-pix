package main

import (
	"os"
	"strings"
	"testing"
)

func TestParseFlagsShortAndLongNames(t *testing.T) {
	cases := []struct {
		args []string
		want config
	}{
		{[]string{"-W", "80", "-H", "30", "-o", "out.txt", "a.png"}, config{width: 80, height: 30, output: "out.txt"}},
		{[]string{"--width", "80", "--height", "30", "--out", "out.txt", "a.png"}, config{width: 80, height: 30, output: "out.txt"}},
		{[]string{"-width", "80", "a.png", "--width=40"}, config{width: 40}},
		{[]string{"--width", "20", "-W", "60", "a.png"}, config{width: 60}},
	}
	for _, c := range cases {
		cfg, err := parseFlags(c.args)
		if err != nil {
			t.Errorf("parseFlags(%v): %v", c.args, err)
			continue
		}
		if cfg.input != "a.png" || cfg.width != c.want.width || cfg.height != c.want.height || cfg.output != c.want.output {
			t.Errorf("parseFlags(%v) = %+v, want width=%d height=%d out=%q", c.args, cfg, c.want.width, c.want.height, c.want.output)
		}
	}
}

func TestParseFlagsInterspersed(t *testing.T) {
	cfg, err := parseFlags([]string{"photo.jpg", "-width", "120", "-chars", " .:#"})
	if err != nil {
		t.Fatalf("parseFlags failed: %v", err)
	}
	if cfg.input != "photo.jpg" || cfg.width != 120 || cfg.charset != " .:#" {
		t.Fatalf("unexpected cfg: %+v", cfg)
	}

	cfg3, err := parseFlags([]string{"-width", "60", "--", "-weird.png"})
	if err != nil {
		t.Fatalf("parseFlags with -- failed: %v", err)
	}
	if cfg3.input != "-weird.png" || cfg3.width != 60 {
		t.Fatalf("unexpected cfg3: %+v", cfg3)
	}

	cfg4, err := parseFlags([]string{"-", "-width", "70", "-height", "20"})
	if err != nil {
		t.Fatalf("parseFlags with leading - failed: %v", err)
	}
	if cfg4.input != "-" || cfg4.width != 70 || cfg4.height != 20 {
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

func TestSpoolReader(t *testing.T) {
	tmpPath, err := spoolReader(strings.NewReader("sample-bytes"))
	if err != nil {
		t.Fatalf("spoolReader: %v", err)
	}
	t.Cleanup(func() { _ = os.Remove(tmpPath) })
	got, err := os.ReadFile(tmpPath)
	if err != nil {
		t.Fatalf("read spooled file: %v", err)
	}
	if string(got) != "sample-bytes" {
		t.Fatalf("spooled content = %q, want %q", string(got), "sample-bytes")
	}
}
