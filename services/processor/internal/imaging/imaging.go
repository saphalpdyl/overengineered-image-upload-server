// Package imaging decodes images and produces thumbnails.
package imaging

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"

	// Register decoders with image.Decode.
	_ "image/gif"

	_ "golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// ErrInvalidImage marks failures that retrying will not fix.
var ErrInvalidImage = errors.New("invalid image")

// MaxPixels guards against decompression bombs (tiny file, huge canvas).
const MaxPixels = 50_000_000

type Result struct {
	Width, Height int
	Format        string // jpeg, png, gif, webp, bmp
	Thumbnail     []byte
}

// Thumbnail decodes data and scales it to fit within maxDim x maxDim,
// preserving aspect ratio and never upscaling. JPEG sources produce JPEG
// thumbnails; everything else produces PNG, so transparency survives.
func Thumbnail(data []byte, maxDim int) (Result, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return Result{}, fmt.Errorf("%w: %v", ErrInvalidImage, err)
	}
	if cfg.Width*cfg.Height > MaxPixels {
		return Result{}, fmt.Errorf("%w: %dx%d exceeds %d pixels", ErrInvalidImage, cfg.Width, cfg.Height, MaxPixels)
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return Result{}, fmt.Errorf("%w: %v", ErrInvalidImage, err)
	}

	w, h := fit(cfg.Width, cfg.Height, maxDim)
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Over, nil)

	var buf bytes.Buffer
	if format == "jpeg" {
		err = jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 85})
	} else {
		err = png.Encode(&buf, dst)
	}
	if err != nil {
		return Result{}, err
	}
	return Result{Width: cfg.Width, Height: cfg.Height, Format: format, Thumbnail: buf.Bytes()}, nil
}

func fit(w, h, maxDim int) (int, int) {
	if w <= maxDim && h <= maxDim {
		return w, h
	}
	if w >= h {
		return maxDim, max(1, h*maxDim/w)
	}
	return max(1, w*maxDim/h), maxDim
}
