package client

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif" // Only the first frame, never DecodeAll.
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const maxBytes = 3 << 20
const maxIconBytes = 64 << 10

var errImage = errors.New("No supported image under the preview limit.")

const (
	spoilerFlag    = 1 << 3
	sensitiveFlags = 1<<4 | 1<<6 | 1<<7
)

func (a Attachment) Hidden() bool {
	return a.Spoiler || a.Flags&(spoilerFlag|sensitiveFlags) != 0 || strings.HasPrefix(a.Filename, "SPOILER_")
}

func (e Embed) Sensitive() bool { return e.Flags&sensitiveFlags != 0 }

func (m Media) mediaFlags() uint64 {
	flags := m.Flags
	if m.Scan != nil && m.Scan.Flags != 0 {
		flags |= 1 << 4
	}
	return flags
}

// URL checks are repeated at the point of use (including cached attachments).
// Never fetch a link preview directly from the origin in a message. Discord's
// media host can return a proxied image, or we fall back to a text-only card.
func acceptedMedia(raw string) (*url.URL, bool) {
	if len(raw) > 8192 {
		return nil, false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" || u.Opaque != "" ||
		strings.ContainsAny(u.Path, "\\\r\n\x00") || u.Path != path.Clean(u.Path) || strings.Contains(u.Path, "%") {
		return nil, false
	}
	// Exact names only, no suffix matching or caller-controlled ports. The
	// two external proxy hosts may serve only Discord's external URLs.
	switch u.Host {
	case "media.discordapp.net", "cdn.discordapp.com":
	case "images-ext-1.discordapp.net", "images-ext-2.discordapp.net":
		if !strings.HasPrefix(u.Path, "/external/") {
			return nil, false
		}
	default:
		return nil, false
	}
	parts := strings.Split(strings.TrimPrefix(u.Path, "/"), "/")
	if len(parts) < 2 || strings.HasPrefix(path.Base(u.Path), "SPOILER_") {
		return nil, false
	}
	switch parts[0] {
	case "attachments", "ephemeral-attachments":
		return u, len(parts) == 4 && valid(parts[1]) && valid(parts[2])
	case "stickers", "emojis":
		ext := path.Ext(parts[1])
		return u, len(parts) == 2 && valid(strings.TrimSuffix(parts[1], ext)) &&
			(ext == ".png" || ext == ".webp" || ext == ".gif" && parts[0] == "stickers" && u.Host == "media.discordapp.net")
	case "external":
		if u.Host == "cdn.discordapp.com" || len(parts) < 4 || parts[2] != "https" && parts[2] != "http" || strings.ContainsAny(parts[3], "@?# ") {
			return nil, false
		}
		for _, c := range parts[1] {
			if !strings.ContainsRune("0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ_-", c) {
				return nil, false
			}
		}
		return u, true
	}
	return nil, false
}

func (a Attachment) Allowed() bool {
	u, ok := acceptedMedia(a.URL)
	return ok && !a.Hidden() && a.Size >= 0 && a.Size <= maxBytes &&
		(a.Type == "image/png" || a.Type == "image/jpeg" || a.Type == "image/webp" ||
			a.Type == "image/gif" && u.Host == "media.discordapp.net" && strings.HasPrefix(u.Path, "/stickers/"))
}

func (m Media) Attachment() Attachment {
	a := Attachment{ID: m.AttachmentID, Type: m.ContentType, Description: m.Description, Flags: m.mediaFlags(), Width: m.Width, Height: m.Height}
	for _, raw := range []string{m.ProxyURL, m.URL} {
		u, ok := acceptedMedia(raw)
		if !ok {
			continue
		}
		a.URL = raw
		// External proxy paths may contain private URL segments. Only expose
		// the final filename of a normal Discord attachment, never a URL.
		a.Filename = "Image preview"
		if strings.HasPrefix(u.Path, "/attachments/") {
			a.Filename = path.Base(u.Path)
		}
		if a.Type == "" {
			switch strings.ToLower(path.Ext(u.Path)) {
			case ".jpeg", ".jpg":
				a.Type = "image/jpeg"
			case ".webp":
				a.Type = "image/webp"
			case ".png":
				a.Type = "image/png"
			default:
				// Some media proxies don't use an extension. A format hint
				// permits the request, but DecodeConfig checks the actual bytes.
				if u.Host != "cdn.discordapp.com" && m.Width > 0 && m.Height > 0 {
					a.Type = "image/png"
				}
			}
		}
		break
	}
	return a
}

// Match an attachment reference locally instead of treating it as a URL.
func (m Message) MediaAttachment(media Media) Attachment {
	for _, a := range m.Attachments {
		if media.AttachmentID != "" && media.AttachmentID == a.ID || a.Filename != "" && media.URL == "attachment://"+a.Filename ||
			media.URL != "" && media.URL == a.URL || media.ProxyURL != "" && media.ProxyURL == a.ProxyURL {
			a.Flags |= media.mediaFlags()
			return a
		}
	}
	return media.Attachment()
}

func (s Sticker) Attachment() Attachment {
	if !valid(s.ID) {
		return Attachment{}
	}
	switch s.FormatType {
	case 1, 2:
		return Attachment{ID: s.ID, Filename: s.Name + ".png", Type: "image/png", URL: "https://cdn.discordapp.com/stickers/" + s.ID + ".png"}
	case 4:
		return Attachment{ID: s.ID, Filename: s.Name + ".gif", Type: "image/gif", URL: "https://media.discordapp.net/stickers/" + s.ID + ".gif"}
	default:
		return Attachment{} // Lottie and unknown formats stay labeled.
	}
}

func (e Emoji) Attachment() Attachment {
	if !valid(e.ID) {
		return Attachment{}
	}
	return Attachment{ID: e.ID, Filename: e.Name + ".png", Type: "image/png", URL: "https://cdn.discordapp.com/emojis/" + e.ID + ".png?size=128"}
}
func (m Message) Image() (Attachment, bool) {
	for _, a := range m.Attachments {
		if a.Allowed() {
			return a, true
		}
	}
	return Attachment{}, false
}

// Icon resolves a guild, group DM or direct recipient. Missing images remain
// local monograms; don't spend a Kindle radio wakeup on a default avatar.
func (c *Client) Icon(ctx context.Context, item Item) (*image.Gray, error) {
	return c.sized(ctx, item, 64)
}

// Portrait is the same picture for the head of a page of its own.
func (c *Client) Portrait(ctx context.Context, item Item) (*image.Gray, error) {
	return c.sized(ctx, item, 160)
}

func (c *Client) sized(ctx context.Context, item Item, size int) (*image.Gray, error) {
	switch {
	case item.Group:
		return c.icon(ctx, "channel-icons", item.ID, item.Icon, size)
	case item.OwnerID != "":
		return c.icon(ctx, "avatars", item.OwnerID, item.Icon, size)
	default:
		return c.icon(ctx, "icons", item.ID, item.Icon, size)
	}
}

func (c *Client) Avatar(ctx context.Context, user User) (*image.Gray, error) {
	return c.icon(ctx, "avatars", user.ID, user.Avatar, 64)
}

// Badge fetches the small picture on a server tag.
func (c *Client) Badge(ctx context.Context, t GuildTag) (*image.Gray, error) {
	return c.icon(ctx, "guild-tag-badges", t.Guild, t.Badge, 64)
}

func (c *Client) icon(ctx context.Context, kind, id, hash string, size int) (*image.Gray, error) {
	// Animated hashes carry an a_ prefix. Request only a static PNG frame.
	digest := strings.TrimPrefix(hash, "a_")
	if !valid(id) || len(digest) != 32 {
		return nil, errImage
	}
	for _, r := range digest {
		if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
			return nil, errImage
		}
	}
	addr := "https://cdn.discordapp.com/" + kind + "/" + id + "/" + hash + ".png?size=" + strconv.Itoa(size)
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	b, err := c.download(ctx, addr, maxIconBytes*max(1, size/64*size/64))
	if err != nil {
		return nil, err
	}
	return grayscale(b, 2*size, 4*size*size, size)
}

// Preview fetches one picture. It runs beside the REST worker as well as on
// it, so the caller passes the context instead of relying on Attach.
func (c *Client) Preview(ctx context.Context, a Attachment) (*image.Gray, error) {
	if !a.Allowed() {
		return nil, errImage
	}
	b, err := c.download(ctx, a.URL, maxBytes)
	if err != nil {
		return nil, err
	}
	return grayscale(b, 4096, 3000000, 840)
}

// Construct a fresh, anonymous request, never an API request with an account
// header. Both callers restrict the host and path before reaching this point.
func (c *Client) download(ctx context.Context, addr string, limit int) ([]byte, error) {
	if !c.reachable() {
		return nil, ErrNoNetwork
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, addr, nil)
	if err != nil {
		return nil, errImage
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, ErrOffline
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, errors.New("Image unavailable. Refresh the conversation.")
	}
	if resp.ContentLength > int64(limit) {
		return nil, ErrLarge
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if err != nil {
		return nil, ErrOffline
	}
	if len(b) > limit {
		return nil, ErrLarge
	}
	return b, nil
}

func grayscale(b []byte, maxSide, maxPixels, outputSide int) (*image.Gray, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return nil, errImage
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxSide || cfg.Height > maxSide || cfg.Width*cfg.Height > maxPixels {
		return nil, ErrLarge
	}
	im, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, errImage
	}
	w, h := cfg.Width, cfg.Height
	if d := max(w, h); d > outputSide {
		w = max(1, w*outputSide/d)
		h = max(1, h*outputSide/d)
	}
	g := image.NewGray(image.Rect(0, 0, w, h))
	draw.Draw(g, g.Rect, image.NewUniform(color.White), image.Point{}, draw.Src)
	xdraw.ApproxBiLinear.Scale(g, g.Rect, im, im.Bounds(), draw.Over, nil)
	for i, y := range g.Pix {
		g.Pix[i] = uint8(((int(y) + 8) / 17) * 17)
	}
	return g, nil
}
