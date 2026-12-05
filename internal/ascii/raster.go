package ascii

import (
	"image"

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
		dr, mask, maskp, _, _ := face.Glyph(fixed.P(0, face.Ascent), rune(c))
		for y := range RasterGlyphH {
			var rowBits uint8
			for x := range RasterGlyphW {
				if image.Pt(x, y).In(dr) {
					_, _, _, a := mask.At(maskp.X+(x-dr.Min.X), maskp.Y+(y-dr.Min.Y)).RGBA()
					if a > 0 {
						rowBits |= 1 << x
					}
				}
			}
			out[c][y] = rowBits
		}
	}
	return out
}

func RasterDimensions(cols, rows int) (width, height int) {
	return cols * RasterGlyphW, rows * RasterGlyphH
}

func (r *Renderer) RenderImage(frame Frame) *image.Gray {
	cols, rows := frame.grid()
	outW, outH := RasterDimensions(cols, rows)
	img := image.NewGray(image.Rect(0, 0, outW, outH))
	if cols <= 0 || rows <= 0 {
		return img
	}
	chars := r.chars(frame, cols, rows)
	for row := range rows {
		for col := range cols {
			bits := &glyphBitmaps[chars[row*cols+col]]
			for gy := range RasterGlyphH {
				p := (row*RasterGlyphH+gy)*img.Stride + col*RasterGlyphW
				for gx := range RasterGlyphW {
					if bits[gy]&(1<<gx) != 0 {
						img.Pix[p+gx] = 255
					}
				}
			}
		}
	}
	return img
}
