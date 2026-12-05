# ascii-pix
Image to monochrome ASCII art in your terminal.

Each cell is drawn with the character whose ink coverage best matches the cell's average brightness.

## Requirements

- Go 1.26.5+
- `ffmpeg` and `ffprobe` in `PATH`
  - macOS: `brew install ffmpeg`
  - Linux: `sudo apt install ffmpeg` / `sudo dnf install ffmpeg` / `sudo pacman -S ffmpeg`
  - Windows: `winget install Gyan.FFmpeg` (reopen terminal after installing)
  - Other: https://ffmpeg.org/download.html

## Build

```sh
go build -o ascii-pix ./cmd/ascii-pix
```

## Usage

```text
ascii-pix [options] FILE
```

Use `-` as `FILE` to read from stdin. Options may come before or after `FILE`; if an option is given twice, the last value wins. For a file name that starts with `-`, put `--` before it: `ascii-pix -- -photo.png`.

```sh
./ascii-pix photo.jpg
./ascii-pix -W 120 photo.png
cat photo.jpg | ./ascii-pix -
./ascii-pix -W 100 -o art.txt photo.png
./ascii-pix -W 120 -o art.png photo.png
```

## Options

| Option | Default | Description |
| :--- | :--- | :--- |
| `-W`, `--width N` | terminal width, or `100` | Width in characters |
| `-H`, `--height N` | keep aspect ratio | Height in rows |
| `-o`, `--out FILE` | stdout | Save to `FILE`; `.png`/`.jpg` save an image, any other extension saves text |
| `--chars SET` | all printable ASCII | Characters to draw with (space through `~`) |
| `--aspect N` | `0.5` | Width-to-height ratio of your terminal font |
| `-h`, `--help` | | Show help |

`--aspect` applies only to terminal and text output; image exports always use 1:2 cells and ignore it.

## Exit Status

| Code | Meaning |
| :--- | :--- |
| `0` | Success |
| `1` | Error, including interruption with Ctrl+C |
| `2` | Invalid usage: an option that cannot be parsed, or not exactly one input file |

Image exports render each ASCII cell at `7×14` pixels (`basicfont.Face7x13` + 1px line spacing for an exact 1:2 aspect ratio), white on black.

## Architecture

```text
cmd/ascii-pix/
  main.go                    Entry point, Ctrl+C context, stdin spooling, image conversion
  flags.go                   Option parsing and help text
internal/media/
  media.go                   ffprobe metadata (incl. rotation) and ffmpeg RGB24 frame decoding
  export.go                  Image saving (.png/.jpg)
internal/ascii/
  glyph.go                   Charset handling and glyph ink-coverage ramp
  render.go                  Per-cell glyph selection and text output
  raster.go                  7x14 (1:2) bitmap rasterizer for PNG/JPEG export
```

## Test & Benchmark

```sh
go vet ./...
go test -race ./...
go test -run=^$ -bench=. -benchmem ./internal/ascii
```
