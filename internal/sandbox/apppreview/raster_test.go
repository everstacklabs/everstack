package apppreview

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBlankScreenshotRequiresExactlyOneOutputColor(t *testing.T) {
	screen := image.NewRGBA(image.Rect(0, 0, pageWidth, pageHeight))
	encode := func() []byte {
		var buf bytes.Buffer
		require.NoError(t, png.Encode(&buf, screen))
		return buf.Bytes()
	}
	for _, fill := range []color.Color{color.White, color.Black, color.RGBA{G: 128, B: 128, A: 255}} {
		draw.Draw(screen, screen.Bounds(), image.NewUniform(fill), image.Point{}, draw.Src)
		_, err := raster(encode(), false)
		require.ErrorIs(t, err, errCapture)
	}
	// Even one different output pixel (the last one) is enough.
	draw.Draw(screen, screen.Bounds(), image.White, image.Point{}, draw.Src)
	screen.Set(pageWidth-1, pageHeight-1, color.Black)
	_, err := raster(encode(), false)
	require.NoError(t, err)
}

func TestRasterIsBoundedAndReencoded(t *testing.T) {
	for _, tc := range []struct {
		icon                                 bool
		width, height, wantWidth, wantHeight int
	}{
		{false, 1360, 800, 680, 400}, {true, 96, 96, 96, 96},
	} {
		raw := image.NewNRGBA(image.Rect(0, 0, tc.width, tc.height))
		raw.Set(0, 0, color.NRGBA{G: 255, A: 255})
		var buf bytes.Buffer
		require.NoError(t, png.Encode(&buf, raw))
		buf.WriteString("untrusted suffix")
		data, err := raster(buf.Bytes(), tc.icon)
		require.NoError(t, err)
		require.NotContains(t, string(data), "untrusted suffix")
		cfg, err := png.DecodeConfig(bytes.NewReader(data))
		require.NoError(t, err)
		require.Equal(t, tc.wantWidth, cfg.Width)
		require.Equal(t, tc.wantHeight, cfg.Height)
		_, err = raster(buf.Bytes(), !tc.icon)
		require.Error(t, err)
	}
	for _, bad := range [][]byte{nil, []byte("<svg></svg>"), []byte("GIF89a"), make([]byte, maxShotBytes+1)} {
		_, err := raster(bad, false)
		require.Error(t, err)
	}
	_, err := raster(make([]byte, maxIconBytes+1), true)
	require.ErrorIs(t, err, errLimit)
}
