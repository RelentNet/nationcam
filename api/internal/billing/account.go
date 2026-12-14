// Package billing moves accounts between billing states and carries out what
// a state means outside the database (DAN-627): the hourly job, stopping and
// starting a frozen account's streams, the ledger and the notices.
//
// What a state gives is not decided here. That is plans.Resolve, the one
// function every reader asks; this package only turns database rows into its
// input and acts on its answer.
package billing

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
)

// EventChanged is the webhook event sent when an account's billing state
// changes. data is {state, plan, camera_seats}.
const EventChanged = "account.billing_changed"

// Who wrote a ledger row.
const (
	ProviderStaff = "staff"
	ProviderJob   = "job"
)

// Ledger kinds this step writes.
const (
	KindStateChanged = "state.changed"
	KindOverrideSet  = "override.set"
	// KindOverrideEnded: an "active" override ran out and the job cleared it,
	// restarting the grace or the hold. detail has the new date.
	KindOverrideEnded = "override.ended"
	KindUpdated       = "billing.updated"
	// KindSeatsOver: the job first saw the account with more private cameras
	// in service than it pays for; detail has both numbers and when the
	// newest ones stop. KindSeatsWithin: it is back within its seats.
	KindSeatsOver   = "seats.over"
	KindSeatsWithin = "seats.within"
	KindNotice      = "notice." // + the notice's kind
)

// Columns are the account columns plans.Resolve reads, as the queries return
// them. Every reader's row is turned into this and nothing else, so no reader
// can read the state table differently.
type Columns struct {
	// HasAccount is false for a camera with no account; the rest is then
	// ignored.
	HasAccount     bool
	Plan           pgtype.Text
	PhotoRetention pgtype.Text
	Status         string
	GraceEndsAt    pgtype.Timestamptz
	Override       pgtype.Text
	OverrideUntil  pgtype.Timestamptz
}

// Account is the columns as plans.Resolve takes them.
func (c Columns) Account() plans.Account {
	a := plans.Account{HasAccount: c.HasAccount, Status: c.Status, Override: c.Override.String}
	if c.Plan.Valid {
		a.Plan = &c.Plan.String
	}
	if c.PhotoRetention.Valid {
		a.RetentionOverride = &c.PhotoRetention.String
	}
	if c.GraceEndsAt.Valid {
		a.GraceEndsAt = &c.GraceEndsAt.Time
	}
	if !c.Override.Valid {
		a.Override = ""
	}
	if c.OverrideUntil.Valid {
		a.OverrideUntil = &c.OverrideUntil.Time
	}
	return a
}

// Resolve is plans.Resolve on the columns.
func (c Columns) Resolve(now time.Time) plans.Service { return plans.Resolve(c.Account(), now) }

// What a member is told when a frozen account's service is refused.
const (
	// FrozenViewing answers a request to watch a private camera, or read its
	// photos, while its account's service is off.
	FrozenViewing = "this account's private cameras are off until its bill is paid; nothing has been deleted"
	// FrozenWrites answers adding a camera or a location, or resuming a
	// private camera, while the account's service is off.
	FrozenWrites = plans.RefuseFrozen
)

// CreationOf is what an account may add right now, and how what it adds is
// stored: plans.Creating on the row GetAccountPlan returns. base is the fixed
// camera limit of an account that has no number of cameras paid for.
func CreationOf(r PlanRow, base plans.Limits, now time.Time) plans.Creation {
	c := plans.Creating(OfPlan(r).Account(), r.Personal, r.CameraSeats, base, now).
		WithSeats(r.BillingStatus, r.Personal, r.CameraSeats, int(r.SeatCameras))
	c.AlwaysReview = r.AlwaysReview
	return c
}

// SeatsOfBilling is where an account stands against the cameras it pays for,
// from its billing row.
func SeatsOfBilling(r db.GetAccountBillingRow) plans.Seats {
	return plans.SeatsOf(r.BillingStatus, r.Personal, r.CameraSeats, int(r.SeatCameras))
}

// BlockStore is where the review blocks are read. *db.Queries satisfies it.
type BlockStore interface {
	GetReviewBlock(ctx context.Context, arg db.GetReviewBlockParams) (db.AccountReviewBlock, error)
}

// Block kinds (account_review_blocks.kind).
const (
	BlockCamera   = "camera"
	BlockLocation = "location"
)

// Reviewed is the last word on how something an account adds is stored: a
// row that would go live without a review is held for one when staff turned
// the same thing down on this account before (a camera by its source
// address, a location by its name). Both create paths, /v1 and /me, call it
// with the row plans.Creation gave them. key is plans.SourceKey or
// plans.LocationKey; an empty key matches nothing.
func Reviewed(ctx context.Context, q BlockStore, accountID int32, kind, key string, row plans.Row) (plans.Row, error) {
	if !row.AutoApproved || key == "" {
		return row, nil
	}
	b, err := q.GetReviewBlock(ctx, db.GetReviewBlockParams{AccountID: accountID, Kind: kind, MatchKey: key})
	if errors.Is(err, pgx.ErrNoRows) {
		return row, nil
	}
	if err != nil {
		return row, err
	}
	return row.Held(plans.BlockReason(kind, b.Note, b.CreatedAt)), nil
}

// OfPlan is the row GetAccountPlan returns as Resolve's input.
func OfPlan(r PlanRow) Columns {
	return Columns{HasAccount: true, Plan: r.Plan, PhotoRetention: r.PhotoRetention, Status: r.BillingStatus,
		GraceEndsAt: r.GraceEndsAt, Override: r.ServiceOverride, OverrideUntil: r.ServiceOverrideUntil}
}

// PlanRow is db.GetAccountPlanRow.
type PlanRow = db.GetAccountPlanRow

// OverrideEnded is the rule for the end of an "active" staff override: the
// time an account was held active does not count against the clock it was on.
// For an account whose status is past_due it returns the grace date, and for
// a frozen one the hold date, that the account has from then on: the full
// length from `ended` (when the override stopped applying), or the date it
// already had when that is later. ok is false for any other status, which has
// no clock.
//
// The job calls it for an override that ran out by its date, and the staff
// edit for one cleared (or replaced by a freeze) by hand; a "frozen" override
// held nothing active and restarts nothing.
func OverrideEnded(status string, ended time.Time, grace, hold pgtype.Timestamptz) (field string, date time.Time, ok bool) {
	later := func(restart time.Time, cur pgtype.Timestamptz) time.Time {
		if cur.Valid && cur.Time.After(restart) {
			return cur.Time
		}
		return restart
	}
	switch status {
	case plans.StatusPastDue:
		return "grace_ends_at", later(plans.GraceEnd(ended), grace), true
	case plans.StatusFrozen:
		return "hold_ends_at", later(plans.HoldEnd(ended), hold), true
	}
	return "", time.Time{}, false
}
