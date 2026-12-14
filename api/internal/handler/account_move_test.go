package handler

import (
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/brandon-relentnet/nationcam/api/internal/archive"
)

// The unversioned move routes move the archived frames with the camera, as
// the v1 operations do (DAN-585): the frames are served from the camera's
// account's area, so a move that left them behind would hide the archive
// until the next hourly reconcile.
func TestLegacyAccountMovesRelocateFrames(t *testing.T) {
	store := newFakeStore()
	snaps := &archive.Store{Dir: t.TempDir()}
	r := chi.NewRouter()
	mountOwnerRoutes(r, store, newTestCache(t), nil, snaps, nil)
	h := &ownerHarness{t: t, store: store, h: r}

	first := store.addAccount("First", userA)
	second := store.addAccount("Second", userA)
	at := time.Date(2026, 9, 25, 9, 0, 0, 0, archive.Location)
	days := func(id, account int32) []string {
		t.Helper()
		d, err := snaps.Days(archive.Key{VideoID: id, AccountID: account})
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	one := []string{"2026-09-25"}

	// A camera with no account: its frames are in the public area.
	legacySub := store.addSub("", statusApproved, 1)
	cam := store.addVid("", statusActive, legacySub, "")
	if _, err := snaps.Write(archive.Key{VideoID: cam}, at, []byte("a")); err != nil {
		t.Fatal(err)
	}
	wantStatus(t, h.do(adminCtx, http.MethodPut, "/videos/"+itos(cam)+"/account", `{"account_id":`+itos(first)+`}`), http.StatusOK)
	if got := days(cam, first); !reflect.DeepEqual(got, one) {
		t.Errorf("after the camera move, the account's area has days %v, want %v", got, one)
	}
	if got := days(cam, 0); len(got) != 0 {
		t.Errorf("frames left in the public area: %v", got)
	}

	// From one account to another.
	wantStatus(t, h.do(adminCtx, http.MethodPut, "/videos/"+itos(cam)+"/account", `{"account_id":`+itos(second)+`}`), http.StatusOK)
	if got := days(cam, second); !reflect.DeepEqual(got, one) {
		t.Errorf("after the second move: %v, want %v", got, one)
	}
	if got := days(cam, first); len(got) != 0 {
		t.Errorf("frames left in the first account's area: %v", got)
	}

	// A location with two cameras, one a user's (personal account) and one
	// with no account: both follow the location.
	sub := store.addSub(userB, statusApproved, 1)
	camB := store.addVid(userB, statusActive, sub, "b1")
	personal := store.personal(userB)
	camNone := store.addVid(userB, statusActive, sub, "b2")
	store.mu.Lock()
	v := store.vids[camNone]
	v.AccountID = nil
	store.vids[camNone] = v
	store.mu.Unlock()
	if _, err := snaps.Write(archive.Key{VideoID: camB, AccountID: personal}, at, []byte("b")); err != nil {
		t.Fatal(err)
	}
	if _, err := snaps.Write(archive.Key{VideoID: camNone}, at, []byte("c")); err != nil {
		t.Fatal(err)
	}
	wantStatus(t, h.do(adminCtx, http.MethodPut, "/sublocations/"+itos(sub)+"/account", `{"account_id":`+itos(first)+`}`), http.StatusOK)
	for _, id := range []int32{camB, camNone} {
		if got := days(id, first); !reflect.DeepEqual(got, one) {
			t.Errorf("camera %d after the location move: %v, want %v", id, got, one)
		}
	}
	if got := append(days(camB, personal), days(camNone, 0)...); len(got) != 0 {
		t.Errorf("frames left where the cameras were: %v", got)
	}

	// With no archive (nil store) the routes still answer.
	wantStatus(t, newOwnerHarness(t, false).do(adminCtx, http.MethodPut, "/videos/999/account", `{"account_id":1}`), http.StatusNotFound)
}
