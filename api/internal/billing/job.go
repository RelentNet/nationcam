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
	ListBillingDue(ctx context.Context, now time.Time) ([]db.ListBillingDueRow, error)
	BillingToPastDue(ctx context.Context, arg db.BillingToPastDueParams) (int64, error)
	BillingToFrozen(ctx context.Context, arg db.BillingToFrozenParams) (int64, error)
	BillingToEnded(ctx context.Context, arg db.BillingToEndedParams) (int64, error)
	InsertBillingEvent(ctx context.Context, arg db.InsertBillingEventParams) (int64, error)
	GetAccountBilling(ctx context.Context, accountID int32) (db.GetAccountBillingRow, error)
	ListBillingWatched(ctx context.Context) ([]db.ListBillingWatchedRow, error)
	EnqueueWebhookEvent(ctx context.Context, arg db.EnqueueWebhookEventParams) (int64, error)
	StreamStore
}

// Job is the clock of billing. Once an hour it:
//
//   - moves an invoice account whose paid period has ended to past_due, with
//     a grace date plans.GraceDays ahead;
//   - moves a past-due account whose grace has run out to frozen, with a hold
//     date plans.HoldDays after the freeze;
//   - moves a frozen account whose hold has run out to ended, the only state
//     under which photos are deleted early, and so the only one that exists
//     only because this job wrote it;
//   - stops the streams of every account whose private service is off, and
//     starts them again for one that is back;
//   - tells accounts whose grace or hold is about to end.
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
	// Lost counts moves that matched no row: the account changed between the
	// list and the update.
	Lost int
	// Failed counts accounts a pass could not finish (a database error).
	Failed  int
	Streams StreamResult
	Notices int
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

// RunOnce is one pass.
func (j *Job) RunOnce(ctx context.Context) Result {
	var res Result
	now := j.now()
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
	for _, a := range watched {
		if ctx.Err() != nil {
			return res
		}
		svc := Columns{HasAccount: true, Plan: a.Plan, PhotoRetention: a.PhotoRetention, Status: a.BillingStatus,
			GraceEndsAt: a.GraceEndsAt, Override: a.ServiceOverride, OverrideUntil: a.ServiceOverrideUntil}.Resolve(now)
		s := SyncStreams(ctx, j.Store, j.Streams, a.AccountID, svc.PrivateOn, a.StreamsStoppedAt, now)
		res.Streams.Stopped += s.Stopped
		res.Streams.Started += s.Started
		res.Streams.Failed += s.Failed
		j.endingSoon(ctx, a, svc, now, &res)
	}
	if res != (Result{}) {
		slog.Info("billing pass", "to_past_due", res.ToPastDue, "to_frozen", res.ToFrozen, "to_ended", res.ToEnded,
			"lost", res.Lost, "failed", res.Failed, "streams_stopped", res.Streams.Stopped,
			"streams_started", res.Streams.Started, "streams_failed", res.Streams.Failed, "notices", res.Notices)
	}
	return res
}

// move takes one account one step.
func (j *Job) move(ctx context.Context, a db.ListBillingDueRow, now time.Time, res *Result) {
	var (
		to     string
		detail = map[string]any{}
		notice string
	)
	tx := j.Tx
	if tx == nil {
		tx = func(ctx context.Context, fn func(q Store) error) error { return fn(j.Store) }
	}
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
