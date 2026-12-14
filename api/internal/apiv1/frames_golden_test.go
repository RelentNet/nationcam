package apiv1

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brandon-relentnet/nationcam/api/internal/archive"
)

// TestFramesWithoutIncludeGolden pins list-camera-frames as it was before
// frames could carry conditions (DAN-577 step 3): asked without
// include=conditions, the response is the same bytes it always was.
//
// testdata/golden/frames_*.golden were written by this test on the commit
// before conditions existed (this file uses nothing newer than that commit,
// so it runs there unchanged). UPDATE_GOLDEN=1 rewrites them; do that only
// for a change to the plain frame list that is meant.
//
// One change was meant: the photo named 01:30 on the day the clock is set
// back. Its taken_at used to be the first 01:30 whatever the photo was; it is
// now the one its file time is nearer (the files here are written now, long
// after both, so the second), the same moment its conditions are linked by.
// Every other line of every file is as it was.
func TestFramesWithoutIncludeGolden(t *testing.T) {
	h, store, snaps := archiveRouter(t)
	store.setPlan(1, "pro")
	// A summer day and both days the archive's clock changes.
	for _, stamp := range []string{
		"2026-07-01 00:00", "2026-07-01 14:30", "2026-07-01 23:59",
		"2026-11-01 00:45", "2026-11-01 01:30", "2026-11-01 02:00",
		"2026-03-08 01:45", "2026-03-08 03:00",
	} {
		at, err := time.ParseInLocation("2006-01-02 15:04", stamp, archive.Location)
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range []int32{10, 11} {
			if _, err := snaps.Write(archive.KeyOf(id, store.camera(id).AccountID), at, []byte("jpeg")); err != nil {
				t.Fatal(err)
			}
		}
	}
	tok := bearer(mustCreate(t, h, "read:archive").Token)
	for _, tc := range []struct {
		file string
		who  map[string]string
		path string
	}{
		{"frames_summer.golden", as("alice"), "/v1/cameras/11/frames?day=2026-07-01"},
		{"frames_summer.golden", tok, "/v1/cameras/11/frames?day=2026-07-01"},
		{"frames_summer.golden", staff(), "/v1/cameras/11/frames?day=2026-07-01"},
		{"frames_public_camera.golden", as("victor"), "/v1/cameras/10/frames?day=2026-07-01"},
		{"frames_clocks_back.golden", as("alice"), "/v1/cameras/11/frames?day=2026-11-01"},
		{"frames_clocks_forward.golden", as("alice"), "/v1/cameras/11/frames?day=2026-03-08"},
		{"frames_empty_day.golden", as("alice"), "/v1/cameras/11/frames?day=2026-01-01"},
	} {
		rec := call(t, h, http.MethodGet, tc.path, tc.who, nil)
		got := fmt.Sprintf("%d\nContent-Type: %s\nCache-Control: %s\n\n%s", rec.Code,
			rec.Header().Get("Content-Type"), rec.Header().Get("Cache-Control"), rec.Body.String())
		if strings.Contains(got, "conditions") {
			t.Errorf("%s: the plain frame list mentions conditions", tc.path)
		}
		path := filepath.Join("testdata", "golden", tc.file)
		if os.Getenv("UPDATE_GOLDEN") != "" {
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%v (UPDATE_GOLDEN=1 writes it)", err)
		}
		if string(want) != got {
			t.Errorf("%s: the frame list without include=conditions changed.\n--- was\n%s\n--- now\n%s", tc.path, want, got)
		}
	}
}
