package imaging

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func pngOf(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := range w {
		img.Set(x, 0, color.RGBA{R: 255, A: 255})
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestThumbnailScalesDown(t *testing.T) {
	res, err := Thumbnail(pngOf(t, 1000, 500), 200)
	if err != nil {
		t.Fatal(err)
	}
	if res.Width != 1000 || res.Height != 500 || res.Format != "png" {
		t.Fatalf("got %+v", res)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(res.Thumbnail))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Width != 200 || cfg.Height != 100 {
		t.Fatalf("thumbnail is %dx%d, want 200x100", cfg.Width, cfg.Height)
	}
}

func TestThumbnailNoUpscale(t *testing.T) {
	res, err := Thumbnail(pngOf(t, 50, 80), 200)
	if err != nil {
		t.Fatal(err)
	}
	cfg, _, _ := image.DecodeConfig(bytes.NewReader(res.Thumbnail))
	if cfg.Width != 50 || cfg.Height != 80 {
		t.Fatalf("got %dx%d", cfg.Width, cfg.Height)
	}
}

func TestThumbnailRejectsGarbage(t *testing.T) {
	if _, err := Thumbnail([]byte("not an image"), 200); !errors.Is(err, ErrInvalidImage) {
		t.Fatalf("want ErrInvalidImage, got %v", err)
	}
}
