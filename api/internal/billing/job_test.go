package billing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
	"github.com/brandon-relentnet/nationcam/api/internal/restreamer"
)

// memAccount is one row of accounts, as far as billing reads it.
type memAccount struct {
	db.GetAccountBillingRow
	streams []db.ListAccountStreamsRow // its cameras at the start; see newJob
}

// memCam is one row of videos, as far as billing reads it.
type memCam struct {
	id       int32
	account  *int32
	status   string
	streamID string
	private  bool
	stopped  pgtype.Timestamptz // videos.billing_stopped_at
}

// memStore applies the same conditions as the SQL in sql/queries/billing.sql
// (sql/billing_test.go holds the real queries to the same cases).
type memStore struct {
	mu       sync.Mutex
	accounts map[int32]*memAccount
	cams     map[int32]*memCam
	// onLock runs when LockAccount is called, before the lock is "taken": to
	// play a staff edit that commits between the job's list and its lock.
	onLock func(id int32)
	events []db.InsertBillingEventParams
	hooks  []db.EnqueueWebhookEventParams
	// beforeMove runs between the job's list and its update, to play staff
	// (or another instance) getting there first.
	beforeMove func(id int32)
	failTx     error
}

func ts(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }
func text(s string) pgtype.Text         { return pgtype.Text{String: s, Valid: s != ""} }

// An account with an "active" override on its row is never due a move,
// expired or not: an expired one is ended first (BillingEndOverride).
func due(a *memAccount, now time.Time) bool {
	if a.ServiceOverride.String == plans.OverrideActive {
		return false
	}
	switch a.BillingStatus {
	case plans.StatusActive:
		return a.BillingSource.String == "invoice" && a.PaidThrough.Valid && !a.PaidThrough.Time.After(now)
	case plans.StatusPastDue:
		return !a.GraceEndsAt.Time.After(now)
	case plans.StatusFrozen:
		return !a.HoldEndsAt.Time.After(now)
	}
	return false
}

func (m *memStore) ids() []int32 {
	ids := make([]int32, 0, len(m.accounts))
	for id := range m.accounts {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func (m *memStore) ListBillingOverridesEnded(_ context.Context, now time.Time) ([]db.ListBillingOverridesEndedRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var rows []db.ListBillingOverridesEndedRow
	for _, id := range m.ids() {
		a := m.accounts[id]
		if a.ServiceOverride.String == plans.OverrideActive && a.ServiceOverrideUntil.Valid && !a.ServiceOverrideUntil.Time.After(now) {
			rows = append(rows, db.ListBillingOverridesEndedRow{AccountID: id, BillingStatus: a.BillingStatus,
				ServiceOverrideUntil: a.ServiceOverrideUntil, GraceEndsAt: a.GraceEndsAt, HoldEndsAt: a.HoldEndsAt})
		}
	}
	return rows, nil
}

func (m *memStore) BillingEndOverride(_ context.Context, arg db.BillingEndOverrideParams) (int64, error) {
	if m.beforeMove != nil {
		m.beforeMove(arg.AccountID)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failTx != nil {
		return 0, m.failTx
	}
	a := m.accounts[arg.AccountID]
	if a == nil || a.BillingStatus != arg.BillingStatus || a.ServiceOverride.String != plans.OverrideActive ||
		!a.ServiceOverrideUntil.Valid || !a.ServiceOverrideUntil.Time.Equal(arg.OverrideUntil) || a.ServiceOverrideUntil.Time.After(arg.Now) {
		return 0, nil
	}
	greatest := func(cur pgtype.Timestamptz, t time.Time) pgtype.Timestamptz {
		if cur.Valid && cur.Time.After(t) {
			return cur
		}
		return ts(t)
	}
	switch a.BillingStatus {
	case plans.StatusPastDue:
		a.GraceEndsAt = greatest(a.GraceEndsAt, arg.GraceEndsAt)
	case plans.StatusFrozen:
		a.HoldEndsAt = greatest(a.HoldEndsAt, arg.HoldEndsAt)
	}
	a.ServiceOverride, a.ServiceOverrideUntil, a.ServiceOverrideNote = pgtype.Text{}, pgtype.Timestamptz{}, ""
	return 1, nil
}

func (m *memStore) ListBillingDue(_ context.Context, now time.Time) ([]db.ListBillingDueRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var rows []db.ListBillingDueRow
	for _, id := range m.ids() {
		if a := m.accounts[id]; due(a, now) {
			rows = append(rows, db.ListBillingDueRow{AccountID: id, BillingStatus: a.BillingStatus})
		}
	}
	return rows, nil
}

func (m *memStore) step(id int32, from string, now time.Time, apply func(a *memAccount)) (int64, error) {
	if m.beforeMove != nil {
		m.beforeMove(id)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failTx != nil {
		return 0, m.failTx
	}
	a := m.accounts[id]
	if a == nil || a.BillingStatus != from || !due(a, now) {
		return 0, nil
	}
	apply(a)
	return 1, nil
}

func (m *memStore) BillingToPastDue(_ context.Context, arg db.BillingToPastDueParams) (int64, error) {
	return m.step(arg.AccountID, plans.StatusActive, arg.Now, func(a *memAccount) {
		a.BillingStatus, a.GraceEndsAt = plans.StatusPastDue, ts(arg.GraceEndsAt)
	})
}

func (m *memStore) BillingToFrozen(_ context.Context, arg db.BillingToFrozenParams) (int64, error) {
	return m.step(arg.AccountID, plans.StatusPastDue, arg.Now, func(a *memAccount) {
		a.BillingStatus, a.FrozenAt, a.HoldEndsAt = plans.StatusFrozen, ts(arg.Now), ts(arg.HoldEndsAt)
	})
}

func (m *memStore) BillingToEnded(_ context.Context, arg db.BillingToEndedParams) (int64, error) {
	return m.step(arg.AccountID, plans.StatusFrozen, arg.Now, func(a *memAccount) { a.BillingStatus = plans.StatusEnded })
}

func (m *memStore) InsertBillingEvent(_ context.Context, arg db.InsertBillingEventParams) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if arg.ProviderEventID.Valid {
		for _, e := range m.events {
			if e.Provider == arg.Provider && e.ProviderEventID == arg.ProviderEventID {
				return 0, pgx.ErrNoRows
			}
		}
	}
	m.events = append(m.events, arg)
	return int64(len(m.events)), nil
}

func (m *memStore) GetAccountBilling(_ context.Context, id int32) (db.GetAccountBillingRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a := m.accounts[id]
	if a == nil {
		return db.GetAccountBillingRow{}, pgx.ErrNoRows
	}
	row := a.GetAccountBillingRow
	row.StreamsStoppedAt = m.stoppedLocked(id)
	return row, nil
}

// stoppedLocked is since when a freeze has held any of the account's streams.
func (m *memStore) stoppedLocked(account int32) pgtype.Timestamptz {
	var out pgtype.Timestamptz
	for _, c := range m.cams {
		if c.account != nil && *c.account == account && c.stopped.Valid && (!out.Valid || c.stopped.Time.Before(out.Time)) {
			out = c.stopped
		}
	}
	return out
}

func (m *memStore) stoppedAt(account int32) pgtype.Timestamptz {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stoppedLocked(account)
}

func (m *memStore) LockAccount(_ context.Context, id int32) (int32, error) {
	if m.onLock != nil {
		m.onLock(id)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.accounts[id] == nil {
		return 0, pgx.ErrNoRows
	}
	return id, nil
}

func (m *memStore) camIDs() []int32 {
	ids := make([]int32, 0, len(m.cams))
	for id := range m.cams {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func (m *memStore) GetCameraStream(_ context.Context, id int32) (db.GetCameraStreamRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.cams[id]
	if c == nil {
		return db.GetCameraStreamRow{}, pgx.ErrNoRows
	}
	row := db.GetCameraStreamRow{VideoID: id, AccountID: c.account, Status: c.status, StreamID: text(c.streamID),
		BillingStoppedAt: c.stopped, Private: c.private, BillingStatus: plans.StatusExempt}
	if c.account != nil {
		if a := m.accounts[*c.account]; a != nil {
			row.Plan, row.BillingStatus, row.GraceEndsAt = a.Plan, a.BillingStatus, a.GraceEndsAt
			row.ServiceOverride, row.ServiceOverrideUntil = a.ServiceOverride, a.ServiceOverrideUntil
		}
	}
	return row, nil
}

func (m *memStore) ListStoppedStreams(context.Context) ([]int32, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var ids []int32
	for _, id := range m.camIDs() {
		if m.cams[id].stopped.Valid {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func (m *memStore) SetCameraStreamStopped(_ context.Context, arg db.SetCameraStreamStoppedParams) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cams[arg.VideoID].stopped = arg.StoppedAt
	return nil
}

func (m *memStore) ListBillingWatched(context.Context) ([]db.ListBillingWatchedRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var rows []db.ListBillingWatchedRow
	for _, id := range m.ids() {
		a := m.accounts[id]
		if (a.BillingStatus == plans.StatusExempt || a.BillingStatus == plans.StatusActive) && !a.ServiceOverride.Valid {
			continue
		}
		rows = append(rows, db.ListBillingWatchedRow{AccountID: id, Plan: a.Plan, PhotoRetention: a.PhotoRetention,
			BillingStatus: a.BillingStatus, GraceEndsAt: a.GraceEndsAt, HoldEndsAt: a.HoldEndsAt,
			ServiceOverride: a.ServiceOverride, ServiceOverrideUntil: a.ServiceOverrideUntil})
	}
	return rows, nil
}

func (m *memStore) EnqueueWebhookEvent(_ context.Context, arg db.EnqueueWebhookEventParams) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.hooks = append(m.hooks, arg)
	return 1, nil
}

func (m *memStore) ListAccountStreams(_ context.Context, id int32) ([]db.ListAccountStreamsRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var rows []db.ListAccountStreamsRow
	for _, cid := range m.camIDs() {
		c := m.cams[cid]
		if c.account == nil || *c.account != id || c.streamID == "" || (c.status != "active" && !c.stopped.Valid) {
			continue
		}
		rows = append(rows, db.ListAccountStreamsRow{VideoID: cid, StreamID: c.streamID, Private: c.private, Stopped: c.stopped.Valid})
	}
	return rows, nil
}

func (m *memStore) status(id int32) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.accounts[id].BillingStatus
}

// fakeStreams is the streaming server: it records commands and can be down.
type fakeStreams struct {
	mu      sync.Mutex
	calls   []string
	down    bool
	failFor map[string]bool
	// gone: streams the server no longer has (404), and how often each was asked for.
	gone  map[string]bool
	asked map[string]int
	// before runs before each command, to play something happening meanwhile.
	before func(command, id string)
}

func (f *fakeStreams) Command(_ context.Context, id, command string) error {
	if f.before != nil {
		f.before(command, id)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.asked == nil {
		f.asked = map[string]int{}
	}
	f.asked[command+" "+id]++
	if f.down || f.failFor[id] {
		return errors.New("streaming server is down")
	}
	if f.gone[id] {
		return fmt.Errorf("command: %w", &restreamer.Error{StatusCode: 404, Message: "process not found"})
	}
	f.calls = append(f.calls, command+" "+id)
	return nil
}

func (f *fakeStreams) take() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.calls
	f.calls = nil
	return out
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

var t0 = time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)

const day = 24 * time.Hour

func invoice(id int32, status string, mut ...func(*memAccount)) *memAccount {
	a := &memAccount{}
	a.AccountID, a.BillingStatus, a.BillingSource, a.Plan = id, status, text("invoice"), text(plans.Pro)
	for _, m := range mut {
		m(a)
	}
	return a
}

func newJob(accounts ...*memAccount) (*Job, *memStore, *fakeStreams, *clock) {
	st := &memStore{accounts: map[int32]*memAccount{}, cams: map[int32]*memCam{}}
	for _, a := range accounts {
		st.accounts[a.AccountID] = a
		for _, c := range a.streams {
			id := a.AccountID
			st.cams[c.VideoID] = &memCam{id: c.VideoID, account: &id, status: "active", streamID: c.StreamID, private: c.Private}
		}
	}
	fs, c := &fakeStreams{}, &clock{t: t0}
	return &Job{Store: st, Streams: fs, Notifier: LogNotifier{Q: st}, Now: c.now}, st, fs, c
}

func kinds(st *memStore) []string {
	st.mu.Lock()
	defer st.mu.Unlock()
	var out []string
	for _, e := range st.events {
		k := e.Kind
		if e.Kind == KindStateChanged {
			k = e.FromStatus.String + ">" + e.ToStatus.String
		}
		out = append(out, k)
	}
	return out
}

// An invoice account is driven through every state by the clock alone.
func TestJobDrivesAnInvoiceAccountThroughEveryState(t *testing.T) {
	paid := t0.Add(30 * day)
	j, st, _, c := newJob(invoice(1, plans.StatusActive, func(a *memAccount) { a.PaidThrough = ts(paid) }))
	ctx := context.Background()
	at := func(when time.Time, want string, moved bool) {
		t.Helper()
		c.t = when
		res := j.RunOnce(ctx)
		if got := res.ToPastDue + res.ToFrozen + res.ToEnded; (got == 1) != moved || got > 1 {
			t.Errorf("%s: moves = %+v, want moved=%v", when.Format(time.DateOnly), res, moved)
		}
		if got := st.status(1); got != want {
			t.Errorf("%s: status = %s, want %s", when.Format(time.DateOnly), got, want)
		}
	}
	at(paid.Add(-time.Second), plans.StatusActive, false)
	at(paid, plans.StatusPastDue, true)
	a := st.accounts[1]
	if !a.GraceEndsAt.Time.Equal(paid.Add(14 * day)) {
		t.Fatalf("grace ends %v, want 14 days after %v", a.GraceEndsAt.Time, paid)
	}
	// Grace: day 13 nothing, day 14 frozen. (Day 15 is its own test below.)
	at(paid.Add(13*day), plans.StatusPastDue, false)
	at(paid.Add(14*day-time.Second), plans.StatusPastDue, false)
	frozenAt := paid.Add(14 * day)
	at(frozenAt, plans.StatusFrozen, true)
	if !a.FrozenAt.Time.Equal(frozenAt) || !a.HoldEndsAt.Time.Equal(frozenAt.Add(90*day)) {
		t.Fatalf("frozen at %v, hold ends %v", a.FrozenAt.Time, a.HoldEndsAt.Time)
	}
	// Hold: day 89 nothing, day 90 ended.
	at(frozenAt.Add(89*day), plans.StatusFrozen, false)
	at(frozenAt.Add(90*day-time.Second), plans.StatusFrozen, false)
	at(frozenAt.Add(90*day), plans.StatusEnded, true)
	// Ended is the end: nothing more ever moves.
	at(frozenAt.Add(500*day), plans.StatusEnded, false)

	want := []string{"active>past_due", "notice.payment_failed", "notice.grace_ending", "past_due>frozen", "notice.frozen", "notice.hold_ending", "frozen>ended"}
	if got := kinds(st); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("ledger = %v\n   want %v", got, want)
	}
	// One webhook event per move, with the state now in effect.
	var states []string
	for _, h := range st.hooks {
		var env struct {
			Type string
			Data ChangedData
		}
		if err := json.Unmarshal(h.Payload, &env); err != nil || env.Type != EventChanged || h.Event != EventChanged {
			t.Fatalf("webhook payload %s: %v", h.Payload, err)
		}
		states = append(states, env.Data.State)
		if env.Data.Plan != plans.Pro {
			t.Errorf("event plan = %q", env.Data.Plan)
		}
	}
	if fmt.Sprint(states) != "[past_due frozen ended]" {
		t.Errorf("webhook states = %v", states)
	}
	for _, e := range st.events {
		if e.Kind == KindStateChanged && (e.Provider != ProviderJob || e.Actor == "" || e.AccountID == nil || *e.AccountID != 1) {
			t.Errorf("ledger row %+v", e)
		}
	}
}

// Grace day 15 and hold day 91: a job that was not running on the day itself
// makes the same move when it next runs, and still one step per pass.
func TestJobCatchesUpOneStepAtATime(t *testing.T) {
	grace := t0.Add(14 * day)
	j, st, _, c := newJob(
		invoice(1, plans.StatusPastDue, func(a *memAccount) { a.GraceEndsAt = ts(grace) }),
		invoice(2, plans.StatusFrozen, func(a *memAccount) { a.FrozenAt, a.HoldEndsAt = ts(t0), ts(t0.Add(90*day)) }),
	)
	c.t = t0.Add(15 * day)
	if res := j.RunOnce(context.Background()); res.ToFrozen != 1 || res.ToEnded != 0 {
		t.Fatalf("day 15: %+v", res)
	}
	a := st.accounts[1]
	if a.BillingStatus != plans.StatusFrozen || !a.HoldEndsAt.Time.Equal(c.t.Add(90*day)) {
		t.Errorf("day 15: %s, hold ends %v (the hold runs from the freeze, not from the missed day)", a.BillingStatus, a.HoldEndsAt.Time)
	}
	c.t = t0.Add(91 * day)
	if res := j.RunOnce(context.Background()); res.ToEnded != 1 || res.ToFrozen != 0 {
		t.Fatalf("day 91: %+v", res)
	}
	if st.status(2) != plans.StatusEnded || st.status(1) != plans.StatusFrozen {
		t.Errorf("day 91: %s, %s", st.status(1), st.status(2))
	}
	// An account years overdue goes past_due, then frozen, then ended on
	// three separate passes: ended is never reached by the clock alone in one
	// jump, and its photos get the whole grace and hold.
	j, st, _, c = newJob(invoice(3, plans.StatusActive, func(a *memAccount) { a.PaidThrough = ts(t0.Add(-1000 * day)) }))
	for _, want := range []string{plans.StatusPastDue, plans.StatusPastDue} {
		j.RunOnce(context.Background())
		if st.status(3) != want {
			t.Fatalf("overdue account: %s, want %s", st.status(3), want)
		}
	}
	if g := st.accounts[3].GraceEndsAt.Time; !g.Equal(c.t.Add(14 * day)) {
		t.Errorf("grace runs from the move: %v", g)
	}
}

// Running a pass twice does nothing the second time.
func TestJobIsIdempotent(t *testing.T) {
	j, st, _, c := newJob(
		invoice(1, plans.StatusActive, func(a *memAccount) { a.PaidThrough = ts(t0) }),
		invoice(2, plans.StatusPastDue, func(a *memAccount) { a.GraceEndsAt = ts(t0) }),
		invoice(3, plans.StatusFrozen, func(a *memAccount) { a.FrozenAt, a.HoldEndsAt = ts(t0.Add(-90*day)), ts(t0) }),
	)
	c.t = t0
	first := j.RunOnce(context.Background())
	if first.ToPastDue != 1 || first.ToFrozen != 1 || first.ToEnded != 1 || first.Lost != 0 || first.Failed != 0 {
		t.Fatalf("first pass = %+v", first)
	}
	events, hooks := len(st.events), len(st.hooks)
	second := j.RunOnce(context.Background())
	if second.ToPastDue+second.ToFrozen+second.ToEnded+second.Lost+second.Notices != 0 {
		t.Fatalf("second pass = %+v", second)
	}
	if len(st.events) != events || len(st.hooks) != hooks {
		t.Errorf("second pass wrote %d ledger rows and %d events", len(st.events)-events, len(st.hooks)-hooks)
	}
	// The "ending soon" notice is sent once however many passes see it.
	j, st, _, c = newJob(invoice(4, plans.StatusPastDue, func(a *memAccount) { a.GraceEndsAt = ts(t0.Add(14 * day)) }))
	c.t = t0.Add(11*day - time.Second)
	if res := j.RunOnce(context.Background()); res.Notices != 0 {
		t.Errorf("3 days and a second ahead: %+v", res)
	}
	for i := 0; i < 5; i++ {
		c.t = t0.Add(11*day + time.Duration(i)*time.Hour)
		j.RunOnce(context.Background())
	}
	if got := kinds(st); fmt.Sprint(got) != "[notice.grace_ending]" {
		t.Errorf("notices = %v", got)
	}
}

// Staff record a payment between the job's list and its update: the update
// matches nothing, and no ledger row, event or notice is written.
func TestJobLosesARace(t *testing.T) {
	for _, tc := range []struct {
		name  string
		acct  *memAccount
		staff func(a *memAccount)
	}{
		{"payment recorded", invoice(1, plans.StatusActive, func(a *memAccount) { a.PaidThrough = ts(t0) }),
			func(a *memAccount) { a.PaidThrough = ts(t0.Add(30 * day)) }},
		{"reactivated", invoice(1, plans.StatusPastDue, func(a *memAccount) { a.GraceEndsAt = ts(t0) }),
			func(a *memAccount) { a.BillingStatus = plans.StatusActive }},
		{"hold extended", invoice(1, plans.StatusFrozen, func(a *memAccount) { a.HoldEndsAt = ts(t0) }),
			func(a *memAccount) { a.HoldEndsAt = ts(t0.Add(30 * day)) }},
		{"held active by staff", invoice(1, plans.StatusFrozen, func(a *memAccount) { a.HoldEndsAt = ts(t0) }),
			func(a *memAccount) { a.ServiceOverride = text(plans.OverrideActive) }},
		{"made exempt", invoice(1, plans.StatusFrozen, func(a *memAccount) { a.HoldEndsAt = ts(t0) }),
			func(a *memAccount) { a.BillingStatus = plans.StatusExempt }},
	} {
		j, st, _, _ := newJob(tc.acct)
		before := tc.acct.BillingStatus
		st.beforeMove = func(id int32) {
			st.mu.Lock()
			defer st.mu.Unlock()
			tc.staff(st.accounts[id])
		}
		res := j.RunOnce(context.Background())
		if res.Lost != 1 || res.ToPastDue+res.ToFrozen+res.ToEnded != 0 {
			t.Errorf("%s: %+v", tc.name, res)
		}
		after := st.status(1)
		if after == plans.StatusEnded || (after != before && tc.name != "reactivated" && tc.name != "made exempt") {
			t.Errorf("%s: the job moved the account to %s", tc.name, after)
		}
		if len(st.events) != 0 || len(st.hooks) != 0 {
			t.Errorf("%s: wrote %d ledger rows, %d events", tc.name, len(st.events), len(st.hooks))
		}
	}
}

// What the clock leaves alone.
func TestJobLeavesTheRestAlone(t *testing.T) {
	past := ts(t0.Add(-day))
	j, st, _, _ := newJob(
		invoice(1, plans.StatusActive), // open-ended contract: never lapses
		invoice(2, plans.StatusActive, func(a *memAccount) { a.PaidThrough, a.BillingSource = past, text("stripe") }), // the payment provider's to move
		invoice(3, plans.StatusExempt, func(a *memAccount) { a.PaidThrough, a.GraceEndsAt, a.HoldEndsAt = past, past, past }),
		invoice(4, plans.StatusUnpaid, func(a *memAccount) { a.BillingSource = pgtype.Text{} }),
		invoice(5, plans.StatusEnded, func(a *memAccount) { a.HoldEndsAt = past }),
		// Staff are holding it active: the clock waits for the override to end.
		invoice(6, plans.StatusFrozen, func(a *memAccount) { a.HoldEndsAt, a.ServiceOverride = past, text(plans.OverrideActive) }),
		invoice(7, plans.StatusPastDue, func(a *memAccount) {
			a.GraceEndsAt, a.ServiceOverride, a.ServiceOverrideUntil = past, text(plans.OverrideActive), ts(t0.Add(day))
		}),
	)
	if res := j.RunOnce(context.Background()); res.ToPastDue+res.ToFrozen+res.ToEnded+res.Lost+res.Failed != 0 {
		t.Fatalf("pass = %+v", res)
	}
	for id, want := range map[int32]string{1: "active", 2: "active", 3: "exempt", 4: "unpaid", 5: "ended", 6: "frozen", 7: "past_due"} {
		if got := st.status(id); got != want {
			t.Errorf("account %d: %s, want %s", id, got, want)
		}
	}
	// A staff freeze does not stop the clock. An "active" override that ran out
	// is ended, and the grace it was holding off runs in full from its end
	// (TestJobOverride*), so that account is not frozen by this pass.
	j, st, _, _ = newJob(
		invoice(8, plans.StatusPastDue, func(a *memAccount) { a.GraceEndsAt, a.ServiceOverride = past, text(plans.OverrideFrozen) }),
		invoice(9, plans.StatusPastDue, func(a *memAccount) {
			a.GraceEndsAt, a.ServiceOverride, a.ServiceOverrideUntil = past, text(plans.OverrideActive), ts(t0)
		}),
	)
	if res := j.RunOnce(context.Background()); res.ToFrozen != 1 || res.OverridesEnded != 1 {
		t.Fatalf("pass = %+v", res)
	}
	if st.status(8) != plans.StatusFrozen || st.status(9) != plans.StatusPastDue {
		t.Errorf("statuses %s %s", st.status(8), st.status(9))
	}
}

// A move and its ledger row are one transaction: when it fails, neither is
// kept and nothing is announced.
func TestJobMoveIsOneTransaction(t *testing.T) {
	j, st, _, _ := newJob(invoice(1, plans.StatusPastDue, func(a *memAccount) { a.GraceEndsAt = ts(t0) }))
	ran := 0
	j.Tx = func(ctx context.Context, fn func(q Store) error) error {
		ran++
		snapshot := *st.accounts[1]
		events := len(st.events)
		if err := fn(failingEvents{st}); err != nil {
			*st.accounts[1] = snapshot // roll back
			st.events = st.events[:events]
			return err
		}
		return nil
	}
	res := j.RunOnce(context.Background())
	if ran != 1 || res.Failed != 1 || res.ToFrozen != 0 {
		t.Fatalf("pass = %+v (transactions: %d)", res, ran)
	}
	if st.status(1) != plans.StatusPastDue || len(st.events) != 0 || len(st.hooks) != 0 {
		t.Errorf("after a failed move: %s, %d ledger rows, %d events", st.status(1), len(st.events), len(st.hooks))
	}
}

type failingEvents struct{ *memStore }

func (failingEvents) InsertBillingEvent(context.Context, db.InsertBillingEventParams) (int64, error) {
	return 0, errors.New("disk full")
}

func streams(rows ...db.ListAccountStreamsRow) func(*memAccount) {
	return func(a *memAccount) { a.streams = rows }
}

// Freeze stops the private, active cameras' streams and nothing else;
// reactivation starts them again.
func TestJobStopsAndStartsStreams(t *testing.T) {
	cams := streams(
		db.ListAccountStreamsRow{VideoID: 1, StreamID: "priv-a", Private: true},
		db.ListAccountStreamsRow{VideoID: 2, StreamID: "pub", Private: false},
		db.ListAccountStreamsRow{VideoID: 3, StreamID: "priv-b", Private: true},
	)
	j, st, fs, c := newJob(
		invoice(1, plans.StatusPastDue, func(a *memAccount) { a.GraceEndsAt = ts(t0.Add(day)) }, cams),
		invoice(2, plans.StatusActive, streams(db.ListAccountStreamsRow{VideoID: 9, StreamID: "other", Private: true})),
	)
	ctx := context.Background()

	// Within grace: nothing is stopped.
	j.RunOnce(ctx)
	if calls := fs.take(); len(calls) != 0 || st.stoppedAt(1).Valid {
		t.Fatalf("within grace: %v", calls)
	}
	// The pass that freezes the account stops its private streams.
	c.t = t0.Add(day)
	res := j.RunOnce(ctx)
	if calls := fs.take(); fmt.Sprint(calls) != "[stop priv-a stop priv-b]" || res.Streams.Stopped != 2 {
		t.Fatalf("freeze: %v, %+v", calls, res)
	}
	if got := st.stoppedAt(1); !got.Valid || !got.Time.Equal(c.t) || st.cams[2].stopped.Valid {
		t.Errorf("streams_stopped_at = %+v", got)
	}
	// Every later pass stops them again (someone may have started one), and
	// the mark keeps its first time.
	c.t = t0.Add(2 * day)
	j.RunOnce(ctx)
	if calls := fs.take(); fmt.Sprint(calls) != "[stop priv-a stop priv-b]" || !st.stoppedAt(1).Time.Equal(t0.Add(day)) {
		t.Fatalf("second frozen pass: %v", calls)
	}
	// Staff record the payment: the next pass starts the cameras the freeze
	// stopped (not the public one, which it never touched) and clears their
	// marks; the pass after that does nothing.
	a := st.accounts[1]
	a.BillingStatus, a.GraceEndsAt, a.FrozenAt, a.HoldEndsAt = plans.StatusActive, pgtype.Timestamptz{}, pgtype.Timestamptz{}, pgtype.Timestamptz{}
	res = j.RunOnce(ctx)
	if calls := fs.take(); fmt.Sprint(calls) != "[start priv-a start priv-b]" || res.Streams.Started != 2 {
		t.Fatalf("reactivation: %v", calls)
	}
	if st.stoppedAt(1).Valid {
		t.Error("the mark was not cleared")
	}
	j.RunOnce(ctx)
	if calls := fs.take(); len(calls) != 0 {
		t.Fatalf("after reactivation: %v", calls)
	}
}

// The streaming server being down changes no state and is retried; with none
// configured the states still move.
func TestJobStreamsBestEffort(t *testing.T) {
	cams := streams(db.ListAccountStreamsRow{VideoID: 1, StreamID: "a", Private: true}, db.ListAccountStreamsRow{VideoID: 2, StreamID: "b", Private: true})
	j, st, fs, c := newJob(invoice(1, plans.StatusPastDue, func(a *memAccount) { a.GraceEndsAt = ts(t0) }, cams))
	ctx := context.Background()
	fs.down = true
	res := j.RunOnce(ctx)
	if res.ToFrozen != 1 || res.Streams.Failed != 2 || st.status(1) != plans.StatusFrozen {
		t.Fatalf("freeze with the streaming server down: %+v, %s", res, st.status(1))
	}
	if !st.cams[1].stopped.Valid || !st.cams[2].stopped.Valid {
		t.Error("the cameras are not marked, so a later reactivation would not start its streams")
	}
	// It comes back: the next pass stops them.
	fs.down = false
	c.t = t0.Add(time.Hour)
	if j.RunOnce(ctx); fmt.Sprint(fs.take()) != "[stop a stop b]" {
		t.Error("the stop was not retried")
	}
	// Reactivated while one stream cannot be started: that camera keeps its
	// mark and is the only one tried again.
	st.accounts[1].BillingStatus = plans.StatusActive
	fs.failFor = map[string]bool{"b": true}
	res = j.RunOnce(ctx)
	if fmt.Sprint(fs.take()) != "[start a]" || res.Streams.Failed != 1 || st.cams[1].stopped.Valid || !st.cams[2].stopped.Valid {
		t.Fatalf("partial start: %+v", res)
	}
	fs.failFor = nil
	j.RunOnce(ctx)
	if fmt.Sprint(fs.take()) != "[start b]" || st.stoppedAt(1).Valid {
		t.Fatal("the start was not retried, or the mark not cleared")
	}

	// No streaming server at all.
	j, st, _, _ = newJob(invoice(2, plans.StatusPastDue, func(a *memAccount) { a.GraceEndsAt = ts(t0) }, cams))
	j.Streams = nil
	res = j.RunOnce(ctx)
	if res.ToFrozen != 1 || res.Streams != (StreamResult{}) || st.stoppedAt(2).Valid {
		t.Fatalf("no streaming server: %+v", res)
	}
	st.accounts[2].BillingStatus = plans.StatusActive
	if res = j.RunOnce(ctx); res.Failed != 0 || res.Streams != (StreamResult{}) {
		t.Fatalf("reactivation with no streaming server: %+v", res)
	}
}

// A staff freeze (the override) stops streams like any other, and an
// account's public cameras and paused ones are never touched.
func TestSyncStreamsFollowsTheOverride(t *testing.T) {
	j, st, fs, _ := newJob(invoice(1, plans.StatusActive, func(a *memAccount) { a.ServiceOverride = text(plans.OverrideFrozen) },
		streams(db.ListAccountStreamsRow{VideoID: 1, StreamID: "priv", Private: true}, db.ListAccountStreamsRow{VideoID: 2, StreamID: "pub"})))
	j.RunOnce(context.Background())
	if fmt.Sprint(fs.take()) != "[stop priv]" {
		t.Fatal("a staff freeze did not stop the private stream")
	}
	st.accounts[1].ServiceOverride = pgtype.Text{}
	j.RunOnce(context.Background())
	if fmt.Sprint(fs.take()) != "[start priv]" {
		t.Fatal("clearing the override did not start the streams")
	}
}

func TestRunStopsWithItsContext(t *testing.T) {
	j, _, _, _ := newJob()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { j.Run(ctx); close(done) }()
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop")
	}
}
