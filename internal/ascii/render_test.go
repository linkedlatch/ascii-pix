package ascii

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"strings"
	"testing"
)

func TestAtlasNormalizationAndTaps(t *testing.T) {
	atlas := NewAtlas("")
	if len(atlas.Glyphs) != 95 {
		t.Fatalf("expected 95 printable ASCII glyphs, got %d", len(atlas.Glyphs))
	}

	var maxDim [numInternalCircles]float32
	var foundSpace bool
	for _, g := range atlas.Glyphs {
		if g.Char == ' ' {
			foundSpace = true
			for d, v := range g.Shape {
				if v != 0 {
					t.Errorf("space glyph dim %d = %v, want 0", d, v)
				}
			}
		}
		for d, v := range g.Shape {
			if v < 0 || v > 1.0001 {
				t.Errorf("glyph %q dim %d out of [0,1]: %v", g.Char, d, v)
			}
			if v > maxDim[d] {
				maxDim[d] = v
			}
		}
	}
	if !foundSpace {
		t.Fatal("space glyph missing from default atlas")
	}
	for d, m := range maxDim {
		if m < 0.999 {
			t.Errorf("dimension %d max = %v, want ~1.0", d, m)
		}
	}

	for i, taps := range atlas.InternalTaps {
		var sum float32
		for _, tp := range taps {
			if tp.dx < 0 || tp.dx >= CellSubW || tp.dy < 0 || tp.dy >= CellSubH {
				t.Errorf("internal circle %d tap (%d,%d) escaped cell bounds", i, tp.dx, tp.dy)
			}
			sum += tp.weight
		}
		if sum < 0.9999 || sum > 1.0001 {
			t.Errorf("internal circle %d weight sum = %v, want 1.0", i, sum)
		}
	}
	for i, taps := range atlas.ExternalTaps {
		var sum float32
		for _, tp := range taps {
			sum += tp.weight
		}
		if sum < 0.9999 || sum > 1.0001 {
			t.Errorf("external circle %d weight sum = %v, want 1.0", i, sum)
		}
	}
}

func TestShapeDistinguishesPatterns(t *testing.T) {
	r := NewRenderer(DefaultOptions())

	renderCell := func(pred func(x, y int) bool) byte {
		rgb := make([]byte, CellSubW*CellSubH*3)
		for y := 0; y < CellSubH; y++ {
			for x := 0; x < CellSubW; x++ {
				if pred(x, y) {
					p := (y*CellSubW + x) * 3
					rgb[p], rgb[p+1], rgb[p+2] = 255, 255, 255
				}
			}
		}
		var buf bytes.Buffer
		if err := r.Render(Frame{Width: CellSubW, Height: CellSubH, RGB: rgb}, &buf); err != nil {
			t.Fatalf("Render failed: %v", err)
		}
		out := buf.Bytes()
		if len(out) != 2 || out[1] != '\n' {
			t.Fatalf("unexpected single-cell output %q", string(out))
		}
		return out[0]
	}

	black := renderCell(func(x, y int) bool { return false })
	white := renderCell(func(x, y int) bool { return true })
	topBar := renderCell(func(x, y int) bool { return y < 5 })
	botBar := renderCell(func(x, y int) bool { return y >= 11 })
	slash := renderCell(func(x, y int) bool {
		d := float64(x)/float64(CellSubW-1) + float64(y)/float64(CellSubH-1) - 1.0
		return d > -0.22 && d < 0.22
	})
	backslash := renderCell(func(x, y int) bool {
		d := float64(x)/float64(CellSubW-1) - float64(y)/float64(CellSubH-1)
		return d > -0.22 && d < 0.22
	})

	if black != ' ' {
		t.Errorf("black cell rendered %q, want ' '", black)
	}
	if white == ' ' || white == '.' {
		t.Errorf("white cell rendered sparse %q, want dense glyph", white)
	}
	if topBar == botBar {
		t.Errorf("top bar (%q) and bottom bar (%q) should pick distinct glyphs", topBar, botBar)
	}
	if slash == backslash {
		t.Errorf("slash (%q) and backslash (%q) should pick distinct glyphs", slash, backslash)
	}
	t.Logf("matched glyphs: black=%q white=%q top=%q bot=%q slash=%q backslash=%q",
		black, white, topBar, botBar, slash, backslash)
}

func TestParallelDeterminism(t *testing.T) {
	cols, rows := 40, 20
	w, h := cols*CellSubW, rows*CellSubH
	rgb := make([]byte, w*h*3)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			p := (y*w + x) * 3
			rgb[p] = uint8((x * 255) / w)
			rgb[p+1] = uint8((y * 255) / h)
			rgb[p+2] = uint8(((x ^ y) * 3) & 0xFF)
		}
	}
	frame := Frame{Width: w, Height: h, RGB: rgb}

	opts1 := DefaultOptions()
	opts1.Color = ColorTrue
	opts1.Workers = 1

	opts8 := opts1
	opts8.Workers = 8

	var b1, b8 bytes.Buffer
	if err := NewRenderer(opts1).Render(frame, &b1); err != nil {
		t.Fatal(err)
	}
	if err := NewRenderer(opts8).Render(frame, &b8); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(b1.Bytes(), b8.Bytes()) {
		t.Fatal("single-worker and multi-worker render outputs differ")
	}
}

func TestColorModesAndRunLengthElision(t *testing.T) {
	cols, rows := 4, 1
	w, h := cols*CellSubW, rows*CellSubH
	rgb := make([]byte, w*h*3)
	for i := 0; i < len(rgb); i += 3 {
		rgb[i], rgb[i+1], rgb[i+2] = 220, 40, 60
	}
	frame := Frame{Width: w, Height: h, RGB: rgb}

	opts := DefaultOptions()
	opts.Color = ColorNone
	var plain bytes.Buffer
	if err := NewRenderer(opts).Render(frame, &plain); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(plain.Bytes(), []byte{'\x1b'}) {
		t.Errorf("ColorNone emitted ANSI escape codes: %q", plain.String())
	}

	opts.Color = ColorTrue
	var tc bytes.Buffer
	if err := NewRenderer(opts).Render(frame, &tc); err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(tc.String(), "\x1b[38;2;"); got != 1 {
		t.Errorf("expected 1 truecolor SGR due to run-length elision, got %d in %q", got, tc.String())
	}
	if !strings.Contains(tc.String(), "\x1b[38;2;220;40;60m") {
		t.Errorf("expected exact cell mean RGB (220,40,60), got %q", tc.String())
	}

	edgeRGB := make([]byte, CellSubW*CellSubH*3)
	for y := 0; y < CellSubH/2; y++ {
		for x := 0; x < CellSubW; x++ {
			p := (y*CellSubW + x) * 3
			edgeRGB[p] = 200
		}
	}
	var edgeOut bytes.Buffer
	if err := NewRenderer(opts).Render(Frame{Width: CellSubW, Height: CellSubH, RGB: edgeRGB}, &edgeOut); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(edgeOut.String(), "\x1b[38;2;100;0;0m") {
		t.Errorf("expected cell mean RGB (100,0,0), got %q", edgeOut.String())
	}
}

func TestRGBToANSI256(t *testing.T) {
	tests := []struct {
		in   RGB
		want uint8
	}{
		{RGB{0, 0, 0}, 16},
		{RGB{255, 255, 255}, 231},
		{RGB{255, 0, 0}, 196},
		{RGB{0, 255, 0}, 46},
		{RGB{0, 0, 255}, 21},
		{RGB{128, 128, 128}, 244},
	}
	for _, tc := range tests {
		if got := RGBToANSI256(tc.in); got != tc.want {
			t.Errorf("RGBToANSI256(%+v) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestResampleImageAlphaAndAreaAverage(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			v := uint8(0)
			if (x+y)%2 == 0 {
				v = 200
			}
			img.SetNRGBA(x, y, color.NRGBA{R: v, G: v, B: v, A: 255})
		}
	}
	f := ResampleImage(img, 1, 1, RGB{})
	if f.RGB[0] != 100 || f.RGB[1] != 100 || f.RGB[2] != 100 {
		t.Errorf("area downscale of checkerboard = (%d,%d,%d), want (100,100,100)", f.RGB[0], f.RGB[1], f.RGB[2])
	}

	trans := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	fw := ResampleImage(trans, 2, 2, RGB{255, 255, 255})
	if fw.RGB[0] != 255 || fw.RGB[1] != 255 || fw.RGB[2] != 255 {
		t.Errorf("transparent composite over white = (%d,%d,%d), want (255,255,255)", fw.RGB[0], fw.RGB[1], fw.RGB[2])
	}
}

func TestOutputGridAspectAndMaxRows(t *testing.T) {
	c, r, err := OutputGrid(1920, 1080, 100, 0, 0, 0.5)
	if err != nil || c != 100 || r != 28 {
		t.Errorf("OutputGrid(1920x1080, 100) = %dx%d (%v), want 100x28", c, r, err)
	}
	c, r, err = OutputGrid(1920, 1080, 100, 0, 14, 0.5)
	if err != nil || c != 50 || r != 14 {
		t.Errorf("OutputGrid with maxRows=14 = %dx%d (%v), want 50x14", c, r, err)
	}
	c, r, err = OutputGrid(1920, 1080, 0, 28, 0, 0.5)
	if err != nil || c != 100 || r != 28 {
		t.Errorf("OutputGrid(reqRows=28) = %dx%d (%v), want 100x28", c, r, err)
	}
	if _, _, err := OutputGrid(100, 100, 100, 0, 0, 1e30); err == nil {
		t.Errorf("OutputGrid with extreme aspect should fail")
	}
	if _, _, err := OutputGrid(100, 100, 2000000000, 0, 0, 0.5); !errors.Is(err, ErrOutputTooLarge) {
		t.Errorf("OutputGrid exceeding MaxGridCells = %v, want ErrOutputTooLarge", err)
	}
	if _, _, err := OutputGrid(100, 100, 400, 0, 0, 0.5); !errors.Is(err, ErrOutputTooLarge) {
		t.Errorf("OutputGrid(400x200=80000 > %d) = %v, want ErrOutputTooLarge", MaxGridCells, err)
	}
	if c, r, err := OutputGrid(100, 100, 360, 0, 0, 0.5); err != nil || c*r > MaxGridCells {
		t.Errorf("OutputGrid(360x180=64800 <= %d) = %dx%d (%v), want success", MaxGridCells, c, r, err)
	}
}

func TestValidateCharsetAndParseColorMode(t *testing.T) {
	if err := ValidateCharset(""); err != nil {
		t.Errorf("empty charset should be valid: %v", err)
	}
	if err := ValidateCharset(" .:-=+*#%@"); err != nil {
		t.Errorf("printable ASCII charset should be valid: %v", err)
	}
	for _, bad := range []string{"한글", "abc\ndef", "ab\tc", "\x1b"} {
		if err := ValidateCharset(bad); err == nil {
			t.Errorf("ValidateCharset(%q) succeeded, want error", bad)
		}
	}

	for _, valid := range []string{"", "none", "ansi256", "truecolor"} {
		if _, err := ParseColorMode(valid); err != nil {
			t.Errorf("ParseColorMode(%q) failed: %v", valid, err)
		}
	}
	for _, removed := range []string{"off", "256", "24bit", "rgb", "ansi", "NONE", "TrueColor"} {
		if _, err := ParseColorMode(removed); err == nil {
			t.Errorf("ParseColorMode(%q) succeeded, want error", removed)
		}
	}
}

func TestRasterRenderAndDimensions(t *testing.T) {
	w, h := RasterDimensions(5, 3, false)
	if w != 35 || h != 42 {
		t.Fatalf("RasterDimensions(5,3,false) = %dx%d, want 35x42", w, h)
	}
	we, he := RasterDimensions(5, 3, true)
	if we != 36 || he != 42 {
		t.Fatalf("RasterDimensions(5,3,true) = %dx%d, want 36x42", we, he)
	}

	cols, rows := 4, 2
	fw, fh := cols*CellSubW, rows*CellSubH
	rgb := make([]byte, fw*fh*3)
	for i := 0; i < len(rgb); i += 3 {
		rgb[i], rgb[i+1], rgb[i+2] = 240, 120, 40
	}
	frame := Frame{Width: fw, Height: fh, RGB: rgb}

	opts := DefaultOptions()
	opts.Color = ColorTrue
	r := NewRenderer(opts)

	img, err := r.RenderImage(frame)
	if err != nil {
		t.Fatalf("RenderImage failed: %v", err)
	}
	if img.Bounds().Dx() != cols*RasterGlyphW || img.Bounds().Dy() != rows*RasterGlyphH {
		t.Fatalf("RenderImage size = %v, want %dx%d", img.Bounds(), cols*RasterGlyphW, rows*RasterGlyphH)
	}

	var hasColor, hasBg bool
	for y := 0; y < img.Bounds().Dy(); y++ {
		for x := 0; x < img.Bounds().Dx(); x++ {
			c := img.RGBAAt(x, y)
			if c.R == 240 && c.G == 120 && c.B == 40 {
				hasColor = true
			}
			if c.R == 0 && c.G == 0 && c.B == 0 {
				hasBg = true
			}
		}
	}
	if !hasColor || !hasBg {
		t.Errorf("RenderImage expected both foreground color and dark background pixels (hasColor=%v, hasBg=%v)", hasColor, hasBg)
	}

	outW, outH := RasterDimensions(cols, rows, true)
	dst := make([]byte, outW*outH*3)
	if err := r.RenderRGB24(frame, dst, outW, outH); err != nil {
		t.Fatalf("RenderRGB24 failed: %v", err)
	}
}

func BenchmarkRenderShape120x34(b *testing.B) {
	cols, rows := 120, 34
	w, h := cols*CellSubW, rows*CellSubH
	rgb := make([]byte, w*h*3)
	for i := range rgb {
		rgb[i] = byte(i * 31)
	}
	frame := Frame{Width: w, Height: h, RGB: rgb}
	r := NewRenderer(DefaultOptions())
	var buf bytes.Buffer
	buf.Grow(cols * rows * 2)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf.Reset()
		if err := r.Render(frame, &buf); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRenderTrueColor120x34(b *testing.B) {
	cols, rows := 120, 34
	w, h := cols*CellSubW, rows*CellSubH
	rgb := make([]byte, w*h*3)
	for i := range rgb {
		rgb[i] = byte(i * 31)
	}
	frame := Frame{Width: w, Height: h, RGB: rgb}
	opts := DefaultOptions()
	opts.Color = ColorTrue
	r := NewRenderer(opts)
	var buf bytes.Buffer
	buf.Grow(cols * rows * 24)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf.Reset()
		if err := r.Render(frame, &buf); err != nil {
			b.Fatal(err)
		}
	}
}
