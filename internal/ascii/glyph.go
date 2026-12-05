package ascii

import "math/bits"

const (
	CellSubW = 8
	CellSubH = 16
)

type atlas struct {
	chars []byte
	tone  []float32
}

func defaultCharset() string {
	b := make([]byte, 0, 0x7E-0x20+1)
	for c := byte(0x20); c <= 0x7E; c++ {
		b = append(b, c)
	}
	return string(b)
}

// sanitizeCharset keeps unique printable ASCII characters (0x20..0x7E) in
// order, falling back to the default printable ASCII set if none remain.
func sanitizeCharset(charset string) []byte {
	if charset == "" {
		return []byte(defaultCharset())
	}
	var seen [128]bool
	chars := make([]byte, 0, len(charset))
	for _, r := range charset {
		if r >= 0x20 && r <= 0x7E && !seen[r] {
			seen[r] = true
			chars = append(chars, byte(r))
		}
	}
	if len(chars) == 0 {
		return []byte(defaultCharset())
	}
	return chars
}

func newAtlas(charset string) *atlas {
	chars := sanitizeCharset(charset)
	a := &atlas{chars: chars, tone: make([]float32, len(chars))}
	var maxInk int
	ink := make([]int, len(chars))
	for i, c := range chars {
		for _, row := range glyphBitmaps[c] {
			ink[i] += bits.OnesCount8(row)
		}
		maxInk = max(maxInk, ink[i])
	}
	for i := range chars {
		if maxInk > 0 {
			a.tone[i] = float32(ink[i]) / float32(maxInk)
		}
	}
	return a
}

func (a *atlas) pick(tone float32) byte {
	best, bestD := a.chars[0], float32(2)
	for i, t := range a.tone {
		d := t - tone
		if d < 0 {
			d = -d
		}
		if d < bestD {
			best, bestD = a.chars[i], d
		}
	}
	return best
}
