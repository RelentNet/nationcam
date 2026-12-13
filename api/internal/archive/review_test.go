package archive

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// Tests for the four findings of the DAN-585 review.

// allFiles lists every regular file under dir, temp files and the staging
// directory included (tree and bag are used on trees that hold frames only).
func allFiles(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			rel, _ := filepath.Rel(dir, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// Finding 2. A retention pass reads the owners, a staff move commits and
// relocates the camera from account 5 to account 6, and only then does the
// pass reconcile, with owners that still say 5. The frames must end in
// account 6's area, not be moved back.
func TestStaleReconcileDoesNotUndoARelocate(t *testing.T) {
	dir := t.TempDir()
	s := &Store{Dir: dir}
	put(t, dir, "accounts/5/7/2026-09-25/0900.jpg", "a")
	put(t, dir, "accounts/5/7/2026-09-25/0915.jpg", "b")

	relocated := make(chan struct{})
	j := &Job{
		Store:       s,
		ListSources: func(context.Context) ([]Source, error) { return nil, nil },
		Capture:     func(context.Context, Source) ([]byte, error) { return nil, ErrSkip },
		Policies: func(context.Context) (Policies, error) {
			// What the database said when the read began: account 5.
			stale := Policies{
				Accounts: map[int32]AccountPolicy{5: {Rule: RulePermanent}, 6: {Rule: RulePermanent}},
				Cameras:  map[int32]Policy{7: {AccountID: 5, Rule: RulePermanent}},
			}
			// The staff move, committed just after that read.
			go func() {
				defer close(relocated)
				if _, err := s.Relocate(7, 5, 6); err != nil {
					t.Errorf("relocate: %v", err)
				}
			}()
			// Give it every chance to run before the reconcile does.
			select {
			case <-relocated:
			case <-time.After(300 * time.Millisecond):
			}
			return stale, nil
		},
	}
	j.PruneOnce(context.Background(), time.Date(2026, 9, 26, 10, 0, 0, 0, Location))
	select {
	case <-relocated:
	case <-time.After(5 * time.Second):
		t.Fatal("the relocate never ran")
	}

	want := []string{"accounts/6/7/2026-09-25/0900.jpg", "accounts/6/7/2026-09-25/0915.jpg"}
	if got := tree(t, dir); !reflect.DeepEqual(got, want) {
		t.Errorf("after a move during a retention pass: %v, want %v", got, want)
	}
}

// The boot reconcile reads the owners under the same lock.
func TestStaleBootReconcileDoesNotUndoARelocate(t *testing.T) {
	dir := t.TempDir()
	s := &Store{Dir: dir}
	put(t, dir, "accounts/5/7/2026-09-25/0900.jpg", "a")
	relocated := make(chan struct{})
	j := &Job{
		Store: s,
		Policies: func(context.Context) (Policies, error) {
			go func() {
				defer close(relocated)
				_, _ = s.Relocate(7, 5, 6)
			}()
			select {
			case <-relocated:
			case <-time.After(300 * time.Millisecond):
			}
			return Policies{Cameras: map[int32]Policy{7: {AccountID: 5, Rule: RulePermanent}}}, nil
		},
	}
	j.ReconcileOnce(context.Background())
	<-relocated
	if got, want := tree(t, dir), []string{"accounts/6/7/2026-09-25/0900.jpg"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// Finding 3. The destination's camera directory is gone when the day is
// renamed (retention removed it as empty): the day must still be moved, and
// a rename that cannot work must be reported, never passed off as "already
// moved".
func TestMoveDayWhenTheDestinationParentIsGone(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "7/2026-09-25/0900.jpg", "a")
	put(t, dir, "7/2026-09-25/thumbs/0900.w320.jpg", "t")
	src := filepath.Join(dir, "7", "2026-09-25")
	dst := filepath.Join(dir, "accounts", "5", "7", "2026-09-25") // accounts/5/7 does not exist

	var res MoveResult
	if err := moveDay(src, dst, &res); err != nil {
		t.Fatalf("moveDay: %v", err)
	}
	if res.DaysMoved != 1 || res.Failed != 0 {
		t.Errorf("result = %+v, want one day moved", res)
	}
	want := []string{"accounts/5/7/2026-09-25/0900.jpg", "accounts/5/7/2026-09-25/thumbs/0900.w320.jpg"}
	if got := tree(t, dir); !reflect.DeepEqual(got, want) {
		t.Errorf("tree = %v, want %v", got, want)
	}

	// A source that is really gone is still "nothing to do".
	res = MoveResult{}
	if err := moveDay(src, filepath.Join(dir, "accounts", "9", "7", "2026-09-25"), &res); err != nil || res != (MoveResult{}) {
		t.Errorf("a day that is already gone: err %v, result %+v", err, res)
	}

	// The parent cannot be made (a file is in the way): a failure, counted,
	// and the frames stay where they were.
	put(t, dir, "8/2026-09-25/0900.jpg", "b")
	put(t, dir, "blocked", "not a directory")
	res = MoveResult{}
	err := moveDay(filepath.Join(dir, "8", "2026-09-25"), filepath.Join(dir, "blocked", "8", "2026-09-25"), &res)
	if err == nil || res.Failed != 1 || res.DaysMoved != 0 {
		t.Errorf("an impossible move: err %v, result %+v, want an error and one failure", err, res)
	}
	if read(t, dir, "8/2026-09-25/0900.jpg") != "b" {
		t.Error("the frame of a failed move is gone")
	}
}

// Finding 3, the other side: retention and moves take the same lock, so a
// relocate that is running is never interleaved with a prune.
func TestPruneWaitsForARelocate(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	inside := make(chan struct{})
	release := make(chan struct{})
	go s.Exclusive(func(Exclusive) { close(inside); <-release })
	<-inside

	done := make(chan string, 2)
	go func() { s.Prune(time.Now(), Policies{}); done <- "prune" }()
	go func() { _, _ = s.Relocate(7, 0, 5); done <- "relocate" }()
	select {
	case who := <-done:
		t.Fatalf("%s ran while the archive was held", who)
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	for range 2 {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("still waiting after the archive was released")
		}
	}
}

// Moves back and forth while retention tidies empty directories: every frame
// is still there at the end, in one area or the other.
func TestRelocateAndPruneNeverLoseFrames(t *testing.T) {
	dir := t.TempDir()
	s := &Store{Dir: dir}
	now := time.Date(2026, 9, 26, 10, 0, 0, 0, Location)
	for d := 20; d <= 25; d++ {
		for _, f := range []string{"0900.jpg", "1200.jpg"} {
			put(t, dir, "accounts/5/7/2026-09-"+itoa2(d)+"/"+f, itoa2(d)+f)
		}
	}
	before := bag(t, dir)
	p := Policies{Accounts: map[int32]AccountPolicy{5: {Rule: RulePermanent}, 6: {Rule: RulePermanent}}}

	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				s.Prune(now, p)
			}
		}
	}()
	for i := 0; i < 200; i++ {
		from, to := int32(5), int32(6)
		if i%2 == 1 {
			from, to = 6, 5
		}
		res, err := s.Relocate(7, from, to)
		if err != nil || res.Failed != 0 || res.DaysMoved != 6 {
			t.Fatalf("relocate %d: err %v, result %+v", i, err, res)
		}
	}
	close(stop)
	wg.Wait()
	if got := bag(t, dir); !reflect.DeepEqual(got, before) {
		t.Errorf("frames changed: %v, want %v", got, before)
	}
}

func itoa2(n int) string { return string([]byte{byte('0' + n/10), byte('0' + n%10)}) }

// Finding 4. A capture that was started with the camera's old account files
// its frame in the area the camera has been moved to.
func TestWriteAfterARelocateGoesToTheNewArea(t *testing.T) {
	dir := t.TempDir()
	s := &Store{Dir: dir}
	at := time.Date(2026, 9, 25, 9, 0, 0, 0, Location)
	if _, err := s.Write(Key{VideoID: 7, AccountID: 5}, at, []byte("a")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Relocate(7, 5, 6); err != nil {
		t.Fatal(err)
	}
	// Still keyed by account 5: its lane read the sources before the move.
	path, err := s.Write(Key{VideoID: 7, AccountID: 5}, at.Add(15*time.Minute), []byte("b"))
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, "accounts", "6", "7", "2026-09-25", "0915.jpg"); path != want {
		t.Errorf("written to %s, want %s", path, want)
	}
	want := []string{"accounts/6/7/2026-09-25/0900.jpg", "accounts/6/7/2026-09-25/0915.jpg"}
	if got := tree(t, dir); !reflect.DeepEqual(got, want) {
		t.Errorf("tree = %v, want %v", got, want)
	}
	// A capture keyed by any other account is not redirected.
	if p, _ := s.Write(Key{VideoID: 7, AccountID: 9}, at, []byte("c")); !strings.Contains(filepath.ToSlash(p), "accounts/9/7/") {
		t.Errorf("a write for another account went to %s", p)
	}
}

// Finding 4. The day directory disappears between being made and the frame
// being renamed into it: the frame is placed again, once, and no temp file is
// left anywhere.
func TestWriteRetriesWhenItsDirectoryIsRemoved(t *testing.T) {
	dir := t.TempDir()
	s := &Store{Dir: dir}
	at := time.Date(2026, 9, 25, 9, 0, 0, 0, Location)
	removed := 0
	s.beforePlace = func() {
		if removed == 0 {
			if err := os.RemoveAll(filepath.Join(dir, "accounts", "5", "7")); err != nil {
				t.Error(err)
			}
		}
		removed++
	}
	if _, err := s.Write(Key{VideoID: 7, AccountID: 5}, at, []byte("a")); err != nil {
		t.Fatalf("write: %v", err)
	}
	if removed != 2 {
		t.Errorf("placed %d times, want 2", removed)
	}
	if got, want := allFiles(t, dir), []string{"accounts/5/7/2026-09-25/0900.jpg"}; !reflect.DeepEqual(got, want) {
		t.Errorf("files = %v, want %v", got, want)
	}

	// Removed every time: one retry, then the error, and still no temp file.
	s.beforePlace = func() { _ = os.RemoveAll(filepath.Join(dir, "accounts", "5", "8")) }
	if _, err := s.Write(Key{VideoID: 8, AccountID: 5}, at, []byte("b")); err == nil {
		t.Error("a write whose directory keeps vanishing reported success")
	}
	if got, want := allFiles(t, dir), []string{"accounts/5/7/2026-09-25/0900.jpg"}; !reflect.DeepEqual(got, want) {
		t.Errorf("files after a failed write = %v, want %v", got, want)
	}
}

// Finding 4. Captures keyed by the old account keep running while the camera
// is moved back and forth: every frame is kept, each is in the area the
// camera was in when it was placed or has been moved since, and no temp file
// is left behind.
func TestCaptureDuringRelocatesLosesNothing(t *testing.T) {
	dir := t.TempDir()
	s := &Store{Dir: dir}
	day := time.Date(2026, 9, 25, 0, 0, 0, 0, Location)
	const frames = 600

	var wg sync.WaitGroup
	wg.Add(2)
	stop := make(chan struct{})
	go func() {
		defer wg.Done()
		defer close(stop)
		for m := 0; m < frames; m++ {
			if _, err := s.Write(Key{VideoID: 7, AccountID: 5}, day.Add(time.Duration(m)*time.Minute), []byte("x")); err != nil {
				t.Errorf("write %d: %v", m, err)
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			from, to := int32(5), int32(6)
			if i%2 == 1 {
				from, to = 6, 5
			}
			if _, err := s.Relocate(7, from, to); err != nil {
				t.Errorf("relocate: %v", err)
			}
		}
	}()
	wg.Wait()

	seen := map[string]bool{}
	for _, f := range allFiles(t, dir) {
		if strings.Contains(f, tempPrefix) {
			t.Errorf("temp file left behind: %s", f)
			continue
		}
		name := filepath.Base(f)
		if seen[name] {
			t.Errorf("frame %s is in two places", name)
		}
		seen[name] = true
	}
	if len(seen) != frames {
		t.Errorf("%d frames kept, want %d", len(seen), frames)
	}
}

// Finding 4. Temp files a dead process left next to the frames are never
// frames, are removed once they are old, and are left alone while they may
// still be in use.
func TestStaleTempFilesAreCleaned(t *testing.T) {
	dir := t.TempDir()
	s := &Store{Dir: dir}
	now := time.Now()
	today, old := Day(now), Day(now.AddDate(0, 0, -20))
	age := func(rel string) {
		t.Helper()
		past := now.Add(-2 * staleTemp)
		if err := os.Chtimes(filepath.Join(dir, filepath.FromSlash(rel)), past, past); err != nil {
			t.Fatal(err)
		}
	}
	stale := []string{
		"3/" + today + "/.tmp-111",
		"3/" + today + "/thumbs/.tmp-112",
		"3/" + old + "/.tmp-113", // a thinned day
		".tmp/.tmp-114",          // the staging directory
		"7/" + today + "/.tmp-115",
		"7/" + today + "/thumbs/.tmp-116",
	}
	fresh := []string{"3/" + today + "/.tmp-211", ".tmp/.tmp-212", "7/" + today + "/.tmp-213"}
	for _, f := range append(append([]string{}, stale...), fresh...) {
		put(t, dir, f, "half a jpeg")
	}
	for _, f := range stale {
		age(f)
	}
	put(t, dir, "3/"+today+"/0900.jpg", "a")
	put(t, dir, "3/"+old+"/1200.jpg", "b")
	put(t, dir, "7/"+today+"/0900.jpg", "c")
	put(t, dir, "accounts/5/7/"+today+"/0915.jpg", "d") // so camera 7's day is merged, not renamed

	// Never frames.
	for _, cam := range []int32{3, 7} {
		frames, err := s.Frames(Key{VideoID: cam}, today)
		if err != nil || len(frames) != 1 {
			t.Errorf("camera %d: frames = %v, err %v, want the one real frame", cam, frames, err)
		}
	}

	res := s.Reconcile(map[int32]int32{7: 5})
	if res.FramesMoved != 1 || res.Failed != 0 {
		t.Errorf("reconcile = %+v", res)
	}
	pr := s.Prune(now, Policies{
		Accounts: map[int32]AccountPolicy{5: {Rule: RulePermanent}},
		Cameras:  map[int32]Policy{7: {AccountID: 5, Rule: RulePermanent}},
	})
	if pr.FramesDeleted != 0 {
		t.Errorf("prune deleted %d frames", pr.FramesDeleted)
	}

	want := []string{
		".tmp/.tmp-212",
		"3/" + old + "/1200.jpg",
		"3/" + today + "/.tmp-211",
		"3/" + today + "/0900.jpg",
		"7/" + today + "/.tmp-213", // in use: stays, and so does its directory
		"accounts/5/7/" + today + "/0900.jpg",
		"accounts/5/7/" + today + "/0915.jpg",
	}
	got := allFiles(t, dir)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("files = %v\nwant    %v", got, want)
	}
}

// A thumbnail is staged too, and is not written into a day that has gone.
func TestWriteThumb(t *testing.T) {
	dir := t.TempDir()
	s := &Store{Dir: dir}
	put(t, dir, "7/2026-09-25/0900.jpg", "a")
	frame := filepath.Join(dir, "7", "2026-09-25", "0900.jpg")
	if err := s.WriteThumb(ThumbPath(frame, 320), []byte("t")); err != nil {
		t.Fatal(err)
	}
	if err := s.WriteThumb(ThumbPath(frame, 640), []byte("u")); err != nil {
		t.Fatal(err)
	}
	gone := filepath.Join(dir, "7", "2026-09-24", "0900.jpg")
	if err := s.WriteThumb(ThumbPath(gone, 320), []byte("t")); err == nil {
		t.Error("a thumbnail was written into a day that does not exist")
	}
	want := []string{"7/2026-09-25/0900.jpg", "7/2026-09-25/thumbs/0900.w320.jpg", "7/2026-09-25/thumbs/0900.w640.jpg"}
	if got := allFiles(t, dir); !reflect.DeepEqual(got, want) {
		t.Errorf("files = %v, want %v", got, want)
	}
}
