package archive

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// put writes one file with its own content at dir/rel, so a test can tell
// which copy of a frame survived.
func put(t *testing.T, dir, rel, content string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// bag is the content of every regular file under dir, sorted: what the
// archive holds, wherever it holds it. A move must leave it unchanged.
func bag(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	for _, c := range contents(t, dir) {
		out = append(out, c)
	}
	sort.Strings(out)
	return out
}

func read(t *testing.T, dir, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(b)
}

func gone(t *testing.T, dir, rel string) {
	t.Helper()
	if _, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(rel))); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("%s should be gone: %v", rel, err)
	}
}

// A camera that gains an account: nothing of its is in the account's area
// yet, so every day is renamed whole, thumbnails and stray files with it.
func TestRelocateIntoAnEmptyArea(t *testing.T) {
	dir := t.TempDir()
	s := &Store{Dir: dir}
	put(t, dir, "7/2026-09-25/0900.jpg", "a")
	put(t, dir, "7/2026-09-25/1200.jpg", "b")
	put(t, dir, "7/2026-09-25/thumbs/0900.w320.jpg", "ta")
	put(t, dir, "7/2026-09-25/.tmp-x", "tmp")
	put(t, dir, "7/2026-09-26/0900.jpg", "c")
	put(t, dir, "8/2026-09-26/0900.jpg", "other camera")
	before := bag(t, dir)

	res, err := s.Relocate(7, 0, 5)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"8/2026-09-26/0900.jpg",
		"accounts/5/7/2026-09-25/.tmp-x",
		"accounts/5/7/2026-09-25/0900.jpg",
		"accounts/5/7/2026-09-25/1200.jpg",
		"accounts/5/7/2026-09-25/thumbs/0900.w320.jpg",
		"accounts/5/7/2026-09-26/0900.jpg",
	}
	if got := tree(t, dir); !reflect.DeepEqual(got, want) {
		t.Errorf("tree = %v\nwant %v", got, want)
	}
	if got := bag(t, dir); !reflect.DeepEqual(got, before) {
		t.Errorf("contents changed: %v, were %v", got, before)
	}
	if res != (MoveResult{Cameras: 1, DaysMoved: 2}) {
		t.Errorf("result = %+v", res)
	}
	gone(t, dir, "7")

	// Reads find the frames under the new key, with the same URLs, and no
	// longer under the old one.
	frames, _ := s.Frames(Key{VideoID: 7, AccountID: 5}, "2026-09-25")
	if want := []Frame{{Time: "09:00", URL: "/api/snapshots/7/2026-09-25/0900.jpg"}, {Time: "12:00", URL: "/api/snapshots/7/2026-09-25/1200.jpg"}}; !reflect.DeepEqual(frames, want) {
		t.Errorf("frames in the account's area = %+v", frames)
	}
	if old, _ := s.Frames(Key{VideoID: 7}, "2026-09-25"); len(old) != 0 {
		t.Errorf("frames still listed in the public area: %+v", old)
	}
	if days, _ := s.Days(Key{VideoID: 7, AccountID: 5}); !reflect.DeepEqual(days, []string{"2026-09-26", "2026-09-25"}) {
		t.Errorf("days = %v", days)
	}

	// Again, and for a camera with nothing: no error, nothing changes.
	for _, id := range []int32{7, 99} {
		if res, err := s.Relocate(id, 0, 5); err != nil || res != (MoveResult{}) {
			t.Errorf("Relocate(%d) again = %+v, %v", id, res, err)
		}
	}
	if res, err := s.Relocate(7, 5, 5); err != nil || res != (MoveResult{}) {
		t.Errorf("Relocate to the same account = %+v, %v", res, err)
	}
	if got := tree(t, dir); !reflect.DeepEqual(got, want) {
		t.Errorf("tree after no-op moves = %v", got)
	}
}

// Both areas hold frames of the camera: a rolled-back build wrote to the
// public area while the account's area already existed. Days are merged one
// by one; inside a day both sides have, frame by frame.
func TestReconcileMergesDayByDay(t *testing.T) {
	dir := t.TempDir()
	s := &Store{Dir: dir}
	// Already in the account's area.
	put(t, dir, "accounts/5/7/2026-09-24/0900.jpg", "new-24-0900")
	put(t, dir, "accounts/5/7/2026-09-25/0900.jpg", "new-25-0900")
	put(t, dir, "accounts/5/7/2026-09-25/thumbs/0900.w320.jpg", "new-25-0900-thumb")
	// Still in the public area.
	put(t, dir, "7/2026-09-23/0900.jpg", "old-23-0900") // a day only here: renamed whole
	put(t, dir, "7/2026-09-23/thumbs/0900.w640.jpg", "old-23-0900-thumb")
	put(t, dir, "7/2026-09-25/0915.jpg", "old-25-0915") // a day on both sides: merged
	put(t, dir, "7/2026-09-25/0930.jpg", "old-25-0930")
	put(t, dir, "7/2026-09-25/thumbs/0915.w320.jpg", "old-25-0915-thumb")
	put(t, dir, "7/2026-09-25/thumbs/0915.w640.jpg", "old-25-0915-thumb640")
	put(t, dir, "7/2026-09-26/1200.jpg", "old-26-1200")
	// Cameras Reconcile must not touch: one with no account, one that is
	// not in owners at all.
	put(t, dir, "8/2026-09-25/0900.jpg", "public camera")
	put(t, dir, "accounts/6/9/2026-09-25/0900.jpg", "camera 9 lost its account")
	before := bag(t, dir)

	res := s.Reconcile(map[int32]int32{7: 5})

	want := []string{
		"8/2026-09-25/0900.jpg",
		"accounts/5/7/2026-09-23/0900.jpg",
		"accounts/5/7/2026-09-23/thumbs/0900.w640.jpg",
		"accounts/5/7/2026-09-24/0900.jpg",
		"accounts/5/7/2026-09-25/0900.jpg",
		"accounts/5/7/2026-09-25/0915.jpg",
		"accounts/5/7/2026-09-25/0930.jpg",
		"accounts/5/7/2026-09-25/thumbs/0900.w320.jpg",
		"accounts/5/7/2026-09-25/thumbs/0915.w320.jpg",
		"accounts/5/7/2026-09-25/thumbs/0915.w640.jpg",
		"accounts/5/7/2026-09-26/1200.jpg",
		"accounts/6/9/2026-09-25/0900.jpg",
	}
	if got := tree(t, dir); !reflect.DeepEqual(got, want) {
		t.Errorf("tree = %v\nwant %v", got, want)
	}
	if got := bag(t, dir); !reflect.DeepEqual(got, before) {
		t.Errorf("contents changed:\n got %v\nwere %v", got, before)
	}
	if res != (MoveResult{Cameras: 1, DaysMoved: 2, DaysMerged: 1, FramesMoved: 2}) {
		t.Errorf("result = %+v", res)
	}
	gone(t, dir, "7")
	if got := read(t, dir, "accounts/5/7/2026-09-25/thumbs/0915.w320.jpg"); got != "old-25-0915-thumb" {
		t.Errorf("thumbnail did not move with its frame: %q", got)
	}
	// A second pass has nothing to do.
	if res := s.Reconcile(map[int32]int32{7: 5}); res != (MoveResult{}) {
		t.Errorf("second pass = %+v", res)
	}
}

// The same frame on both sides: the destination's is kept, the source's is
// left exactly where it is, and the pair is counted. Nothing is deleted.
func TestMoveNeverOverwritesOrDeletes(t *testing.T) {
	for _, how := range []string{"Relocate", "Reconcile"} {
		dir := t.TempDir()
		s := &Store{Dir: dir}
		put(t, dir, "accounts/5/7/2026-09-25/0900.jpg", "kept: the account area's 09:00")
		put(t, dir, "accounts/5/7/2026-09-25/thumbs/0900.w320.jpg", "kept: its thumbnail")
		put(t, dir, "7/2026-09-25/0900.jpg", "left behind: the public area's 09:00")
		put(t, dir, "7/2026-09-25/thumbs/0900.w320.jpg", "left behind: its thumbnail")
		put(t, dir, "7/2026-09-25/0915.jpg", "moves: 09:15")
		put(t, dir, "7/2026-09-25/thumbs/0915.w320.jpg", "moves: its thumbnail")
		before := bag(t, dir)

		var res MoveResult
		if how == "Relocate" {
			var err error
			if res, err = s.Relocate(7, 0, 5); err != nil {
				t.Fatalf("%s: a collision is not an error: %v", how, err)
			}
		} else {
			res = s.Reconcile(map[int32]int32{7: 5})
		}

		want := []string{
			"7/2026-09-25/0900.jpg",
			"7/2026-09-25/thumbs/0900.w320.jpg",
			"accounts/5/7/2026-09-25/0900.jpg",
			"accounts/5/7/2026-09-25/0915.jpg",
			"accounts/5/7/2026-09-25/thumbs/0900.w320.jpg",
			"accounts/5/7/2026-09-25/thumbs/0915.w320.jpg",
		}
		if got := tree(t, dir); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: tree = %v\nwant %v", how, got, want)
		}
		if got := bag(t, dir); !reflect.DeepEqual(got, before) {
			t.Errorf("%s: a photo was lost or overwritten:\n got %v\nwere %v", how, got, before)
		}
		if got := read(t, dir, "accounts/5/7/2026-09-25/0900.jpg"); got != "kept: the account area's 09:00" {
			t.Errorf("%s: the destination's frame was replaced: %q", how, got)
		}
		if got := read(t, dir, "7/2026-09-25/0900.jpg"); got != "left behind: the public area's 09:00" {
			t.Errorf("%s: the source's frame changed: %q", how, got)
		}
		if res != (MoveResult{Cameras: 1, DaysMerged: 1, FramesMoved: 1, Collisions: 1}) {
			t.Errorf("%s: result = %+v", how, res)
		}

		// Every later pass reports the collision again and still changes
		// nothing; and retention never thins what was left behind.
		again := s.Reconcile(map[int32]int32{7: 5})
		if again.Collisions != 1 || again.FramesMoved != 0 || again.DaysMoved != 0 {
			t.Errorf("%s: second pass = %+v", how, again)
		}
		s.Prune(time.Date(2030, 1, 1, 0, 0, 0, 0, Location), Policies{
			Accounts: map[int32]AccountPolicy{5: {Rule: RulePermanent}},
			Cameras:  map[int32]Policy{7: {AccountID: 5, Rule: RulePermanent}},
		})
		if got := bag(t, dir); !reflect.DeepEqual(got, before) {
			t.Errorf("%s: retention removed a frame left behind by a collision", how)
		}
	}
}

// A move cut short at any point is finished by the next Reconcile, and what
// was already moved is neither moved back nor counted as a collision.
func TestReconcileResumesAnInterruptedMove(t *testing.T) {
	dir := t.TempDir()
	s := &Store{Dir: dir}
	// Day 23 was renamed whole before the interruption.
	put(t, dir, "accounts/5/7/2026-09-23/0900.jpg", "23-0900")
	// Day 24 was being merged frame by frame: 0900 moved, its thumbnail did
	// not; 0915 was linked under its new name and the old name not yet
	// removed (one file, two names); 0930 and day 25 were not reached.
	put(t, dir, "accounts/5/7/2026-09-24/0900.jpg", "24-0900")
	put(t, dir, "7/2026-09-24/thumbs/0900.w320.jpg", "24-0900-thumb")
	put(t, dir, "7/2026-09-24/0915.jpg", "24-0915")
	if err := os.Link(filepath.Join(dir, "7", "2026-09-24", "0915.jpg"), filepath.Join(dir, "accounts", "5", "7", "2026-09-24", "0915.jpg")); err != nil {
		t.Skipf("hard links are not available here: %v", err)
	}
	put(t, dir, "7/2026-09-24/0930.jpg", "24-0930")
	put(t, dir, "7/2026-09-24/thumbs/0930.w320.jpg", "24-0930-thumb")
	put(t, dir, "7/2026-09-25/1200.jpg", "25-1200")
	// A capture has meanwhile written today's frame straight to the new area.
	put(t, dir, "accounts/5/7/2026-09-26/0900.jpg", "26-0900")

	res := s.Reconcile(map[int32]int32{7: 5})

	want := map[string]string{
		"accounts/5/7/2026-09-23/0900.jpg":             "23-0900",
		"accounts/5/7/2026-09-24/0900.jpg":             "24-0900",
		"accounts/5/7/2026-09-24/0915.jpg":             "24-0915",
		"accounts/5/7/2026-09-24/0930.jpg":             "24-0930",
		"accounts/5/7/2026-09-24/thumbs/0900.w320.jpg": "24-0900-thumb",
		"accounts/5/7/2026-09-24/thumbs/0930.w320.jpg": "24-0930-thumb",
		"accounts/5/7/2026-09-25/1200.jpg":             "25-1200",
		"accounts/5/7/2026-09-26/0900.jpg":             "26-0900",
	}
	if got := contents(t, dir); !reflect.DeepEqual(got, want) {
		t.Errorf("after the resumed move:\n got %v\nwant %v", got, want)
	}
	if res.Collisions != 0 || res.Failed != 0 || res.Cameras != 1 || res.DaysMoved != 1 || res.DaysMerged != 1 {
		t.Errorf("result = %+v", res)
	}
	gone(t, dir, "7")
}

// Reconcile's three cases for a camera in an account's area, and the
// cameras it leaves alone.
func TestReconcileBetweenAccounts(t *testing.T) {
	dir := t.TempDir()
	s := &Store{Dir: dir}
	put(t, dir, "accounts/5/7/2026-09-25/0900.jpg", "7: moved from account 5 to 6, rename not finished")
	put(t, dir, "accounts/5/8/2026-09-25/0900.jpg", "8: still account 5's")
	put(t, dir, "accounts/5/9/2026-09-25/0900.jpg", "9: lost its account")
	put(t, dir, "accounts/5/10/2026-09-25/0900.jpg", "10: deleted")
	put(t, dir, "accounts/44/11/2026-09-25/0900.jpg", "11: its account was deleted, the camera with it")
	put(t, dir, "12/2026-09-25/0900.jpg", "12: no account")
	put(t, dir, "9/2026-09-26/0900.jpg", "9: captured to the public area since")
	put(t, dir, "accounts/junk/7/2026-09-25/0900.jpg", "not an account directory")
	put(t, dir, "accounts/5/junk/2026-09-25/0900.jpg", "not a camera directory")
	put(t, dir, "notacam/2026-09-25/0900.jpg", "not a camera directory either")
	before := bag(t, dir)

	// 9 and 10 are not in owners: no account, or no such camera.
	res := s.Reconcile(map[int32]int32{7: 6, 8: 5})

	want := []string{
		"12/2026-09-25/0900.jpg",
		"9/2026-09-26/0900.jpg",
		"accounts/44/11/2026-09-25/0900.jpg",
		"accounts/5/10/2026-09-25/0900.jpg",
		"accounts/5/8/2026-09-25/0900.jpg",
		"accounts/5/9/2026-09-25/0900.jpg",
		"accounts/5/junk/2026-09-25/0900.jpg",
		"accounts/6/7/2026-09-25/0900.jpg",
		"accounts/junk/7/2026-09-25/0900.jpg",
		"notacam/2026-09-25/0900.jpg",
	}
	if got := tree(t, dir); !reflect.DeepEqual(got, want) {
		t.Errorf("tree = %v\nwant %v", got, want)
	}
	if got := bag(t, dir); !reflect.DeepEqual(got, before) {
		t.Errorf("contents changed")
	}
	if res != (MoveResult{Cameras: 1, DaysMoved: 1}) {
		t.Errorf("result = %+v", res)
	}
	// No owners at all (the zero map a failed read would never even pass):
	// nothing moves.
	if res := s.Reconcile(nil); res != (MoveResult{}) {
		t.Errorf("Reconcile(nil) = %+v", res)
	}
	if got := tree(t, dir); !reflect.DeepEqual(got, want) {
		t.Errorf("Reconcile(nil) changed the tree")
	}
	// A missing root is nothing to do.
	if res := (&Store{Dir: filepath.Join(dir, "nope")}).Reconcile(map[int32]int32{7: 6}); res != (MoveResult{}) {
		t.Errorf("Reconcile of a missing root = %+v", res)
	}
}

// Relocate between two accounts' areas, as a staff move does.
func TestRelocateBetweenAccounts(t *testing.T) {
	dir := t.TempDir()
	s := &Store{Dir: dir}
	put(t, dir, "accounts/5/7/2026-09-25/0900.jpg", "a")
	put(t, dir, "accounts/5/7/2026-09-25/thumbs/0900.w320.jpg", "ta")
	put(t, dir, "accounts/5/8/2026-09-25/0900.jpg", "stays")
	if _, err := s.Relocate(7, 5, 6); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"accounts/5/8/2026-09-25/0900.jpg",
		"accounts/6/7/2026-09-25/0900.jpg",
		"accounts/6/7/2026-09-25/thumbs/0900.w320.jpg",
	}
	if got := tree(t, dir); !reflect.DeepEqual(got, want) {
		t.Errorf("tree = %v\nwant %v", got, want)
	}
}

// A capture writing to the new area while the camera's old frames are being
// moved into it: every frame ends up in the new area, none lost. Run with
// -race.
func TestRelocateWhileCapturing(t *testing.T) {
	dir := t.TempDir()
	s := &Store{Dir: dir}
	day := time.Date(2026, 9, 25, 12, 0, 0, 0, Location)
	for m := 0; m < 300; m++ {
		if _, err := s.Write(Key{VideoID: 7}, day.Add(time.Duration(m)*time.Minute), []byte("old")); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	wg.Add(3)
	go func() { // the capture job, already writing under the new owner
		defer wg.Done()
		for m := 300; m < 600; m++ {
			if _, err := s.Write(Key{VideoID: 7, AccountID: 5}, day.Add(time.Duration(m)*time.Minute), []byte("new")); err != nil {
				t.Errorf("write: %v", err)
			}
		}
	}()
	go func() { // the staff move
		defer wg.Done()
		if _, err := s.Relocate(7, 0, 5); err != nil {
			t.Errorf("relocate: %v", err)
		}
	}()
	go func() { // the retention loop's reconcile
		defer wg.Done()
		s.Reconcile(map[int32]int32{7: 5})
	}()
	wg.Wait()
	s.Reconcile(map[int32]int32{7: 5})

	n := 0
	for _, f := range tree(t, dir) {
		if !strings.HasPrefix(f, "accounts/5/7/") {
			t.Errorf("left outside the account's area: %s", f)
		}
		n++
	}
	if n != 600 {
		t.Errorf("%d frames, want 600", n)
	}
}

// The job files an account camera under its account from the first capture,
// in both lanes, and a camera whose owner changes is filed under the new one
// from the next tick.
func TestCaptureWritesToTheOwnersArea(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	owner := int32(5)
	j := &Job{
		Store: s,
		ListSources: func(context.Context) ([]Source, error) {
			return []Source{
				{VideoID: 1, Src: "a"},                                       // no account, every 15 minutes
				{VideoID: 2, AccountID: owner, Src: "b"},                     // an account's, every 15 minutes
				{VideoID: 3, AccountID: owner, Src: "c", IntervalMinutes: 1}, // an account's, every minute
				{VideoID: 4, Src: "d", IntervalMinutes: 5},                   // (cannot happen: no plan) still the public area
			}, nil
		},
		Capture: func(context.Context, Source) ([]byte, error) { return []byte("jpeg"), nil },
	}
	at := time.Date(2026, 9, 26, 17, 30, 0, 0, time.UTC)
	j.Now = func() time.Time { return at }
	j.CaptureAll(context.Background(), at)
	j.CaptureFast(context.Background(), at)

	want := []string{
		"1/2026-09-26/1230.jpg",
		"4/2026-09-26/1230.jpg",
		"accounts/5/2/2026-09-26/1230.jpg",
		"accounts/5/3/2026-09-26/1230.jpg",
	}
	if got := tree(t, s.Dir); !reflect.DeepEqual(got, want) {
		t.Errorf("tree = %v\nwant %v", got, want)
	}

	// Staff move cameras 2 and 3 to account 6: the next tick files them there.
	owner = 6
	next := at.Add(15 * time.Minute)
	j.Now = func() time.Time { return next }
	j.CaptureAll(context.Background(), next)
	j.CaptureFast(context.Background(), next)
	for _, f := range []string{"accounts/6/2/2026-09-26/1245.jpg", "accounts/6/3/2026-09-26/1245.jpg"} {
		if _, err := os.Stat(filepath.Join(s.Dir, filepath.FromSlash(f))); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}
}

// The job reconciles when it starts, before anything is captured or pruned,
// and again before each retention pass; with no owners read it moves nothing.
func TestJobReconciles(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "7/2026-09-25/0900.jpg", "a")
	put(t, dir, "8/2026-09-25/0900.jpg", "b")
	fail := true
	j := &Job{
		Store:       &Store{Dir: dir},
		ListSources: func(context.Context) ([]Source, error) { return nil, nil },
		Capture:     func(context.Context, Source) ([]byte, error) { return nil, ErrSkip },
		Policies: func(context.Context) (Policies, error) {
			if fail {
				return Policies{}, errors.New("database is down")
			}
			return Policies{
				Accounts: map[int32]AccountPolicy{5: {Rule: RulePermanent}},
				Cameras:  map[int32]Policy{7: {AccountID: 5, Rule: RulePermanent}},
			}, nil
		},
	}
	run := func() {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { j.Run(ctx); close(done) }()
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("Run did not return after cancel")
		}
	}

	run()
	flat := []string{"7/2026-09-25/0900.jpg", "8/2026-09-25/0900.jpg"}
	if got := tree(t, dir); !reflect.DeepEqual(got, flat) {
		t.Fatalf("a start with the owners unreadable moved something: %v", got)
	}

	fail = false
	run()
	moved := []string{"8/2026-09-25/0900.jpg", "accounts/5/7/2026-09-25/0900.jpg"}
	if got := tree(t, dir); !reflect.DeepEqual(got, moved) {
		t.Fatalf("after a start: %v, want %v", got, moved)
	}

	// A rolled-back build writes camera 7 to the public area again; the next
	// retention pass moves it before it prunes.
	put(t, dir, "7/2026-09-26/0900.jpg", "c")
	j.PruneOnce(context.Background(), time.Date(2026, 9, 26, 10, 0, 0, 0, Location))
	want := []string{"8/2026-09-25/0900.jpg", "accounts/5/7/2026-09-25/0900.jpg", "accounts/5/7/2026-09-26/0900.jpg"}
	if got := tree(t, dir); !reflect.DeepEqual(got, want) {
		t.Errorf("after a retention pass: %v, want %v", got, want)
	}
}
