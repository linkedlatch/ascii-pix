package ascii

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"runtime"
	"sync"
)

const (
	lumaWeightR float32 = 0.2126 / 255.0
	lumaWeightG float32 = 0.7152 / 255.0
	lumaWeightB float32 = 0.0722 / 255.0

	MaxGridCells = 65535
)

var ErrOutputTooLarge = errors.New("output too large")

type Frame struct {
	Width  int
	Height int
	RGB    []byte
}

type Options struct {
	Color       ColorMode
	Charset     string
	Contrast    float64
	Directional float64
	Invert      bool
	Workers     int
}

func DefaultOptions() Options {
	return Options{
		Color:       ColorNone,
		Charset:     DefaultCharset(),
		Contrast:    2.0,
		Directional: 2.5,
		Invert:      false,
		Workers:     0,
	}
}

type Renderer struct {
	atlas      *Atlas
	opts       Options
	workers    int
	luma       []float32
	rowBuffers [][]byte
}

func NewRenderer(opts Options) *Renderer {
	if math.IsNaN(opts.Contrast) || math.IsInf(opts.Contrast, 0) || opts.Contrast < 1.0 {
		opts.Contrast = 1.0
	}
	if math.IsNaN(opts.Directional) || math.IsInf(opts.Directional, 0) || opts.Directional < 1.0 {
		opts.Directional = 1.0
	}
	workers := opts.Workers
	if workers <= 0 {
		workers = runtime.GOMAXPROCS(0)
	}
	if workers < 1 {
		workers = 1
	}

	return &Renderer{
		atlas:   NewAtlas(opts.Charset),
		opts:    opts,
		workers: workers,
	}
}

func (r *Renderer) Render(frame Frame, out *bytes.Buffer) error {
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

	r.computeLuminance(frame)

	if len(r.rowBuffers) < rows {
		r.rowBuffers = make([][]byte, rows)
	}

	workers := r.workers
	if workers > rows {
		workers = rows
	}

	if workers == 1 {
		for row := 0; row < rows; row++ {
			r.rowBuffers[row] = r.renderRow(frame, cols, row, r.rowBuffers[row][:0])
		}
	} else {
		var wg sync.WaitGroup
		wg.Add(workers)
		for w := 0; w < workers; w++ {
			start := rowRangeStart(rows, workers, w)
			end := rowRangeStart(rows, workers, w+1)
			go func(start, end int) {
				defer wg.Done()
				for row := start; row < end; row++ {
					r.rowBuffers[row] = r.renderRow(frame, cols, row, r.rowBuffers[row][:0])
				}
			}(start, end)
		}
		wg.Wait()
	}

	for row := 0; row < rows; row++ {
		out.Write(r.rowBuffers[row])
	}
	return nil
}

func rowRangeStart(rows, workers, idx int) int {
	return (rows * idx) / workers
}

func (r *Renderer) computeLuminance(frame Frame) {
	n := frame.Width * frame.Height
	if cap(r.luma) < n {
		r.luma = make([]float32, n)
	} else {
		r.luma = r.luma[:n]
	}

	rgb := frame.RGB
	if r.opts.Invert {
		for i, p := 0, 0; i < n; i, p = i+1, p+3 {
			y := float32(rgb[p])*lumaWeightR + float32(rgb[p+1])*lumaWeightG + float32(rgb[p+2])*lumaWeightB
			r.luma[i] = 1.0 - y
		}
	} else {
		for i, p := 0, 0; i < n; i, p = i+1, p+3 {
			r.luma[i] = float32(rgb[p])*lumaWeightR + float32(rgb[p+1])*lumaWeightG + float32(rgb[p+2])*lumaWeightB
		}
	}
}

func (r *Renderer) renderRow(frame Frame, cols, row int, dst []byte) []byte {
	cellY0 := row * CellSubH

	hasFG := false
	var lastFG RGB
	var last256 uint8

	for col := 0; col < cols; col++ {
		cellX0 := col * CellSubW
		ch := r.matchCellShape(frame.Width, frame.Height, cellX0, cellY0)

		switch r.opts.Color {
		case ColorNone:
			dst = append(dst, ch)

		case ColorANSI256:
			if ch == ' ' {
				dst = append(dst, ' ')
				continue
			}
			idx := RGBToANSI256(r.cellForegroundColor(frame, cellX0, cellY0))
			if !hasFG || idx != last256 {
				dst = appendFG256(dst, idx)
				last256 = idx
				hasFG = true
			}
			dst = append(dst, ch)

		case ColorTrue:
			if ch == ' ' {
				dst = append(dst, ' ')
				continue
			}
			fg := r.cellForegroundColor(frame, cellX0, cellY0)
			if !hasFG || fg != lastFG {
				dst = appendFGTrue(dst, fg)
				lastFG = fg
				hasFG = true
			}
			dst = append(dst, ch)
		}
	}

	if hasFG {
		dst = append(dst, "\x1b[0m"...)
	}
	return append(dst, '\n')
}

func (r *Renderer) matchCellShape(frameW, frameH, cellX0, cellY0 int) byte {
	var v [numInternalCircles]float32
	for c := 0; c < numInternalCircles; c++ {
		v[c] = r.sampleCircle(frameW, frameH, cellX0, cellY0, r.atlas.InternalTaps[c])
	}

	if r.opts.Directional > 1.0 {
		var ext [numExternalCircles]float32
		for e := 0; e < numExternalCircles; e++ {
			ext[e] = r.sampleCircle(frameW, frameH, cellX0, cellY0, r.atlas.ExternalTaps[e])
		}
		p := r.opts.Directional
		for c := 0; c < numInternalCircles; c++ {
			m := v[c]
			for _, eIdx := range externalNeighbors[c] {
				if ext[eIdx] > m {
					m = ext[eIdx]
				}
			}
			if m > 1e-6 && v[c] < m {
				v[c] = m * float32(math.Pow(float64(v[c]/m), p))
			}
		}
	}

	if r.opts.Contrast > 1.0 {
		m := v[0]
		for c := 1; c < numInternalCircles; c++ {
			if v[c] > m {
				m = v[c]
			}
		}
		if m > 1e-6 {
			p := r.opts.Contrast
			for c := 0; c < numInternalCircles; c++ {
				if v[c] < m {
					v[c] = m * float32(math.Pow(float64(v[c]/m), p))
				}
			}
		}
	}

	return r.atlas.MatchShape(v)
}

func (r *Renderer) sampleCircle(frameW, frameH, cellX0, cellY0 int, taps []sampleTap) float32 {
	var sum float32
	maxX := frameW - 1
	maxY := frameH - 1
	luma := r.luma

	for i := range taps {
		x := cellX0 + taps[i].dx
		if x < 0 {
			x = 0
		} else if x > maxX {
			x = maxX
		}
		y := cellY0 + taps[i].dy
		if y < 0 {
			y = 0
		} else if y > maxY {
			y = maxY
		}
		sum += luma[y*frameW+x] * taps[i].weight
	}
	return sum
}

func (r *Renderer) cellForegroundColor(frame Frame, cellX0, cellY0 int) RGB {
	var sumR, sumG, sumB uint32
	rgb := frame.RGB
	frameW := frame.Width

	for dy := 0; dy < CellSubH; dy++ {
		p := ((cellY0+dy)*frameW + cellX0) * 3
		for dx := 0; dx < CellSubW; dx++ {
			sumR += uint32(rgb[p])
			sumG += uint32(rgb[p+1])
			sumB += uint32(rgb[p+2])
			p += 3
		}
	}

	const n = CellSubW * CellSubH
	return RGB{
		R: uint8((sumR + n/2) / n),
		G: uint8((sumG + n/2) / n),
		B: uint8((sumB + n/2) / n),
	}
}

func OutputGrid(srcW, srcH, reqCols, reqRows, maxRows int, cellAspect float64) (cols, rows int, err error) {
	if srcW <= 0 || srcH <= 0 {
		return 80, 24, nil
	}
	if math.IsNaN(cellAspect) || math.IsInf(cellAspect, 0) || cellAspect <= 0 {
		cellAspect = 0.5
	}

	imgRatio := float64(srcH) / float64(srcW)
	var fCols, fRows float64

	switch {
	case reqCols > 0 && reqRows > 0:
		fCols, fRows = float64(reqCols), float64(reqRows)
	case reqCols > 0:
		fCols = float64(reqCols)
		fRows = math.Round(fCols * imgRatio * cellAspect)
	case reqRows > 0:
		fRows = float64(reqRows)
		fCols = math.Round(fRows / (imgRatio * cellAspect))
	default:
		fCols = 100
		fRows = math.Round(fCols * imgRatio * cellAspect)
	}

	if reqRows <= 0 && maxRows > 0 && fRows > float64(maxRows) {
		fRows = float64(maxRows)
		fCols = math.Round(fRows / (imgRatio * cellAspect))
	}

	if math.IsNaN(fCols) || math.IsInf(fCols, 0) || math.IsNaN(fRows) || math.IsInf(fRows, 0) {
		return 0, 0, fmt.Errorf("output grid dimensions overflowed")
	}
	if fCols < 1 {
		fCols = 1
	}
	if fRows < 1 {
		fRows = 1
	}
	if fCols > MaxGridCells || fRows > MaxGridCells || fCols*fRows > MaxGridCells {
		return 0, 0, fmt.Errorf("%w: %.0fx%.0f characters (limit %d)", ErrOutputTooLarge, fCols, fRows, MaxGridCells)
	}

	return int(fCols), int(fRows), nil
}
