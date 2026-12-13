package archive

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"
)

type fakeMirror struct {
	mu   sync.Mutex
	vals map[string]string
	ttl  time.Duration
	err  error
}

func (m *fakeMirror) Get(_ context.Context, key string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.vals[key], m.err
}

func (m *fakeMirror) Set(_ context.Context, key, value string, ttl time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.vals == nil {
		m.vals = map[string]string{}
	}
	m.vals[key], m.ttl = value, ttl
	return m.err
}

func seedUsage(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	// The public area: cameras 1 and 2.
	put(t, dir, "1/2026-09-25/0900.jpg", "12345")
	put(t, dir, "1/2026-09-25/thumbs/0900.w320.jpg", "12")
	put(t, dir, "2/2026-09-20/0900.jpg", "123")
	// Account 5: cameras 7 (its own) and 8 (deleted since).
	put(t, dir, "accounts/5/7/2026-09-24/0900.jpg", "1234567890")
	put(t, dir, "accounts/5/7/2026-09-24/0915.jpg", "1234567890")
	put(t, dir, "accounts/5/7/2026-09-26/0900.jpg", "12345")
	put(t, dir, "accounts/5/7/2026-09-26/thumbs/0900.w320.jpg", "123")
	put(t, dir, "accounts/5/7/2026-09-26/thumbs/0900.w640.jpg", "1234")
	put(t, dir, "accounts/5/7/2026-09-26/.tmp-x", "not counted")
	put(t, dir, "accounts/5/7/2026-09-27/notes.txt", "a day with no frame")
	put(t, dir, "accounts/5/8/2026-01-01/1200.jpg", "1")
	// Account 6 has no photos at all. Account 9 was deleted.
	put(t, dir, "accounts/9/3/2026-02-02/1200.jpg", "1234")
	put(t, dir, "accounts/9/4/2026-02-03/1200.jpg", "12")
	put(t, dir, "accounts/junk/3/2026-02-02/1200.jpg", "not an account")
	return dir
}

var usageKnown = &Policies{
	Accounts: map[int32]AccountPolicy{5: {}, 6: {}},
	Cameras:  map[int32]Policy{7: {AccountID: 5}},
}

func TestMeasure(t *testing.T) {
	dir := seedUsage(t)
	before := tree(t, dir)
	now := time.Date(2026, 9, 27, 8, 0, 0, 0, time.UTC)
	u := (&Store{Dir: dir}).Measure(now, usageKnown)

	if !u.MeasuredAt.Equal(now) || !u.OrphansKnown {
		t.Errorf("measured_at = %v, orphans known = %v", u.MeasuredAt, u.OrphansKnown)
	}
	if want := (AreaUsage{Bytes: 8, Frames: 2, ThumbBytes: 2}); u.Public != want {
		t.Errorf("public area = %+v, want %+v", u.Public, want)
	}
	want5 := AccountUsage{AccountID: 5, AreaUsage: AreaUsage{Bytes: 26, Frames: 4, ThumbBytes: 7}, Cameras: []CameraUsage{
		{CameraID: 7, AreaUsage: AreaUsage{Bytes: 25, Frames: 3, ThumbBytes: 7}, OldestDay: "2026-09-24", NewestDay: "2026-09-26"},
		{CameraID: 8, AreaUsage: AreaUsage{Bytes: 1, Frames: 1}, OldestDay: "2026-01-01", NewestDay: "2026-01-01"},
	}}
	if got := u.Accounts[5]; !reflect.DeepEqual(got, want5) {
		t.Errorf("account 5 = %+v\nwant %+v", got, want5)
	}
	if _, ok := u.Accounts[6]; ok {
		t.Errorf("account 6 has no directory and should not be listed")
	}
	if got := u.Accounts[9]; got.Bytes != 6 || got.Frames != 2 || len(got.Cameras) != 2 {
		t.Errorf("account 9's directory = %+v", got)
	}
	wantOrphans := []Orphan{
		{Path: "accounts/5/8", AccountID: 5, CameraID: 8, Reason: OrphanCameraGone, AreaUsage: AreaUsage{Bytes: 1, Frames: 1}},
		{Path: "accounts/9", AccountID: 9, Reason: OrphanAccountGone, AreaUsage: AreaUsage{Bytes: 6, Frames: 2}},
	}
	if !reflect.DeepEqual(u.Orphans, wantOrphans) {
		t.Errorf("orphans = %+v\nwant %+v", u.Orphans, wantOrphans)
	}
	if got := tree(t, dir); !reflect.DeepEqual(got, before) {
		t.Errorf("measuring changed the tree")
	}

	// Without the accounts the sizes are the same and no orphan is claimed.
	blind := (&Store{Dir: dir}).Measure(now, nil)
	if blind.OrphansKnown || len(blind.Orphans) != 0 || !reflect.DeepEqual(blind.Accounts, u.Accounts) || blind.Public != u.Public {
		t.Errorf("measurement without the accounts = %+v", blind)
	}
	// An archive with nothing in it.
	if empty := (&Store{Dir: t.TempDir()}).Measure(now, usageKnown); len(empty.Accounts) != 0 || empty.Public != (AreaUsage{}) || len(empty.Orphans) != 0 {
		t.Errorf("empty archive = %+v", empty)
	}
}

func TestUsageTrackerMirror(t *testing.T) {
	ctx := context.Background()
	var nilTracker *UsageTracker
	if _, ok := nilTracker.Get(); ok {
		t.Error("a nil tracker has a measurement")
	}
	tr := NewUsageTracker()
	if _, ok := tr.Get(); ok {
		t.Error("a new tracker has a measurement")
	}
	m := &fakeMirror{}
	if err := tr.Save(ctx, m); err != nil || len(m.vals) != 0 {
		t.Errorf("saving nothing wrote %v, %v", m.vals, err)
	}
	if ok, err := tr.Load(ctx, m); ok || err != nil {
		t.Errorf("loading a missing key = %v, %v", ok, err)
	}

	u := (&Store{Dir: seedUsage(t)}).Measure(time.Date(2026, 9, 27, 8, 0, 0, 0, time.UTC), usageKnown)
	tr.Set(u)
	if err := tr.Save(ctx, m); err != nil || m.vals[UsageMirrorKey] == "" || m.ttl != UsageMirrorTTL {
		t.Fatalf("save: %v, ttl %v", err, m.ttl)
	}

	// A restart: a new tracker finds the measurement.
	restarted := NewUsageTracker()
	if ok, err := restarted.Load(ctx, m); !ok || err != nil {
		t.Fatalf("load = %v, %v", ok, err)
	}
	got, ok := restarted.Get()
	if !ok || !reflect.DeepEqual(got, u) {
		t.Errorf("loaded measurement differs:\n got %+v\nwant %+v", got, u)
	}
	// A measurement already held that is newer is not replaced by the mirror.
	newer := u
	newer.MeasuredAt = u.MeasuredAt.Add(time.Hour)
	restarted.Set(newer)
	if ok, _ := restarted.Load(ctx, m); ok {
		t.Error("an older mirror replaced a newer measurement")
	}
	// A mirror that cannot be read or parsed loads nothing.
	if ok, err := NewUsageTracker().Load(ctx, &fakeMirror{vals: map[string]string{UsageMirrorKey: "{not json"}}); ok || err == nil {
		t.Errorf("bad mirror = %v, %v", ok, err)
	}
	if ok, err := NewUsageTracker().Load(ctx, &fakeMirror{err: errors.New("redis is down")}); ok || err == nil {
		t.Errorf("unreadable mirror = %v, %v", ok, err)
	}
}

func TestNextUsageRun(t *testing.T) {
	at := func(s string) time.Time {
		tm, err := time.ParseInLocation("2006-01-02 15:04", s, Location)
		if err != nil {
			t.Fatal(err)
		}
		return tm
	}
	for now, want := range map[string]string{
		"2026-09-26 02:59": "2026-09-26 03:00",
		"2026-09-26 03:00": "2026-09-27 03:00", // strictly after
		"2026-09-26 15:00": "2026-09-27 03:00",
		"2026-12-31 23:59": "2027-01-01 03:00",
		"2026-03-07 12:00": "2026-03-08 03:00", // the night the clocks go forward: 03:00 still exists
	} {
		if got := NextUsageRun(at(now)); !got.Equal(at(want)) {
			t.Errorf("NextUsageRun(%s) = %s, want %s", now, got.In(Location).Format("2006-01-02 15:04"), want)
		}
	}
}

// MeasureOnce hands the measurement to the tracker and the mirror; a failed
// read of the accounts still measures, without the orphan list.
func TestMeasureOnce(t *testing.T) {
	dir := seedUsage(t)
	fail := false
	m := &fakeMirror{}
	j := &Job{Store: &Store{Dir: dir}, UsageMirror: m, Policies: func(context.Context) (Policies, error) {
		if fail {
			return Policies{}, errors.New("database is down")
		}
		return *usageKnown, nil
	}}
	now := time.Date(2026, 9, 27, 8, 0, 0, 0, time.UTC)
	u := j.MeasureOnce(context.Background(), now)
	got, ok := j.Usage.Get()
	if !ok || !reflect.DeepEqual(got, u) || len(u.Orphans) != 2 || u.Accounts[5].Frames != 4 {
		t.Errorf("tracker = %+v (%v)", got, ok)
	}
	if m.vals[UsageMirrorKey] == "" {
		t.Error("the measurement was not mirrored")
	}

	fail = true
	u = j.MeasureOnce(context.Background(), now.Add(time.Hour))
	if u.OrphansKnown || len(u.Orphans) != 0 || u.Accounts[5].Frames != 4 || u.Public.Frames != 2 {
		t.Errorf("measurement with the accounts unreadable = %+v", u)
	}

	// With no Policies func at all (no accounts): still measured.
	plain := &Job{Store: &Store{Dir: dir}}
	if u := plain.MeasureOnce(context.Background(), now); u.Public.Frames != 2 || u.OrphansKnown {
		t.Errorf("job without policies = %+v", u)
	}
}

// The first measurement comes UsageDelay after the job starts, on a
// goroutine of its own: capture and retention do not wait for it.
func TestUsageLoopMeasuresAfterTheDelay(t *testing.T) {
	dir := seedUsage(t)
	usage := NewUsageTracker()
	j := &Job{
		Store:       &Store{Dir: dir},
		ListSources: func(context.Context) ([]Source, error) { return nil, nil },
		Capture:     func(context.Context, Source) ([]byte, error) { return nil, ErrSkip },
		Usage:       usage,
		UsageDelay:  20 * time.Millisecond,
	}
	if _, ok := usage.Get(); ok {
		t.Fatal("measured before the job started")
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { j.Run(ctx); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if u, ok := usage.Get(); ok {
			if u.Public.Frames != 2 || u.Accounts[5].Frames != 4 {
				t.Errorf("measurement = %+v", u)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no measurement after the delay")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done
}
