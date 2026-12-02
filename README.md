# ascii-pix
Image &amp; video to ASCII art in your terminal — shape-aware, true color, exportable.

Each output cell is sampled with 6 staggered internal circles and 10 external boundary circles for global & directional contrast enhancement, then matched against normalized 6D glyph vectors across printable ASCII characters, with optional ANSI 256-color and 24-bit TrueColor output.

## Requirements

- Go 1.26.5+
- `ffmpeg` and `ffprobe` in `PATH` (optional for PNG/JPEG/WebP/static GIF; required for videos, animated GIFs, video export, and extended image formats such as AVIF/HEIC/TIFF)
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
# Monochrome ASCII art from an image
./ascii-pix photo.jpg

# Turn on color (truecolor when COLORTERM advertises it, otherwise 256 colors)
./ascii-pix -c -w 120 photo.png

# Pick a color mode explicitly
./ascii-pix --color ansi256 -w 120 photo.png

# Pipe from stdin
cat photo.jpg | ./ascii-pix -c -

# Play a video in the terminal at 24 FPS (Ctrl+C restores the terminal; Unix also supports Ctrl+Z and live resize)
./ascii-pix -c --fps 24 clip.mp4

# Invert brightness for light terminal backgrounds
./ascii-pix -i diagram.png

# Save as text, an image (.png/.jpg), or a video (.mp4/.mov/.mkv/.webm/.avi/.gif)
./ascii-pix -w 100 -o art.txt photo.png
./ascii-pix -c -w 120 -o art.png photo.png
./ascii-pix -c -w 120 -o art.mp4 clip.mp4
```

## Options

| Option | Default | Description |
| :--- | :--- | :--- |
| `-w`, `--width N` | terminal width, or `100` | Width in characters |
| `--height N` | keep aspect ratio | Height in rows |
| `-o`, `--out FILE` | stdout | Save to `FILE`; `.txt` saves text, `.png`/`.jpg` save an image, `.mp4`/`.mov`/`.mkv`/`.webm`/`.avi`/`.gif` save a video. Other extensions are rejected |
| `-c` | off | Turn on color; same as `--color auto` |
| `--color MODE` | `none` | `auto`, `truecolor`, `ansi256`, or `none`. `auto` picks `truecolor` when `COLORTERM` is `truecolor` or `24bit`, otherwise `ansi256`. Overrides `-c` |
| `-i`, `--invert` | off | Invert brightness for light terminal backgrounds (also composites alpha over white) |
| `--contrast N` | `2.0` | Stroke sharpness; higher is crisper (`>= 1.0`; `1.0` = off) |
| `--edge N` | `2.5` | Edge sharpening; reduces halos at borders (`>= 1.0`; `1.0` = off) |
| `--chars SET` | all printable ASCII | Characters to draw with (space through `~`) |
| `--fps N` | source rate, up to `60` | Video playback frame rate |
| `--loop` | off | Loop video playback until interrupted |
| `--aspect N` | `0.5` | Width-to-height ratio of your terminal font |
| `--workers N` | number of CPUs | Parallel workers |
| `-h`, `--help` | | Show help |

`--fps` and `--loop` apply only to video; with a still image they are ignored with a warning.

## Exit Status

| Code | Meaning |
| :--- | :--- |
| `0` | Success |
| `1` | Runtime error, such as an unreadable file or a failed export |
| `2` | Invalid usage, such as an unknown option or an out-of-range value |
| `128+N` | Stopped by signal N (`130` for Ctrl+C) |

Rasterized media exports render each ASCII cell at `7×14` pixels (`basicfont.Face7x13` + 1px line spacing for exact 1:2 aspect ratio, i.e. `cols×7` by `rows×14`; padded by at most 1px horizontally to even width for video codecs, preserving original audio tracks when supported by the container).

## Architecture

```text
cmd/ascii-pix/
  main.go                    Entry point, stdin spooling, terminal lifecycle, synchronized video player
  flags.go                   Option parsing, validation, color selection, help text
  errors.go                  Usage and signal errors, exit status mapping, user-facing error wording
  signals_unix.go            SIGWINCH (live resize) and SIGTSTP/SIGCONT (Ctrl+Z suspend/resume)
  signals_other.go           Non-Unix no-op signal hooks
internal/media/
  image.go                   Format detection, stdlib PNG/JPEG/GIF/WebP + EXIF + ffmpeg fallback, image saving
  video.go                   ffprobe metadata (incl. rotation), RGB24 ffmpeg decoder/encoder pipes
internal/ascii/
  glyph.go                   7x13 bitmap 6D glyph atlas, 6 internal + 10 external circle kernels
  resample.go                Separable exact area-averaging & bilinear RGB24 resampler
  color.go                   Color modes, Redmean xterm-256 mapping & ANSI SGR writer
  render.go                  Unified Frame renderer (Alex Harri 6D pipeline, cell mean RGB, row workers)
  raster.go                  7x14 (1:2) bitmap rasterizer for PNG/JPEG/MP4/GIF export
```

## Test & Benchmark

```sh
go vet ./...
go test -race ./...
go test -run=^$ -bench=. -benchmem ./internal/ascii
```
