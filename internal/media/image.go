package media

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	_ "golang.org/x/image/webp"
)

type Kind int

const (
	KindImage Kind = iota
	KindVideo
)

const MaxImagePixels = 100_000_000

var imageExts = map[string]bool{
	".png":  true,
	".jpg":  true,
	".jpeg": true,
	".webp": true,
	".bmp":  true,
	".tif":  true,
	".tiff": true,
	".avif": true,
	".heic": true,
	".heif": true,
	".ppm":  true,
	".pgm":  true,
	".pbm":  true,
	".tga":  true,
	".qoi":  true,
	".exr":  true,
	".jxl":  true,
	".jp2":  true,
}

var videoExts = map[string]bool{
	".mp4":  true,
	".mov":  true,
	".mkv":  true,
	".webm": true,
	".avi":  true,
	".m4v":  true,
	".flv":  true,
	".wmv":  true,
	".ts":   true,
	".mts":  true,
	".ogv":  true,
	".3gp":  true,
}

func DetectKind(ctx context.Context, path string) (Kind, error) {
	info, err := os.Stat(path)
	if err != nil {
		return KindImage, err
	}
	if info.IsDir() {
		return KindImage, fmt.Errorf("%s: is a directory", path)
	}

	ext := strings.ToLower(filepath.Ext(path))
	if ext == ".gif" {
		if animated, err := isAnimatedGIF(path); err == nil {
			if animated {
				return KindVideo, nil
			}
			return KindImage, nil
		}
	}
	if imageExts[ext] {
		return KindImage, nil
	}
	if videoExts[ext] {
		return KindVideo, nil
	}

	if f, err := os.Open(path); err == nil {
		_, format, decErr := image.DecodeConfig(f)
		_ = f.Close()
		if decErr == nil {
			if format == "gif" {
				if animated, gErr := isAnimatedGIF(path); gErr == nil && animated {
					return KindVideo, nil
				}
			}
			return KindImage, nil
		}
	}

	vInfo, err := ProbeVideo(ctx, path)
	if err == nil {
		if vInfo.IsStillImage {
			return KindImage, nil
		}
		return KindVideo, nil
	}
	if ctx.Err() != nil {
		return KindImage, ctx.Err()
	}
	var missingErr *missingBinaryError
	if errors.As(err, &missingErr) {
		return KindImage, err
	}
	return KindImage, fmt.Errorf("%s: not a supported image or video", path)
}

func isAnimatedGIF(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()

	r := bufio.NewReader(f)
	var header [13]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return false, err
	}
	if string(header[:6]) != "GIF87a" && string(header[:6]) != "GIF89a" {
		return false, errors.New("not a gif")
	}
	if header[10]&0x80 != 0 {
		gctSize := 3 * (1 << ((header[10] & 0x07) + 1))
		if _, err := io.CopyN(io.Discard, r, int64(gctSize)); err != nil {
			return false, err
		}
	}

	frames := 0
	for {
		b, err := r.ReadByte()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return frames > 1, nil
			}
			return false, err
		}
		switch b {
		case 0x3B:
			return frames > 1, nil
		case 0x2C:
			frames++
			if frames > 1 {
				return true, nil
			}
			var desc [9]byte
			if _, err := io.ReadFull(r, desc[:]); err != nil {
				return false, err
			}
			if desc[8]&0x80 != 0 {
				lctSize := 3 * (1 << ((desc[8] & 0x07) + 1))
				if _, err := io.CopyN(io.Discard, r, int64(lctSize)); err != nil {
					return false, err
				}
			}
			if _, err := r.ReadByte(); err != nil {
				return false, err
			}
			if err := skipGIFSubBlocks(r); err != nil {
				return false, err
			}
		case 0x21:
			if _, err := r.ReadByte(); err != nil {
				return false, err
			}
			if err := skipGIFSubBlocks(r); err != nil {
				return false, err
			}
		default:
			return frames > 1, nil
		}
	}
}

func skipGIFSubBlocks(r *bufio.Reader) error {
	for {
		n, err := r.ReadByte()
		if err != nil {
			return err
		}
		if n == 0 {
			return nil
		}
		if _, err := io.CopyN(io.Discard, r, int64(n)); err != nil {
			return err
		}
	}
}

func DecodeImage(ctx context.Context, path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	cfg, _, cfgErr := image.DecodeConfig(f)
	if cfgErr == nil {
		if int64(cfg.Width)*int64(cfg.Height) > MaxImagePixels {
			_ = f.Close()
			return nil, fmt.Errorf("%s: image too large (%dx%d, limit %d pixels)", path, cfg.Width, cfg.Height, MaxImagePixels)
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			_ = f.Close()
			return nil, err
		}
	} else {
		_, _ = f.Seek(0, io.SeekStart)
	}
	img, format, decErr := image.Decode(f)
	_ = f.Close()
	if decErr == nil {
		if format == "jpeg" {
			if orient := readJPEGOrientation(path); orient > 1 {
				img = applyOrientation(img, orient)
			}
		}
		return img, nil
	}

	ffImg, ffErr := decodeImageWithFFmpeg(ctx, path)
	if ffErr == nil {
		return ffImg, nil
	}
	if errors.Is(decErr, image.ErrFormat) || ctx.Err() != nil {
		return nil, ffErr
	}
	return nil, fmt.Errorf("decode %s: %w", path, decErr)
}

func readJPEGOrientation(path string) int {
	f, err := os.Open(path)
	if err != nil {
		return 1
	}
	defer f.Close()

	var soi [2]byte
	if _, err := io.ReadFull(f, soi[:]); err != nil || soi[0] != 0xFF || soi[1] != 0xD8 {
		return 1
	}

	var hdr [2]byte
	for {
		if _, err := io.ReadFull(f, hdr[:1]); err != nil {
			return 1
		}
		if hdr[0] != 0xFF {
			return 1
		}
		marker := byte(0xFF)
		for marker == 0xFF {
			if _, err := io.ReadFull(f, hdr[:1]); err != nil {
				return 1
			}
			marker = hdr[0]
		}
		if marker == 0xD9 || marker == 0xDA {
			return 1
		}
		if (marker >= 0xD0 && marker <= 0xD8) || marker == 0x01 {
			continue
		}

		if _, err := io.ReadFull(f, hdr[:2]); err != nil {
			return 1
		}
		segLen := int(binary.BigEndian.Uint16(hdr[:2]))
		if segLen < 2 {
			return 1
		}
		payLen := segLen - 2

		if marker == 0xE1 && payLen >= 14 {
			payload := make([]byte, payLen)
			if _, err := io.ReadFull(f, payload); err != nil {
				return 1
			}
			if orient := parseEXIFOrientation(payload); orient > 0 {
				return orient
			}
			continue
		}

		if _, err := f.Seek(int64(payLen), io.SeekCurrent); err != nil {
			return 1
		}
	}
}

func parseEXIFOrientation(payload []byte) int {
	if len(payload) < 14 || string(payload[:6]) != "Exif\x00\x00" {
		return 0
	}
	tiff := payload[6:]
	var bo binary.ByteOrder
	switch string(tiff[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return 0
	}
	if bo.Uint16(tiff[2:4]) != 0x002A {
		return 0
	}
	ifdOff := int(bo.Uint32(tiff[4:8]))
	if ifdOff < 8 || ifdOff+2 > len(tiff) {
		return 0
	}
	numEntries := int(bo.Uint16(tiff[ifdOff : ifdOff+2]))
	off := ifdOff + 2
	for i := 0; i < numEntries && off+12 <= len(tiff); i, off = i+1, off+12 {
		if bo.Uint16(tiff[off:off+2]) == 0x0112 {
			val := int(bo.Uint16(tiff[off+8 : off+10]))
			if val >= 1 && val <= 8 {
				return val
			}
			return 0
		}
	}
	return 0
}

func applyOrientation(img image.Image, orient int) image.Image {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 || orient <= 1 || orient > 8 {
		return img
	}

	dstW, dstH := w, h
	if orient >= 5 {
		dstW, dstH = h, w
	}
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))

	for y := 0; y < dstH; y++ {
		for x := 0; x < dstW; x++ {
			var sx, sy int
			switch orient {
			case 2:
				sx, sy = w-1-x, y
			case 3:
				sx, sy = w-1-x, h-1-y
			case 4:
				sx, sy = x, h-1-y
			case 5:
				sx, sy = y, x
			case 6:
				sx, sy = y, h-1-x
			case 7:
				sx, sy = w-1-y, h-1-x
			case 8:
				sx, sy = w-1-y, x
			}
			dst.Set(x, y, img.At(b.Min.X+sx, b.Min.Y+sy))
		}
	}
	return dst
}

func decodeImageWithFFmpeg(ctx context.Context, path string) (image.Image, error) {
	ffmpegPath, err := requireBinary("ffmpeg", "required for extended image formats")
	if err != nil {
		return nil, err
	}

	cmd := exec.CommandContext(ctx, ffmpegPath,
		"-hide_banner",
		"-v", "error",
		"-i", ffmpegLocalPath(path),
		"-frames:v", "1",
		"-f", "image2pipe",
		"-vcodec", "png",
		"-",
	)
	var stdout bytes.Buffer
	stderr := newLimitedBuffer(maxStderrBytes)
	cmd.Stdout = &stdout
	cmd.Stderr = stderr

	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return nil, fmt.Errorf("ffmpeg decode %s: %s", path, msg)
		}
		return nil, fmt.Errorf("ffmpeg decode %s: %w", path, err)
	}

	img, err := png.Decode(&stdout)
	if err != nil {
		return nil, fmt.Errorf("decode ffmpeg png output for %s: %w", path, err)
	}
	return img, nil
}

func IsTextExportExt(path string) bool {
	return strings.ToLower(filepath.Ext(path)) == ".txt"
}

func IsImageExportExt(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png", ".jpg", ".jpeg":
		return true
	default:
		return false
	}
}

func IsVideoExportExt(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mp4", ".mov", ".mkv", ".webm", ".avi", ".gif":
		return true
	default:
		return false
	}
}

func SaveImage(path string, img image.Image) (retErr error) {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := f.Close(); cerr != nil && retErr == nil {
			retErr = cerr
		}
		if retErr != nil {
			_ = os.Remove(path)
		}
	}()

	switch strings.ToLower(filepath.Ext(path)) {
	case ".jpg", ".jpeg":
		return jpeg.Encode(f, img, &jpeg.Options{Quality: 92})
	default:
		return png.Encode(f, img)
	}
}
