package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestDetectAndDecodePNG(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sample.png")

	img := image.NewRGBA(image.Rect(0, 0, 32, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 32; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x * 8), G: uint8(y * 16), B: 128, A: 255})
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	_ = f.Close()

	ctx := context.Background()
	kind, err := DetectKind(ctx, path)
	if err != nil {
		t.Fatalf("DetectKind: %v", err)
	}
	if kind != KindImage {
		t.Fatalf("DetectKind(png) = %v, want KindImage", kind)
	}

	decoded, err := DecodeImage(ctx, path)
	if err != nil {
		t.Fatalf("DecodeImage: %v", err)
	}
	if decoded.Bounds().Dx() != 32 || decoded.Bounds().Dy() != 16 {
		t.Fatalf("decoded size = %v, want 32x16", decoded.Bounds())
	}
}

func TestJPEGEXIFOrientation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rotated.jpg")

	img := image.NewRGBA(image.Rect(0, 0, 32, 16))
	var raw bytes.Buffer
	if err := jpeg.Encode(&raw, img, nil); err != nil {
		t.Fatal(err)
	}
	b := raw.Bytes()

	var app1 bytes.Buffer
	app1.Write([]byte{0xFF, 0xE1})
	tiff := make([]byte, 26)
	copy(tiff[0:2], "MM")
	binary.BigEndian.PutUint16(tiff[2:4], 0x002A)
	binary.BigEndian.PutUint32(tiff[4:8], 8)
	binary.BigEndian.PutUint16(tiff[8:10], 1)
	binary.BigEndian.PutUint16(tiff[10:12], 0x0112)
	binary.BigEndian.PutUint16(tiff[12:14], 3)
	binary.BigEndian.PutUint32(tiff[14:18], 1)
	binary.BigEndian.PutUint16(tiff[18:20], 6)
	payloadLen := 2 + 6 + len(tiff)
	var lenBuf [2]byte
	binary.BigEndian.PutUint16(lenBuf[:], uint16(payloadLen))
	app1.Write(lenBuf[:])
	app1.WriteString("Exif\x00\x00")
	app1.Write(tiff)

	var withExif bytes.Buffer
	withExif.Write(b[:2])
	withExif.Write(app1.Bytes())
	withExif.Write(b[2:])

	if err := os.WriteFile(path, withExif.Bytes(), 0644); err != nil {
		t.Fatal(err)
	}

	decoded, err := DecodeImage(context.Background(), path)
	if err != nil {
		t.Fatalf("DecodeImage(exif jpeg): %v", err)
	}
	if decoded.Bounds().Dx() != 16 || decoded.Bounds().Dy() != 32 {
		t.Fatalf("rotated jpeg size = %dx%d, want 16x32", decoded.Bounds().Dx(), decoded.Bounds().Dy())
	}
}

func TestGIFAnimatedDetection(t *testing.T) {
	dir := t.TempDir()
	pal := color.Palette{color.Black, color.White}
	frame1 := image.NewPaletted(image.Rect(0, 0, 8, 8), pal)
	frame2 := image.NewPaletted(image.Rect(0, 0, 8, 8), pal)

	staticPath := filepath.Join(dir, "static.gif")
	f1, err := os.Create(staticPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := gif.EncodeAll(f1, &gif.GIF{Image: []*image.Paletted{frame1}, Delay: []int{0}}); err != nil {
		_ = f1.Close()
		t.Fatal(err)
	}
	_ = f1.Close()

	animPath := filepath.Join(dir, "anim.gif")
	f2, err := os.Create(animPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := gif.EncodeAll(f2, &gif.GIF{Image: []*image.Paletted{frame1, frame2}, Delay: []int{10, 10}}); err != nil {
		_ = f2.Close()
		t.Fatal(err)
	}
	_ = f2.Close()

	ctx := context.Background()
	if k, err := DetectKind(ctx, staticPath); err != nil || k != KindImage {
		t.Fatalf("DetectKind(static.gif) = (%v, %v), want KindImage", k, err)
	}
	if k, err := DetectKind(ctx, animPath); err != nil || k != KindVideo {
		t.Fatalf("DetectKind(anim.gif) = (%v, %v), want KindVideo", k, err)
	}
}

func TestProbeAndStreamVideo(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not installed")
	}

	dir := t.TempDir()
	videoPath := filepath.Join(dir, "clip.mp4")

	gen := exec.Command("ffmpeg",
		"-hide_banner", "-v", "error",
		"-f", "lavfi", "-i", "testsrc2=size=160x90:rate=10:duration=0.5",
		"-pix_fmt", "yuv420p",
		videoPath,
	)
	if out, err := gen.CombinedOutput(); err != nil {
		t.Fatalf("generate test mp4: %v (%s)", err, string(out))
	}

	ctx := context.Background()
	kind, err := DetectKind(ctx, videoPath)
	if err != nil {
		t.Fatalf("DetectKind(mp4): %v", err)
	}
	if kind != KindVideo {
		t.Fatalf("DetectKind(mp4) = %v, want KindVideo", kind)
	}

	info, err := ProbeVideo(ctx, videoPath)
	if err != nil {
		t.Fatalf("ProbeVideo: %v", err)
	}
	if info.Width != 160 || info.Height != 90 {
		t.Errorf("video dimensions = %dx%d, want 160x90", info.Width, info.Height)
	}
	if info.FPS < 9.5 || info.FPS > 10.5 {
		t.Errorf("video FPS = %v, want ~10", info.FPS)
	}

	stream, err := OpenVideoStream(ctx, videoPath, 64, 32, VideoStreamOptions{TargetFPS: info.FPS})
	if err != nil {
		t.Fatalf("OpenVideoStream: %v", err)
	}
	defer stream.Close()

	buf := make([]byte, stream.FrameSize())
	frames := 0
	for {
		err := stream.ReadFrame(buf)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("ReadFrame %d: %v", frames, err)
		}
		frames++
	}
	if frames != 5 {
		t.Errorf("read %d frames, want 5", frames)
	}

	stillPath := filepath.Join(dir, "still_noext")
	genStill := exec.Command("ffmpeg",
		"-hide_banner", "-v", "error",
		"-f", "lavfi", "-i", "color=c=red:s=32x16:d=0.1",
		"-frames:v", "1",
		"-f", "image2", "-vcodec", "bmp",
		stillPath,
	)
	if out, err := genStill.CombinedOutput(); err != nil {
		t.Fatalf("generate bmp still: %v (%s)", err, string(out))
	}
	if k, err := DetectKind(ctx, stillPath); err != nil || k != KindImage {
		t.Fatalf("DetectKind(extensionless bmp) = (%v, %v), want KindImage", k, err)
	}
}

func TestWhiteBGTransparentAnimatedGIF(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}

	dir := t.TempDir()
	gifPath := filepath.Join(dir, "transparent.gif")

	pal := color.Palette{color.Transparent, color.Black}
	f1 := image.NewPaletted(image.Rect(0, 0, 16, 16), pal)
	f2 := image.NewPaletted(image.Rect(0, 0, 16, 16), pal)
	f3 := image.NewPaletted(image.Rect(0, 0, 16, 16), pal)
	f, err := os.Create(gifPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := gif.EncodeAll(f, &gif.GIF{
		Image: []*image.Paletted{f1, f2, f3},
		Delay: []int{10, 10, 10},
	}); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	_ = f.Close()

	for _, whiteBG := range []bool{false, true} {
		stream, err := OpenVideoStream(context.Background(), gifPath, 16, 16, VideoStreamOptions{
			TargetFPS: 10,
			WhiteBG:   whiteBG,
		})
		if err != nil {
			t.Fatalf("OpenVideoStream(WhiteBG=%v): %v", whiteBG, err)
		}

		buf := make([]byte, stream.FrameSize())
		frames := 0
		for {
			err := stream.ReadFrame(buf)
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				_ = stream.Close()
				t.Fatalf("ReadFrame(WhiteBG=%v, %d): %v", whiteBG, frames, err)
			}
			if whiteBG {
				if buf[0] < 250 || buf[1] < 250 || buf[2] < 250 {
					t.Errorf("WhiteBG=true frame %d pixel 0 = (%d,%d,%d), want white", frames, buf[0], buf[1], buf[2])
				}
			} else {
				if buf[0] > 5 || buf[1] > 5 || buf[2] > 5 {
					t.Errorf("WhiteBG=false frame %d pixel 0 = (%d,%d,%d), want black", frames, buf[0], buf[1], buf[2])
				}
			}
			frames++
		}
		_ = stream.Close()
		if frames != 3 {
			t.Errorf("WhiteBG=%v animated GIF produced %d frames, want 3", whiteBG, frames)
		}
	}
}

func TestSaveImageAndVideoWriter(t *testing.T) {
	dir := t.TempDir()

	img := image.NewRGBA(image.Rect(0, 0, 28, 26))
	for y := 0; y < 26; y++ {
		for x := 0; x < 28; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 100, G: 180, B: 220, A: 255})
		}
	}
	for _, name := range []string{"out.png", "out.jpg"} {
		outPath := filepath.Join(dir, name)
		if err := SaveImage(outPath, img); err != nil {
			t.Fatalf("SaveImage(%s): %v", name, err)
		}
		decoded, err := DecodeImage(context.Background(), outPath)
		if err != nil {
			t.Fatalf("DecodeImage(%s): %v", name, err)
		}
		if decoded.Bounds().Dx() != 28 || decoded.Bounds().Dy() != 26 {
			t.Errorf("%s size = %v, want 28x26", name, decoded.Bounds())
		}
	}

	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not installed")
	}

	ctx := context.Background()
	frame := make([]byte, 32*26*3)
	for i := 0; i < len(frame); i += 3 {
		frame[i], frame[i+1], frame[i+2] = 60, 200, 120
	}

	for _, name := range []string{"out.mp4", "out.gif"} {
		outPath := filepath.Join(dir, name)
		w, err := OpenVideoWriter(ctx, outPath, "", 32, 26, 10)
		if err != nil {
			t.Fatalf("OpenVideoWriter(%s): %v", name, err)
		}
		for i := 0; i < 4; i++ {
			if err := w.WriteFrame(frame); err != nil {
				w.Abort()
				t.Fatalf("WriteFrame(%s, %d): %v", name, i, err)
			}
		}
		if err := w.Close(); err != nil {
			t.Fatalf("Close(%s): %v", name, err)
		}
		info, err := ProbeVideo(ctx, outPath)
		if err != nil {
			t.Fatalf("ProbeVideo(%s): %v", name, err)
		}
		if info.Width != 32 || info.Height != 26 {
			t.Errorf("%s dimensions = %dx%d, want 32x26", name, info.Width, info.Height)
		}
	}
}

func TestMissingBinaryMessage(t *testing.T) {
	t.Setenv("PATH", "")

	dir := t.TempDir()
	unknownPath := filepath.Join(dir, "clip")
	if err := os.WriteFile(unknownPath, []byte("not-a-stdlib-image"), 0644); err != nil {
		t.Fatal(err)
	}

	_, err := DetectKind(context.Background(), unknownPath)
	if err == nil {
		t.Fatal("expected missing binary error when PATH is empty")
	}
	if !strings.Contains(err.Error(), "https://ffmpeg.org/download.html") {
		t.Errorf("error missing ffmpeg download hint: %v", err)
	}
}

func TestVideoWriterErrorNoRaceAndAVIWithOpus(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not installed")
	}

	ctx := context.Background()
	dir := t.TempDir()

	badOut := filepath.Join(dir, "missing_dir", "out.mp4")
	w, err := OpenVideoWriter(ctx, badOut, "", 32, 28, 10)
	if err != nil {
		t.Fatalf("OpenVideoWriter: %v", err)
	}
	bigFrame := make([]byte, 32*28*3)
	var writeErr error
	for i := 0; i < 200; i++ {
		if err := w.WriteFrame(bigFrame); err != nil {
			writeErr = err
			break
		}
	}
	if writeErr == nil {
		writeErr = w.Close()
	} else {
		w.Abort()
	}
	if writeErr == nil {
		t.Fatal("expected error writing video to nonexistent directory")
	}

	opusWebm := filepath.Join(dir, "foo:bar.webm")
	gen := exec.Command("ffmpeg",
		"-hide_banner", "-v", "error",
		"-f", "lavfi", "-i", "testsrc2=size=64x64:rate=10:duration=0.3",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=0.3",
		"-c:v", "libvpx-vp9", "-c:a", "libopus",
		"file:"+opusWebm,
	)
	if out, err := gen.CombinedOutput(); err != nil {
		t.Fatalf("generate opus webm: %v (%s)", err, string(out))
	}

	if _, err := ProbeVideo(ctx, opusWebm); err != nil {
		t.Fatalf("ProbeVideo(colon filename): %v", err)
	}

	aviOut := filepath.Join(dir, "out.avi")
	aw, err := OpenVideoWriter(ctx, aviOut, opusWebm, 32, 28, 10)
	if err != nil {
		t.Fatalf("OpenVideoWriter(avi): %v", err)
	}
	for i := 0; i < 3; i++ {
		if err := aw.WriteFrame(bigFrame); err != nil {
			aw.Abort()
			t.Fatalf("WriteFrame(avi, %d): %v", i, err)
		}
	}
	if err := aw.Close(); err != nil {
		t.Fatalf("Close(avi with opus audio): %v", err)
	}
	info, err := ProbeVideo(ctx, aviOut)
	if err != nil {
		t.Fatalf("ProbeVideo(avi): %v", err)
	}
	if info.Width != 32 || info.Height != 28 {
		t.Errorf("avi dimensions = %dx%d, want 32x28", info.Width, info.Height)
	}
}

func TestDecodeImageRejectsOversizedDimensions(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "huge.png")

	var buf bytes.Buffer
	buf.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], 20000)
	binary.BigEndian.PutUint32(ihdr[4:8], 20000)
	ihdr[8] = 8
	ihdr[9] = 2
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(ihdr)))
	chunk := append([]byte("IHDR"), ihdr...)
	var crcBuf [4]byte
	binary.BigEndian.PutUint32(crcBuf[:], crc32.ChecksumIEEE(chunk))
	buf.Write(lenBuf[:])
	buf.Write(chunk)
	buf.Write(crcBuf[:])

	if err := os.WriteFile(path, buf.Bytes(), 0644); err != nil {
		t.Fatal(err)
	}

	_, err := DecodeImage(context.Background(), path)
	if err == nil || !strings.Contains(err.Error(), "image too large") {
		t.Fatalf("DecodeImage(20000x20000) = %v, want image too large error", err)
	}
}
