package ui

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"discodle/internal/client"
	xdraw "golang.org/x/image/draw"
)

// A double two-finger swipe saves the page on the panel as a PNG in one
// fixed folder beside the vault. The picture button next to the message
// field lists that folder and posts one file to the open conversation.
//
// These files are not encrypted: they are pictures the reader asked for, in
// a folder visible over USB. They are never made on a sign-in screen, never
// sent without a preview and a tap, and they go when the local copy is
// erased or from Settings.
const (
	maxShots  = 300
	shotCols  = 3
	shotRows  = 2
	shotW     = 312
	shotH     = 422 // the panel's own proportions
	fullH     = 1010
	toastTime = 3 * time.Second
	// The same bounds as an incoming preview, for a PNG copied in over USB.
	maxShotSide   = 4096
	maxShotPixels = 3 << 20
)

type shot struct {
	name string
	size int64
	at   time.Time
}

type shotState struct {
	dir    string // fixed; set once from the vault's folder
	saving bool
	erased int // local copies erased since start; see Screenshot

	count          int // what Settings shows, recounted when stale
	bytes          int64
	stale, confirm bool

	list   []shot // the picker's listing, newest first
	page   int
	thumbs map[string]*image.Gray
	pick   shot
	full   *image.Gray

	toast, detail string
	toastDue      <-chan time.Time
}

var errShotsFull = errors.New("screenshot folder full")

// listShots never follows a folder that was replaced by a link, and skips
// anything that is not a plain PNG small enough to send.
func listShots(dir string) []shot {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []shot
	for _, e := range entries {
		name := e.Name()
		if !e.Type().IsRegular() || strings.HasPrefix(name, ".") || !strings.EqualFold(filepath.Ext(name), ".png") {
			continue
		}
		info, err := e.Info()
		if err != nil || info.Size() < 8 || info.Size() > client.MaxPicture {
			continue
		}
		out = append(out, shot{name, info.Size(), info.ModTime()})
		if len(out) == maxShots*2 {
			break
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].at.Equal(out[j].at) {
			return out[i].at.After(out[j].at)
		}
		return out[i].name > out[j].name
	})
	return out
}

// saveShot reports how many pictures the folder holds and the new file's path.
func saveShot(dir string, frame *image.Gray, now time.Time) (int, string, error) {
	if info, err := os.Lstat(dir); err == nil && !info.IsDir() {
		return 0, "", errors.New("screenshot folder is not a folder")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return 0, "", err
	}
	have := len(listShots(dir))
	if have >= maxShots {
		return have, "", errShotsFull
	}
	base := "Discodle-" + now.Format("20060102-150405")
	name := base + ".png"
	for i := 2; i < 10; i++ {
		if _, err := os.Lstat(filepath.Join(dir, name)); err != nil {
			break
		}
		name = fmt.Sprintf("%s-%d.png", base, i)
	}
	// Publish by rename, so the picker never lists half a file.
	tmp, err := os.CreateTemp(dir, ".shot-*")
	if err != nil {
		return have, "", err
	}
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	err = enc.Encode(tmp, frame)
	if e := tmp.Close(); err == nil {
		err = e
	}
	path := filepath.Join(dir, name)
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		os.Remove(tmp.Name())
		return have, "", err
	}
	return have + 1, path, nil
}

// clearShots removes the pictures and any unfinished write, then the folder
// if nothing else is in it. Other files someone put there are left alone.
func clearShots(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var failed error
	for _, e := range entries {
		name := e.Name()
		if e.Type().IsRegular() && (strings.EqualFold(filepath.Ext(name), ".png") || strings.HasPrefix(name, ".shot-")) {
			if err := os.Remove(filepath.Join(dir, name)); err != nil {
				failed = err
			}
		}
	}
	os.Remove(dir)
	return failed
}

func readPicture(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > client.MaxPicture {
		return nil, client.ErrPicture
	}
	return os.ReadFile(path)
}

// loadPicture decodes one PNG to gray at the largest size that fits a box, so
// that drawing it is a copy: scaling a page takes a PW4 most of a second.
// Dimensions are checked before any pixel is allocated.
func loadPicture(path string, w, h int) *image.Gray {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > client.MaxPicture {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	cfg, err := png.DecodeConfig(f)
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > maxShotSide || cfg.Height > maxShotSide ||
		cfg.Width*cfg.Height > maxShotPixels {
		return nil
	}
	if _, err := f.Seek(0, 0); err != nil {
		return nil
	}
	im, err := png.Decode(f)
	if err != nil {
		return nil
	}
	gray, ok := im.(*image.Gray)
	if !ok {
		gray = image.NewGray(im.Bounds())
		draw.Draw(gray, gray.Rect, image.White, image.Point{}, draw.Src)
		draw.Draw(gray, gray.Rect, im, im.Bounds().Min, draw.Over)
	}
	b := gray.Bounds()
	dw, dh := w, max(1, w*b.Dy()/b.Dx())
	if dh > h {
		dw, dh = max(1, h*b.Dx()/b.Dy()), h
	}
	if dw == b.Dx() && dh == b.Dy() {
		return gray
	}
	fit := image.NewGray(image.Rect(0, 0, dw, dh))
	xdraw.ApproxBiLinear.Scale(fit, fit.Rect, gray, b, draw.Src, nil)
	return fit
}

// uploadName is what Discord is told the file is called. The local name can
// be anything a USB host allowed; the wire name is plain.
func uploadName(name string) string {
	stem := strings.TrimSuffix(name, filepath.Ext(name))
	var b strings.Builder
	for _, c := range stem {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
			b.WriteRune(c)
		case b.Len() > 0 && (c == '-' || c == '_' || c == '.'):
			b.WriteRune(c)
		case b.Len() > 0:
			b.WriteByte('_')
		}
		if b.Len() == 60 {
			break
		}
	}
	if b.Len() == 0 {
		return "picture.png"
	}
	return b.String() + ".png"
}

func shotSize(n int64) string {
	if n < 1<<20 {
		return fmt.Sprintf("%d KB", (n+1023)>>10)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
}

// Screenshot saves the page that is on the panel. The canvas is copied here,
// on the event loop; encoding and the write happen off it and report back
// with a toast. It reports whether the screen changed already.
func (a *App) Screenshot() bool {
	s := &a.shots
	if a.hidden || a.Gray == nil || s.saving || s.dir == "" {
		return false
	}
	switch a.screen {
	case "login", "code", "challenge", "remember", "sessionCheck", "unlock", "save":
		a.toast("No screenshots here", "Sign-in and passphrase screens are never saved.")
		return true
	}
	if s.toast != "" {
		// Its own confirmation is not part of the page.
		s.toast, s.toastDue = "", nil
		a.Render()
	}
	frame := image.NewGray(a.Rect)
	copy(frame.Pix, a.Pix)
	s.saving = true
	dir, now, erased := s.dir, here(time.Now()), s.erased
	go func() {
		n, path, err := saveShot(dir, frame, now)
		a.Ready <- func() bool {
			s.saving, s.stale = false, true
			if s.erased != erased {
				// The local copy was erased during the write. So is this.
				if path != "" {
					os.Remove(path)
					os.Remove(dir)
				}
				return false
			}
			switch {
			case errors.Is(err, errShotsFull):
				a.toast("Screenshot folder is full", "Clear it under Settings → Screenshots.")
			case err != nil:
				a.toast("Screenshot not saved", "The folder could not be written.")
			case n == 1:
				a.toast("Screenshot saved", "Send it with the picture button beside Message.")
			default:
				a.toast("Screenshot saved", trf("%d in the folder.", n))
			}
			return true
		}
	}()
	return false
}

func (a *App) toast(title, detail string) {
	a.shots.toast, a.shots.detail, a.shots.toastDue = title, detail, nil
}

func (a *App) drawToast() {
	s := &a.shots
	if s.toast == "" {
		return
	}
	if s.toastDue == nil {
		s.toastDue = time.After(toastTime)
	}
	a.fill(0, 0, Width, bannerHeight+2, white)
	a.round(14, 10, Width-28, 126, 36, black)
	a.round(18, 14, Width-36, 118, 32, white)
	a.icon("image", 82, 73, 58, black)
	a.text(146, 63, -33, a.fit(tr(s.toast), -33, 880))
	a.label(146, 109, 29, a.fit(tr(s.detail), 29, 880), secondary)
	// It says something and does nothing: a tap only puts it away, and never
	// reaches the header control or the banner underneath.
	under := append([]target(nil), a.buttons...)
	a.buttons = a.buttons[:0]
	a.hit(0, 0, Width, bannerHeight, func() { s.toast, s.toastDue = "", nil })
	a.flag(free)
	a.buttons = append(a.buttons, under...)
}

// ToastDue fires once, three seconds after a toast was first painted.
func (a *App) ToastDue() <-chan time.Time {
	if a.hidden {
		return nil
	}
	return a.shots.toastDue
}

func (a *App) ExpireToast() bool {
	shown := a.shots.toast != ""
	a.shots.toast, a.shots.toastDue = "", nil
	return shown && !a.hidden
}

func (a *App) shotStats() (int, int64) {
	s := &a.shots
	if s.stale {
		s.count, s.bytes, s.stale = 0, 0, false
		for _, sh := range listShots(s.dir) {
			s.count++
			s.bytes += sh.size
		}
	}
	return s.count, s.bytes
}

// shotsRow is the Settings entry. Deleting takes a second tap on the same
// visit; any navigation disarms it.
func (a *App) shotsRow(y int) {
	s := &a.shots
	n, size := a.shotStats()
	caption := trf("%d saved  ·  %s  ·  Tap to delete all", n, shotSize(size))
	switch {
	case n == 0 && !a.Gesture:
		caption = tr("The two-finger gesture is unavailable here.")
	case n == 0:
		caption = tr("Swipe down twice with two fingers to save one.")
	case s.confirm:
		caption = trf("Tap again to delete all %d pictures.", n)
	}
	a.settingRow(y, tr("Screenshots"), caption, "image", func() {
		switch {
		case n == 0:
			a.notice = "No screenshots to delete."
		case !s.confirm:
			s.confirm = true
		default:
			dir := s.dir
			a.local("Deleting screenshots…", func() func() {
				err := clearShots(dir)
				return func() {
					s.confirm, s.stale = false, true
					s.list, s.thumbs, s.full = nil, nil, nil
					a.notice = "Screenshots deleted."
					if err != nil {
						a.notice = "Some screenshots could not be deleted."
					}
				}
			})
		}
	})
}

func (a *App) openPictures() {
	a.shots.page, a.shots.list, a.shots.thumbs = 0, nil, nil
	a.move("pictures")
	a.loadPictures()
}

func (a *App) closePictures() {
	a.shots.list, a.shots.thumbs, a.shots.full = nil, nil, nil
	a.move("messages")
}

// loadPictures lists the folder and decodes one page of thumbnails off the
// event loop. Thumbnails already made for this visit are kept.
func (a *App) loadPictures() {
	s := &a.shots
	dir, page := s.dir, s.page
	have := make(map[string]*image.Gray, len(s.thumbs))
	for k, v := range s.thumbs {
		have[k] = v
	}
	a.peek("Loading pictures…", func() func() {
		list := listShots(dir)
		const per = shotCols * shotRows
		page = max(0, min(page, (len(list)-1)/per))
		thumbs := make(map[string]*image.Gray, per)
		for _, sh := range list[min(len(list), page*per):min(len(list), (page+1)*per)] {
			im := have[sh.name]
			if im == nil {
				im = loadPicture(filepath.Join(dir, sh.name), shotW, shotH)
			}
			thumbs[sh.name] = im
		}
		return func() { s.list, s.page, s.thumbs = list, page, thumbs }
	})
}

func (a *App) roomLabel() string {
	if a.server.ID == "dm" {
		return "@" + a.room.Name
	}
	return "#" + a.room.Name
}

// framePicture centers a picture that was loaded for this box.
func (a *App) framePicture(im *image.Gray, x, y, w, h int) {
	b := im.Bounds()
	dw, dh := min(w, b.Dx()), min(h, b.Dy())
	x, y = x+(w-dw)/2, y+(h-dh)/2
	a.fill(x-2, y-2, dw+4, dh+4, line)
	for j := range dh {
		copy(a.Pix[a.PixOffset(x, y+j):][:dw], im.Pix[im.PixOffset(b.Min.X, b.Min.Y+j):])
	}
}

func (a *App) picturesView() {
	s := &a.shots
	a.top(tr("Send a picture"), "", a.closePictures, nil)
	a.label(margin, 208, 30, a.fit(trf("To %s", a.roomLabel())+"   ·   "+tr("tap one to preview it first"), 30, space), secondary)
	const per = shotCols * shotRows
	pages := max(1, (len(s.list)+per-1)/per)
	s.page = min(s.page, pages-1)
	for i, sh := range s.list[min(len(s.list), s.page*per):min(len(s.list), (s.page+1)*per)] {
		x := margin + i%shotCols*(shotW+26)
		y := 246 + i/shotCols*(shotH+84)
		if im := s.thumbs[sh.name]; im != nil {
			a.framePicture(im, x, y, shotW, shotH)
			a.hit(x-10, y-10, shotW+20, shotH+70, func() { a.pickPicture(sh) })
		} else {
			a.round(x, y, shotW, shotH, 18, mist)
			a.icon("image", x+shotW/2, y+shotH/2-20, 72, quiet)
			a.center(x+shotW/2, y+shotH/2+62, 27, tr("Cannot be shown"), secondary)
		}
		a.center(x+shotW/2, y+shotH+44, 28, shortDate(sh.at)+"  ·  "+clock(sh.at), secondary)
	}
	if len(s.list) == 0 && a.busy == "" {
		a.icon("image", 536, 520, 104, secondary)
		a.center(536, 664, -42, tr("No pictures yet"), black)
		caption := tr("Swipe down twice with two fingers on any page to save it as a screenshot.")
		if !a.Gesture {
			caption = tr("The two-finger gesture is unavailable here. PNG files copied into the folder still appear.")
		}
		a.paragraph(536, 733, 31, 48, 690, caption, secondary)
	}
	var prev, next func()
	if s.page > 0 {
		prev = func() { s.page--; a.loadPictures() }
	}
	if s.page+1 < pages {
		next = func() { s.page++; a.loadPictures() }
	}
	a.fill(margin, 1312, space, 2, light)
	info := fmtPages(s.page, pages)
	if len(s.list) > 0 {
		info = trf("%d pictures", len(s.list)) + "   ·   " + info
	}
	a.pager(27, 1018, 1374, false, info, prev, next)
}

func (a *App) pickPicture(sh shot) {
	dir := a.shots.dir
	a.peek("Opening picture…", func() func() {
		im := loadPicture(filepath.Join(dir, sh.name), space, fullH)
		return func() {
			if im == nil {
				a.notice = "This picture cannot be read."
				return
			}
			a.shots.pick, a.shots.full = sh, im
			a.move("picture")
			a.full = true
		}
	})
}

func (a *App) pictureView() {
	s := &a.shots
	back := func() { s.full = nil; a.move("pictures"); a.full = true; a.loadPictures() }
	a.top(tr("Send this picture?"), "trash", back, func() {
		if os.Remove(filepath.Join(s.dir, s.pick.name)) != nil {
			a.notice = "Could not delete this picture."
			return
		}
		s.stale = true
		delete(s.thumbs, s.pick.name)
		back()
	})
	if s.full != nil {
		a.framePicture(s.full, margin, 172, space, fullH)
	}
	if a.feedback() != "" {
		a.noticeAt(536, 1242, space)
	} else {
		a.center(536, 1242, 28, a.fit(s.pick.name+"   ·   "+shotSize(s.pick.size), 28, space), secondary)
	}
	a.pill(margin, 1291, space, 110, a.fit(trf("Send to %s", a.roomLabel()), -32, space-80), true, a.sendPicture)
}

// Only this tap uploads, and only the file that was just previewed.
func (a *App) sendPicture() {
	sh, dir, id, dm := a.shots.pick, a.shots.dir, a.room.ID, a.server.ID == "dm"
	a.write("Sending picture…", sendUncertain, func(_ context.Context, api *client.Client) func() {
		data, err := readPicture(filepath.Join(dir, sh.name))
		var m client.Message
		if err == nil {
			m, err = api.SendPicture(id, uploadName(sh.name), data)
		}
		return func() {
			switch {
			case err == nil:
			case errors.Is(err, client.ErrDenied):
				a.notice = "Pictures are not allowed in this channel."
				return
			case err == client.ErrOffline:
				a.offline, a.lost = true, true
				a.notice = sendUncertain
				return
			default:
				a.fail(err)
				return
			}
			a.offline = false
			a.shots.list, a.shots.thumbs, a.shots.full = nil, nil, nil
			a.page, a.archive, a.cursors = 0, nil, nil
			a.move("messages")
			a.full = true
			a.book().insert(m)
			if dm {
				client.BumpDM(a.db.Rooms["dm"], id, m.ID)
			}
			a.save()
		}
	})
}
