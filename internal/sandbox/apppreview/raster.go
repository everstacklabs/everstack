package apppreview

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
)

const (
	pageWidth, pageHeight = 1360, 800
	iconSize              = 96
	maxShotBytes          = 5 << 20
	maxIconBytes          = 64 << 10
	maxStoredBytes        = 1 << 20
)

// Only a fixed-size PNG from Page.captureScreenshot may cross the renderer
// boundary. Check before decoding, then write only the pixels into a new PNG.
// No renderer metadata, trailing bytes, embedded files or original icons.
func raster(raw []byte, icon bool) ([]byte, error) {
	w, h, inputLimit, outputLimit := pageWidth, pageHeight, maxShotBytes, maxStoredBytes
	if icon {
		w, h, inputLimit, outputLimit = iconSize, iconSize, maxIconBytes, maxIconBytes
	}
	if len(raw) == 0 || len(raw) > inputLimit {
		return nil, errLimit
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width != w || cfg.Height != h ||
		(cfg.ColorModel != color.RGBAModel && cfg.ColorModel != color.NRGBAModel) {
		return nil, errCapture
	}
	src, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, errCapture
	}
	var dst *image.RGBA
	if icon {
		dst = image.NewRGBA(image.Rect(0, 0, w, h))
		draw.Draw(dst, dst.Bounds(), src, image.Point{}, draw.Src)
	} else {
		// A 2x box filter gives a 680 x 400 card without storing full pages.
		dst = image.NewRGBA(image.Rect(0, 0, w/2, h/2))
		var first color.RGBA
		flat := true
		for y := 0; y < h; y += 2 {
			for x := 0; x < w; x += 2 {
				r, g, b, a := src.At(x, y).RGBA()
				for _, d := range [...]image.Point{{1, 0}, {0, 1}, {1, 1}} {
					rr, gg, bb, aa := src.At(x+d.X, y+d.Y).RGBA()
					r += rr
					g += gg
					b += bb
					a += aa
				}
				pixel := color.RGBA{uint8(r >> 10), uint8(g >> 10), uint8(b >> 10), uint8(a >> 10)}
				if x == 0 && y == 0 {
					first = pixel
				}
				flat = flat && pixel == first
				dst.SetRGBA(x/2, y/2, pixel)
			}
		}
		// Reject only a perfectly uniform card. A sparse page is valid,
		// and a deliberately solid app icon is independent of this check.
		if flat {
			return nil, errCapture
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, dst); err != nil || buf.Len() > outputLimit {
		return nil, errLimit
	}
	return buf.Bytes(), nil
}
