package cfp

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeImage(t *testing.T, dir, name string, w, h int) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), uint8(x + y), 255})
		}
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if strings.HasSuffix(name, ".png") {
		png.Encode(f, img)
	} else {
		jpeg.Encode(f, img, nil)
	}
}

func TestLoadPhoto(t *testing.T) {
	dir := t.TempDir()
	writeImage(t, dir, "wide.png", 2400, 1600)
	writeImage(t, dir, "small.jpg", 300, 300)

	url, err := LoadPhoto("wide.png", dir)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(url, "data:image/jpeg;base64,"))
	if err != nil {
		t.Fatal(err)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || format != "jpeg" || cfg.Width != 1000 || cfg.Height != 1000 {
		t.Errorf("got %s %dx%d (%v), want a 1000x1000 jpeg", format, cfg.Width, cfg.Height, err)
	}
	if len(raw) > photoMaxBytes {
		t.Errorf("photo is %d bytes, over the limit", len(raw))
	}

	if _, err := LoadPhoto("small.jpg", dir); err == nil || !strings.Contains(err.Error(), "too small") {
		t.Errorf("small photo: err = %v", err)
	}
	if _, err := LoadPhoto("", dir); err == nil {
		t.Error("an empty path must be refused")
	}
	if got, _ := LoadPhoto(url, dir); got != url {
		t.Error("an already converted photo must pass through")
	}
}
