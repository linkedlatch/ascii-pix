package ascii

import (
	"image"
	"math"
)

func ResampleImage(img image.Image, dstW, dstH int, bg RGB) Frame {
	bounds := img.Bounds()
	srcW := bounds.Dx()
	srcH := bounds.Dy()
	if srcW <= 0 || srcH <= 0 || dstW <= 0 || dstH <= 0 {
		return Frame{Width: dstW, Height: dstH}
	}

	horiz := make([]float32, dstW*srcH*3)
	bgR := float32(bg.R)
	bgG := float32(bg.G)
	bgB := float32(bg.B)

	rowBuf := make([]float32, srcW*3)
	scaleX := float64(srcW) / float64(dstW)

	for sy := 0; sy < srcH; sy++ {
		extractRowRGB(img, bounds.Min.X, bounds.Min.Y+sy, srcW, bgR, bgG, bgB, rowBuf)
		dstRow := horiz[sy*dstW*3 : (sy+1)*dstW*3]

		if dstW < srcW {
			invScale := float32(1.0 / scaleX)
			for dx := 0; dx < dstW; dx++ {
				x0 := float64(dx) * scaleX
				x1 := float64(dx+1) * scaleX
				ix0 := int(math.Floor(x0))
				ix1 := int(math.Ceil(x1))
				if ix1 > srcW {
					ix1 = srcW
				}
				var r, g, b float32
				for sx := ix0; sx < ix1; sx++ {
					left := math.Max(float64(sx), x0)
					right := math.Min(float64(sx+1), x1)
					w := float32(right - left)
					base := sx * 3
					r += rowBuf[base] * w
					g += rowBuf[base+1] * w
					b += rowBuf[base+2] * w
				}
				base := dx * 3
				dstRow[base] = r * invScale
				dstRow[base+1] = g * invScale
				dstRow[base+2] = b * invScale
			}
		} else {
			for dx := 0; dx < dstW; dx++ {
				fx := (float64(dx)+0.5)*scaleX - 0.5
				if fx < 0 {
					fx = 0
				} else if fx > float64(srcW-1) {
					fx = float64(srcW - 1)
				}
				x0 := int(math.Floor(fx))
				x1 := x0 + 1
				if x1 >= srcW {
					x1 = srcW - 1
				}
				t := float32(fx - float64(x0))
				s0 := x0 * 3
				s1 := x1 * 3
				base := dx * 3
				dstRow[base] = rowBuf[s0]*(1-t) + rowBuf[s1]*t
				dstRow[base+1] = rowBuf[s0+1]*(1-t) + rowBuf[s1+1]*t
				dstRow[base+2] = rowBuf[s0+2]*(1-t) + rowBuf[s1+2]*t
			}
		}
	}

	rgb := make([]byte, dstW*dstH*3)
	scaleY := float64(srcH) / float64(dstH)
	stride := dstW * 3

	if dstH < srcH {
		invScale := float32(1.0 / scaleY)
		for dy := 0; dy < dstH; dy++ {
			y0 := float64(dy) * scaleY
			y1 := float64(dy+1) * scaleY
			iy0 := int(math.Floor(y0))
			iy1 := int(math.Ceil(y1))
			if iy1 > srcH {
				iy1 = srcH
			}
			outRow := rgb[dy*stride : (dy+1)*stride]
			for dx := 0; dx < dstW; dx++ {
				var r, g, b float32
				col := dx * 3
				for sy := iy0; sy < iy1; sy++ {
					top := math.Max(float64(sy), y0)
					bot := math.Min(float64(sy+1), y1)
					w := float32(bot - top)
					base := sy*stride + col
					r += horiz[base] * w
					g += horiz[base+1] * w
					b += horiz[base+2] * w
				}
				outRow[col] = clampU8(r * invScale)
				outRow[col+1] = clampU8(g * invScale)
				outRow[col+2] = clampU8(b * invScale)
			}
		}
	} else {
		for dy := 0; dy < dstH; dy++ {
			fy := (float64(dy)+0.5)*scaleY - 0.5
			if fy < 0 {
				fy = 0
			} else if fy > float64(srcH-1) {
				fy = float64(srcH - 1)
			}
			y0 := int(math.Floor(fy))
			y1 := y0 + 1
			if y1 >= srcH {
				y1 = srcH - 1
			}
			t := float32(fy - float64(y0))
			oneMinusT := 1 - t
			row0 := horiz[y0*stride : (y0+1)*stride]
			row1 := horiz[y1*stride : (y1+1)*stride]
			outRow := rgb[dy*stride : (dy+1)*stride]
			for i := 0; i < stride; i++ {
				outRow[i] = clampU8(row0[i]*oneMinusT + row1[i]*t)
			}
		}
	}

	return Frame{
		Width:  dstW,
		Height: dstH,
		RGB:    rgb,
	}
}

func extractRowRGB(img image.Image, minX, y, width int, bgR, bgG, bgB float32, dst []float32) {
	switch src := img.(type) {
	case *image.NRGBA:
		off := (y-src.Rect.Min.Y)*src.Stride + (minX-src.Rect.Min.X)*4
		pix := src.Pix
		for x := 0; x < width; x++ {
			a := float32(pix[off+3]) * (1.0 / 255.0)
			invA := 1.0 - a
			base := x * 3
			dst[base] = float32(pix[off])*a + bgR*invA
			dst[base+1] = float32(pix[off+1])*a + bgG*invA
			dst[base+2] = float32(pix[off+2])*a + bgB*invA
			off += 4
		}
	case *image.RGBA:
		off := (y-src.Rect.Min.Y)*src.Stride + (minX-src.Rect.Min.X)*4
		pix := src.Pix
		for x := 0; x < width; x++ {
			invA := 1.0 - float32(pix[off+3])*(1.0/255.0)
			base := x * 3
			dst[base] = float32(pix[off]) + bgR*invA
			dst[base+1] = float32(pix[off+1]) + bgG*invA
			dst[base+2] = float32(pix[off+2]) + bgB*invA
			off += 4
		}
	default:
		for x := 0; x < width; x++ {
			r16, g16, b16, a16 := img.At(minX+x, y).RGBA()
			invA := 1.0 - float32(a16)*(1.0/65535.0)
			base := x * 3
			dst[base] = float32(r16)*(255.0/65535.0) + bgR*invA
			dst[base+1] = float32(g16)*(255.0/65535.0) + bgG*invA
			dst[base+2] = float32(b16)*(255.0/65535.0) + bgB*invA
		}
	}
}

func clampU8(v float32) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(v + 0.5)
}
