package cfp

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	_ "image/png" // PNG photos are accepted too
	"os"
	"path/filepath"
	"strings"
)

// Speaker photos: every new proposal needs one per speaker. The template's
// "photo" field is a path to a JPEG or PNG on disk; LoadPhoto turns it into
// what the server stores, a JPEG data URL of at most 1000x1000 and 200 KB.
// The website lets speakers frame their face and shoulders; here the photo is
// cropped to a square from the top (where faces usually are), so a photo that
// is already framed on the face and shoulders works best.

const (
	photoMinSide  = 400
	photoMaxSide  = 1000
	photoMaxBytes = 200 << 10
)

// LoadPhoto reads the photo at path (relative paths start at baseDir) and
// returns it as a JPEG data URL ready to submit.
func LoadPhoto(path, baseDir string) (string, error) {
	if strings.HasPrefix(path, "data:image/jpeg;base64,") {
		return path, nil // already converted
	}
	if path == "" {
		return "", fmt.Errorf("a photo is required (path to a JPEG or PNG of your face and shoulders)")
	}
	if strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			path = filepath.Join(home, path[2:])
		}
	}
	if !filepath.IsAbs(path) && baseDir != "" {
		path = filepath.Join(baseDir, path)
	}
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("photo: %w", err)
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		return "", fmt.Errorf("photo %s: not a JPEG or PNG image", filepath.Base(path))
	}
	sq := squareTop(img)
	if sq.Bounds().Dx() < photoMinSide {
		return "", fmt.Errorf("photo %s is too small (at least %dx%d pixels)", filepath.Base(path), photoMinSide, photoMinSide)
	}
	out := shrink(sq, photoMaxSide)
	for _, q := range []int{85, 75, 65, 55} {
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, out, &jpeg.Options{Quality: q}); err != nil {
			return "", fmt.Errorf("photo: %w", err)
		}
		if buf.Len() <= photoMaxBytes {
			return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(buf.Bytes()), nil
		}
	}
	return "", fmt.Errorf("photo %s is too detailed to fit in 200 KB; try a smaller or simpler photo", filepath.Base(path))
}

// squareTop crops the image to a square: centred across, from the top down.
func squareTop(img image.Image) image.Image {
	b := img.Bounds()
	side := b.Dx()
	if b.Dy() < side {
		side = b.Dy()
	}
	x0 := b.Min.X + (b.Dx()-side)/2
	r := image.Rect(0, 0, side, side)
	dst := image.NewRGBA(r)
	draw.Draw(dst, r, img, image.Pt(x0, b.Min.Y), draw.Src)
	return dst
}

// shrink scales a square image down to at most max pixels a side with a box
// filter (good enough: the photo is redone into a headshot anyway).
func shrink(img image.Image, max int) image.Image {
	b := img.Bounds()
	side := b.Dx()
	if side <= max {
		return img
	}
	src := image.NewRGBA(b)
	draw.Draw(src, b, img, b.Min, draw.Src)
	dst := image.NewRGBA(image.Rect(0, 0, max, max))
	scale := float64(side) / float64(max)
	for y := 0; y < max; y++ {
		sy0, sy1 := int(float64(y)*scale), int(float64(y+1)*scale)
		if sy1 <= sy0 {
			sy1 = sy0 + 1
		}
		for x := 0; x < max; x++ {
			sx0, sx1 := int(float64(x)*scale), int(float64(x+1)*scale)
			if sx1 <= sx0 {
				sx1 = sx0 + 1
			}
			var r, g, bl, n int
			for sy := sy0; sy < sy1 && sy < side; sy++ {
				i := src.PixOffset(sx0, sy)
				for sx := sx0; sx < sx1 && sx < side; sx++ {
					r += int(src.Pix[i])
					g += int(src.Pix[i+1])
					bl += int(src.Pix[i+2])
					n++
					i += 4
				}
			}
			o := dst.PixOffset(x, y)
			dst.Pix[o], dst.Pix[o+1], dst.Pix[o+2], dst.Pix[o+3] = uint8(r/n), uint8(g/n), uint8(bl/n), 255
		}
	}
	return dst
}
