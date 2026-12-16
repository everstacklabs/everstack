package apppreview

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/stretchr/testify/require"
)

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
