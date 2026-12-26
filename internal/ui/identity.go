package ui

import (
	"context"
	"errors"
	"image"
	"image/draw"
	"math"
	"strings"
	"time"
	"unicode"

	"discodle/internal/client"
	xdraw "golang.org/x/image/draw"
)

// Collect the visible hashes during layout. One small, anonymous CDN batch
// updates the entire visible group at once, never a full flash per avatar.
type iconJob struct {
	key   string
	item  client.Item
	large bool // for the head of a page about this item
	media *client.Attachment
	limit int // the longer side of media, as kept
	tag   *client.GuildTag
}
type cachedIcon struct {
	img   *image.Gray
	retry time.Time
}
type identityStore struct {
	visibleEmoji int
	cache        map[string]cachedIcon
	order        []string
	wanted       []iconJob
	loading      bool
	stop         context.CancelFunc
}

func (s *identityStore) put(key string, img *image.Gray) {
	if s.cache == nil {
		s.cache = make(map[string]cachedIcon)
	}
	if _, exists := s.cache[key]; !exists {
		if len(s.order) >= 72 {
			delete(s.cache, s.order[0])
			s.order = s.order[1:]
		}
		s.order = append(s.order, key)
	}
	s.cache[key] = cachedIcon{img, time.Now().Add(10 * time.Minute)}
}

// miss remembers a picture that got no answer, for a short while only: it is
// the connection that failed, not the picture that is missing.
func (s *identityStore) miss(key string) {
	s.put(key, nil)
	s.cache[key] = cachedIcon{retry: time.Now().Add(20 * time.Second)}
}
func (s *identityStore) cancel() {
	if s.stop != nil {
		s.stop()
		s.stop = nil
	}
}
func (a *App) fetchIcons() {
	s := &a.pics
	if a.offline || a.hidden || a.db.Session == "" || len(s.wanted) == 0 || s.loading || a.busy != "" || a.db.HideIcons || !a.online() {
		return
	}
	ctx, stop := context.WithCancel(context.Background())
	s.stop = stop
	s.loading = true
	api := a.api
	jobs := append([]iconJob(nil), s.wanted[:min(6, len(s.wanted))]...)
	go func() {
		out := map[string]*image.Gray{}
		lost := ""
		for _, j := range jobs {
			if ctx.Err() != nil {
				break
			}
			if _, exists := out[j.key]; exists {
				continue
			}
			var im *image.Gray
			var err error
			switch {
			case j.media != nil:
				im, err = api.Preview(ctx, *j.media)
				im = smallImage(im, j.limit)
			case j.tag != nil:
				im, err = api.Badge(ctx, *j.tag)
			case j.large:
				im, err = api.Portrait(ctx, j.item)
			default:
				im, err = api.Icon(ctx, j.item)
			}
			if errors.Is(err, client.ErrOffline) {
				if ctx.Err() == nil {
					lost = j.key
				}
				break
			}
			out[j.key] = im
		}
		stop()
		a.Ready <- func() bool {
			if a.api != api {
				return false
			}
			s.loading = false
			s.stop = nil
			if !a.db.HideIcons {
				for key, im := range out {
					s.put(key, im)
				}
				if lost != "" {
					s.miss(lost)
				}
			}
			return !a.db.HideIcons
		}
	}()
}

// picture returns what is cached, or notes the job for the next batch.
func (a *App) picture(j iconJob) *image.Gray {
	if a.db.HideIcons {
		return nil
	}
	if entry, ok := a.pics.cache[j.key]; ok && (entry.img != nil || time.Now().Before(entry.retry)) {
		return entry.img
	}
	a.pics.wanted = append(a.pics.wanted, j)
	return nil
}
func iconKeyFor(item client.Item) string {
	switch {
	case item.OwnerID != "":
		return "user:" + item.OwnerID + ":" + item.Icon
	case item.Group:
		return "group:" + item.ID + ":" + item.Icon
	}
	return "guild:" + item.ID + ":" + item.Icon
}
func (a *App) iconFor(item client.Item) *image.Gray {
	if item.Icon == "" {
		return nil
	}
	return a.picture(iconJob{key: iconKeyFor(item), item: item})
}

// headIcon is large, and the small one until it is there.
func (a *App) headIcon(item client.Item) *image.Gray {
	if item.Icon == "" {
		return nil
	}
	if im := a.picture(iconJob{key: "large " + iconKeyFor(item), item: item, large: true}); im != nil {
		return im
	}
	return a.pics.cache[iconKeyFor(item)].img
}
func smallImage(src *image.Gray, limit int) *image.Gray {
	if src == nil {
		return nil
	}
	w, h := src.Rect.Dx(), src.Rect.Dy()
	d := max(w, h)
	if d <= limit {
		return src
	}
	dst := image.NewGray(image.Rect(0, 0, max(1, w*limit/d), max(1, h*limit/d)))
	xdraw.ApproxBiLinear.Scale(dst, dst.Rect, src, src.Rect, draw.Src, nil)
	return dst
}
func (a *App) emojiImage(e client.Emoji, large bool) *image.Gray {
	if e.ID == "" || a.db.HideIcons || a.pics.visibleEmoji >= 20 {
		return nil
	}
	a.pics.visibleEmoji++
	att := e.Attachment()
	if !att.Allowed() {
		return nil
	}
	if large {
		return a.picture(iconJob{key: "large emoji:" + e.ID, media: &att, limit: 128})
	}
	return a.picture(iconJob{key: "emoji:" + e.ID, media: &att, limit: 64})
}
func (p *paper) crop(im *image.Gray, x, y, size, r int) {
	b := im.Bounds()
	for j := 0; j < size; j++ {
		inset := 0
		if d := min(j, size-j-1); d < r {
			v := float64(r-d) - .5
			inset = int(float64(r) + .5 - math.Sqrt(float64(r*r)-v*v))
		}
		if y+j < 0 || y+j >= Height {
			continue
		}
		dst := (y+j)*p.Stride + x
		source := j * b.Dy() / size * im.Stride
		for i := max(-x, inset); i < min(Width-x, size-inset); i++ {
			p.Pix[dst+i] = im.Pix[source+i*b.Dx()/size]
		}
	}
}
func (a *App) avatar(u client.User, x, y, size int) {
	var img *image.Gray
	if u.ID != "" {
		img = a.iconFor(client.Item{OwnerID: u.ID, Icon: u.Avatar})
	}
	if img == nil {
		seed := u.ID
		if seed == "" {
			seed = u.Display()
		}
		key := "local:" + seed
		img = a.pics.cache[key].img
		if img == nil {
			img = portrait(seed)
			a.pics.put(key, img)
		}
	}
	a.crop(img, x, y, size, size/2)
}
func (a *App) tile(item client.Item, x, y, size int, person bool) {
	r := size / 3
	if person {
		r = size / 2
	}
	if im := a.iconFor(item); im != nil {
		a.crop(im, x, y, size, r)
		return
	}
	if person {
		seed := item.OwnerID
		if seed == "" {
			seed = item.ID
		}
		a.avatar(client.User{ID: seed, Name: item.Name}, x, y, size)
		return
	}
	var initials []rune
	for _, word := range strings.FieldsFunc(item.Name, func(c rune) bool { return !unicode.IsLetter(c) && !unicode.IsNumber(c) }) {
		for _, c := range word {
			initials = append(initials, unicode.ToUpper(c))
			break
		}
		if len(initials) == 2 {
			break
		}
	}
	if len(initials) == 0 {
		initials = []rune{'#'}
	}
	var hash int
	for _, c := range item.ID {
		hash = (hash*31 + int(c)) & 255
	}
	tone := []uint8{17, 204, 68, 255, 102, 34}[hash%6]
	fg := uint8(white)
	if tone > 130 {
		fg = black
	}
	a.round(x, y, size, size, r, tone)
	if tone == 255 {
		a.round(x, y, size, size, r, line)
		a.round(x+2, y+2, size-4, size-4, r-2, white)
	}
	fontSize := size * 37 / 100
	if len(initials) == 1 {
		fontSize = size * 45 / 100
	}
	a.center(x+size/2, y+size/2+fontSize*36/100, -fontSize, string(initials), fg)
}
