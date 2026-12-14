package handler

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/brandon-relentnet/nationcam/api/internal/archive"
)

// A camera that is not on the streaming server gets its still from its still
// source; one on it keeps using the streaming server's; one with neither is
// skipped, as before.
func TestStillFor(t *testing.T) {
	jpegOf := func(w, h int, c color.RGBA) []byte {
		img := image.NewRGBA(image.Rect(0, 0, w, h))
		draw.Draw(img, img.Bounds(), image.NewUniform(c), image.Point{}, draw.Src)
		var b bytes.Buffer
		if err := jpeg.Encode(&b, img, nil); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	var hits []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits = append(hits, r.URL.Path)
		switch r.URL.Path {
		case "/dot/cam.jpg":
			_, _ = w.Write(jpegOf(352, 240, color.RGBA{200, 200, 200, 255}))
		case "/dot/cam.png":
			img := image.NewRGBA(image.Rect(0, 0, 640, 360))
			draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{90, 90, 90, 255}), image.Point{}, draw.Src)
			_ = png.Encode(w, img)
		case "/memfs/cam-a.jpg":
			_, _ = w.Write(jpegOf(1280, 720, color.RGBA{128, 128, 128, 255}))
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	old := externalStillClient
	externalStillClient = upstream.Client()
	defer func() { externalStillClient = old }()

	ctx, client := context.Background(), NewSnapshotClient()
	width := func(b []byte) int {
		img, err := jpeg.Decode(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		return img.Bounds().Dx()
	}

	b, err := StillFor(ctx, client, "https://elsewhere.example/live.m3u8", upstream.URL+"/dot/cam.jpg", nil)
	if err != nil || width(b) != 352 {
		t.Fatalf("outside camera with a still source: width %d, err %v", width(b), err)
	}
	// The mark is scaled to the small frame: the top-left keeps the picture.
	img, _ := jpeg.Decode(bytes.NewReader(b))
	if r, _, _, _ := img.At(120, 60).RGBA(); r>>8 < 190 {
		t.Errorf("watermark covers the middle of a 352px still: red = %d", r>>8)
	}

	// A publisher's still may be a PNG; what we serve is always a JPEG.
	if b, err := StillFor(ctx, client, "https://elsewhere.example/live.m3u8", upstream.URL+"/dot/cam.png", nil); err != nil || width(b) != 640 {
		t.Fatalf("a PNG still source: err %v", err)
	}

	if _, err := StillFor(ctx, client, "https://elsewhere.example/live.m3u8", "", nil); !errors.Is(err, archive.ErrSkip) {
		t.Errorf("outside camera without a still source: err = %v, want ErrSkip", err)
	}
	if _, err := StillFor(ctx, client, "https://elsewhere.example/live.m3u8", upstream.URL+"/dot/gone.jpg", nil); err == nil || errors.Is(err, archive.ErrSkip) {
		t.Errorf("a still source that answers 404: err = %v, want a failure", err)
	}

	hits = nil
	b, err = StillFor(ctx, client, upstream.URL+"/memfs/cam-a.m3u8", upstream.URL+"/dot/cam.jpg", nil)
	if err != nil || width(b) != 1280 || len(hits) != 1 || hits[0] != "/memfs/cam-a.jpg" {
		t.Fatalf("camera on the streaming server: width %d, fetched %v, err %v", width(b), hits, err)
	}

	if !HasStill("https://s.example/memfs/a.m3u8", "") || !HasStill("https://x.example/a.m3u8", "https://x.example/a.jpg") || HasStill("https://x.example/a.m3u8", "") {
		t.Error("HasStill")
	}
}

func TestWatermarkFor(t *testing.T) {
	if watermarkFor(1920) != watermark || watermarkFor(3840) != watermark {
		t.Error("a 1080p-or-larger frame must get the watermark as embedded")
	}
	for _, w := range []int{352, 640, 1280} {
		m := watermarkFor(w).Bounds()
		if m.Dx() > w*28/100 || m.Dx() < w*26/100 || m.Dy() < 1 {
			t.Errorf("frame %d: watermark %dx%d", w, m.Dx(), m.Dy())
		}
	}
}
