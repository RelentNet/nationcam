package billing

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
)

// Tests for the findings of the DAN-627 review. The rule they hold: photos
// are never deleted under a shorter rule than the customer was promised, and
// `ended` is reached only after a full 90-day hold that ran with the account
// out of service.

func noticeCount(st *memStore, kind string) int {
	n := 0
	for _, k := range kinds(st) {
		if k == KindNotice+kind {
			n++
		}
	}
	return n
}

// Finding 1. Frozen on day 0 (hold to day 90), held active by staff until day
// 120. The days held do not count: at day 120 the hold starts over, the
// account is told 14 days before the new end, and it is ended on day 210 and
// not a pass earlier.
func TestJobOverrideExpiringRestartsTheHold(t *testing.T) {
	j, st, _, c := newJob(invoice(1, plans.StatusFrozen, func(a *memAccount) {
		a.FrozenAt, a.HoldEndsAt = ts(t0), ts(t0.Add(90*day))
		a.ServiceOverride, a.ServiceOverrideUntil, a.ServiceOverrideNote = text(plans.OverrideActive), ts(t0.Add(120*day)), "paying by cheque"
	}))
	ctx := context.Background()
	a := st.accounts[1]
	at := func(d time.Duration) Result { c.t = t0.Add(d); return j.RunOnce(ctx) }

	// While held, past the original hold date: nothing moves, nothing is said.
	for _, d := range []time.Duration{76 * day, 90 * day, 100 * day, 120*day - time.Second} {
		if res := at(d); res != (Result{}) || st.status(1) != plans.StatusFrozen {
			t.Fatalf("day %v, held active: %+v, %s", d/day, res, st.status(1))
		}
	}
	// The override runs out: the job ends it and restarts the hold. Not ended.
	res := at(120 * day)
	if res.OverridesEnded != 1 || res.ToEnded != 0 || st.status(1) != plans.StatusFrozen {
		t.Fatalf("the pass after the override ran out: %+v, %s", res, st.status(1))
	}
	if !a.HoldEndsAt.Time.Equal(t0.Add(210*day)) || a.ServiceOverride.Valid || a.ServiceOverrideUntil.Valid || a.ServiceOverrideNote != "" {
		t.Fatalf("hold ends %v (want day 210), override %+v until %+v", a.HoldEndsAt.Time, a.ServiceOverride, a.ServiceOverrideUntil)
	}
	if got := kinds(st); fmt.Sprint(got) != "[override.ended]" || st.events[0].Provider != ProviderJob || string(st.events[0].Detail) == "{}" {
		t.Fatalf("ledger = %v %s", got, st.events[0].Detail)
	}
	if noticeCount(st, NoticeHoldEnding) != 0 {
		t.Fatal("told the hold is ending 90 days ahead of it")
	}
	// A second pass in the same hour does nothing more.
	if res := at(120*day + time.Minute); res != (Result{}) {
		t.Fatalf("second pass: %+v", res)
	}
	// The notice goes out 14 days before the new date, once.
	if at(196*day - time.Second); noticeCount(st, NoticeHoldEnding) != 0 {
		t.Fatal("notice a second early")
	}
	at(196 * day)
	at(200 * day)
	if noticeCount(st, NoticeHoldEnding) != 1 {
		t.Fatalf("hold_ending notices = %d, want 1; ledger %v", noticeCount(st, NoticeHoldEnding), kinds(st))
	}
	if res := at(210*day - time.Second); res.ToEnded != 0 || st.status(1) != plans.StatusFrozen {
		t.Fatalf("a second before the restarted hold ends: %+v", res)
	}
	if res := at(210 * day); res.ToEnded != 1 || st.status(1) != plans.StatusEnded {
		t.Fatalf("day 210: %+v, %s", res, st.status(1))
	}
}

// The same for the grace of a past-due account, and an account that is held
// with no clock running (active) just loses the override.
func TestJobOverrideExpiringRestartsTheGrace(t *testing.T) {
	j, st, _, c := newJob(
		invoice(1, plans.StatusPastDue, func(a *memAccount) {
			a.GraceEndsAt = ts(t0.Add(14 * day))
			a.ServiceOverride, a.ServiceOverrideUntil = text(plans.OverrideActive), ts(t0.Add(30*day))
		}),
		invoice(2, plans.StatusActive, func(a *memAccount) {
			a.ServiceOverride, a.ServiceOverrideUntil = text(plans.OverrideActive), ts(t0.Add(30*day))
		}),
	)
	ctx := context.Background()
	c.t = t0.Add(29 * day)
	if res := j.RunOnce(ctx); res != (Result{}) {
		t.Fatalf("held: %+v", res)
	}
	c.t = t0.Add(30 * day)
	res := j.RunOnce(ctx)
	a := st.accounts[1]
	if res.OverridesEnded != 2 || res.ToFrozen != 0 || a.BillingStatus != plans.StatusPastDue || !a.GraceEndsAt.Time.Equal(t0.Add(44*day)) {
		t.Fatalf("override ran out: %+v, %s, grace %v (want day 44)", res, a.BillingStatus, a.GraceEndsAt.Time)
	}
	if b := st.accounts[2]; b.ServiceOverride.Valid || b.GraceEndsAt.Valid || b.HoldEndsAt.Valid || b.BillingStatus != plans.StatusActive {
		t.Errorf("active account after its override ran out: %+v", b.GetAccountBillingRow)
	}
	// In service for the whole restarted grace, by the one function.
	if svc := ColumnsOf(a.GetAccountBillingRow).Resolve(t0.Add(44*day - time.Second)); !svc.PrivateOn {
		t.Error("frozen inside the restarted grace")
	}
	c.t = t0.Add(41 * day)
	if j.RunOnce(ctx); noticeCount(st, NoticeGraceEnding) != 1 {
		t.Errorf("grace_ending notices = %d", noticeCount(st, NoticeGraceEnding))
	}
	c.t = t0.Add(44 * day)
	if res := j.RunOnce(ctx); res.ToFrozen != 1 || !a.HoldEndsAt.Time.Equal(t0.Add(134*day)) {
		t.Fatalf("day 44: %+v, hold %v", res, a.HoldEndsAt.Time)
	}
}

// Held and released over and over: every release starts the hold again in
// full, and the account is never ended while that keeps happening.
func TestJobOverrideSetRepeatedly(t *testing.T) {
	j, st, _, c := newJob(invoice(1, plans.StatusFrozen, func(a *memAccount) { a.FrozenAt, a.HoldEndsAt = ts(t0), ts(t0.Add(90*day)) }))
	a, ctx := st.accounts[1], context.Background()
	now := t0
	for round := 0; round < 6; round++ {
		// Staff hold it active for 40 days, starting 60 days into the hold.
		now = now.Add(60 * day)
		st.mu.Lock()
		a.ServiceOverride, a.ServiceOverrideUntil = text(plans.OverrideActive), ts(now.Add(40*day))
		st.mu.Unlock()
		for d := time.Duration(0); d <= 40*day; d += 10 * day {
			c.t = now.Add(d)
			if res := j.RunOnce(ctx); res.ToEnded != 0 || st.status(1) != plans.StatusFrozen {
				t.Fatalf("round %d, day %v of the override: %+v, %s", round, d/day, res, st.status(1))
			}
		}
		now = now.Add(40 * day)
		if !a.HoldEndsAt.Time.Equal(now.Add(90*day)) || a.ServiceOverride.Valid {
			t.Fatalf("round %d: hold ends %v, want %v", round, a.HoldEndsAt.Time, now.Add(90*day))
		}
	}
	// Left alone at last, it runs the whole 90 days and is ended.
	c.t = now.Add(90*day - time.Second)
	if res := j.RunOnce(ctx); res.ToEnded != 0 {
		t.Fatalf("early: %+v", res)
	}
	c.t = now.Add(90 * day)
	if res := j.RunOnce(ctx); res.ToEnded != 1 {
		t.Fatalf("at the end: %+v", res)
	}
}

// What must not restart anything: a "frozen" override (it held nothing
// active), an "active" one that has not run out, and one with no end date.
// And a restart never moves a date earlier.
func TestJobOverrideThatRestartsNothing(t *testing.T) {
	hold := ts(t0.Add(10 * day))
	j, st, _, c := newJob(
		invoice(1, plans.StatusFrozen, func(a *memAccount) {
			a.HoldEndsAt, a.ServiceOverride, a.ServiceOverrideUntil = hold, text(plans.OverrideFrozen), ts(t0.Add(5*day))
		}),
		invoice(2, plans.StatusFrozen, func(a *memAccount) {
			a.HoldEndsAt, a.ServiceOverride, a.ServiceOverrideUntil = hold, text(plans.OverrideActive), ts(t0.Add(50*day))
		}),
		invoice(3, plans.StatusFrozen, func(a *memAccount) { a.HoldEndsAt, a.ServiceOverride = hold, text(plans.OverrideActive) }),
		// Staff gave this one a year; a week held active must not cut it to 90 days.
		invoice(4, plans.StatusFrozen, func(a *memAccount) {
			a.HoldEndsAt, a.ServiceOverride, a.ServiceOverrideUntil = ts(t0.Add(365*day)), text(plans.OverrideActive), ts(t0.Add(7*day))
		}),
	)
	c.t = t0.Add(9 * day)
	if res := j.RunOnce(context.Background()); res.OverridesEnded != 1 || res.ToEnded != 0 {
		t.Fatalf("day 9: %+v", res)
	}
	for id, want := range map[int32]time.Time{1: hold.Time, 2: hold.Time, 3: hold.Time, 4: t0.Add(365 * day)} {
		if got := st.accounts[id].HoldEndsAt.Time; !got.Equal(want) {
			t.Errorf("account %d: hold ends %v, want %v", id, got, want)
		}
	}
	// The frozen override held nothing off: that account's hold ends on its day.
	c.t = t0.Add(10 * day)
	if res := j.RunOnce(context.Background()); res.ToEnded != 1 || st.status(1) != plans.StatusEnded {
		t.Fatalf("day 10: %+v", res)
	}
	for _, id := range []int32{2, 3, 4} {
		if st.status(id) != plans.StatusFrozen {
			t.Errorf("account %d was moved to %s", id, st.status(id))
		}
	}
}

// Ending an override and its ledger row are one transaction, and while the
// override cannot be ended the account is not moved either.
func TestJobOverrideEndIsOneTransaction(t *testing.T) {
	j, st, _, c := newJob(invoice(1, plans.StatusFrozen, func(a *memAccount) {
		a.HoldEndsAt, a.ServiceOverride, a.ServiceOverrideUntil = ts(t0), text(plans.OverrideActive), ts(t0.Add(day))
	}))
	j.Tx = func(ctx context.Context, fn func(q Store) error) error {
		snapshot := *st.accounts[1]
		if err := fn(failingEvents{st}); err != nil {
			*st.accounts[1] = snapshot
			return err
		}
		return nil
	}
	c.t = t0.Add(2 * day)
	res := j.RunOnce(context.Background())
	if res.Failed != 1 || res.OverridesEnded != 0 || res.ToEnded != 0 || st.status(1) != plans.StatusFrozen || !st.accounts[1].ServiceOverride.Valid {
		t.Fatalf("pass = %+v, %s", res, st.status(1))
	}
}

func TestOverrideEnded(t *testing.T) {
	end := t0.Add(5 * day)
	none := pgtype.Timestamptz{}
	for _, tc := range []struct {
		status      string
		grace, hold pgtype.Timestamptz
		field       string
		date        time.Time
		ok          bool
	}{
		{plans.StatusFrozen, none, ts(t0), "hold_ends_at", end.Add(90 * day), true},
		{plans.StatusFrozen, none, ts(end.Add(200 * day)), "hold_ends_at", end.Add(200 * day), true},
		{plans.StatusPastDue, ts(t0), none, "grace_ends_at", end.Add(14 * day), true},
		{plans.StatusPastDue, ts(end.Add(20 * day)), none, "grace_ends_at", end.Add(20 * day), true},
		{plans.StatusActive, none, none, "", time.Time{}, false},
		{plans.StatusEnded, none, ts(t0), "", time.Time{}, false},
		{plans.StatusExempt, none, none, "", time.Time{}, false},
	} {
		field, date, ok := OverrideEnded(tc.status, end, tc.grace, tc.hold)
		if field != tc.field || !date.Equal(tc.date) || ok != tc.ok {
			t.Errorf("%s: %q %v %v", tc.status, field, date, ok)
		}
	}
}

// ── Finding 3: streams ───────────────────────────────────────────────

func frozenWith(id int32, cams ...db.ListAccountStreamsRow) *memAccount {
	return invoice(id, plans.StatusFrozen, func(a *memAccount) { a.FrozenAt, a.HoldEndsAt = ts(t0), ts(t0.Add(90*day)) }, streams(cams...))
}

func reactivate(st *memStore, id int32) {
	a := st.accounts[id]
	a.BillingStatus, a.GraceEndsAt, a.FrozenAt, a.HoldEndsAt = plans.StatusActive, pgtype.Timestamptz{}, pgtype.Timestamptz{}, pgtype.Timestamptz{}
}

// 3a. The job lists an account as frozen; before it reaches the camera, staff
// reactivate the account and its streams are started. The job must act on the
// account as it is under the lock, not on the row it listed: it stops nothing.
func TestSyncerActsOnTheAccountUnderTheLock(t *testing.T) {
	j, st, fs, _ := newJob(frozenWith(1, db.ListAccountStreamsRow{VideoID: 1, StreamID: "priv", Private: true}))
	ctx := context.Background()
	j.RunOnce(ctx)
	if fmt.Sprint(fs.take()) != "[stop priv]" || !st.cams[1].stopped.Valid {
		t.Fatal("the freeze did not stop the stream")
	}
	// The staff edit commits just as the job asks for the lock.
	locks := 0
	st.onLock = func(id int32) {
		locks++
		st.mu.Lock()
		defer st.mu.Unlock()
		reactivate(st, id)
	}
	res := j.RunOnce(ctx)
	if calls := fs.take(); fmt.Sprint(calls) != "[start priv]" || res.Streams.Stopped != 0 {
		t.Fatalf("the job acted on its stale row: %v, %+v", calls, res)
	}
	if locks == 0 {
		t.Fatal("the job did not take the account's lock before acting")
	}
	if st.cams[1].stopped.Valid {
		t.Error("an in-service account's camera is still marked stopped")
	}
	st.onLock = nil
	if j.RunOnce(ctx); len(fs.take()) != 0 {
		t.Error("the next pass touched a stream of an account in service")
	}

	// The other way round: listed in service, frozen by the time of the lock.
	// Nothing is started for an account that is off.
	j, st, fs, _ = newJob(frozenWith(2, db.ListAccountStreamsRow{VideoID: 5, StreamID: "p", Private: true}))
	j.RunOnce(ctx)
	fs.take()
	st.accounts[2].ServiceOverride = text(plans.OverrideActive) // listed as held active
	st.onLock = func(id int32) {
		st.mu.Lock()
		defer st.mu.Unlock()
		st.accounts[id].ServiceOverride = pgtype.Text{}
	}
	j.RunOnce(ctx)
	for _, call := range fs.take() {
		if call == "start p" {
			t.Error("started a stream of an account that was frozen again by the time of the lock")
		}
	}
}

// 3b. A camera stopped by a freeze and then moved to an account that is in
// service (or to no account) is started; the account it left is not asked.
func TestSyncerStartsACameraMovedOutOfAFrozenAccount(t *testing.T) {
	j, st, fs, _ := newJob(
		frozenWith(1,
			db.ListAccountStreamsRow{VideoID: 1, StreamID: "moved", Private: true},
			db.ListAccountStreamsRow{VideoID: 2, StreamID: "stays", Private: true},
			db.ListAccountStreamsRow{VideoID: 3, StreamID: "unowned", Private: true}),
		invoice(2, plans.StatusActive),
	)
	ctx := context.Background()
	j.RunOnce(ctx)
	if fmt.Sprint(fs.take()) != "[stop moved stop stays stop unowned]" {
		t.Fatal("freeze")
	}
	two := int32(2)
	st.cams[1].account, st.cams[3].account = &two, nil
	res := j.RunOnce(ctx)
	if calls := fs.take(); fmt.Sprint(calls) != "[stop stays start moved start unowned]" || res.Streams.Started != 2 {
		t.Fatalf("after the move: %v", calls)
	}
	if st.cams[1].stopped.Valid || st.cams[3].stopped.Valid || !st.cams[2].stopped.Valid {
		t.Errorf("marks: moved %v, unowned %v, stays %v", st.cams[1].stopped.Valid, st.cams[3].stopped.Valid, st.cams[2].stopped.Valid)
	}
	// Syncer.Stopped is what the move handlers call: the same, at once.
	st.cams[1].stopped, st.cams[1].account = ts(t0), &two
	if got := j.syncer().Stopped(ctx); got.Started != 1 || fmt.Sprint(fs.take()) != "[start moved stop stays]" {
		t.Errorf("Stopped() after a move: %+v", got)
	}
	// Moved into another frozen account: it stays stopped and marked.
	j, st, fs, _ = newJob(frozenWith(1, db.ListAccountStreamsRow{VideoID: 1, StreamID: "s", Private: true}), frozenWith(2))
	j.RunOnce(ctx)
	fs.take()
	st.cams[1].account = &two
	if j.RunOnce(ctx); fmt.Sprint(fs.take()) != "[stop s]" || !st.cams[1].stopped.Valid {
		t.Error("a camera moved between two frozen accounts was started")
	}
}

// 3c. A camera made public during a freeze is started: a public camera is
// never held stopped by billing. One paused by its owner meanwhile is not
// started, only unmarked.
func TestSyncerStartsACameraMadePublic(t *testing.T) {
	j, st, fs, _ := newJob(frozenWith(1,
		db.ListAccountStreamsRow{VideoID: 1, StreamID: "now-public", Private: true},
		db.ListAccountStreamsRow{VideoID: 2, StreamID: "private", Private: true}))
	ctx := context.Background()
	j.RunOnce(ctx)
	fs.take()
	st.cams[1].private = false
	if got := j.syncer().Stopped(ctx); got.Started != 1 || got.Stopped != 1 {
		t.Fatalf("Stopped() after the switch: %+v", got)
	}
	if fmt.Sprint(fs.take()) != "[start now-public stop private]" || st.cams[1].stopped.Valid {
		t.Fatal("the public camera was not started and unmarked")
	}
	if j.RunOnce(ctx); fmt.Sprint(fs.take()) != "[stop private]" {
		t.Error("a later pass touched the public camera")
	}

	// Paused by its owner during the freeze, then the account pays.
	st.cams[2].status = "paused"
	reactivate(st, 1)
	res := j.RunOnce(ctx)
	if calls := fs.take(); len(calls) != 0 || st.cams[2].stopped.Valid || res.Streams.Started != 0 {
		t.Errorf("a paused camera: %v, marked %v", calls, st.cams[2].stopped.Valid)
	}
}

// Finding 4. A camera whose process is gone from the streaming server is
// asked to start once: its mark is cleared and it is never asked again. A
// camera that fails for another reason is retried, alone.
func TestSyncerGivesUpOnAStreamThatIsGone(t *testing.T) {
	j, st, fs, _ := newJob(frozenWith(1,
		db.ListAccountStreamsRow{VideoID: 1, StreamID: "gone", Private: true},
		db.ListAccountStreamsRow{VideoID: 2, StreamID: "ok", Private: true},
		db.ListAccountStreamsRow{VideoID: 3, StreamID: "flaky", Private: true}))
	ctx := context.Background()
	j.RunOnce(ctx)
	fs.take()
	reactivate(st, 1)
	fs.gone, fs.failFor = map[string]bool{"gone": true}, map[string]bool{"flaky": true}
	res := j.RunOnce(ctx)
	if res.Streams.Started != 1 || res.Streams.Gone != 1 || res.Streams.Failed != 1 || fmt.Sprint(fs.take()) != "[start ok]" {
		t.Fatalf("first pass after reactivation: %+v", res.Streams)
	}
	if st.cams[1].stopped.Valid || st.cams[2].stopped.Valid || !st.cams[3].stopped.Valid {
		t.Fatalf("marks: gone %v ok %v flaky %v", st.cams[1].stopped.Valid, st.cams[2].stopped.Valid, st.cams[3].stopped.Valid)
	}
	for i := 0; i < 5; i++ {
		j.RunOnce(ctx)
	}
	if fs.asked["start gone"] != 1 || fs.asked["start ok"] != 1 || fs.asked["start flaky"] != 6 {
		t.Errorf("start was sent: gone %d (want 1), ok %d (want 1), flaky %d (want 6)", fs.asked["start gone"], fs.asked["start ok"], fs.asked["start flaky"])
	}
	fs.failFor = nil
	if res := j.RunOnce(ctx); res.Streams.Started != 1 || st.cams[3].stopped.Valid {
		t.Errorf("the flaky stream was not started when it could be: %+v", res.Streams)
	}
	if j.RunOnce(ctx); fs.asked["start flaky"] != 7 {
		t.Error("a started stream was started again")
	}
	if !streamGone(fmt.Errorf("x: %w", ErrStreamGone)) || streamGone(context.DeadlineExceeded) {
		t.Error("streamGone")
	}
}
