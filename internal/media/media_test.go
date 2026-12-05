package media

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func requireFFmpeg(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not installed")
	}
}

func TestProbeAndDecodePNG(t *testing.T) {
	requireFFmpeg(t)

	dir := t.TempDir()
	path := filepath.Join(dir, "sample.png")

	img := image.NewRGBA(image.Rect(0, 0, 32, 16))
	for y := range 16 {
		for x := range 32 {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x * 8), G: uint8(y * 16), B: 128, A: 255})
		}
	}
	if err := SaveImage(path, img); err != nil {
		t.Fatal(err)
	}

	ctx := t.Context()
	info, err := Probe(ctx, path)
	if err != nil {
		t.Fatalf("Probe(png): %v", err)
	}
	if info.Width != 32 || info.Height != 16 {
		t.Fatalf("Probe(png) size = %dx%d, want 32x16", info.Width, info.Height)
	}

	rgb, err := DecodeFrame(ctx, path, 16, 8)
	if err != nil {
		t.Fatalf("DecodeFrame(png): %v", err)
	}
	if len(rgb) != 16*8*3 {
		t.Fatalf("decoded len = %d, want %d", len(rgb), 16*8*3)
	}

	transPath := filepath.Join(dir, "transparent.png")
	if err := SaveImage(transPath, image.NewNRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	blk, err := DecodeFrame(ctx, transPath, 2, 2)
	if err != nil {
		t.Fatalf("DecodeFrame(transparent, black): %v", err)
	}
	if blk[0] != 0 || blk[1] != 0 || blk[2] != 0 {
		t.Errorf("transparent over black = (%d,%d,%d), want (0,0,0)", blk[0], blk[1], blk[2])
	}
}

func TestJPEGEXIFOrientation(t *testing.T) {
	requireFFmpeg(t)

	dir := t.TempDir()
	path := filepath.Join(dir, "rotated.jpg")

	img := image.NewRGBA(image.Rect(0, 0, 32, 16))
	for y := range 16 {
		for x := range 32 {
			c := color.RGBA{R: 255, A: 255}
			if x >= 16 {
				c = color.RGBA{B: 255, A: 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	var raw bytes.Buffer
	if err := jpeg.Encode(&raw, img, &jpeg.Options{Quality: 95}); err != nil {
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

	if err := os.WriteFile(path, withExif.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	ctx := t.Context()
	info, err := Probe(ctx, path)
	if err != nil {
		t.Fatalf("Probe(exif jpeg): %v", err)
	}
	if info.Width != 16 || info.Height != 32 {
		t.Fatalf("rotated jpeg size = %dx%d, want 16x32", info.Width, info.Height)
	}

	rgb, err := DecodeFrame(ctx, path, 4, 8)
	if err != nil {
		t.Fatalf("DecodeFrame(exif jpeg): %v", err)
	}
	if rgb[0] < 200 || rgb[2] > 50 {
		t.Errorf("top pixel = (%d,%d,%d), want red", rgb[0], rgb[1], rgb[2])
	}
	last := len(rgb) - 3
	if rgb[last] > 50 || rgb[last+2] < 200 {
		t.Errorf("bottom pixel = (%d,%d,%d), want blue", rgb[last], rgb[last+1], rgb[last+2])
	}
}

func TestProbeErrorsAndRotation(t *testing.T) {
	requireFFmpeg(t)

	ctx := t.Context()
	dir := t.TempDir()

	audioPath := filepath.Join(dir, "audio.wav")
	genAudio := exec.Command("ffmpeg",
		"-hide_banner", "-v", "error",
		"-f", "lavfi", "-i", "sine=duration=0.2",
		"file:"+audioPath,
	)
	if out, err := genAudio.CombinedOutput(); err != nil {
		t.Fatalf("generate wav: %v (%s)", err, string(out))
	}
	if _, err := Probe(ctx, audioPath); err == nil {
		t.Fatal("Probe(audio.wav) succeeded, want error")
	}

	txtPath := filepath.Join(dir, "plain.txt")
	if err := os.WriteFile(txtPath, []byte("not media\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Probe(ctx, txtPath); err == nil {
		t.Fatal("Probe(plain.txt) succeeded, want error")
	}

	sarPath := filepath.Join(dir, "sar.mp4")
	genSAR := exec.Command("ffmpeg",
		"-hide_banner", "-v", "error",
		"-f", "lavfi", "-i", "color=c=blue:s=160x90:r=10:d=0.4,setsar=2/1",
		"-pix_fmt", "yuv420p",
		"file:"+sarPath,
	)
	if out, err := genSAR.CombinedOutput(); err != nil {
		t.Fatalf("generate sar mp4: %v (%s)", err, string(out))
	}
	rotPath := filepath.Join(dir, "sar_rot.mp4")
	genRot := exec.Command("ffmpeg",
		"-hide_banner", "-v", "error",
		"-display_rotation", "90",
		"-i", "file:"+sarPath,
		"-c", "copy",
		"file:"+rotPath,
	)
	if out, err := genRot.CombinedOutput(); err != nil {
		t.Fatalf("generate rotated mp4: %v (%s)", err, string(out))
	}

	info, err := Probe(ctx, rotPath)
	if err != nil {
		t.Fatalf("Probe(sar_rot.mp4): %v", err)
	}
	if info.Width != 90 || info.Height != 320 {
		t.Fatalf("sar_rot.mp4 dimensions = %dx%d, want 90x320", info.Width, info.Height)
	}
}

func TestSaveImage(t *testing.T) {
	dir := t.TempDir()

	img := image.NewRGBA(image.Rect(0, 0, 28, 26))
	for y := range 26 {
		for x := range 28 {
			img.SetRGBA(x, y, color.RGBA{R: 100, G: 180, B: 220, A: 255})
		}
	}
	for _, name := range []string{"out.png", "out.jpg"} {
		outPath := filepath.Join(dir, name)
		if err := SaveImage(outPath, img); err != nil {
			t.Fatalf("SaveImage(%s): %v", name, err)
		}
		f, err := os.Open(outPath)
		if err != nil {
			t.Fatalf("Open(%s): %v", name, err)
		}
		var cfg image.Config
		if strings.HasSuffix(name, ".jpg") {
			cfg, err = jpeg.DecodeConfig(f)
		} else {
			cfg, err = png.DecodeConfig(f)
		}
		_ = f.Close()
		if err != nil {
			t.Fatalf("DecodeConfig(%s): %v", name, err)
		}
		if cfg.Width != 28 || cfg.Height != 26 {
			t.Errorf("%s size = %dx%d, want 28x26", name, cfg.Width, cfg.Height)
		}
	}
}
