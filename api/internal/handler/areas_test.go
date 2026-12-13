package handler

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/brandon-relentnet/nationcam/api/internal/archive"
	"github.com/go-chi/chi/v5"
)

// The archive routes answer the same for a camera's frames whichever area
// they are in (DAN-585): the public area for a camera with no account, its
// account's area otherwise. The URLs name the camera only.

type areaReply struct {
	Status       int
	Body         string
	CacheControl string
	ContentType  string
}

// areaFixture is a public camera 1 and a private camera 5 ("member" can view
// both), each with the same two frames, filed where `accounts` says the
// cameras belong.
func areaFixture(t *testing.T, accounts map[int32]int32) (*chi.Mux, *archive.Store) {
	t.Helper()
	var frame bytes.Buffer
	if err := jpeg.Encode(&frame, image.NewRGBA(image.Rect(0, 0, 800, 450)), nil); err != nil {
		t.Fatal(err)
	}
	snapshots := &archive.Store{Dir: t.TempDir()}
	day := time.Date(2026, 9, 25, 0, 0, 0, 0, archive.Location)
	for _, id := range []int32{1, 5} {
		for _, at := range []time.Duration{9 * time.Hour, 12*time.Hour + 15*time.Minute} {
			if _, err := snapshots.Write(archive.Key{VideoID: id, AccountID: accounts[id]}, day.Add(at), frame.Bytes()); err != nil {
				t.Fatal(err)
			}
		}
	}
	store := fakeHLSStore{
		srcs:     map[int32]string{1: "https://streamer.example/memfs/pub.m3u8"},
		private:  map[int32]string{5: "https://streamer.example/memfs/priv.m3u8"},
		members:  map[int32][]string{1: {"member"}, 5: {"member"}},
		accounts: accounts,
	}
	r := chi.NewRouter()
	r.Get("/snapshots/*", ServeSnapshots(snapshots, func(_ context.Context, id int32) (bool, int32, error) {
		_, private := store.private[id]
		return private, store.accounts[id], nil
	}).ServeHTTP)
	mountPrivateRoutes(r, store, newTestCache(t), snapshots, http.DefaultClient)
	return r, snapshots
}

var areaTargets = []string{
	// The public file route.
	"/snapshots/1/2026-09-25/0900.jpg",
	"/snapshots/1/2026-09-25/1215.jpg",
	"/snapshots/1/2026-09-25/1215.jpg?w=320",
	"/snapshots/1/2026-09-25/1215.jpg?w=640",
	"/snapshots/1/2026-09-25/1215.jpg?w=99",
	"/snapshots/1/2026-09-25/1300.jpg",
	"/snapshots/1/2026-09-24/1215.jpg",
	"/snapshots/5/2026-09-25/1215.jpg", // private: never here
	"/snapshots/9/2026-09-25/1215.jpg", // no such camera
	// The authenticated routes, for the public camera and the private one.
	"/private/videos/1/frames?day=2026-09-25",
	"/private/videos/1/frames?day=2026-09-24",
	"/private/videos/1/frames/days",
	"/private/videos/1/frames/2026-09-25/1215.jpg",
	"/private/videos/5/frames?day=2026-09-25",
	"/private/videos/5/frames/days",
	"/private/videos/5/frames/2026-09-25/0900.jpg",
	"/private/videos/5/frames/2026-09-25/1215.jpg",
	"/private/videos/5/frames/2026-09-25/1215.jpg?w=320",
	"/private/videos/5/frames/2026-09-25/1300.jpg",
	"/private/videos/5/frames/2026-09-25/..%2F..%2F..%2F1%2F2026-09-25%2F1215.jpg",
	"/private/videos/5/frames/..%2F1/1215.jpg",
}

func areaReplies(t *testing.T, r http.Handler) map[string]areaReply {
	t.Helper()
	out := map[string]areaReply{}
	for _, target := range areaTargets {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil).WithContext(as("member", "")))
		out[target] = areaReply{rec.Code, rec.Body.String(), rec.Header().Get("Cache-Control"), rec.Header().Get("Content-Type")}
	}
	return out
}

func TestArchiveRoutesAnswerTheSameInEitherArea(t *testing.T) {
	publicArea, publicStore := areaFixture(t, nil)
	accountArea, accountStore := areaFixture(t, map[int32]int32{1: 31, 5: 32})

	// The frames really are in different places.
	for file, wantErr := range map[string]bool{"1/2026-09-25/1215.jpg": false, "accounts/31/1/2026-09-25/1215.jpg": true} {
		if _, err := os.Stat(filepath.Join(publicStore.Dir, filepath.FromSlash(file))); (err != nil) != wantErr {
			t.Fatalf("public-area fixture: %s: %v", file, err)
		}
		if _, err := os.Stat(filepath.Join(accountStore.Dir, filepath.FromSlash(file))); (err != nil) == wantErr {
			t.Fatalf("account-area fixture: %s: %v", file, err)
		}
	}

	a, b := areaReplies(t, publicArea), areaReplies(t, accountArea)
	for _, target := range areaTargets {
		if !reflect.DeepEqual(a[target], b[target]) {
			t.Errorf("%s differs between the areas:\n public area: %d %q %q\naccount area: %d %q %q", target,
				a[target].Status, a[target].CacheControl, a[target].Body, b[target].Status, b[target].CacheControl, b[target].Body)
		}
	}
	// And the answers are the right ones, not two matching failures.
	for target, want := range map[string]int{
		"/snapshots/1/2026-09-25/0900.jpg":                   200,
		"/snapshots/1/2026-09-25/1215.jpg?w=320":             200,
		"/snapshots/1/2026-09-25/1215.jpg?w=99":              400,
		"/snapshots/1/2026-09-25/1300.jpg":                   404,
		"/snapshots/5/2026-09-25/1215.jpg":                   404,
		"/snapshots/9/2026-09-25/1215.jpg":                   404,
		"/private/videos/1/frames?day=2026-09-25":            200,
		"/private/videos/1/frames/2026-09-25/1215.jpg":       200,
		"/private/videos/5/frames?day=2026-09-25":            200,
		"/private/videos/5/frames/days":                      200,
		"/private/videos/5/frames/2026-09-25/1215.jpg":       200,
		"/private/videos/5/frames/2026-09-25/1215.jpg?w=320": 200,
		"/private/videos/5/frames/2026-09-25/1300.jpg":       404,
		"/private/videos/5/frames/..%2F1/1215.jpg":           404,
	} {
		if b[target].Status != want {
			t.Errorf("%s: status = %d, want %d (%s)", target, b[target].Status, want, b[target].Body)
		}
	}
	const list = `{"day":"2026-09-25","frames":[{"time":"09:00","url":"/api/private/videos/5/frames/2026-09-25/0900.jpg"},{"time":"12:15","url":"/api/private/videos/5/frames/2026-09-25/1215.jpg"}]}` + "\n"
	if got := b["/private/videos/5/frames?day=2026-09-25"].Body; got != list {
		t.Errorf("frame list in the account's area = %s", got)
	}
	if got := b["/private/videos/5/frames/days"].Body; got != `{"days":["2026-09-25"]}`+"\n" {
		t.Errorf("days in the account's area = %s", got)
	}
	if got := b["/snapshots/1/2026-09-25/1215.jpg"]; got.CacheControl != "public, max-age=31536000, immutable" || got.ContentType != "image/jpeg" {
		t.Errorf("public frame headers = %+v", got)
	}

	// Thumbnails are made beside their frames, in the same area.
	for store, thumb := range map[*archive.Store]string{
		publicStore:  "1/2026-09-25/thumbs/1215.w320.jpg",
		accountStore: "accounts/31/1/2026-09-25/thumbs/1215.w320.jpg",
	} {
		if _, err := os.Stat(filepath.Join(store.Dir, filepath.FromSlash(thumb))); err != nil {
			t.Errorf("thumbnail %s: %v", thumb, err)
		}
	}
	if _, err := os.Stat(filepath.Join(accountStore.Dir, "1")); !os.IsNotExist(err) {
		t.Errorf("a request for an account camera wrote to the public area: %v", err)
	}
}

// The routes read where the owner lookup says, and nowhere else: frames in
// the public area of a camera that has an account are not served (they are
// waiting for the reconcile), and the other way round.
func TestArchiveRoutesReadOnlyTheOwnersArea(t *testing.T) {
	for name, tc := range map[string]struct{ filedUnder, owner int32 }{
		"account camera, frames still in the public area": {0, 31},
		"camera with no account, frames in an old area":   {31, 0},
		"frames in another account's area":                {31, 32},
	} {
		// Filed as one owner, then the fixture's store is told another.
		r, snapshots := areaFixture(t, map[int32]int32{1: tc.filedUnder, 5: tc.filedUnder})
		owner := map[int32]int32{1: tc.owner, 5: tc.owner}
		store := fakeHLSStore{
			srcs:    map[int32]string{1: "x"},
			private: map[int32]string{5: "y"}, members: map[int32][]string{1: {"member"}, 5: {"member"}}, accounts: owner,
		}
		r = chi.NewRouter()
		r.Get("/snapshots/*", ServeSnapshots(snapshots, func(_ context.Context, id int32) (bool, int32, error) {
			return false, owner[id], nil
		}).ServeHTTP)
		mountPrivateRoutes(r, store, newTestCache(t), snapshots, http.DefaultClient)

		for target, want := range map[string]int{
			"/snapshots/1/2026-09-25/1215.jpg":             404,
			"/private/videos/5/frames/2026-09-25/1215.jpg": 404,
			"/private/videos/5/frames?day=2026-09-25":      200,
			"/private/videos/5/frames/days":                200,
		} {
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil).WithContext(as("member", "")))
			if rec.Code != want {
				t.Errorf("%s: %s: status = %d, want %d", name, target, rec.Code, want)
			}
			if want == 200 && bytes.Contains(rec.Body.Bytes(), []byte("1215")) {
				t.Errorf("%s: %s listed a frame from another area: %s", name, target, rec.Body.String())
			}
		}
	}
}

// A failed owner lookup is a 500, never a guess at the area.
func TestArchiveRoutesOwnerLookupFails(t *testing.T) {
	_, snapshots := areaFixture(t, nil)
	h := ServeSnapshots(snapshots, func(context.Context, int32) (bool, int32, error) {
		return false, 0, context.DeadlineExceeded
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/snapshots/1/2026-09-25/1215.jpg", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", rec.Code)
	}
	// A malformed path never reaches the lookup.
	called := false
	h = ServeSnapshots(snapshots, func(context.Context, int32) (bool, int32, error) {
		called = true
		return false, 0, nil
	})
	for _, bad := range []string{
		"/snapshots/accounts/31/1/2026-09-25/1215.jpg", "/snapshots/accounts/2026-09-25/1215.jpg",
		"/snapshots/1/../1/2026-09-25/1215.jpg", "/snapshots/1/2026-09-25/thumbs/1215.w320.jpg", "/snapshots/01/2026-09-25/1215.jpg",
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, bad, nil))
		if rec.Code != http.StatusNotFound || called {
			t.Errorf("%s: status = %d, lookup called = %v", bad, rec.Code, called)
		}
	}
}
