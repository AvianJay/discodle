package ui

import (
	"fmt"
	"image"
	"image/draw"

	xdraw "golang.org/x/image/draw"
)

// The zoom is relative to the fitted preview, not the original upload. Keep
// the point of interest in ten-thousandths of the picture across zoom steps.
// Even at 4×, draw directly into the viewport: never allocate a 4× bitmap.
type photoZoom struct {
	level int
	x, y  int
}

const photoUnits = 10000

var photoArea = image.Rect(margin, 186, Width-margin, 1386)

func (z *photoZoom) set(level int) {
	if level <= 1 {
		*z = photoZoom{}
		return
	}
	if z.level == 0 {
		z.x, z.y = photoUnits/2, photoUnits/2
	}
	z.level = min(4, level)
}

func (z photoZoom) frame(bounds image.Rectangle) image.Rectangle {
	w, h := space*max(1, z.level), photoArea.Dy()*max(1, z.level)
	if w*bounds.Dy() > h*bounds.Dx() {
		w = max(1, h*bounds.Dx()/bounds.Dy())
	} else {
		h = max(1, w*bounds.Dy()/bounds.Dx())
	}
	offset := func(size, viewport, center int) int {
		if size <= viewport {
			return (viewport - size) / 2
		}
		return max(viewport-size, min(0, viewport/2-center*size/photoUnits))
	}
	x := photoArea.Min.X + offset(w, space, z.x)
	y := photoArea.Min.Y + offset(h, photoArea.Dy(), z.y)
	return image.Rect(x, y, x+w, y+h)
}

func (a *App) preview() {
	z := &a.zoom
	a.exit("back", 64, 75, 56, func() {
		a.photo, a.zoom = nil, photoZoom{}
		a.move(a.imageFrom)
		a.full = true
	})
	label, help := tr("Fit"), tr("Tap a spot to zoom in.")
	var less, more func()
	if z.level > 1 {
		label, help = fmt.Sprintf("%d×", z.level), tr("Tap to center. Tap the scale to fit.")
		less = func() { z.set(z.level - 1) }
		a.hit(730, 24, 100, 102, func() { z.set(1) })
	}
	if z.level < 4 {
		more = func() { z.set(max(2, z.level+1)) }
	}
	a.text(141, 70, -39, a.fit(a.mediaTitle, -39, 462))
	a.label(141, 116, 27, a.fit(help, 27, 465), secondary)
	a.tool("minus", 670, 75, 44, less)
	a.center(780, 87, -33, label, black)
	a.tool("plus", 891, 75, 44, more)
	a.tool("sync", 1002, 75, 45, func() { a.full = true })
	a.fill(0, 145, Width, 2, light)

	b := a.photo.Bounds()
	frame := z.frame(b)
	visible := frame.Intersect(photoArea)
	xdraw.NearestNeighbor.Scale(a.Gray.SubImage(photoArea).(*image.Gray), frame, a.photo, b, draw.Src, nil)
	a.hit(visible.Min.X, visible.Min.Y, visible.Dx(), visible.Dy(), func() {
		z.set(max(2, z.level))
		z.x = (a.tapped.X - frame.Min.X) * photoUnits / frame.Dx()
		z.y = (a.tapped.Y - frame.Min.Y) * photoUnits / frame.Dy()
	})
	// Show how far the reader has moved and how much remains off-screen.
	if frame.Dx() > visible.Dx() {
		x := margin + (margin-frame.Min.X)*space/frame.Dx()
		a.round(margin, 1405, space, 8, 4, light)
		a.round(x, 1405, space*space/frame.Dx(), 8, 4, secondary)
	}
	if frame.Dy() > visible.Dy() {
		h := photoArea.Dy()
		y := photoArea.Min.Y + (photoArea.Min.Y-frame.Min.Y)*h/frame.Dy()
		a.round(1047, photoArea.Min.Y, 8, h, 4, light)
		a.round(1047, y, 8, h*h/frame.Dy(), 4, secondary)
	}
}
