package ascii

import (
	"errors"
	"image"

	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

const (
	CellSubW = 8
	CellSubH = 16

	numInternalCircles = 6
	numExternalCircles = 10

	circleRx = 0.39
	circleRy = 0.195
)

type circlePos struct {
	u, v float64
}

var internalCircleCenters = [numInternalCircles]circlePos{
	{0.25, 0.21},
	{0.75, 0.13},
	{0.25, 0.54},
	{0.75, 0.46},
	{0.25, 0.87},
	{0.75, 0.79},
}

var externalNeighbors = [numInternalCircles][]int{
	{0, 1, 2, 4},
	{0, 1, 3, 5},
	{2, 4, 6},
	{3, 5, 7},
	{4, 6, 8, 9},
	{5, 7, 8, 9},
}

func externalCircleCenters() [numExternalCircles]circlePos {
	ic := internalCircleCenters
	return [numExternalCircles]circlePos{
		{ic[4].u, ic[4].v - 1},
		{ic[5].u, ic[5].v - 1},
		{ic[1].u - 1, ic[1].v},
		{ic[0].u + 1, ic[0].v},
		{ic[3].u - 1, ic[3].v},
		{ic[2].u + 1, ic[2].v},
		{ic[5].u - 1, ic[5].v},
		{ic[4].u + 1, ic[4].v},
		{ic[0].u, ic[0].v + 1},
		{ic[1].u, ic[1].v + 1},
	}
}

type sampleTap struct {
	dx, dy int
	weight float32
}

type Glyph struct {
	Char  byte
	Shape [numInternalCircles]float32
}

type Atlas struct {
	Glyphs       []Glyph
	InternalTaps [numInternalCircles][]sampleTap
	ExternalTaps [numExternalCircles][]sampleTap
}

func DefaultCharset() string {
	b := make([]byte, 0, 95)
	for c := byte(0x20); c <= 0x7E; c++ {
		b = append(b, c)
	}
	return string(b)
}

func ValidateCharset(charset string) error {
	for i := 0; i < len(charset); i++ {
		if charset[i] < 0x20 || charset[i] > 0x7E {
			return errors.New("must contain only printable ASCII characters (space through ~)")
		}
	}
	return nil
}

func NewAtlas(charset string) *Atlas {
	if charset == "" {
		charset = DefaultCharset()
	}

	var seen [128]bool
	chars := make([]byte, 0, len(charset))
	for i := 0; i < len(charset); i++ {
		c := charset[i]
		if c >= 0x20 && c <= 0x7E && !seen[c] {
			seen[c] = true
			chars = append(chars, c)
		}
	}
	if len(chars) == 0 {
		chars = []byte(DefaultCharset())
	}

	face := basicfont.Face7x13
	glyphs := make([]Glyph, len(chars))

	var dimMax [numInternalCircles]float32
	for i, c := range chars {
		vec := measureGlyph(face, rune(c))
		glyphs[i] = Glyph{
			Char:  c,
			Shape: vec,
		}
		for d := 0; d < numInternalCircles; d++ {
			if vec[d] > dimMax[d] {
				dimMax[d] = vec[d]
			}
		}
	}

	for i := range glyphs {
		for d := 0; d < numInternalCircles; d++ {
			if dimMax[d] > 0 {
				glyphs[i].Shape[d] /= dimMax[d]
			}
		}
	}

	extCenters := externalCircleCenters()
	a := &Atlas{Glyphs: glyphs}
	fillTaps(a.InternalTaps[:], internalCircleCenters[:], true)
	fillTaps(a.ExternalTaps[:], extCenters[:], false)
	return a
}

func measureGlyph(face *basicfont.Face, r rune) [numInternalCircles]float32 {
	w := face.Advance
	h := face.Height

	dr, mask, maskp, _, ok := face.Glyph(fixed.P(0, face.Ascent), r)
	if !ok {
		return [numInternalCircles]float32{}
	}

	const sub = 4
	var ink [numInternalCircles]float64
	var area [numInternalCircles]float64

	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			lit := false
			if image.Pt(x, y).In(dr) {
				_, _, _, alpha := mask.At(maskp.X+(x-dr.Min.X), maskp.Y+(y-dr.Min.Y)).RGBA()
				lit = alpha > 0
			}

			for sy := 0; sy < sub; sy++ {
				v := (float64(y) + (float64(sy)+0.5)/sub) / float64(h)
				for sx := 0; sx < sub; sx++ {
					u := (float64(x) + (float64(sx)+0.5)/sub) / float64(w)
					for c := 0; c < numInternalCircles; c++ {
						du := (u - internalCircleCenters[c].u) / circleRx
						dv := (v - internalCircleCenters[c].v) / circleRy
						if du*du+dv*dv <= 1.0 {
							area[c]++
							if lit {
								ink[c]++
							}
						}
					}
				}
			}
		}
	}

	var vec [numInternalCircles]float32
	for c := 0; c < numInternalCircles; c++ {
		if area[c] > 0 {
			vec[c] = float32(ink[c] / area[c])
		}
	}
	return vec
}

func fillTaps(dst [][]sampleTap, centers []circlePos, clipToCell bool) {
	for i, c := range centers {
		dst[i] = circleTaps(c, clipToCell)
	}
}

func circleTaps(c circlePos, clipToCell bool) []sampleTap {
	minX := int((c.u-circleRx)*CellSubW) - 1
	maxX := int((c.u+circleRx)*CellSubW) + 1
	minY := int((c.v-circleRy)*CellSubH) - 1
	maxY := int((c.v+circleRy)*CellSubH) + 1

	if clipToCell {
		if minX < 0 {
			minX = 0
		}
		if maxX >= CellSubW {
			maxX = CellSubW - 1
		}
		if minY < 0 {
			minY = 0
		}
		if maxY >= CellSubH {
			maxY = CellSubH - 1
		}
	}

	const sub = 4
	var taps []sampleTap
	var totalWeight float64

	for dy := minY; dy <= maxY; dy++ {
		for dx := minX; dx <= maxX; dx++ {
			hits := 0
			for sy := 0; sy < sub; sy++ {
				v := (float64(dy) + (float64(sy)+0.5)/sub) / float64(CellSubH)
				dv := (v - c.v) / circleRy
				dv2 := dv * dv
				for sx := 0; sx < sub; sx++ {
					u := (float64(dx) + (float64(sx)+0.5)/sub) / float64(CellSubW)
					du := (u - c.u) / circleRx
					if du*du+dv2 <= 1.0 {
						hits++
					}
				}
			}
			if hits > 0 {
				w := float64(hits) / float64(sub*sub)
				taps = append(taps, sampleTap{dx: dx, dy: dy, weight: float32(w)})
				totalWeight += w
			}
		}
	}

	if totalWeight > 0 {
		inv := float32(1.0 / totalWeight)
		for i := range taps {
			taps[i].weight *= inv
		}
	}
	return taps
}

func (a *Atlas) MatchShape(v [numInternalCircles]float32) byte {
	bestChar := a.Glyphs[0].Char
	bestDist := float32(1e9)

	v0, v1, v2, v3, v4, v5 := v[0], v[1], v[2], v[3], v[4], v[5]
	for i := range a.Glyphs {
		g := &a.Glyphs[i].Shape
		d0 := v0 - g[0]
		d1 := v1 - g[1]
		d2 := v2 - g[2]
		d3 := v3 - g[3]
		d4 := v4 - g[4]
		d5 := v5 - g[5]
		dist := d0*d0 + d1*d1 + d2*d2 + d3*d3 + d4*d4 + d5*d5
		if dist < bestDist {
			bestDist = dist
			bestChar = a.Glyphs[i].Char
		}
	}
	return bestChar
}
