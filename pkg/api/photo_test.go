package api

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"math"
	"math/rand"
	"strings"
	"testing"
)

func dataURL(t *testing.T, img image.Image) string {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	return photoPrefix + base64.StdEncoding.EncodeToString(buf.Bytes())
}

// fakePortrait: a noisy background, a skin-coloured oval face and a dark
// shirt, with grain everywhere, like a photo (an invented picture).
func fakePortrait(w, h int, skin color.RGBA) image.Image {
	r := rand.New(rand.NewSource(1))
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			fx, fy := float64(x)/float64(w), float64(y)/float64(h)
			c := color.RGBA{uint8(60 + fx*120), uint8(90 + fy*90), uint8(150 - fx*60), 255}
			shade := 1.0
			if d := math.Pow((fx-0.5)/0.18, 2) + math.Pow((fy-0.38)/0.24, 2); d <= 1 {
				c, shade = skin, 1.15-0.35*d // light on the middle of the face
			} else if fy > 0.7 {
				c, shade = color.RGBA{40, 46, 70, 255}, 0.7+0.6*fx
			}
			n := func(v uint8) uint8 {
				return uint8(math.Max(0, math.Min(255, float64(v)*shade+r.NormFloat64()*12)))
			}
			img.Set(x, y, color.RGBA{n(c.R), n(c.G), n(c.B), 255})
		}
	}
	return img
}

func TestValidatePhoto(t *testing.T) {
	// Real-looking portraits pass, light and dark skin alike.
	for _, skin := range []color.RGBA{{224, 172, 140, 255}, {141, 85, 54, 255}, {92, 56, 38, 255}} {
		if err := validatePhoto(dataURL(t, fakePortrait(600, 600, skin))); err != nil {
			t.Errorf("portrait with skin %v refused: %v", skin, err)
		}
	}
	// A logo: flat shapes on white.
	logo := image.NewRGBA(image.Rect(0, 0, 600, 600))
	draw.Draw(logo, logo.Bounds(), image.White, image.Point{}, draw.Src)
	draw.Draw(logo, image.Rect(150, 150, 450, 450), image.NewUniform(color.RGBA{220, 40, 60, 255}), image.Point{}, draw.Src)
	// Text: dark strokes on a plain light background.
	text := image.NewRGBA(image.Rect(0, 0, 600, 600))
	draw.Draw(text, text.Bounds(), image.NewUniform(color.RGBA{245, 245, 240, 255}), image.Point{}, draw.Src)
	for line := 0; line < 8; line++ {
		for x := 40; x < 560; x += 14 {
			draw.Draw(text, image.Rect(x, 60+line*60, x+8, 90+line*60), image.Black, image.Point{}, draw.Src)
		}
	}
	// A colourful landscape with no person (no skin anywhere).
	r := rand.New(rand.NewSource(2))
	land := image.NewRGBA(image.Rect(0, 0, 600, 600))
	for y := 0; y < 600; y++ {
		for x := 0; x < 600; x++ {
			land.Set(x, y, color.RGBA{uint8(20 + r.Intn(40)), uint8(100 + y/6 + r.Intn(30)), uint8(60 + r.Intn(40)), 255})
		}
	}
	for name, img := range map[string]image.Image{"logo": logo, "text": text, "no person": land} {
		err := validatePhoto(dataURL(t, img))
		if err == nil || !strings.Contains(err.Error(), "person") {
			t.Errorf("%s: err = %v, want refused as not a person", name, err)
		}
	}
}
