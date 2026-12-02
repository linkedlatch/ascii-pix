package ascii

import (
	"fmt"
	"strconv"
)

type ColorMode int

const (
	ColorNone ColorMode = iota
	ColorANSI256
	ColorTrue
)

func ParseColorMode(s string) (ColorMode, error) {
	switch s {
	case "", "none":
		return ColorNone, nil
	case "ansi256":
		return ColorANSI256, nil
	case "truecolor":
		return ColorTrue, nil
	default:
		return ColorNone, fmt.Errorf("unknown color mode %q (expected: none, ansi256, truecolor)", s)
	}
}

func (m ColorMode) String() string {
	switch m {
	case ColorANSI256:
		return "ansi256"
	case ColorTrue:
		return "truecolor"
	default:
		return "none"
	}
}

type RGB struct {
	R, G, B uint8
}

var xtermPalette = buildXtermPalette()

func buildXtermPalette() [256]RGB {
	var pal [256]RGB
	levels := [6]uint8{0, 95, 135, 175, 215, 255}
	for r := 0; r < 6; r++ {
		for g := 0; g < 6; g++ {
			for b := 0; b < 6; b++ {
				pal[16+36*r+6*g+b] = RGB{levels[r], levels[g], levels[b]}
			}
		}
	}
	for i := 0; i < 24; i++ {
		v := uint8(8 + 10*i)
		pal[232+i] = RGB{v, v, v}
	}
	return pal
}

func RGBToANSI256(c RGB) uint8 {
	r1, g1, b1 := int(c.R), int(c.G), int(c.B)
	bestIdx := uint8(16)
	bestDist := int(^uint(0) >> 1)

	for idx := 16; idx < 256; idx++ {
		p := xtermPalette[idx]
		r2, g2, b2 := int(p.R), int(p.G), int(p.B)
		rMean := (r1 + r2) >> 1
		dr, dg, db := r1-r2, g1-g2, b1-b2
		dist := ((512+rMean)*dr*dr)>>8 + 4*dg*dg + ((767-rMean)*db*db)>>8
		if dist < bestDist {
			bestDist = dist
			bestIdx = uint8(idx)
		}
	}
	return bestIdx
}

func appendFG256(dst []byte, idx uint8) []byte {
	dst = append(dst, "\x1b[38;5;"...)
	dst = strconv.AppendUint(dst, uint64(idx), 10)
	return append(dst, 'm')
}

func appendFGTrue(dst []byte, c RGB) []byte {
	dst = append(dst, "\x1b[38;2;"...)
	dst = strconv.AppendUint(dst, uint64(c.R), 10)
	dst = append(dst, ';')
	dst = strconv.AppendUint(dst, uint64(c.G), 10)
	dst = append(dst, ';')
	dst = strconv.AppendUint(dst, uint64(c.B), 10)
	return append(dst, 'm')
}
