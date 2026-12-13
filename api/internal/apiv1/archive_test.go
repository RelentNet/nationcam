package apiv1

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/brandon-relentnet/nationcam/api/internal/archive"
)

func archiveRouter(t *testing.T) (http.Handler, *fakeStore, *archive.Store) {
	t.Helper()
	store := newFakeStore()
	seedCameras(store)
	snaps := &archive.Store{Dir: t.TempDir()}
	resized := func(b []byte, w int) ([]byte, error) { return []byte("small:" + string(b)), nil }
	still := func(_ context.Context, id int32, w int) ([]byte, error) {
		switch id {
		case 12:
			return nil, ErrNoStill
		case 13:
			return nil, errors.New("upstream said no: 10.0.0.5")
		}
		if w != 0 {
			return []byte("still-small"), nil
		}
		return []byte("still"), nil
	}
	h := routerFor(t, Deps{Store: store, Snapshots: snaps, Resize: resized, Still: still})
	return h, store, snaps
}

func TestArchive(t *testing.T) {
	h, store, snaps := archiveRouter(t)
	tok := mustCreate(t, h, "read:archive").Token
	camsOnly := mustCreate(t, h, "read:cameras").Token

	// Two frames on one day and one on another, for camera 10; one for 20.
	at := func(day string, hh, mm int) time.Time {
		d, _ := time.ParseInLocation("2006-01-02", day, archive.Location)
		return d.Add(time.Duration(hh)*time.Hour + time.Duration(mm)*time.Minute)
	}
	for _, w := range []struct {
		id int32
		t  time.Time
	}{{10, at("2026-07-01", 14, 30)}, {10, at("2026-07-01", 9, 0)}, {10, at("2026-06-30", 12, 0)}, {20, at("2026-07-01", 8, 0)}} {
		if _, err := snaps.Write(archive.KeyOf(w.id, store.camera(w.id).AccountID), w.t, []byte("jpeg-"+w.t.Format("1504"))); err != nil {
			t.Fatal(err)
		}
	}

	rec := call(t, h, http.MethodGet, "/v1/cameras/10/frames/days", bearer(tok), nil)
	var days struct {
		Timezone string
		Data     []string
	}
	if days = decode[struct {
		Timezone string
		Data     []string
	}](t, rec.Body.Bytes()); rec.Code != 200 || days.Timezone != "America/Chicago" || strings.Join(days.Data, ",") != "2026-07-01,2026-06-30" {
		t.Errorf("days: %d %+v", rec.Code, days)
	}

	rec = call(t, h, http.MethodGet, "/v1/cameras/10/frames?day=2026-07-01", as("alice"), nil)
	type frames struct {
		Day  string
		Data []Frame
	}
	fr := decode[frames](t, rec.Body.Bytes())
	if rec.Code != 200 || fr.Day != "2026-07-01" || len(fr.Data) != 2 || fr.Data[0].LocalTime != "09:00" ||
		fr.Data[1].URL != "/api/v1/cameras/10/frames/2026-07-01/1430.jpg" {
		t.Fatalf("frames: %d %+v", rec.Code, fr)
	}
	// 14:30 in Chicago in July is 19:30 UTC.
	if got := fr.Data[1].TakenAt.Format(time.RFC3339); got != "2026-07-01T19:30:00Z" {
		t.Errorf("taken_at = %s", got)
	}
	// An empty day, and today by default.
	rec = call(t, h, http.MethodGet, "/v1/cameras/10/frames?day=2020-01-01", as("alice"), nil)
	if fr = decode[frames](t, rec.Body.Bytes()); rec.Code != 200 || fr.Data == nil || len(fr.Data) != 0 {
		t.Errorf("empty day: %d %+v", rec.Code, fr)
	}
	rec = call(t, h, http.MethodGet, "/v1/cameras/10/frames", as("alice"), nil)
	if fr = decode[frames](t, rec.Body.Bytes()); fr.Day != archive.Today() {
		t.Errorf("default day = %q", fr.Day)
	}

	// The picture, full size and small.
	rec = call(t, h, http.MethodGet, "/v1/cameras/10/frames/2026-07-01/1430.jpg", bearer(tok), nil)
	if rec.Code != 200 || rec.Body.String() != "jpeg-1430" || rec.Header().Get("Content-Type") != "image/jpeg" ||
		!strings.HasPrefix(rec.Header().Get("Cache-Control"), "private") {
		t.Errorf("frame: %d %q %v", rec.Code, rec.Body.String(), rec.Header())
	}
	for i := 0; i < 2; i++ { // the second read comes from the stored small copy
		rec = call(t, h, http.MethodGet, "/v1/cameras/10/frames/2026-07-01/1430.jpg?w=320", bearer(tok), nil)
		if rec.Code != 200 || rec.Body.String() != "small:jpeg-1430" {
			t.Errorf("small frame, read %d: %d %q", i+1, rec.Code, rec.Body.String())
		}
	}

	for name, tc := range map[string]struct {
		headers map[string]string
		path    string
		status  int
	}{
		"bad day":                        {as("alice"), "/v1/cameras/10/frames?day=yesterday", 422},
		"bad width":                      {as("alice"), "/v1/cameras/10/frames/2026-07-01/1430.jpg?w=5000", 422},
		"no such frame":                  {as("alice"), "/v1/cameras/10/frames/2026-07-01/0000.jpg", 404},
		"not a frame name":               {as("alice"), "/v1/cameras/10/frames/2026-07-01/passwd", 404},
		"traversal":                      {as("alice"), "/v1/cameras/10/frames/..%2F..%2F20/2026-07-01/0800.jpg", 404},
		"another account's camera":       {as("alice"), "/v1/cameras/20/frames/2026-07-01/0800.jpg", 404},
		"token, another account's":       {bearer(tok), "/v1/cameras/20/frames?day=2026-07-01", 404},
		"token without the scope":        {bearer(camsOnly), "/v1/cameras/10/frames", 403},
		"token without the scope, image": {bearer(camsOnly), "/v1/cameras/10/frames/2026-07-01/1430.jpg", 403},
		"nobody":                         {nil, "/v1/cameras/10/frames/days", 401},
		"nobody, image":                  {nil, "/v1/cameras/10/frames/2026-07-01/1430.jpg", 401},
	} {
		rec := call(t, h, http.MethodGet, tc.path, tc.headers, nil)
		if rec.Code != tc.status {
			t.Errorf("%s: %d, want %d (%s)", name, rec.Code, tc.status, rec.Body.String())
		} else if strings.Contains(rec.Body.String(), "jpeg-") {
			t.Errorf("%s: leaked a frame", name)
		}
	}
}

func TestStill(t *testing.T) {
	h, _, _ := archiveRouter(t)
	tok := mustCreate(t, h, "read:archive").Token
	rec := call(t, h, http.MethodGet, "/v1/cameras/10/still.jpg", bearer(tok), nil)
	if rec.Code != 200 || rec.Body.String() != "still" || rec.Header().Get("Content-Type") != "image/jpeg" {
		t.Errorf("still: %d %q", rec.Code, rec.Body.String())
	}
	rec = call(t, h, http.MethodGet, "/v1/cameras/10/still.jpg?w=640", as("alice"), nil)
	if rec.Body.String() != "still-small" {
		t.Errorf("small still: %q", rec.Body.String())
	}
	if rec := call(t, h, http.MethodGet, "/v1/cameras/12/still.jpg", as("alice"), nil); rec.Code != 404 {
		t.Errorf("no still: %d", rec.Code)
	}
	rec = call(t, h, http.MethodGet, "/v1/cameras/13/still.jpg", as("alice"), nil)
	if e := decodeError(t, rec); rec.Code != 502 || e.Code != "upstream_failed" || strings.Contains(rec.Body.String(), "10.0.0.5") {
		t.Errorf("failed still: %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(t, h, http.MethodGet, "/v1/cameras/20/still.jpg", as("alice"), nil); rec.Code != 404 {
		t.Errorf("another account's still: %d", rec.Code)
	}
}

func TestArchiveWithoutAnArchive(t *testing.T) {
	store := newFakeStore()
	seedCameras(store)
	h := routerFor(t, Deps{Store: store})
	rec := call(t, h, http.MethodGet, "/v1/cameras/10/frames/days", as("alice"), nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"data":[]`) {
		t.Errorf("days: %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(t, h, http.MethodGet, "/v1/cameras/10/frames/2026-07-01/1430.jpg", as("alice"), nil); rec.Code != 404 {
		t.Errorf("frame: %d", rec.Code)
	}
	if rec := call(t, h, http.MethodGet, "/v1/cameras/10/still.jpg", as("alice"), nil); rec.Code != 404 {
		t.Errorf("still: %d", rec.Code)
	}
}
