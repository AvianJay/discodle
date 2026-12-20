package ui

import (
	"bytes"
	"image"
	"image/draw"
	"image/jpeg"
	"os"
	"testing"

	xdraw "golang.org/x/image/draw"
)

// Regenerate the static Library thumbnail with DISCODLE_RENDER_COVER=1.
// No application instance, network requests, or reading history are involved.
func TestLibraryCover(t *testing.T) {
	const path = "../../assets/Discodle.jpg"
	p, err := newPaper("../../assets")
	if err != nil {
		t.Fatal(err)
	}
	p.Gray = image.NewGray(image.Rect(0, 0, 600, 900))
	logo := &paper{Gray: image.NewGray(image.Rect(0, 0, 256, 256))}
	logo.icon("logo", 128, 128, 256, white)
	xdraw.CatmullRom.Scale(p.Gray, image.Rect(90, 112, 488, 510), logo.Gray, logo.Rect, draw.Src, nil)
	p.round(350, 340, 184, 184, 92, black)
	p.crop(portrait("6"), 362, 352, 160, 80)
	p.center(300, 682, -120, "Discodle", white)
	p.center(300, 775, 45, "Hello  ·  你好", white)

	cover := image.NewGray(image.Rect(0, 0, 300, 450))
	xdraw.ApproxBiLinear.Scale(cover, cover.Rect, p.Gray, p.Rect, draw.Src, nil)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, cover, &jpeg.Options{Quality: 94}); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("DISCODLE_RENDER_COVER") == "1" {
		if err := os.WriteFile(path, buf.Bytes(), 0644); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	im, err := jpeg.Decode(bytes.NewReader(data))
	saved, gray := im.(*image.Gray)
	if err != nil || !gray || saved.Bounds() != cover.Rect {
		t.Fatal("expected a 300×450 grayscale Library thumbnail")
	}
	// Allow small JPEG and rasterization differences across architectures.
	changed := 0
	for y := range cover.Rect.Dy() {
		for x := range cover.Rect.Dx() {
			if (cover.GrayAt(x, y).Y < 128) != (saved.GrayAt(x, y).Y < 128) {
				changed++
			}
		}
	}
	if changed > len(cover.Pix)/100 {
		t.Fatal("stale thumbnail: regenerate with DISCODLE_RENDER_COVER=1")
	}
}
