package ui

import (
	"image"
	"strings"
	"testing"
)

func TestPhotoZoom(t *testing.T) {
	a := sample(t)
	a.offline = true
	a.photo = image.NewGray(image.Rect(7, 16, 847, 436))
	for i := range a.photo.Pix {
		if i%840 >= 420 {
			a.photo.Pix[i] = 150
		}
	}
	a.imageFrom = "messages"
	a.mediaTitle = "photo.png"
	a.move("photo")
	a.Render()
	a.Tap(350, 238) // blank margin above a landscape image
	if a.zoom.level != 0 || a.GrayAt(76, 775).Y != 0 || a.GrayAt(995, 775).Y != 150 {
		t.Fatal("fit or letterbox tap")
	}
	a.Tap(60, 766)
	a.Render()
	if a.zoom.level != 2 || a.GrayAt(993, 775).Y != 0 {
		t.Fatal("tap didn't magnify the left half")
	}
	for range 2 {
		a.Tap(1022, 760)
		a.Render()
	}
	if a.GrayAt(86, 775).Y != 150 || a.zoom.level != 2 {
		t.Fatal("couldn't pan to the right edge")
	}
	for range 3 {
		a.Tap(891, 75)
		a.Render()
	}
	if a.zoom.level != 4 || a.GrayAt(71, 170).Y != white || a.GrayAt(69, 1394).Y != white {
		t.Fatal("zoom escaped its bounds")
	}
	a.Tap(670, 75)
	a.Render()
	if a.zoom.level != 3 {
		t.Fatal("zoom out")
	}
	a.Tap(780, 75)
	a.Render()
	if a.zoom != (photoZoom{}) || a.busy != "" || a.held != nil {
		t.Fatal("fit should be instantaneous and local")
	}
	a.Tap(891, 75)
	a.Render()
	a.Tap(64, 75)
	if a.zoom != (photoZoom{}) || a.screen != "messages" || a.photo != nil || !a.Clean() {
		t.Fatal("preview retained its bitmap or view")
	}
}

func TestPhotoGeometry(t *testing.T) {
	for _, b := range []image.Rectangle{
		image.Rect(0, 0, 1, 840), image.Rect(0, 0, 840, 1), image.Rect(0, 0, 1, 1),
		image.Rect(0, 0, 816, 827), image.Rect(21, 8, 713, 841),
	} {
		for level := 1; level <= 4; level++ {
			for _, point := range []int{0, photoUnits / 2, photoUnits} {
				z := photoZoom{level: level, x: point, y: point}
				frame := z.frame(b)
				drawn := frame.Intersect(photoArea)
				if drawn.Empty() || drawn.Dx() != min(frame.Dx(), photoArea.Dx()) ||
					drawn.Dy() != min(frame.Dy(), photoArea.Dy()) || level == 1 && drawn != frame {
					t.Fatalf("bad geometry for %v at %d×: %v", b, level, frame)
				}
			}
		}
	}
}

func TestPhotoSurfaces(t *testing.T) {
	a := sample(t)
	a.offline = true
	a.photo = portrait("6")
	a.mediaTitle = strings.Repeat("週末去看大貓熊", 6) + ".png"
	a.imageFrom = "detail"
	a.move("photo")
	renderFixture(t, a, "preview-fit")
	a.Tap(660, 620)
	renderFixture(t, a, "preview-zoom")
	for i, b := range a.buttons {
		for _, other := range a.buttons[:i] {
			if b.r.Overlaps(other.r) {
				t.Fatal("overlapping zoom controls")
			}
		}
	}
}
