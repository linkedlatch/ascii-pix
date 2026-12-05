package ascii

import (
	"io"
	"math"
)

const defaultGridCols = 100

type Frame struct {
	Width  int
	Height int
	RGB    []byte
}

func (f Frame) grid() (cols, rows int) {
	return f.Width / CellSubW, f.Height / CellSubH
}

type Options struct {
	Charset string
}

type Renderer struct {
	atlas *atlas
}

func NewRenderer(opts Options) *Renderer {
	return &Renderer{atlas: newAtlas(opts.Charset)}
}

func (r *Renderer) Render(w io.Writer, frame Frame) error {
	cols, rows := frame.grid()
	if cols <= 0 || rows <= 0 {
		return nil
	}
	chars := r.chars(frame, cols, rows)
	out := make([]byte, 0, rows*(cols+1))
	for row := range rows {
		out = append(out, chars[row*cols:(row+1)*cols]...)
		out = append(out, '\n')
	}
	_, err := w.Write(out)
	return err
}

func (r *Renderer) chars(frame Frame, cols, rows int) []byte {
	chars := make([]byte, cols*rows)
	for row := range rows {
		for col := range cols {
			var y float32
			for dy := range CellSubH {
				p := ((row*CellSubH+dy)*frame.Width + col*CellSubW) * 3
				for range CellSubW {
					y += 0.2126*float32(frame.RGB[p]) + 0.7152*float32(frame.RGB[p+1]) + 0.0722*float32(frame.RGB[p+2])
					p += 3
				}
			}
			chars[row*cols+col] = r.atlas.pick(y / (CellSubW * CellSubH * 255))
		}
	}
	return chars
}

func OutputGrid(srcW, srcH, reqCols, reqRows, maxRows int, cellAspect float64) (cols, rows int) {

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
		fCols = defaultGridCols
		fRows = math.Round(fCols * imgRatio * cellAspect)
	}

	if reqRows <= 0 && maxRows > 0 && fRows > float64(maxRows) {
		fRows = float64(maxRows)
		fCols = math.Round(fRows / (imgRatio * cellAspect))
	}

	return int(max(fCols, 1)), int(max(fRows, 1))
}
