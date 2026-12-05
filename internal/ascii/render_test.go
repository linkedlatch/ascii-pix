package ascii

import (
	"bytes"
	"sync"
	"testing"
)

func TestCharsetSanitize(t *testing.T) {
	if n := len(newAtlas("").chars); n != 95 {
		t.Fatalf("expected 95 printable ASCII glyphs, got %d", n)
	}
	if n := len(newAtlas("  ..@@한글\x01\x7f@@").chars); n != 3 {
		t.Fatalf("expected 3 unique printable ASCII glyphs, got %d", n)
	}
	if n := len(newAtlas("한글\x00\x1f").chars); n != 95 {
		t.Fatalf("expected fallback to 95 glyphs for non-ASCII charset, got %d", n)
	}
}

func TestOutputGridAspectAndMaxRows(t *testing.T) {
	c, r := OutputGrid(1920, 1080, 100, 0, 0, 0.5)
	if c != 100 || r != 28 {
		t.Errorf("OutputGrid(1920x1080, 100) = %dx%d, want 100x28", c, r)
	}
	c, r = OutputGrid(1920, 1080, 100, 0, 14, 0.5)
	if c != 50 || r != 14 {
		t.Errorf("OutputGrid with maxRows=14 = %dx%d, want 50x14", c, r)
	}
	c, r = OutputGrid(1920, 1080, 0, 28, 0, 0.5)
	if c != 100 || r != 28 {
		t.Errorf("OutputGrid(reqRows=28) = %dx%d, want 100x28", c, r)
	}
}

func TestFlatGrayRampIsMonotonic(t *testing.T) {
	r := NewRenderer(Options{})
	toneOf := func(ch byte) float32 {
		for i, c := range r.atlas.chars {
			if c == ch {
				return r.atlas.tone[i]
			}
		}
		return -1
	}
	var chars []byte
	for step := range 9 {
		v := byte(step * 255 / 8)
		rgb := make([]byte, CellSubW*CellSubH*3)
		for i := range rgb {
			rgb[i] = v
		}
		var buf bytes.Buffer
		if err := r.Render(&buf, Frame{Width: CellSubW, Height: CellSubH, RGB: rgb}); err != nil {
			t.Fatal(err)
		}
		chars = append(chars, buf.Bytes()[0])
	}
	if chars[0] != ' ' || toneOf(chars[len(chars)-1]) != 1 {
		t.Errorf("ends of ramp = %q, %q; want space and densest glyph", chars[0], chars[len(chars)-1])
	}
	for i := 1; i < len(chars); i++ {
		if toneOf(chars[i]) < toneOf(chars[i-1]) {
			t.Errorf("ramp not monotonic: %q", chars)
			break
		}
	}
}

func TestRenderImage(t *testing.T) {
	if w, h := RasterDimensions(5, 3); w != 35 || h != 42 {
		t.Fatalf("RasterDimensions(5,3) = %dx%d, want 35x42", w, h)
	}
	cols, rows := 4, 2
	rgb := make([]byte, cols*CellSubW*rows*CellSubH*3)
	for i := range rgb {
		rgb[i] = 255
	}
	r := NewRenderer(Options{})
	img := r.RenderImage(Frame{Width: cols * CellSubW, Height: rows * CellSubH, RGB: rgb})
	if img.Bounds().Dx() != cols*RasterGlyphW || img.Bounds().Dy() != rows*RasterGlyphH {
		t.Fatalf("RenderImage size = %v, want %dx%d", img.Bounds(), cols*RasterGlyphW, rows*RasterGlyphH)
	}
	var lit, dark bool
	for _, v := range img.Pix {
		lit = lit || v == 255
		dark = dark || v == 0
	}
	if !lit || !dark {
		t.Errorf("RenderImage want both glyph and background pixels (lit=%v, dark=%v)", lit, dark)
	}
}

func TestConcurrentRenderRaceSafety(t *testing.T) {
	cols, rows := 40, 16
	w, h := cols*CellSubW, rows*CellSubH
	rgb := make([]byte, w*h*3)
	for i := range rgb {
		rgb[i] = byte((i * 37) & 0xFF)
	}
	frame := Frame{Width: w, Height: h, RGB: rgb}

	r := NewRenderer(Options{})
	var ref bytes.Buffer
	if err := r.Render(&ref, frame); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var buf bytes.Buffer
			if err := r.Render(&buf, frame); err != nil {
				t.Errorf("concurrent Render failed: %v", err)
				return
			}
			if buf.String() != ref.String() {
				t.Errorf("concurrent Render output mismatch")
			}
		}()
	}
	wg.Wait()
}

func BenchmarkRender120x34(b *testing.B) {
	cols, rows := 120, 34
	w, h := cols*CellSubW, rows*CellSubH
	rgb := make([]byte, w*h*3)
	for i := range rgb {
		rgb[i] = byte(i * 31)
	}
	frame := Frame{Width: w, Height: h, RGB: rgb}
	r := NewRenderer(Options{})
	var buf bytes.Buffer
	buf.Grow(cols * rows * 2)

	for b.Loop() {
		buf.Reset()
		if err := r.Render(&buf, frame); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRender200x55(b *testing.B) {
	cols, rows := 200, 55
	w, h := cols*CellSubW, rows*CellSubH
	rgb := make([]byte, w*h*3)
	for i := range rgb {
		rgb[i] = byte(i * 31)
	}
	frame := Frame{Width: w, Height: h, RGB: rgb}
	r := NewRenderer(Options{})
	var buf bytes.Buffer
	buf.Grow(cols * rows * 2)

	for b.Loop() {
		buf.Reset()
		if err := r.Render(&buf, frame); err != nil {
			b.Fatal(err)
		}
	}
}
