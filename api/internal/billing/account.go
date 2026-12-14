// Package billing moves accounts between billing states and carries out what
// a state means outside the database (DAN-627): the hourly job, stopping and
// starting a frozen account's streams, the ledger and the notices.
//
// What a state gives is not decided here. That is plans.Resolve, the one
// function every reader asks; this package only turns database rows into its
// input and acts on its answer.
package billing

import (
	"time"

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
	KindUpdated      = "billing.updated"
	KindNotice       = "notice." // + the notice's kind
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
	FrozenWrites = "this account cannot add or resume cameras until its bill is paid"
)

// OfPlan is the row GetAccountPlan returns as Resolve's input.
func OfPlan(r PlanRow) Columns {
	return Columns{HasAccount: true, Plan: r.Plan, PhotoRetention: r.PhotoRetention, Status: r.BillingStatus,
		GraceEndsAt: r.GraceEndsAt, Override: r.ServiceOverride, OverrideUntil: r.ServiceOverrideUntil}
}

// PlanRow is db.GetAccountPlanRow.
type PlanRow = db.GetAccountPlanRow
