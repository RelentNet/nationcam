package apiv1

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/brandon-relentnet/nationcam/api/internal/billing"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
)

// StaffAccount is an account as NationCam staff see it.
type StaffAccount struct {
	ID              int32  `json:"id"`
	Name            string `json:"name"`
	Personal        bool   `json:"personal" doc:"A person's own account; it cannot be renamed or deleted"`
	PersonalOwnerID string `json:"personal_owner_id,omitempty" doc:"The person a personal account belongs to"`
	APIAccess       bool   `json:"api_access" doc:"Whether the account may hold API tokens"`

	Plan                   string `json:"plan,omitempty" enum:"essential,pro,premium" doc:"The plan the account is on; absent with none. See the list of plans"`
	PhotoRetention         string `json:"photo_retention" enum:"standard,project_plus_1y,3y,permanent,hold,unknown" doc:"How long the account's photos are kept right now: photo_retention_override if set, else the plan's rule, else standard. hold: the account is frozen for non-payment and every photo is kept until it is paid or the hold ends. unknown: a plan or rule this server does not know, under which nothing is deleted"`
	PhotoRetentionOverride string `json:"photo_retention_override,omitempty" enum:"standard,project_plus_1y,3y,permanent" doc:"A rule set for this account in place of its plan's; absent when it follows the plan"`
	ProjectEndDate         string `json:"project_end_date,omitempty" format:"date" doc:"The day the account's project ends, as YYYY-MM-DD; absent while it is running. A location's own date wins for its cameras" example:"2027-03-31"`
	FastestCaptureMinutes  int    `json:"fastest_capture_minutes" doc:"The shortest time between two photos the account is entitled to right now, in minutes; 15 with no plan or while it is not in service"`

	BillingState  string     `json:"billing_state" enum:"exempt,unpaid,active,past_due,frozen,ended,unknown" doc:"What the account gets right now: its billing status, or what a lapsed grace or a staff override makes of it. exempt: not billed here"`
	BillingSource string     `json:"billing_source,omitempty" enum:"stripe,invoice" doc:"Who moves the status; absent when no one does"`
	CameraSeats   *int32     `json:"camera_seats,omitempty" doc:"Cameras paid for; absent when not set"`
	PaidThrough   *time.Time `json:"paid_through,omitempty" doc:"The end of the period paid for; absent when open-ended"`
	GraceEndsAt   *time.Time `json:"grace_ends_at,omitempty" doc:"When a past_due account's private cameras stop"`
	HoldEndsAt    *time.Time `json:"hold_ends_at,omitempty" doc:"Until when a frozen account's photos are all kept"`

	OverSeats      bool       `json:"over_seats" doc:"true while the account has more private cameras in service than it pays for (camera_seats). See over_seats in its billing"`
	SeatCameras    int32      `json:"seat_cameras" doc:"Private cameras in service: what counts against camera_seats"`
	OverSeatsSince *time.Time `json:"over_seats_since,omitempty" doc:"When the account was first seen over its seats; 14 days later its newest private cameras beyond the seats are stopped. Absent when it is within them"`
	AlwaysReview   bool       `json:"always_review" doc:"true when everything the account adds is reviewed, whatever it pays for"`

	MemberCount   int32     `json:"member_count"`
	LocationCount int32     `json:"location_count"`
	CameraCount   int32     `json:"camera_count"`
	CreatedBy     string    `json:"created_by"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// staffAccountService is what the account gets right now.
func (d Deps) staffAccountService(r db.ListAccountsStaffV1Row) plans.Service {
	return billing.Columns{HasAccount: true, Plan: r.Plan, PhotoRetention: r.PhotoRetention, Status: r.BillingStatus,
		GraceEndsAt: r.GraceEndsAt, Override: r.ServiceOverride, OverrideUntil: r.ServiceOverrideUntil}.Resolve(d.now())
}

// staffAccountSeats is where the account stands against the cameras it pays
// for.
func staffAccountSeats(r db.ListAccountsStaffV1Row) plans.Seats {
	return plans.SeatsOf(r.BillingStatus, r.PersonalOwnerID.Valid, r.CameraSeats, int(r.SeatCameras))
}

func (d Deps) staffAccount(r db.ListAccountsStaffV1Row) StaffAccount {
	svc := d.staffAccountService(r)
	spec := svc.Spec
	over := staffAccountSeats(r).Over()
	var since *time.Time
	if over {
		since = timePtr(r.OverSeatsSince)
	}
	return StaffAccount{
		OverSeats: over, SeatCameras: r.SeatCameras, OverSeatsSince: since, AlwaysReview: r.AlwaysReview,
		ID: r.AccountID, Name: r.Name, Personal: r.PersonalOwnerID.Valid, PersonalOwnerID: r.PersonalOwnerID.String,
		APIAccess: r.ApiAccess,
		Plan:      r.Plan.String, PhotoRetention: spec.Retention, PhotoRetentionOverride: r.PhotoRetention.String,
		ProjectEndDate: dateString(r.ProjectEndDate), FastestCaptureMinutes: spec.FastestCaptureMinutes,
		BillingState: svc.State, BillingSource: r.BillingSource.String, CameraSeats: r.CameraSeats,
		PaidThrough: timePtr(r.PaidThrough), GraceEndsAt: timePtr(r.GraceEndsAt), HoldEndsAt: timePtr(r.HoldEndsAt),
		MemberCount: r.MemberCount, LocationCount: r.SublocationCount, CameraCount: r.VideoCount,
		CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt.UTC(), UpdatedAt: r.UpdatedAt.UTC(),
	}
}

// shorterRetention is the refusal of an edit that would keep photos for less
// time than now, sent without confirm_shorter_retention. The next retention
// pass (within the hour) deletes for good, so a slip must not get that far.
func shorterRetention(ctx context.Context, what string) error {
	return invalid(ctx, "body.confirm_shorter_retention",
		what+" would keep photos for less time than now, and the photos that no longer fit are deleted for good within the hour; send confirm_shorter_retention: true to go ahead")
}

func plural(n int32, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

type staffListInput struct {
	Limit  int    `query:"limit" minimum:"1" maximum:"200" default:"50" doc:"How many to return"`
	Cursor string `query:"cursor" doc:"The next_cursor of the previous page; leave out for the first page"`
}

type staffAccountsInput struct {
	Limit        int    `query:"limit" minimum:"1" maximum:"200" default:"50" doc:"How many to return"`
	Cursor       string `query:"cursor" doc:"The next_cursor of the previous page; leave out for the first page"`
	BillingState string `query:"billing_state" enum:"exempt,unpaid,active,past_due,frozen,ended,unknown" doc:"Only accounts in this billing state, as billing_state shows it"`
	OverSeats    bool   `query:"over_seats" doc:"true: only accounts that have more private cameras in service than they pay for"`
}

type staffAccountsOutput struct {
	Body struct {
		Data       []StaffAccount `json:"data"`
		NextCursor string         `json:"next_cursor,omitempty" doc:"Pass as cursor to get the next page; absent on the last page"`
	}
}

type staffAccountOutput struct{ Body StaffAccount }

// createAccountBilling starts a new account as one NationCam bills by
// invoice.
type createAccountBilling struct {
	Source      string     `json:"source" enum:"invoice" doc:"invoice: NationCam bills the account. The account starts active, and the hourly job follows paid_through from there"`
	CameraSeats *int32     `json:"camera_seats,omitempty" minimum:"1" maximum:"500" doc:"Cameras paid for: the account's camera limit, and the number of private cameras it may have in service"`
	PaidThrough *time.Time `json:"paid_through,omitempty" doc:"The end of the period paid for, in the future. Left out: open-ended, the account never lapses"`
}

type createStaffAccountInput struct {
	Body struct {
		Name        string                `json:"name" minLength:"1" maxLength:"120"`
		AdminUserID string                `json:"admin_user_id,omitempty" maxLength:"200" doc:"The account's first admin, as the sign-in system identifies them. Left out: the caller, who can invite the customer and then leave. Not with invite"`
		Plan        string                `json:"plan,omitempty" enum:"essential,pro,premium" doc:"The plan to put the account on. Left out: none"`
		Billing     *createAccountBilling `json:"billing,omitempty" doc:"Bill the account by invoice from the start. Left out: the account is not billed here (exempt)"`
		Invite      *MemberSelection      `json:"invite,omitempty" doc:"Make an invitation for the customer's first person instead of a first member: the account then starts with no member at all, and invite_token in the answer is the invitation. A new account has no cameras, so camera_ids must be empty"`
	}
}

// CreatedStaffAccount is the answer to creating an account: the account, and
// the invitation when one was asked for.
type CreatedStaffAccount struct {
	StaffAccount
	InviteToken     string     `json:"invite_token,omitempty" doc:"The invitation for the customer's first person. Shown only in this response: it is stored hashed, so a lost one cannot be shown again; make a new one with the account's invites. Absent when no invite was asked for"`
	InviteExpiresAt *time.Time `json:"invite_expires_at,omitempty" doc:"When the invitation stops working; absent without one"`
}

type createdStaffAccountOutput struct{ Body CreatedStaffAccount }

type updateStaffAccountInput struct {
	AccountID int32 `path:"account_id" minimum:"1" doc:"The account"`
	Body      struct {
		Name                    *string          `json:"name,omitempty" minLength:"1" maxLength:"120" doc:"A personal account cannot be renamed"`
		Plan                    optional[string] `json:"plan,omitempty" enum:"essential,pro,premium" doc:"The plan to put the account on; null takes it off its plan"`
		PhotoRetention          optional[string] `json:"photo_retention,omitempty" enum:"standard,project_plus_1y,3y,permanent" doc:"A photo retention rule for this account in place of its plan's; null goes back to following the plan"`
		ProjectEndDate          optional[string] `json:"project_end_date,omitempty" format:"date" doc:"The day the account's project ends, as YYYY-MM-DD; null clears it (the project is running)" example:"2027-03-31"`
		ConfirmShorterRetention bool             `json:"confirm_shorter_retention,omitempty" doc:"Needed when the change would keep photos for less time than now: photos that no longer fit are deleted for good within the hour"`
	}
}

func registerStaffAccounts(api huma.API, d Deps) {
	store := d.Store

	one := func(ctx context.Context, id int32) (*staffAccountOutput, error) {
		rows, err := store.ListAccountsStaffV1(ctx, db.ListAccountsStaffV1Params{AccountID: &id, RowLimit: 1})
		if err != nil || len(rows) == 0 {
			return nil, fail(ctx, http.StatusInternalServerError, "account lookup failed", err)
		}
		return &staffAccountOutput{Body: d.staffAccount(rows[0])}, nil
	}

	huma.Register(api, staffOp("list-all-accounts", http.MethodGet, "/staff/accounts", "List every account",
		"Every account, personal ones included, oldest first, with its plan, its billing state, how long its photos are kept, and how many members, locations and cameras it has. `billing_state` narrows the list to one state, for example `frozen` or `past_due`; `over_seats=true` to the accounts that have more private cameras in service than they pay for."),
		func(ctx context.Context, in *staffAccountsInput) (*staffAccountsOutput, error) {
			after, err := decodeCursor(ctx, in.Cursor)
			if err != nil {
				return nil, err
			}
			limit := in.Limit
			if limit == 0 {
				limit = defaultPageSize
			}
			// The state is plans.Resolve's answer, not a column, so the
			// filter is applied here: pages are read until one is full.
			var rows []db.ListAccountsStaffV1Row
			for len(rows) <= limit {
				page, err := store.ListAccountsStaffV1(ctx, db.ListAccountsStaffV1Params{AfterID: after, RowLimit: int32(limit) + 1})
				if err != nil {
					return nil, fail(ctx, http.StatusInternalServerError, "account list failed", err)
				}
				for _, r := range page {
					if (in.BillingState == "" || d.staffAccountService(r).State == in.BillingState) &&
						(!in.OverSeats || staffAccountSeats(r).Over()) {
						rows = append(rows, r)
					}
				}
				if len(page) <= limit {
					break
				}
				after = page[len(page)-1].AccountID
			}
			out := &staffAccountsOutput{}
			if len(rows) > limit {
				rows = rows[:limit]
				out.Body.NextCursor = encodeCursor(rows[limit-1].AccountID)
			}
			out.Body.Data = make([]StaffAccount, len(rows))
			for i, r := range rows {
				out.Body.Data[i] = d.staffAccount(r)
			}
			return out, nil
		})

	create := staffOp("create-account", http.MethodPost, "/staff/accounts", "Create an account",
		"A shared account for a customer's team. With only `name` (and `admin_user_id`) it starts with one admin member, no plan, and is not billed here.\n\n"+
			"A customer sold by NationCam is set up in this one call: `plan` puts the account on a plan, `billing: {source: \"invoice\", camera_seats?, paid_through?}` starts it active and billed by invoice (see the account's billing), "+
			"and `invite: {role, all_cameras?}` makes the invitation for the customer's first person. With `invite` the account starts with **no member**: NationCam staff never appear in the customer's member list, "+
			"and the person who accepts the invitation is its first member. `invite_token` is in this response only. Everything is written together or not at all.\n\n"+
			"422, naming the field: `admin_user_id` together with `invite`; `invite.camera_ids` (a new account has no cameras); `billing.paid_through` that is not in the future.")
	create.DefaultStatus = http.StatusCreated
	huma.Register(api, create, func(ctx context.Context, in *createStaffAccountInput) (*createdStaffAccountOutput, error) {
		b := in.Body
		name := strings.TrimSpace(b.Name)
		if name == "" {
			return nil, invalid(ctx, "body.name", "must not be blank")
		}
		who := caller(ctx).UserID
		admin := strings.TrimSpace(b.AdminUserID)
		if b.Invite != nil && admin != "" {
			return nil, invalid(ctx, "body.admin_user_id", "leave it out with invite: the account then starts with no member, and whoever accepts the invitation is the first")
		}
		if admin == "" {
			admin = who
		}
		if b.Plan != "" {
			if _, ok := plans.Lookup(b.Plan); !ok {
				return nil, invalid(ctx, "body.plan", "must be essential, pro or premium")
			}
		}
		now := d.now()
		if b.Billing != nil {
			if b.Billing.Source != "invoice" {
				return nil, invalid(ctx, "body.billing.source", `must be "invoice"`)
			}
			if b.Billing.PaidThrough != nil && !b.Billing.PaidThrough.After(now) {
				return nil, invalid(ctx, "body.billing.paid_through", "must be in the future; leave it out for an open-ended account")
			}
		}
		var inviteAll bool
		if b.Invite != nil {
			inviteAll = b.Invite.AllCameras == nil || *b.Invite.AllCameras
			if b.Invite.Role == "admin" && !inviteAll {
				return nil, invalid(ctx, "body.invite.all_cameras", "an admin always sees every camera")
			}
			if len(b.Invite.CameraIDs) > 0 {
				return nil, invalid(ctx, "body.invite.camera_ids", "a new account has no cameras to pick; leave it out and pick cameras for the member later")
			}
		}
		var token string
		var expires time.Time
		if b.Invite != nil {
			var raw [32]byte
			if _, err := rand.Read(raw[:]); err != nil {
				return nil, fail(ctx, http.StatusInternalServerError, "could not make an invite", err)
			}
			token = base64.RawURLEncoding.EncodeToString(raw[:])
			expires = time.Now().Add(inviteTTL)
		}

		var id int32
		err := d.Tx(ctx, func(q Store) error {
			var err error
			if id, err = q.CreateAccount(ctx, db.CreateAccountParams{Name: name, CreatedBy: who}); err != nil {
				return fail(ctx, http.StatusInternalServerError, "account insert failed", err)
			}
			if b.Plan != "" {
				if _, err := q.SetAccountPlan(ctx, db.SetAccountPlanParams{AccountID: id, Plan: pgText(b.Plan)}); err != nil {
					return fail(ctx, http.StatusInternalServerError, "account plan update failed", err)
				}
			}
			if b.Billing != nil {
				// The same edit staff make later on the account's billing,
				// from the state every new account starts in, so the columns
				// and the ledger row are the ones that edit would write.
				edit := &updateBillingInput{AccountID: id}
				active := plans.StatusActive
				edit.Body.Source = optional[string]{Sent: true, Value: "invoice"}
				edit.Body.Status = &active
				if b.Billing.CameraSeats != nil {
					edit.Body.CameraSeats = optional[int32]{Sent: true, Value: *b.Billing.CameraSeats}
				}
				if b.Billing.PaidThrough != nil {
					edit.Body.PaidThrough = optional[time.Time]{Sent: true, Value: *b.Billing.PaidThrough}
				}
				change, err := planBillingEdit(ctx, db.GetAccountBillingRow{AccountID: id, BillingStatus: plans.StatusExempt}, edit, who, now)
				if err != nil {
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
			}
			if b.Invite == nil {
				if err := q.AddAccountMember(ctx, db.AddAccountMemberParams{AccountID: id, UserID: admin, Role: "admin", AllCameras: true}); err != nil {
					return fail(ctx, http.StatusInternalServerError, "member insert failed", err)
				}
				return nil
			}
			if _, err := q.CreateInvite(ctx, db.CreateInviteParams{
				AccountID: id, TokenHash: hashInvite(token), Role: b.Invite.Role, AllCameras: inviteAll,
				VideoIds: []int32{}, CreatedBy: who, ExpiresAt: expires,
			}); err != nil {
				return fail(ctx, http.StatusInternalServerError, "invite insert failed", err)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		acct, err := one(ctx, id)
		if err != nil {
			return nil, err
		}
		out := &createdStaffAccountOutput{Body: CreatedStaffAccount{StaffAccount: acct.Body}}
		if b.Invite != nil {
			at := expires.UTC()
			out.Body.InviteToken, out.Body.InviteExpiresAt = token, &at
		}
		return out, nil
	})

	// The operation id stays rename-account: the AI connector's tool name is
	// made from it, and callers hold that name.
	huma.Register(api, staffOp("rename-account", http.MethodPatch, "/staff/accounts/{account_id}", "Rename an account, or set its plan and photo retention",
		"Changes the fields given; a field left out is left alone. `name` renames the account; a personal account cannot be renamed (409): every screen shows it as \"Personal\". "+
			"`plan` puts the account on a plan (null: none), `photo_retention` sets a rule in place of the plan's (null: follow the plan) and `project_end_date` says when its project ends (null: still running). "+
			"A change that would keep photos for less time than now is refused with 422 unless `confirm_shorter_retention` is true, because the photos that no longer fit are deleted for good within the hour."),
		func(ctx context.Context, in *updateStaffAccountInput) (*staffAccountOutput, error) {
			b := in.Body
			plansSent := b.Plan.Sent || b.PhotoRetention.Sent || b.ProjectEndDate.Sent
			if b.Name == nil && !plansSent {
				return nil, invalid(ctx, "body", "give at least one field to change")
			}
			var name string
			if b.Name != nil {
				if name = strings.TrimSpace(*b.Name); name == "" {
					return nil, invalid(ctx, "body.name", "must not be blank")
				}
			}
			if b.Plan.Sent && !b.Plan.Null {
				if _, ok := plans.Lookup(b.Plan.Value); !ok {
					return nil, invalid(ctx, "body.plan", "must be essential, pro or premium, or null for no plan")
				}
			}
			if b.PhotoRetention.Sent && !b.PhotoRetention.Null && !plans.ValidRetention(b.PhotoRetention.Value) {
				return nil, invalid(ctx, "body.photo_retention", "must be standard, project_plus_1y, 3y or permanent, or null to follow the plan")
			}
			end, err := parseDate(ctx, "body.project_end_date", b.ProjectEndDate)
			if err != nil {
				return nil, err
			}
			// The checks and the writes run in one transaction with the
			// account locked, so the rule compared against is the one replaced.
			err = d.Tx(ctx, func(q Store) error {
				if _, err := q.LockAccount(ctx, in.AccountID); isNotFound(err) {
					return fail(ctx, http.StatusNotFound, "account not found")
				} else if err != nil {
					return fail(ctx, http.StatusInternalServerError, "account lock failed", err)
				}
				if b.Name != nil {
					cur, err := q.GetAccountV1(ctx, in.AccountID)
					if err != nil {
						return fail(ctx, http.StatusInternalServerError, "account lookup failed", err)
					}
					if cur.Personal {
						return fail(ctx, http.StatusConflict, `a personal account cannot be renamed: it is shown as "Personal" to its user`)
					}
				}
				if plansSent {
					old, err := q.GetAccountPlan(ctx, in.AccountID)
					if err != nil {
						return fail(ctx, http.StatusInternalServerError, "account plan lookup failed", err)
					}
					next := db.SetAccountPlanParams{AccountID: in.AccountID, Plan: old.Plan, PhotoRetention: old.PhotoRetention, ProjectEndDate: old.ProjectEndDate}
					if b.Plan.Sent {
						next.Plan = pgText(b.Plan.Value)
					}
					if b.PhotoRetention.Sent {
						next.PhotoRetention = pgText(b.PhotoRetention.Value)
					}
					if b.ProjectEndDate.Sent {
						next.ProjectEndDate = end
					}
					was := plans.For(true, textPtr(old.Plan), textPtr(old.PhotoRetention)).Retention
					now := plans.For(true, textPtr(next.Plan), textPtr(next.PhotoRetention)).Retention
					if !b.ConfirmShorterRetention && plans.Shorter(was, datePtr(old.ProjectEndDate), now, datePtr(next.ProjectEndDate)) {
						what := "going from " + was + " to " + now
						if was == now {
							what = "an earlier project end date"
						}
						return shorterRetention(ctx, what)
					}
					if _, err := q.SetAccountPlan(ctx, next); err != nil {
						return fail(ctx, http.StatusInternalServerError, "account plan update failed", err)
					}
				}
				if b.Name != nil {
					if _, err := q.RenameAccount(ctx, db.RenameAccountParams{AccountID: in.AccountID, Name: name}); err != nil {
						return fail(ctx, http.StatusInternalServerError, "account update failed", err)
					}
				}
				return nil
			})
			if err != nil {
				return nil, err
			}
			return one(ctx, in.AccountID)
		})

	del := staffOp("delete-account", http.MethodDelete, "/staff/accounts/{account_id}", "Delete an account",
		"Removes an account with its members, their camera picks, its unused invitations, its tokens and its webhooks. "+
			"Refused with 409 while the account still owns a location or a camera (move or delete them first), and for a personal account. "+
			"No camera, location or stream is touched. This cannot be undone.")
	del.DefaultStatus = http.StatusNoContent
	huma.Register(api, del, func(ctx context.Context, in *accountPath) (*struct{}, error) {
		id := in.AccountID
		// The checks and the delete run in one transaction with the account
		// locked, so nothing can be added to it in between.
		return nil, d.Tx(ctx, func(q Store) error {
			if _, err := q.LockAccount(ctx, id); isNotFound(err) {
				return fail(ctx, http.StatusNotFound, "account not found")
			} else if err != nil {
				return fail(ctx, http.StatusInternalServerError, "account lock failed", err)
			}
			a, err := q.GetAccountV1(ctx, id)
			if err != nil {
				return fail(ctx, http.StatusInternalServerError, "account lookup failed", err)
			}
			if a.Personal {
				return fail(ctx, http.StatusConflict, "a personal account cannot be deleted: it belongs to its user and is created again the next time they add a location")
			}
			if a.SublocationCount > 0 || a.VideoCount > 0 {
				return fail(ctx, http.StatusConflict, "this account still owns "+plural(a.SublocationCount, "location")+" and "+plural(a.VideoCount, "camera")+
					"; move them to another account or delete them first")
			}
			if _, err := q.DeleteAccount(ctx, id); err != nil {
				return fail(ctx, http.StatusInternalServerError, "account delete failed", err)
			}
			return nil
		})
	})
}
