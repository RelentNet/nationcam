package apiv1

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/billing"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
)

// Billing state (DAN-627). What a state gives is plans.Resolve's answer and
// nothing here decides it: this file shows an account's billing, lets staff
// change it, and refuses what a frozen account cannot have.

const tagBilling = "Billing"

func (d Deps) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

// ── What an account gets, from the rows v1 already reads ─────────────

// cameraService is what a camera's account gets right now.
func (d Deps) cameraService(r db.ListCamerasV1Row) plans.Service {
	return billing.Columns{HasAccount: r.AccountID != nil, Plan: r.AccountPlan, Status: r.BillingStatus,
		GraceEndsAt: r.GraceEndsAt, Override: r.ServiceOverride, OverrideUntil: r.ServiceOverrideUntil}.Resolve(d.now())
}

func cameraPrivate(r db.ListCamerasV1Row) bool {
	return r.Visibility == "private" || r.SublocationVisibility == "private"
}

// cameraFrozen says whether a camera cannot be watched or photographed
// because of its account's billing: a private camera of an account whose
// service is off. A public camera is never frozen.
func (d Deps) cameraFrozen(r db.ListCamerasV1Row) bool {
	return cameraPrivate(r) && !d.cameraService(r).PrivateOn
}

// mediaAllowed is the check in front of every operation that serves a
// camera's still or archived frames. It runs after oneCamera, so the caller
// already may see the camera: the refusal (403, with the reason) tells them
// why its pictures stopped, and nothing they could not read on the camera
// itself (`service`). NationCam staff are not refused: they support the
// account. A token of the account is refused like its members.
func (d Deps) mediaAllowed(ctx context.Context, r db.ListCamerasV1Row) error {
	if caller(ctx).Admin || !d.cameraFrozen(r) {
		return nil
	}
	return fail(ctx, http.StatusForbidden, billing.FrozenViewing)
}

// accountInService is the check in front of adding a camera or a location to
// an account, and of resuming a private camera: refused with 403 while the
// account's service is off. Everything that reads, pauses or removes still
// works. Staff are not refused.
func (d Deps) accountInService(ctx context.Context, accountID int32) error {
	if caller(ctx).Admin {
		return nil
	}
	r, err := d.Store.GetAccountPlan(ctx, accountID)
	if isNotFound(err) {
		return nil
	}
	if err != nil {
		return fail(ctx, http.StatusInternalServerError, "account plan lookup failed", err)
	}
	if billing.OfPlan(r).Resolve(d.now()).PrivateOn {
		return nil
	}
	return fail(ctx, http.StatusForbidden, billing.FrozenWrites)
}

// ── Shapes ───────────────────────────────────────────────────────────

// AccountBillingSummary is the billing part of an account, as every member
// sees it.
type AccountBillingSummary struct {
	State       string     `json:"state" enum:"exempt,unpaid,active,past_due,frozen,ended,unknown" doc:"Where the account stands. exempt: not billed here; its plan alone decides. unpaid: no payment yet. active: paid. past_due: a payment is overdue and everything still works until grace_ends_at. frozen: private cameras cannot be watched and are not photographed; every photo is kept. ended: as frozen, and photos are now kept by the standard rule only. unknown: a state this server does not know, served as exempt"`
	GraceEndsAt *time.Time `json:"grace_ends_at,omitempty" doc:"When a past_due account's private cameras stop; absent otherwise"`
	HoldEndsAt  *time.Time `json:"hold_ends_at,omitempty" doc:"Until when a frozen account's photos are all kept; absent otherwise"`
}

// BillingOverride is staff's word over an account's status.
type BillingOverride struct {
	Mode  string     `json:"mode" enum:"active,frozen" doc:"active: served in full whatever the status. frozen: frozen whatever the status"`
	Until *time.Time `json:"until,omitempty" doc:"When it stops applying; absent: until staff clear it"`
	Note  string     `json:"note,omitempty" doc:"Why, for other staff. Only staff see it"`
}

// AccountBilling is an account's billing, as its members see it. A viewer
// gets state, plan, message and the two can_ flags; the rest is for the
// account's admins and NationCam staff.
type AccountBilling struct {
	State   string `json:"state" enum:"exempt,unpaid,active,past_due,frozen,ended,unknown" doc:"What the account gets right now: its status, or what a lapsed grace or a staff override makes of it. See the account's billing.state"`
	Plan    string `json:"plan,omitempty" enum:"essential,pro,premium" doc:"The plan the account is on; absent with none. A lapse does not take the plan away"`
	Message string `json:"message" doc:"The state in a sentence, for showing to a person"`
	// CanCheckout and CanManage are false until self-serve payment exists.
	CanCheckout bool `json:"can_checkout" doc:"Whether the caller can start a payment for this account here. Always false today"`
	CanManage   bool `json:"can_manage" doc:"Whether the caller can open the payment provider's own page for this account. Always false today"`

	Status            string           `json:"status,omitempty" enum:"exempt,unpaid,active,past_due,frozen,ended" doc:"The stored status. Differs from state when the grace has run out but the hourly job has not recorded the freeze yet, or under a staff override. Account admins and staff only"`
	Source            string           `json:"source,omitempty" enum:"stripe,invoice" doc:"Who moves the status: a card subscription, or NationCam by invoice. Absent when no one does. Account admins and staff only"`
	CameraSeats       *int32           `json:"camera_seats,omitempty" doc:"Cameras paid for; absent when not set. Account admins and staff only"`
	CamerasUsed       *int32           `json:"cameras_used,omitempty" doc:"Cameras the account has, in any status. Account admins and staff only"`
	PaidThrough       *time.Time       `json:"paid_through,omitempty" doc:"The end of the period paid for; absent when open-ended. Account admins and staff only"`
	GraceEndsAt       *time.Time       `json:"grace_ends_at,omitempty" doc:"When a past_due account's private cameras stop. Account admins and staff only"`
	FrozenAt          *time.Time       `json:"frozen_at,omitempty" doc:"When the account was frozen. Account admins and staff only"`
	HoldEndsAt        *time.Time       `json:"hold_ends_at,omitempty" doc:"Until when a frozen account's photos are all kept. Account admins and staff only"`
	CancelAtPeriodEnd *bool            `json:"cancel_at_period_end,omitempty" doc:"Whether the subscription ends when the paid period does. Account admins and staff only"`
	Override          *BillingOverride `json:"override,omitempty" doc:"Set while NationCam staff are holding the account active or frozen; absent otherwise. Account admins and staff only"`
}

// StaffBilling is an account's billing as NationCam staff see it.
type StaffBilling struct {
	AccountBilling
	AccountID            int32      `json:"account_id"`
	StripeCustomerID     string     `json:"stripe_customer_id,omitempty" doc:"The payment provider's customer; absent without one"`
	StripeSubscriptionID string     `json:"stripe_subscription_id,omitempty" doc:"The payment provider's subscription; absent without one"`
	StreamsStoppedAt     *time.Time `json:"streams_stopped_at,omitempty" doc:"Set while a freeze is holding the account's private camera streams stopped; they are started again when the account is back in service"`
}

// BillingEvent is one row of an account's billing ledger.
type BillingEvent struct {
	ID         int64           `json:"id"`
	Provider   string          `json:"provider" enum:"stripe,staff,job" doc:"Who wrote it: the payment provider, a member of staff, or the hourly job"`
	Kind       string          `json:"kind" doc:"What happened: state.changed, override.set, billing.updated, or notice.<kind> for something the account was told" example:"state.changed"`
	FromStatus string          `json:"from_status,omitempty" doc:"The status before a state.changed"`
	ToStatus   string          `json:"to_status,omitempty" doc:"The status after a state.changed"`
	Detail     json.RawMessage `json:"detail" doc:"The dates and values that go with it, as an object"`
	Actor      string          `json:"actor,omitempty" doc:"The member of staff, or billing-job"`
	CreatedAt  time.Time       `json:"created_at"`
}

// billingSummary is the billing part of the account shape. The two dates are
// shown only while they mean something.
func billingSummary(r db.GetAccountPlanRow, now time.Time) AccountBillingSummary {
	svc := billing.OfPlan(r).Resolve(now)
	out := AccountBillingSummary{State: svc.State}
	if svc.State == plans.StatusPastDue {
		out.GraceEndsAt = timePtr(r.GraceEndsAt)
	}
	if svc.State == plans.StatusFrozen && r.BillingStatus == plans.StatusFrozen {
		out.HoldEndsAt = timePtr(r.HoldEndsAt)
	}
	return out
}

// billingMessage is the state in a sentence.
func billingMessage(svc plans.Service, r db.GetAccountBillingRow) string {
	day := func(t pgtype.Timestamptz) string { return t.Time.UTC().Format("2 January 2006") }
	switch svc.State {
	case plans.StatusActive:
		return "This account is paid up."
	case plans.StatusPastDue:
		if r.GraceEndsAt.Valid {
			return "A payment is overdue. Everything keeps working until " + day(r.GraceEndsAt) + "; after that, private cameras stop until the bill is paid."
		}
		return "A payment is overdue."
	case plans.StatusFrozen:
		msg := "This account is frozen: its private cameras cannot be watched and are not being photographed. Nothing has been deleted."
		if r.BillingStatus == plans.StatusFrozen && r.HoldEndsAt.Valid {
			msg += " Every photo is kept until " + day(r.HoldEndsAt) + "; paying the bill brings everything back."
		}
		return msg
	case plans.StatusEnded:
		return "This account has ended: its private cameras are off and its photos are now kept by the standard rule only."
	case plans.StatusUnpaid:
		return "This account has not been paid for yet: its private cameras are off."
	}
	return "This account is not billed here."
}

func (d Deps) accountBilling(r db.GetAccountBillingRow, full bool) AccountBilling {
	svc := billing.ColumnsOf(r).Resolve(d.now())
	out := AccountBilling{State: svc.State, Message: billingMessage(svc, r)}
	if _, ok := plans.Lookup(r.Plan.String); ok {
		out.Plan = r.Plan.String
	}
	if !full {
		return out
	}
	used, cancel := r.CamerasUsed, r.CancelAtPeriodEnd
	out.Status, out.Source = r.BillingStatus, r.BillingSource.String
	out.CameraSeats, out.CamerasUsed, out.CancelAtPeriodEnd = r.CameraSeats, &used, &cancel
	out.PaidThrough, out.GraceEndsAt = timePtr(r.PaidThrough), timePtr(r.GraceEndsAt)
	out.FrozenAt, out.HoldEndsAt = timePtr(r.FrozenAt), timePtr(r.HoldEndsAt)
	if r.ServiceOverride.Valid {
		out.Override = &BillingOverride{Mode: r.ServiceOverride.String, Until: timePtr(r.ServiceOverrideUntil)}
	}
	return out
}

func (d Deps) staffBilling(r db.GetAccountBillingRow) StaffBilling {
	out := StaffBilling{AccountBilling: d.accountBilling(r, true), AccountID: r.AccountID,
		StripeCustomerID: r.StripeCustomerID.String, StripeSubscriptionID: r.StripeSubscriptionID.String,
		StreamsStoppedAt: timePtr(r.StreamsStoppedAt)}
	if out.Override != nil {
		out.Override.Note = r.ServiceOverrideNote
	}
	return out
}

// ── Inputs and outputs ───────────────────────────────────────────────

type accountBillingOutput struct{ Body AccountBilling }
type staffBillingOutput struct{ Body StaffBilling }

type billingOverrideInput struct {
	Mode  optional[string]    `json:"mode,omitempty" enum:"active,frozen" doc:"active: serve the account in full whatever its status. frozen: freeze it whatever its status. null clears the override"`
	Until optional[time.Time] `json:"until,omitempty" doc:"When the override stops applying, in the future; null or left out with a new mode: until staff clear it"`
	Note  *string             `json:"note,omitempty" maxLength:"500" doc:"Why, for other staff"`
}

type updateBillingInput struct {
	AccountID int32 `path:"account_id" minimum:"1" doc:"The account"`
	Body      struct {
		Source      optional[string]      `json:"source,omitempty" enum:"invoice" doc:"invoice: NationCam bills the account and the hourly job follows paid_through. null: no one moves the status (only for exempt and unpaid)"`
		Status      *string               `json:"status,omitempty" enum:"exempt,unpaid,active,past_due,frozen,ended" doc:"The status to put the account in. active restores service at once"`
		CameraSeats optional[int32]       `json:"camera_seats,omitempty" minimum:"1" maximum:"500" doc:"Cameras paid for; null clears it. Recorded only: it is not yet a limit"`
		PaidThrough optional[time.Time]   `json:"paid_through,omitempty" doc:"The end of the period paid for; null: open-ended, the account never lapses. Moving it into the future on an account that is past due, frozen or ended records the payment and makes it active"`
		GraceEndsAt optional[time.Time]   `json:"grace_ends_at,omitempty" doc:"When a past_due account's private cameras stop. Left out when moving to past_due: 14 days from now"`
		HoldEndsAt  optional[time.Time]   `json:"hold_ends_at,omitempty" doc:"Until when a frozen account's photos are all kept. Left out when moving to frozen: 90 days from now"`
		Override    *billingOverrideInput `json:"override,omitempty" doc:"Hold the account active or frozen whatever its status says"`
	}
}

type billingEventsInput struct {
	AccountID int32  `path:"account_id" minimum:"1" doc:"The account"`
	Limit     int    `query:"limit" minimum:"1" maximum:"200" default:"50" doc:"How many to return"`
	Cursor    string `query:"cursor" doc:"The next_cursor of the previous page; leave out for the first page"`
}

type billingEventsOutput struct {
	Body struct {
		Data       []BillingEvent `json:"data"`
		NextCursor string         `json:"next_cursor,omitempty" doc:"Pass as cursor to get the next page; absent on the last page"`
	}
}

// billingOp is an operation of an account's own billing: for a signed-in
// member, never a token (billing is not something a script is given).
func billingOp(id, method, path, summary, description string) huma.Operation {
	return huma.Operation{
		OperationID: id, Method: method, Path: path, Summary: summary, Description: description,
		Tags:     []string{tagBilling},
		Security: requires(),
		Metadata: map[string]any{"session_only": true},
	}
}

// staffBillingOp is staffOp filed under Billing.
func staffBillingOp(id, method, path, summary, description string) huma.Operation {
	op := staffOp(id, method, path, summary, description)
	op.Tags = []string{tagBilling}
	return op
}

func encodeCursor64(id int64) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(id, 10)))
}

func decodeCursor64(ctx context.Context, cursor string) (int64, error) {
	if cursor == "" {
		return 0, nil
	}
	if b, err := base64.RawURLEncoding.DecodeString(cursor); err == nil {
		if n, err := strconv.ParseInt(string(b), 10, 64); err == nil && n > 0 {
			return n, nil
		}
	}
	return 0, fail(ctx, http.StatusBadRequest, "cursor is not one this API issued")
}

// ── The staff edit ───────────────────────────────────────────────────

func billed(status string) bool {
	switch status {
	case plans.StatusActive, plans.StatusPastDue, plans.StatusFrozen, plans.StatusEnded:
		return true
	}
	return false
}

func sameTime(a, b pgtype.Timestamptz) bool {
	return a.Valid == b.Valid && (!a.Valid || a.Time.Equal(b.Time))
}

func rfc(t pgtype.Timestamptz) any {
	if !t.Valid {
		return nil
	}
	return t.Time.UTC().Format(time.RFC3339)
}

// billingChange is what one staff edit does: the columns to write and the
// ledger rows that describe it.
type billingChange struct {
	next   db.SetAccountBillingParams
	events []db.InsertBillingEventParams
}

// planBillingEdit turns a staff edit into the columns to write, or the 409 /
// 422 that says why it cannot be made. It is the application-side statement
// of the table's CHECKs, so a refused combination names its field instead of
// surfacing as a constraint error.
func planBillingEdit(ctx context.Context, cur db.GetAccountBillingRow, in *updateBillingInput, who string, now time.Time) (billingChange, error) {
	b := in.Body
	var none billingChange
	if !b.Source.Sent && b.Status == nil && !b.CameraSeats.Sent && !b.PaidThrough.Sent && !b.GraceEndsAt.Sent && !b.HoldEndsAt.Sent && b.Override == nil {
		return none, invalid(ctx, "body", "give at least one field to change")
	}
	if cur.BillingSource.String == "stripe" && (b.Source.Sent || b.Status != nil) {
		return none, fail(ctx, http.StatusConflict, "this account is billed by card: its status follows the subscription. Use override to hold it active or frozen")
	}

	next := db.SetAccountBillingParams{
		AccountID: cur.AccountID, BillingStatus: cur.BillingStatus, BillingSource: cur.BillingSource,
		CameraSeats: cur.CameraSeats, PaidThrough: cur.PaidThrough, GraceEndsAt: cur.GraceEndsAt,
		FrozenAt: cur.FrozenAt, HoldEndsAt: cur.HoldEndsAt,
		ServiceOverride: cur.ServiceOverride, ServiceOverrideUntil: cur.ServiceOverrideUntil,
		ServiceOverrideNote: cur.ServiceOverrideNote,
	}
	if b.Source.Sent {
		next.BillingSource = pgText(b.Source.Value)
		if b.Source.Null {
			next.BillingSource = pgtype.Text{}
		}
	}
	if b.CameraSeats.Sent {
		next.CameraSeats = nil
		if !b.CameraSeats.Null {
			seats := b.CameraSeats.Value
			next.CameraSeats = &seats
		}
	}
	if b.PaidThrough.Sent {
		next.PaidThrough = pgtype.Timestamptz{}
		if !b.PaidThrough.Null {
			next.PaidThrough = pgtype.Timestamptz{Time: b.PaidThrough.Value, Valid: true}
		}
	}

	// The status: the one given, or active when a payment is recorded (the
	// paid period moved into the future, or made open-ended, on an invoice
	// account that had lapsed).
	status := cur.BillingStatus
	switch {
	case b.Status != nil:
		status = *b.Status
	case b.PaidThrough.Sent && next.BillingSource.String == "invoice" &&
		(cur.BillingStatus == plans.StatusPastDue || cur.BillingStatus == plans.StatusFrozen || cur.BillingStatus == plans.StatusEnded) &&
		(!next.PaidThrough.Valid || next.PaidThrough.Time.After(now)):
		status = plans.StatusActive
	}
	next.BillingStatus = status

	if billed(status) && !next.BillingSource.Valid {
		return none, invalid(ctx, "body.source", `a status of `+status+` needs someone to bill the account: send source "invoice"`)
	}
	if status == plans.StatusActive && next.BillingSource.String == "invoice" && next.PaidThrough.Valid && !next.PaidThrough.Time.After(now) {
		return none, invalid(ctx, "body.paid_through", "is in the past: an active account paid through then would go past due within the hour. Send a later date, or null for open-ended")
	}

	// The two dates belong to their states.
	switch status {
	case plans.StatusPastDue:
		switch {
		case b.GraceEndsAt.Sent && b.GraceEndsAt.Null:
			return none, invalid(ctx, "body.grace_ends_at", "a past_due account needs a grace date; leave it out for 14 days from now")
		case b.GraceEndsAt.Sent:
			next.GraceEndsAt = pgtype.Timestamptz{Time: b.GraceEndsAt.Value, Valid: true}
		case cur.BillingStatus != plans.StatusPastDue || !cur.GraceEndsAt.Valid:
			next.GraceEndsAt = pgtype.Timestamptz{Time: plans.GraceEnd(now), Valid: true}
		}
	default:
		if b.GraceEndsAt.Sent && !b.GraceEndsAt.Null {
			return none, invalid(ctx, "body.grace_ends_at", "only a past_due account has a grace date")
		}
		next.GraceEndsAt = pgtype.Timestamptz{}
	}
	switch status {
	case plans.StatusFrozen:
		if cur.BillingStatus != plans.StatusFrozen || !cur.FrozenAt.Valid {
			next.FrozenAt = pgtype.Timestamptz{Time: now, Valid: true}
		}
		switch {
		case b.HoldEndsAt.Sent && b.HoldEndsAt.Null:
			return none, invalid(ctx, "body.hold_ends_at", "a frozen account needs a hold date; leave it out for 90 days from now")
		case b.HoldEndsAt.Sent:
			next.HoldEndsAt = pgtype.Timestamptz{Time: b.HoldEndsAt.Value, Valid: true}
		case cur.BillingStatus != plans.StatusFrozen || !cur.HoldEndsAt.Valid:
			next.HoldEndsAt = pgtype.Timestamptz{Time: plans.HoldEnd(next.FrozenAt.Time), Valid: true}
		}
	case plans.StatusEnded:
		// The dates of the freeze it came from stay, as history.
		if b.HoldEndsAt.Sent {
			return none, invalid(ctx, "body.hold_ends_at", "only a frozen account has a hold date")
		}
	default:
		if b.HoldEndsAt.Sent && !b.HoldEndsAt.Null {
			return none, invalid(ctx, "body.hold_ends_at", "only a frozen account has a hold date")
		}
		next.FrozenAt, next.HoldEndsAt = pgtype.Timestamptz{}, pgtype.Timestamptz{}
	}

	if o := b.Override; o != nil {
		if !o.Mode.Sent && !o.Until.Sent && o.Note == nil {
			return none, invalid(ctx, "body.override", "give mode, until or note")
		}
		if o.Mode.Sent {
			next.ServiceOverrideUntil = pgtype.Timestamptz{} // a new override starts open-ended
			if o.Mode.Null {
				next.ServiceOverride, next.ServiceOverrideNote = pgtype.Text{}, ""
			} else {
				next.ServiceOverride = pgText(o.Mode.Value)
			}
		}
		if o.Until.Sent && !o.Until.Null {
			if !next.ServiceOverride.Valid {
				return none, invalid(ctx, "body.override.until", "there is no override to end; send mode with it")
			}
			if !o.Until.Value.After(now) {
				return none, invalid(ctx, "body.override.until", "must be in the future")
			}
			next.ServiceOverrideUntil = pgtype.Timestamptz{Time: o.Until.Value, Valid: true}
		} else if o.Until.Sent {
			next.ServiceOverrideUntil = pgtype.Timestamptz{}
		}
		if o.Note != nil {
			if !next.ServiceOverride.Valid && strings.TrimSpace(*o.Note) != "" {
				return none, invalid(ctx, "body.override.note", "there is no override to explain; send mode with it")
			}
			next.ServiceOverrideNote = strings.TrimSpace(*o.Note)
		}
	}

	// The ledger: one row per thing that changed.
	change := billingChange{next: next}
	add := func(kind string, from, to pgtype.Text, detail map[string]any) error {
		body, err := json.Marshal(detail)
		if err != nil {
			return fail(ctx, http.StatusInternalServerError, "billing event encoding failed", err)
		}
		change.events = append(change.events, db.InsertBillingEventParams{
			AccountID: &cur.AccountID, Provider: billing.ProviderStaff, Kind: kind,
			FromStatus: from, ToStatus: to, Detail: body, Actor: who,
		})
		return nil
	}
	fields := map[string]any{}
	if next.BillingSource != cur.BillingSource {
		fields["source"] = next.BillingSource.String
	}
	if (next.CameraSeats == nil) != (cur.CameraSeats == nil) || (next.CameraSeats != nil && *next.CameraSeats != *cur.CameraSeats) {
		fields["camera_seats"] = next.CameraSeats
	}
	if !sameTime(next.PaidThrough, cur.PaidThrough) {
		fields["paid_through"] = rfc(next.PaidThrough)
	}
	if !sameTime(next.GraceEndsAt, cur.GraceEndsAt) {
		fields["grace_ends_at"] = rfc(next.GraceEndsAt)
	}
	if !sameTime(next.HoldEndsAt, cur.HoldEndsAt) {
		fields["hold_ends_at"] = rfc(next.HoldEndsAt)
	}
	if status != cur.BillingStatus {
		if err := add(billing.KindStateChanged, pgText(cur.BillingStatus), pgText(status), fields); err != nil {
			return none, err
		}
	} else if len(fields) > 0 {
		if err := add(billing.KindUpdated, pgtype.Text{}, pgtype.Text{}, fields); err != nil {
			return none, err
		}
	}
	if next.ServiceOverride != cur.ServiceOverride || !sameTime(next.ServiceOverrideUntil, cur.ServiceOverrideUntil) || next.ServiceOverrideNote != cur.ServiceOverrideNote {
		var mode any
		if next.ServiceOverride.Valid {
			mode = next.ServiceOverride.String
		}
		if err := add(billing.KindOverrideSet, pgtype.Text{}, pgtype.Text{},
			map[string]any{"mode": mode, "until": rfc(next.ServiceOverrideUntil), "note": next.ServiceOverrideNote}); err != nil {
			return none, err
		}
	}
	return change, nil
}

// ── Operations ───────────────────────────────────────────────────────

func registerBilling(api huma.API, d Deps) {
	store := d.Store

	read := func(ctx context.Context, q Store, id int32) (db.GetAccountBillingRow, error) {
		r, err := q.GetAccountBilling(ctx, id)
		if isNotFound(err) {
			return r, fail(ctx, http.StatusNotFound, "account not found")
		}
		if err != nil {
			return r, fail(ctx, http.StatusInternalServerError, "account billing lookup failed", err)
		}
		return r, nil
	}

	huma.Register(api, billingOp("get-account-billing", http.MethodGet, "/accounts/{account_id}/billing", "See where an account stands with its payments",
		"Any member of the account can read `state`, `plan` and `message`: whether the account is in service, and why not if it is not. "+
			"The status, the dates, the seats and any staff override are shown to the account's admins and to NationCam staff only. "+
			"A token cannot call this."),
		func(ctx context.Context, in *accountPath) (*accountBillingOutput, error) {
			p := caller(ctx)
			if p.Kind != "session" {
				return nil, fail(ctx, http.StatusForbidden, "an account's billing is read by a signed-in member, not by a token")
			}
			access, err := accessTo(ctx, store, p, in.AccountID)
			if err != nil {
				return nil, fail(ctx, http.StatusInternalServerError, "membership lookup failed", err)
			}
			if access == accessNone {
				return nil, fail(ctx, http.StatusNotFound, "account not found")
			}
			r, err := read(ctx, store, in.AccountID)
			if err != nil {
				return nil, err
			}
			return &accountBillingOutput{Body: d.accountBilling(r, access == accessAdmin)}, nil
		})

	huma.Register(api, staffBillingOp("get-staff-account-billing", http.MethodGet, "/staff/accounts/{account_id}/billing", "See everything about an account's billing",
		"What the account's own admins see, plus the payment provider's ids, the override's note, and whether a freeze is holding the account's streams stopped."),
		func(ctx context.Context, in *accountPath) (*staffBillingOutput, error) {
			r, err := read(ctx, store, in.AccountID)
			if err != nil {
				return nil, err
			}
			return &staffBillingOutput{Body: d.staffBilling(r)}, nil
		})

	huma.Register(api, staffBillingOp("update-account-billing", http.MethodPatch, "/staff/accounts/{account_id}/billing", "Change an account's billing",
		"Changes the fields given; a field left out is left alone. Every change is written to the account's billing ledger with who made it.\n\n"+
			"- **Bill an account by invoice**: `source: \"invoice\"`, `status: \"active\"` and, for a fixed term, `paid_through`. The hourly job then moves it to `past_due` when the period ends (14 days of grace), to `frozen` after that (every photo kept for 90 days) and to `ended` after that.\n"+
			"- **Record a payment**: move `paid_through` forward (or send null for open-ended), or send `status: \"active\"`. An account that was past due, frozen or ended is back in service at once and its private camera streams are started again.\n"+
			"- **Hold an account active or frozen** whatever its status: `override: {mode, until?, note?}`; `mode: null` clears it. While an account is held active the hourly job does not move it.\n\n"+
			"409: `source` or `status` on an account billed by card (use `override`). 422, naming the field: a status of active, past_due, frozen or ended without a source; `grace_ends_at` on an account that is not past_due, or cleared on one that is; `hold_ends_at` likewise for frozen; an active account with `paid_through` in the past; an override `until` that is not in the future or has no mode."),
		func(ctx context.Context, in *updateBillingInput) (*staffBillingOutput, error) {
			now := d.now()
			var before, after db.GetAccountBillingRow
			var change billingChange
			err := d.Tx(ctx, func(q Store) error {
				if _, err := q.LockAccount(ctx, in.AccountID); isNotFound(err) {
					return fail(ctx, http.StatusNotFound, "account not found")
				} else if err != nil {
					return fail(ctx, http.StatusInternalServerError, "account lock failed", err)
				}
				var err error
				if before, err = read(ctx, q, in.AccountID); err != nil {
					return err
				}
				if change, err = planBillingEdit(ctx, before, in, caller(ctx).UserID, now); err != nil {
					return err
				}
				if _, err := q.SetAccountBilling(ctx, change.next); err != nil {
					return fail(ctx, http.StatusInternalServerError, "account billing update failed", err)
				}
				for _, e := range change.events {
					if _, err := q.InsertBillingEvent(ctx, e); err != nil {
						return fail(ctx, http.StatusInternalServerError, "billing event insert failed", err)
					}
				}
				after, err = read(ctx, q, in.AccountID)
				return err
			})
			if err != nil {
				return nil, err
			}

			// What the change means outside the row: streams, the account's
			// webhooks, and the notice. None of it can fail the edit, which
			// is already committed; the hourly job repeats the stream work.
			was, is := billing.ColumnsOf(before).Resolve(now), billing.ColumnsOf(after).Resolve(now)
			var streams billing.Streams
			if d.Streams != nil {
				streams = d.Streams
			}
			billing.SyncStreams(ctx, store, streams, in.AccountID, is.PrivateOn, after.StreamsStoppedAt, now)
			if was.State != is.State || before.BillingStatus != after.BillingStatus {
				billing.Changed(ctx, store, in.AccountID, now)
			}
			if d.Notifier != nil {
				switch {
				case !was.PrivateOn && is.PrivateOn:
					d.Notifier.Notify(ctx, in.AccountID, billing.NoticeReactivated, map[string]any{"state": is.State})
				case was.PrivateOn && !is.PrivateOn:
					d.Notifier.Notify(ctx, in.AccountID, billing.NoticeFrozen, map[string]any{"state": is.State})
				}
			}
			if was.PrivateOn != is.PrivateOn {
				d.catalogChanged(ctx)
			}
			if after, err = read(ctx, store, in.AccountID); err != nil { // streams_stopped_at may have moved
				return nil, err
			}
			return &staffBillingOutput{Body: d.staffBilling(after)}, nil
		})

	huma.Register(api, staffBillingOp("list-account-billing-events", http.MethodGet, "/staff/accounts/{account_id}/billing/events", "List an account's billing ledger",
		"Everything billing did to the account, newest first: each change of status with who or what made it, each staff edit and override, and each notice the account was sent."),
		func(ctx context.Context, in *billingEventsInput) (*billingEventsOutput, error) {
			before, err := decodeCursor64(ctx, in.Cursor)
			if err != nil {
				return nil, err
			}
			if _, err := read(ctx, store, in.AccountID); err != nil {
				return nil, err
			}
			limit := in.Limit
			if limit == 0 {
				limit = defaultPageSize
			}
			rows, err := store.ListBillingEvents(ctx, db.ListBillingEventsParams{AccountID: in.AccountID, BeforeID: before, RowLimit: int32(limit) + 1})
			if err != nil {
				return nil, fail(ctx, http.StatusInternalServerError, "billing event list failed", err)
			}
			out := &billingEventsOutput{}
			if len(rows) > limit {
				rows = rows[:limit]
				out.Body.NextCursor = encodeCursor64(rows[limit-1].EventID)
			}
			out.Body.Data = make([]BillingEvent, len(rows))
			for i, r := range rows {
				detail := r.Detail
				if len(detail) == 0 {
					detail = json.RawMessage("{}")
				}
				out.Body.Data[i] = BillingEvent{ID: r.EventID, Provider: r.Provider, Kind: r.Kind,
					FromStatus: r.FromStatus.String, ToStatus: r.ToStatus.String, Detail: detail,
					Actor: r.Actor, CreatedAt: r.CreatedAt.UTC()}
			}
			return out, nil
		})
}
