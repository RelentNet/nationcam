package billing

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
	"github.com/brandon-relentnet/nationcam/api/internal/webhooks"
)

// Store is the database access the job needs. *db.Queries satisfies it.
type Store interface {
	ListBillingOverridesEnded(ctx context.Context, now time.Time) ([]db.ListBillingOverridesEndedRow, error)
	BillingEndOverride(ctx context.Context, arg db.BillingEndOverrideParams) (int64, error)
	ListBillingDue(ctx context.Context, now time.Time) ([]db.ListBillingDueRow, error)
	BillingToPastDue(ctx context.Context, arg db.BillingToPastDueParams) (int64, error)
	BillingToFrozen(ctx context.Context, arg db.BillingToFrozenParams) (int64, error)
	BillingToEnded(ctx context.Context, arg db.BillingToEndedParams) (int64, error)
	InsertBillingEvent(ctx context.Context, arg db.InsertBillingEventParams) (int64, error)
	GetAccountBilling(ctx context.Context, accountID int32) (db.GetAccountBillingRow, error)
	ListBillingWatched(ctx context.Context) ([]db.ListBillingWatchedRow, error)
	EnqueueWebhookEvent(ctx context.Context, arg db.EnqueueWebhookEventParams) (int64, error)
	MarkAccountsOverSeats(ctx context.Context, now time.Time) ([]int32, error)
	ClearAccountsWithinSeats(ctx context.Context) ([]int32, error)
	ListAccountsSeatsDue(ctx context.Context, cutoff time.Time) ([]int32, error)
	StreamStore
}

// Job is the clock of billing. Once an hour it:
//
//   - ends every "active" staff override that has run out, restarting the
//     grace or the hold of the account it was on in full from the override's
//     end (time held active does not count against either), before anything
//     below looks at the account;
//   - moves an invoice account whose paid period has ended to past_due, with
//     a grace date plans.GraceDays ahead;
//   - moves a past-due account whose grace has run out to frozen, with a hold
//     date plans.HoldDays after the freeze;
//   - moves a frozen account whose hold has run out to ended, the only state
//     under which photos are deleted early, and so the only one that exists
//     only because this job wrote it;
//   - stamps every account that has more private cameras in service than it
//     pays for (over_seats_since, once), clears the stamp of every account
//     that is back within its seats, and, plans.SeatGraceDays after the
//     stamp, stops the newest private cameras beyond the seat count;
//   - stops the private streams of every account whose private service is
//     off, and starts every stream billing stopped that is back in service
//     or covered by its seats again (Syncer);
//   - tells accounts whose grace or hold is about to end.
//
// An account with an "active" override on its row is never moved, whether the
// override has run out or not: one that has is ended first, and only then,
// with its dates put right, can the account be due anything.
//
// One account moves at most one step per pass. Each move is one transaction:
// an UPDATE that repeats the whole condition (so it matches nothing when
// staff, or another instance of the job, got there first) and one ledger
// row. Nothing a pass does depends on the pass before it, so running it
// twice, or after a week's outage, is safe.
type Job struct {
	Store Store
	// Tx runs fn in one database transaction, committing when it returns nil.
	// nil runs fn against Store directly (tests).
	Tx func(ctx context.Context, fn func(q Store) error) error
	// Streams stops and starts camera processes. nil: no streaming server;
	// the states still move.
	Streams Streams
	// Notifier is told about each move and each "ending soon". nil: no one.
	Notifier Notifier
	// Now is the clock; nil is time.Now.
	Now func() time.Time
	// Every is how often a pass runs; 0 is an hour.
	Every time.Duration
}

// Result is what one pass did.
type Result struct {
	ToPastDue, ToFrozen, ToEnded int
	// OverridesEnded counts "active" overrides that ran out and were cleared.
	OverridesEnded int
	// Lost counts moves that matched no row: the account changed between the
	// list and the update.
	Lost int
	// Failed counts accounts a pass could not finish (a database error).
	Failed  int
	Streams StreamResult
	Notices int
	// OverSeats counts accounts first seen over their seats this pass;
	// WithinSeats, accounts that came back within them.
	OverSeats, WithinSeats int
}

func (j *Job) now() time.Time {
	if j.Now != nil {
		return j.Now()
	}
	return time.Now()
}

// Run passes once a minute after it starts and then every hour until ctx
// ends.
func (j *Job) Run(ctx context.Context) {
	every := j.Every
	if every <= 0 {
		every = time.Hour
	}
	first := time.NewTimer(time.Minute)
	defer first.Stop()
	select {
	case <-ctx.Done():
		return
	case <-first.C:
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		j.RunOnce(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (j *Job) tx() func(ctx context.Context, fn func(q Store) error) error {
	if j.Tx != nil {
		return j.Tx
	}
	return func(ctx context.Context, fn func(q Store) error) error { return fn(j.Store) }
}

// syncer is the job's Syncer: same store, transaction, streaming server and
// clock.
func (j *Job) syncer() Syncer {
	s := Syncer{Store: j.Store, Streams: j.Streams, Now: j.Now}
	if j.Tx != nil {
		s.Tx = func(ctx context.Context, fn func(q StreamStore) error) error {
			return j.Tx(ctx, func(q Store) error { return fn(q) })
		}
	}
	return s
}

// RunOnce is one pass.
func (j *Job) RunOnce(ctx context.Context) Result {
	var res Result
	now := j.now()

	// First, before any account is looked at for a move: overrides that ran
	// out.
	ended, err := j.Store.ListBillingOverridesEnded(ctx, now)
	if err != nil {
		slog.Warn("billing: could not list overrides that ended", "error", err)
		res.Failed++
	}
	for _, a := range ended {
		if ctx.Err() != nil {
			return res
		}
		j.endOverride(ctx, a, now, &res)
	}

	due, err := j.Store.ListBillingDue(ctx, now)
	if err != nil {
		slog.Warn("billing: could not list accounts due a move", "error", err)
		res.Failed++
	}
	for _, a := range due {
		if ctx.Err() != nil {
			return res
		}
		j.move(ctx, a, now, &res)
	}

	watched, err := j.Store.ListBillingWatched(ctx)
	if err != nil {
		slog.Warn("billing: could not list watched accounts", "error", err)
		res.Failed++
	}
	sync, done := j.syncer(), map[int32]bool{}
	for _, a := range watched {
		if ctx.Err() != nil {
			return res
		}
		svc := Columns{HasAccount: true, Plan: a.Plan, PhotoRetention: a.PhotoRetention, Status: a.BillingStatus,
			GraceEndsAt: a.GraceEndsAt, Override: a.ServiceOverride, OverrideUntil: a.ServiceOverrideUntil}.Resolve(now)
		// This row only says which accounts are worth a look. What is done to
		// each camera is decided by Syncer from the account as it is when it
		// holds the account's lock.
		if !svc.PrivateOn {
			res.Streams.add(sync.account(ctx, a.AccountID, done))
		}
		j.endingSoon(ctx, a, svc, now, &res)
	}
	j.seats(ctx, now, sync, done, &res)
	// Every camera billing stopped, wherever it is now: started if it is back
	// in service and covered by its account's seats.
	res.Streams.add(sync.stopped(ctx, done))

	if res != (Result{}) {
		slog.Info("billing pass", "overrides_ended", res.OverridesEnded, "to_past_due", res.ToPastDue, "to_frozen", res.ToFrozen, "to_ended", res.ToEnded,
			"lost", res.Lost, "failed", res.Failed, "over_seats", res.OverSeats, "within_seats", res.WithinSeats, "streams_stopped", res.Streams.Stopped,
			"streams_started", res.Streams.Started, "streams_failed", res.Streams.Failed, "streams_gone", res.Streams.Gone, "notices", res.Notices)
	}
	return res
}

// seats is the seat step of a pass: stamp the accounts newly over their
// seats, clear the ones back within, and settle the cameras of every account
// whose grace has run out. Which cameras stop is decided per camera by
// Syncer, under the account's lock, from the account as it is then; nothing
// is ever deleted and no camera's status changes.
func (j *Job) seats(ctx context.Context, now time.Time, sync Syncer, done map[int32]bool, res *Result) {
	record := func(ids []int32, kind, notice string) {
		for _, id := range ids {
			id := id
			detail := map[string]any{}
			if row, err := j.Store.GetAccountBilling(ctx, id); err == nil {
				s := SeatsOfBilling(row)
				detail["camera_seats"], detail["cameras"] = s.Paid, s.Used
				if kind == KindSeatsOver {
					detail["stops_at"] = plans.SeatGraceEnd(now).UTC().Format(time.RFC3339)
				}
			}
			body, _ := json.Marshal(detail)
			if _, err := j.Store.InsertBillingEvent(ctx, db.InsertBillingEventParams{
				AccountID: &id, Provider: ProviderJob, Kind: kind, Detail: body, Actor: "billing-job"}); err != nil {
				slog.Warn("billing: could not record a seats change", "account_id", id, "kind", kind, "error", err)
			}
			if notice != "" && j.Notifier != nil && j.Notifier.Notify(ctx, id, notice, detail) {
				res.Notices++
			}
		}
	}
	over, err := j.Store.MarkAccountsOverSeats(ctx, now)
	if err != nil {
		slog.Warn("billing: could not mark accounts over their seats", "error", err)
		res.Failed++
	}
	res.OverSeats += len(over)
	record(over, KindSeatsOver, NoticeOverSeats)
	within, err := j.Store.ClearAccountsWithinSeats(ctx)
	if err != nil {
		slog.Warn("billing: could not clear accounts back within their seats", "error", err)
		res.Failed++
	}
	res.WithinSeats += len(within)
	record(within, KindSeatsWithin, "")

	due, err := j.Store.ListAccountsSeatsDue(ctx, now.AddDate(0, 0, -plans.SeatGraceDays))
	if err != nil {
		slog.Warn("billing: could not list accounts past their seat grace", "error", err)
		res.Failed++
	}
	for _, id := range due {
		if ctx.Err() != nil {
			return
		}
		res.Streams.add(sync.account(ctx, id, done))
	}
}

// endOverride clears an "active" override that ran out and restarts the
// clock of the account it was holding: one conditional UPDATE and one ledger
// row, in one transaction.
func (j *Job) endOverride(ctx context.Context, a db.ListBillingOverridesEndedRow, now time.Time, res *Result) {
	until := a.ServiceOverrideUntil.Time
	detail := map[string]any{"mode": plans.OverrideActive, "until": until.UTC().Format(time.RFC3339)}
	arg := db.BillingEndOverrideParams{AccountID: a.AccountID, BillingStatus: a.BillingStatus, OverrideUntil: until, Now: now,
		// Only the one for the account's status is written.
		GraceEndsAt: plans.GraceEnd(until), HoldEndsAt: plans.HoldEnd(until)}
	if field, date, ok := OverrideEnded(a.BillingStatus, until, a.GraceEndsAt, a.HoldEndsAt); ok {
		detail[field] = date.UTC().Format(time.RFC3339)
	}
	done := false
	err := j.tx()(ctx, func(q Store) error {
		n, err := q.BillingEndOverride(ctx, arg)
		if err != nil || n == 0 {
			return err
		}
		body, err := json.Marshal(detail)
		if err != nil {
			return err
		}
		if _, err := q.InsertBillingEvent(ctx, db.InsertBillingEventParams{
			AccountID: &a.AccountID, Provider: ProviderJob, Kind: KindOverrideEnded, Detail: body, Actor: "billing-job",
		}); err != nil {
			return err
		}
		done = true
		return nil
	})
	switch {
	case err != nil:
		// The override stays on the row, so the account is not moved either.
		slog.Warn("billing: could not end an override", "account_id", a.AccountID, "error", err)
		res.Failed++
	case !done:
		res.Lost++
	default:
		res.OverridesEnded++
		slog.Info("billing: override ended", "account_id", a.AccountID, "status", a.BillingStatus, "detail", detail)
		if a.BillingStatus != plans.StatusActive && a.BillingStatus != plans.StatusExempt {
			Changed(ctx, j.Store, a.AccountID, now)
		}
	}
}

// move takes one account one step.
func (j *Job) move(ctx context.Context, a db.ListBillingDueRow, now time.Time, res *Result) {
	var (
		to     string
		detail = map[string]any{}
		notice string
	)
	tx := j.tx()
	moved := false
	err := tx(ctx, func(q Store) error {
		var n int64
		var err error
		switch a.BillingStatus {
		case plans.StatusActive:
			to, notice = plans.StatusPastDue, NoticePaymentFailed
			grace := plans.GraceEnd(now)
			detail["grace_ends_at"] = grace.UTC().Format(time.RFC3339)
			n, err = q.BillingToPastDue(ctx, db.BillingToPastDueParams{AccountID: a.AccountID, Now: now, GraceEndsAt: grace})
		case plans.StatusPastDue:
			to, notice = plans.StatusFrozen, NoticeFrozen
			hold := plans.HoldEnd(now)
			detail["hold_ends_at"] = hold.UTC().Format(time.RFC3339)
			n, err = q.BillingToFrozen(ctx, db.BillingToFrozenParams{AccountID: a.AccountID, Now: now, HoldEndsAt: hold})
		case plans.StatusFrozen:
			to = plans.StatusEnded
			n, err = q.BillingToEnded(ctx, db.BillingToEndedParams{AccountID: a.AccountID, Now: now})
		default:
			return nil
		}
		if err != nil || n == 0 {
			return err
		}
		body, err := json.Marshal(detail)
		if err != nil {
			return err
		}
		if _, err := q.InsertBillingEvent(ctx, db.InsertBillingEventParams{
			AccountID: &a.AccountID, Provider: ProviderJob, Kind: KindStateChanged,
			FromStatus: pgtype.Text{String: a.BillingStatus, Valid: true},
			ToStatus:   pgtype.Text{String: to, Valid: true},
			Detail:     body, Actor: "billing-job",
		}); err != nil {
			return err
		}
		moved = true
		return nil
	})
	switch {
	case err != nil:
		slog.Warn("billing: move failed", "account_id", a.AccountID, "from", a.BillingStatus, "to", to, "error", err)
		res.Failed++
		return
	case !moved:
		if to != "" {
			res.Lost++
		}
		return
	}
	switch to {
	case plans.StatusPastDue:
		res.ToPastDue++
	case plans.StatusFrozen:
		res.ToFrozen++
	case plans.StatusEnded:
		res.ToEnded++
	}
	slog.Info("billing: account moved", "account_id", a.AccountID, "from", a.BillingStatus, "to", to)
	Changed(ctx, j.Store, a.AccountID, now)
	if notice != "" && j.Notifier != nil && j.Notifier.Notify(ctx, a.AccountID, notice, detail) {
		res.Notices++
	}
}

// endingSoon tells an account once that its grace or its hold is about to
// end.
func (j *Job) endingSoon(ctx context.Context, a db.ListBillingWatchedRow, svc plans.Service, now time.Time, res *Result) {
	if j.Notifier == nil {
		return
	}
	tell := func(kind string, ends time.Time, days int) {
		if now.Before(ends.AddDate(0, 0, -days)) || !now.Before(ends) {
			return
		}
		at := ends.UTC().Format(time.RFC3339)
		if j.Notifier.Notify(ctx, a.AccountID, kind, map[string]any{"ends_at": at, OnceKey: at}) {
			res.Notices++
		}
	}
	// By the state in effect: an account staff are holding active is not
	// about to lose anything.
	switch {
	case svc.State == plans.StatusPastDue && a.BillingStatus == plans.StatusPastDue && a.GraceEndsAt.Valid:
		tell(NoticeGraceEnding, a.GraceEndsAt.Time, plans.GraceNoticeDays)
	case svc.State == plans.StatusFrozen && a.BillingStatus == plans.StatusFrozen && a.HoldEndsAt.Valid:
		tell(NoticeHoldEnding, a.HoldEndsAt.Time, plans.HoldNoticeDays)
	}
}

// ChangeStore is what Changed reads and writes.
type ChangeStore interface {
	GetAccountBilling(ctx context.Context, accountID int32) (db.GetAccountBillingRow, error)
	EnqueueWebhookEvent(ctx context.Context, arg db.EnqueueWebhookEventParams) (int64, error)
}

// ChangedData is the data of an account.billing_changed event.
type ChangedData struct {
	State       string `json:"state" doc:"The billing state now in effect"`
	Plan        string `json:"plan,omitempty" doc:"The plan the account is on; absent with none"`
	CameraSeats *int32 `json:"camera_seats,omitempty" doc:"Cameras paid for; absent when not set"`
}

// Changed queues account.billing_changed for the account's webhooks, with the
// state as it is now. It is called after the change has been committed and
// never fails its caller.
func Changed(ctx context.Context, q ChangeStore, accountID int32, now time.Time) {
	row, err := q.GetAccountBilling(ctx, accountID)
	if err == nil {
		data := ChangedData{State: ColumnsOf(row).Resolve(now).State, Plan: row.Plan.String, CameraSeats: row.CameraSeats}
		var payload []byte
		if payload, err = webhooks.Envelope(EventChanged, accountID, data, now); err == nil {
			_, err = q.EnqueueWebhookEvent(ctx, db.EnqueueWebhookEventParams{AccountID: accountID, Event: EventChanged, Payload: payload})
		}
	}
	if err != nil {
		slog.Error("billing: could not queue "+EventChanged, "account_id", accountID, "error", err)
	}
}

// ColumnsOf is an account's billing row as Resolve's input.
func ColumnsOf(r db.GetAccountBillingRow) Columns {
	return Columns{HasAccount: true, Plan: r.Plan, PhotoRetention: r.PhotoRetention, Status: r.BillingStatus,
		GraceEndsAt: r.GraceEndsAt, Override: r.ServiceOverride, OverrideUntil: r.ServiceOverrideUntil}
}
