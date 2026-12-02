package ascii

import (
	"fmt"
	"image"
	"sync"

	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

const (
	RasterGlyphW = 7
	RasterGlyphH = 14
)

var glyphBitmaps = buildGlyphBitmaps()

func buildGlyphBitmaps() [128][RasterGlyphH]uint8 {
	var out [128][RasterGlyphH]uint8
	face := basicfont.Face7x13
	for c := byte(0x20); c <= 0x7E; c++ {
		dr, mask, maskp, _, ok := face.Glyph(fixed.P(0, face.Ascent), rune(c))
		if !ok {
			continue
		}
		for y := 0; y < RasterGlyphH; y++ {
			var rowBits uint8
			for x := 0; x < RasterGlyphW; x++ {
				if image.Pt(x, y).In(dr) {
					_, _, _, a := mask.At(maskp.X+(x-dr.Min.X), maskp.Y+(y-dr.Min.Y)).RGBA()
					if a > 0 {
						rowBits |= 1 << uint(x)
					}
				}
			}
			out[c][y] = rowBits
		}
	}
	return out
}

func RasterDimensions(cols, rows int, evenPad bool) (width, height int) {
	width = cols * RasterGlyphW
	height = rows * RasterGlyphH
	if evenPad {
		if width%2 != 0 {
			width++
		}
		if height%2 != 0 {
			height++
		}
	}
	return width, height
}

func (r *Renderer) RenderImage(frame Frame) (*image.RGBA, error) {
	if frame.Width <= 0 || frame.Height <= 0 {
		return nil, fmt.Errorf("invalid frame dimensions %dx%d", frame.Width, frame.Height)
	}
	if frame.Width%CellSubW != 0 || frame.Height%CellSubH != 0 {
		return nil, fmt.Errorf("frame dimensions %dx%d must be multiples of %dx%d",
			frame.Width, frame.Height, CellSubW, CellSubH)
	}
	cols := frame.Width / CellSubW
	rows := frame.Height / CellSubH
	outW, outH := RasterDimensions(cols, rows, false)

	rgb := make([]byte, outW*outH*3)
	if err := r.RenderRGB24(frame, rgb, outW, outH); err != nil {
		return nil, err
	}

	img := image.NewRGBA(image.Rect(0, 0, outW, outH))
	for y := 0; y < outH; y++ {
		srcOff := y * outW * 3
		dstOff := y * img.Stride
		for x := 0; x < outW; x++ {
			img.Pix[dstOff] = rgb[srcOff]
			img.Pix[dstOff+1] = rgb[srcOff+1]
			img.Pix[dstOff+2] = rgb[srcOff+2]
			img.Pix[dstOff+3] = 255
			srcOff += 3
			dstOff += 4
		}
	}
	return img, nil
}

func (r *Renderer) RenderRGB24(frame Frame, dst []byte, outW, outH int) error {
	if frame.Width <= 0 || frame.Height <= 0 {
		return fmt.Errorf("invalid frame dimensions %dx%d", frame.Width, frame.Height)
	}
	if frame.Width%CellSubW != 0 || frame.Height%CellSubH != 0 {
		return fmt.Errorf("frame dimensions %dx%d must be multiples of %dx%d",
			frame.Width, frame.Height, CellSubW, CellSubH)
	}
	if len(frame.RGB) < frame.Width*frame.Height*3 {
		return fmt.Errorf("frame buffer too short: got %d, need %d", len(frame.RGB), frame.Width*frame.Height*3)
	}

	cols := frame.Width / CellSubW
	rows := frame.Height / CellSubH
	minW, minH := RasterDimensions(cols, rows, false)
	if outW < minW || outH < minH {
		return fmt.Errorf("raster target %dx%d smaller than required %dx%d", outW, outH, minW, minH)
	}
	if len(dst) < outW*outH*3 {
		return fmt.Errorf("raster buffer too short: got %d, need %d", len(dst), outW*outH*3)
	}

	r.computeLuminance(frame)

	bg := RGB{0, 0, 0}
	monoFG := RGB{255, 255, 255}
	if r.opts.Invert {
		bg = RGB{255, 255, 255}
		monoFG = RGB{0, 0, 0}
	}

	stride := outW * 3
	if outH > minH {
		for y := minH; y < outH; y++ {
			fillRGBRow(dst[y*stride:(y+1)*stride], bg)
		}
	}

	workers := r.workers
	if workers > rows {
		workers = rows
	}

	renderRowRange := func(start, end int) {
		for row := start; row < end; row++ {
			r.rasterRow(frame, cols, row, dst, outW, bg, monoFG)
		}
	}

	if workers == 1 {
		renderRowRange(0, rows)
	} else {
		var wg sync.WaitGroup
		wg.Add(workers)
		for w := 0; w < workers; w++ {
			start := rowRangeStart(rows, workers, w)
			end := rowRangeStart(rows, workers, w+1)
			go func(start, end int) {
				defer wg.Done()
				renderRowRange(start, end)
			}(start, end)
		}
		wg.Wait()
	}

	return nil
}

func (r *Renderer) rasterRow(frame Frame, cols, row int, dst []byte, outW int, bg, monoFG RGB) {
	cellY0 := row * CellSubH
	pixY0 := row * RasterGlyphH
	stride := outW * 3
	padStart := cols * RasterGlyphW

	for gy := 0; gy < RasterGlyphH; gy++ {
		rowSlice := dst[(pixY0+gy)*stride : (pixY0+gy+1)*stride]
		if padStart < outW {
			fillRGBRow(rowSlice[padStart*3:], bg)
		}
	}

	for col := 0; col < cols; col++ {
		cellX0 := col * CellSubW
		ch := r.matchCellShape(frame.Width, frame.Height, cellX0, cellY0)
		fg := monoFG
		if ch != ' ' {
			switch r.opts.Color {
			case ColorANSI256:
				fg = xtermPalette[RGBToANSI256(r.cellForegroundColor(frame, cellX0, cellY0))]
			case ColorTrue:
				fg = r.cellForegroundColor(frame, cellX0, cellY0)
			}
		}

		bits := &glyphBitmaps[ch&0x7F]
		pixX0 := col * RasterGlyphW
		for gy := 0; gy < RasterGlyphH; gy++ {
			b := bits[gy]
			p := (pixY0+gy)*stride + pixX0*3
			for gx := 0; gx < RasterGlyphW; gx++ {
				if (b & (1 << uint(gx))) != 0 {
					dst[p] = fg.R
					dst[p+1] = fg.G
					dst[p+2] = fg.B
				} else {
					dst[p] = bg.R
					dst[p+1] = bg.G
					dst[p+2] = bg.B
				}
				p += 3
			}
		}
	}
}

func fillRGBRow(row []byte, c RGB) {
	for i := 0; i < len(row); i += 3 {
		row[i] = c.R
		row[i+1] = c.G
		row[i+2] = c.B
	}
}
