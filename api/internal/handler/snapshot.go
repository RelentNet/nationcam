package handler

import (
	"bytes"
	"context"
	_ "embed"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"sync"
	"time"

	"github.com/brandon-relentnet/nationcam/api/internal/archive"
	"github.com/brandon-relentnet/nationcam/api/internal/cache"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/dewarp"
	"github.com/brandon-relentnet/nationcam/api/internal/webhooks"
	"github.com/jackc/pgx/v5/pgxpool"
)

// snapshotTTL matches Restreamer's snapshot interval, so a cached still is never
// much more than a minute behind the camera.
const snapshotTTL = 60 * time.Second

// memfsHLS matches a Restreamer HLS source; its snapshot sits beside it as .jpg.
// Same rule as streamPoster in web-next/src/lib/seo.ts.
var memfsHLS = regexp.MustCompile(`^(https?://[^?]+/memfs/[^/?]+)\.m3u8`)

// watermarkPNG is rendered from watermark.svg:
//
//	rsvg-convert -w 500 watermark.svg -o watermark.png
//
//go:embed watermark.png
var watermarkPNG []byte

var watermark = func() image.Image {
	img, err := png.Decode(bytes.NewReader(watermarkPNG))
	if err != nil {
		panic(err)
	}
	return img
}()

// CameraSnapshot handles GET /videos/{stateSlug}/{sublocationSlug}/{slug}/snapshot.jpg
// — the camera's latest still with the NationCam watermark, for webcam directories
// such as Windy and Ventusky to poll. Unlike the Restreamer URL behind it, this one
// survives the stream being recreated under a new ID.
func CameraSnapshot(pool *pgxpool.Pool, c *cache.Cache) http.HandlerFunc {
	client := NewSnapshotClient()
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		tw, ok := parseThumbWidth(r)
		if !ok {
			badWidth(w)
			return
		}
		params := cameraParams(r)
		// Under videos: so any camera write invalidates it along with the rest.
		key := "videos:snapshot:" + params.StateSlug + ":" + params.SublocationSlug + ":" + params.Slug

		// A resized still is cached per width beside the full-size one.
		thumbKey := key + ":w" + strconv.Itoa(tw)
		if tw != 0 {
			if img, _ := c.Get(ctx, thumbKey); img != "" {
				writeStill(w, img)
				return
			}
		}

		img, _ := c.Get(ctx, key)
		if img == "" {
			camera, err := db.New(pool).GetVideoBySlug(ctx, params)
			if err != nil || !HasStill(camera.Src, camera.StillSrc) {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "no snapshot for this camera"})
				return
			}
			b, err := StillFor(ctx, client, camera.Src, camera.StillSrc, camera.Projection)
			if err != nil {
				slog.Warn("snapshot fetch failed", "key", key, "error", err)
				writeJSON(w, http.StatusBadGateway, map[string]string{"error": "snapshot unavailable"})
				return
			}
			img = string(b)
			_ = c.Set(ctx, key, img, snapshotTTL)
		}

		if tw != 0 {
			b, err := resizeJPEG([]byte(img), tw)
			if err != nil {
				slog.Warn("snapshot resize failed", "key", key, "error", err)
				writeJSON(w, http.StatusBadGateway, map[string]string{"error": "snapshot unavailable"})
				return
			}
			img = string(b)
			_ = c.Set(ctx, thumbKey, img, snapshotTTL)
		}
		writeStill(w, img)
	}
}

func writeStill(w http.ResponseWriter, img string) {
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "public, max-age=60")
	_, _ = io.WriteString(w, img)
}

// CameraStream handles GET /videos/{stateSlug}/{sublocationSlug}/{slug}/stream.m3u8
// — a stable redirect to the camera's current HLS manifest, for directories that
// also ask for a video URL.
func CameraStream(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		camera, err := db.New(pool).GetVideoBySlug(r.Context(), cameraParams(r))
		if err != nil || !memfsHLS.MatchString(camera.Src) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "no stream for this camera"})
			return
		}
		// Through the HLS proxy (DAN-241), so the Restreamer URL is never handed
		// out, on a signed manifest URL valid hlsRedirectTTL whose rewrite
		// carries signed segment URIs (DAN-242), so a plain HLS player works
		// without our token flow. Never cached: the target expires.
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, hlsSignedManifestURL(camera.VideoID, hlsRedirectTTL), http.StatusFound)
	}
}

// SnapshotForSource returns the watermarked latest still for a camera source
// URL, or archive.ErrSkip when the source is not a Restreamer HLS stream (no
// still exists to fetch). Shared by the on-demand snapshot.jpg endpoint and the
// snapshot archive job.
//
// projection is the camera's raw videos.projection JSON (DAN-567). When set,
// the still is dewarped before the watermark is stamped, so every still of
// such a camera — snapshot.jpg, the poster, the private still, the archive —
// is the corrected picture and the watermark itself is never warped. nil (or
// JSON null) is the unchanged pipeline.
func SnapshotForSource(ctx context.Context, client *http.Client, src string, projection []byte) ([]byte, error) {
	m := memfsHLS.FindStringSubmatch(src)
	if m == nil {
		return nil, archive.ErrSkip
	}
	return brandedSnapshot(ctx, client, m[1]+".jpg", projection)
}

// HasStill reports whether a camera has a still to serve: it is on the
// streaming server (the still sits beside its stream), or it has a still
// source of its own.
func HasStill(src, stillSrc string) bool {
	return memfsHLS.MatchString(src) || stillSrc != ""
}

// externalStillClient fetches a camera's still source and any HLS fallback.
// Addresses written by staff can point at someone else's server, so use
// the client that only connects to the public internet and follows no
// redirects. A variable so tests can point it at a local server.
var externalStillClient = webhooks.SafeClient()

// StillFor returns the watermarked latest still of a camera: the streaming
// server's (SnapshotForSource) for a camera on it, else the camera's still
// source (videos.still_src), else archive.ErrSkip. Only a failed external
// still can fall back to a frame of the camera's HLS stream. Every
// still of a camera goes through here: snapshot.jpg, the poster, the
// private still and the archive. client is used for the streaming server
// only.
func StillFor(ctx context.Context, client *http.Client, src, stillSrc string, projection []byte) ([]byte, error) {
	if memfsHLS.MatchString(src) || stillSrc == "" {
		return SnapshotForSource(ctx, client, src, projection)
	}
	b, err := brandedSnapshot(ctx, externalStillClient, stillSrc, projection)
	if err == nil || ctx.Err() != nil {
		return b, err
	}
	playlist := externalHLSPlaylist(src)
	if playlist == nil {
		return nil, err
	}
	b, fallbackErr := hlsFrameSnapshot(ctx, externalStillClient, playlist, projection)
	if fallbackErr != nil {
		return nil, fmt.Errorf("still: %w, HLS fallback: %w", err, fallbackErr)
	}
	return b, nil
}

// NewSnapshotClient is the HTTP client the snapshot fetchers use: a hard
// timeout so a stalled Restreamer never pins a request or an archive worker.
func NewSnapshotClient() *http.Client {
	return &http.Client{Timeout: 10 * time.Second}
}

// brandedSnapshot fetches a still (JPEG or PNG), dewarps it when the camera has a
// projection, and stamps the watermark on it.
func brandedSnapshot(ctx context.Context, client *http.Client, url string, projection []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("upstream returned %d", resp.StatusCode)
	}
	return brandStill(resp.Body, projection)
}

func brandStill(r io.Reader, projection []byte) ([]byte, error) {
	// The streaming server always sends JPEG; a publisher's still source can
	// be a PNG (Wisconsin's are). image/png is registered by this file's
	// import, so Decode takes either.
	src, _, err := image.Decode(io.LimitReader(r, 20<<20))
	if err != nil {
		return nil, err
	}
	return stampWatermark(dewarpStill(src, projection))
}

// dewarpStill applies a camera's stored projection to a decoded still. No
// projection returns img itself. A stored projection this build cannot use
// (e.g. a profile it no longer knows) is logged and the still is served as
// the camera sent it rather than failing.
func dewarpStill(img image.Image, projection []byte) image.Image {
	p, err := dewarp.Parse(projection)
	if err != nil {
		slog.Warn("snapshot: stored projection is invalid, serving the still as sent", "projection", string(projection), "error", err)
		return img
	}
	if p == nil {
		return img
	}
	params, err := p.Params()
	if err != nil { // Parse already validated; unreachable.
		return img
	}
	return dewarp.Remap(img, params)
}

// watermarkMaxShare is the widest the watermark may be, as a share of the
// frame. It is 500px wide, sized for the 1080p-and-up frames the streaming
// server sends; a still source can be a few hundred pixels wide, where the
// full-size mark would cover the picture.
const watermarkMaxShare = 0.28

var scaledWatermarks sync.Map // width (int) -> image.Image

// watermarkFor returns the watermark for a frame frameW wide: the embedded
// one as it is when it fits within watermarkMaxShare (every 1080p-and-up
// frame, unchanged), else a copy scaled down to that share.
func watermarkFor(frameW int) image.Image {
	wb := watermark.Bounds()
	w := int(float64(frameW) * watermarkMaxShare)
	if w >= wb.Dx() || w < 1 {
		return watermark
	}
	if m, ok := scaledWatermarks.Load(w); ok {
		return m.(image.Image)
	}
	h := wb.Dy() * w / wb.Dx()
	if h < 1 {
		h = 1
	}
	// image.RGBA is alpha-premultiplied, so averaging all four channels over
	// each destination pixel's source area keeps the soft edges right.
	src := image.NewRGBA(image.Rect(0, 0, wb.Dx(), wb.Dy()))
	draw.Draw(src, src.Bounds(), watermark, wb.Min, draw.Src)
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		y0, y1 := y*wb.Dy()/h, max((y+1)*wb.Dy()/h, y*wb.Dy()/h+1)
		for x := 0; x < w; x++ {
			x0, x1 := x*wb.Dx()/w, max((x+1)*wb.Dx()/w, x*wb.Dx()/w+1)
			var sum [4]int
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					o := src.PixOffset(sx, sy)
					for c := 0; c < 4; c++ {
						sum[c] += int(src.Pix[o+c])
					}
				}
			}
			n, o := (y1-y0)*(x1-x0), out.PixOffset(x, y)
			for c := 0; c < 4; c++ {
				out.Pix[o+c] = uint8(sum[c] / n)
			}
		}
	}
	scaledWatermarks.Store(w, out)
	return out
}

// stampWatermark draws the watermark in the bottom-right corner and re-encodes.
//
// ponytail: the watermark is a fixed 500px, ~26% of a 1080p frame and ~16% of a
// 3K one. Scale it to the frame (golang.org/x/image/draw) if cameras ever land
// far outside that range.
func stampWatermark(src image.Image) ([]byte, error) {
	b := src.Bounds()
	dst := image.NewRGBA(b)
	draw.Draw(dst, b, src, b.Min, draw.Src)

	margin := b.Dx() / 60
	mark := watermarkFor(b.Dx())
	size := mark.Bounds().Size()
	at := b.Max.Sub(size).Sub(image.Pt(margin, margin))
	draw.Draw(dst, image.Rectangle{Min: at, Max: at.Add(size)}, mark, mark.Bounds().Min, draw.Over)

	var buf bytes.Buffer
	err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 85})
	return buf.Bytes(), err
}
