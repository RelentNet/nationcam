package apiv1

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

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
	PhotoRetention         string `json:"photo_retention" enum:"standard,project_plus_1y,3y,permanent,unknown" doc:"How long the account's photos are kept: photo_retention_override if set, else the plan's rule, else standard. unknown: a plan or rule this server does not know, under which nothing is deleted"`
	PhotoRetentionOverride string `json:"photo_retention_override,omitempty" enum:"standard,project_plus_1y,3y,permanent" doc:"A rule set for this account in place of its plan's; absent when it follows the plan"`
	ProjectEndDate         string `json:"project_end_date,omitempty" format:"date" doc:"The day the account's project ends, as YYYY-MM-DD; absent while it is running. A location's own date wins for its cameras" example:"2027-03-31"`
	FastestCaptureMinutes  int    `json:"fastest_capture_minutes" doc:"The shortest time between two photos the plan allows, in minutes; 15 with no plan"`

	MemberCount   int32     `json:"member_count"`
	LocationCount int32     `json:"location_count"`
	CameraCount   int32     `json:"camera_count"`
	CreatedBy     string    `json:"created_by"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

func staffAccount(r db.ListAccountsStaffV1Row) StaffAccount {
	spec := plans.For(true, textPtr(r.Plan), textPtr(r.PhotoRetention))
	return StaffAccount{
		ID: r.AccountID, Name: r.Name, Personal: r.PersonalOwnerID.Valid, PersonalOwnerID: r.PersonalOwnerID.String,
		APIAccess: r.ApiAccess,
		Plan:      r.Plan.String, PhotoRetention: spec.Retention, PhotoRetentionOverride: r.PhotoRetention.String,
		ProjectEndDate: dateString(r.ProjectEndDate), FastestCaptureMinutes: spec.FastestCaptureMinutes,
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

type staffAccountsOutput struct {
	Body struct {
		Data       []StaffAccount `json:"data"`
		NextCursor string         `json:"next_cursor,omitempty" doc:"Pass as cursor to get the next page; absent on the last page"`
	}
}

type staffAccountOutput struct{ Body StaffAccount }

type createStaffAccountInput struct {
	Body struct {
		Name        string `json:"name" minLength:"1" maxLength:"120"`
		AdminUserID string `json:"admin_user_id,omitempty" maxLength:"200" doc:"The account's first admin, as the sign-in system identifies them. Left out: the caller, who can invite the customer and then leave"`
	}
}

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
		return &staffAccountOutput{Body: staffAccount(rows[0])}, nil
	}

	huma.Register(api, staffOp("list-all-accounts", http.MethodGet, "/staff/accounts", "List every account",
		"Every account, personal ones included, oldest first, with its plan, how long its photos are kept, and how many members, locations and cameras it has."),
		func(ctx context.Context, in *staffListInput) (*staffAccountsOutput, error) {
			after, err := decodeCursor(ctx, in.Cursor)
			if err != nil {
				return nil, err
			}
			limit := in.Limit
			if limit == 0 {
				limit = defaultPageSize
			}
			rows, err := store.ListAccountsStaffV1(ctx, db.ListAccountsStaffV1Params{AfterID: after, RowLimit: int32(limit) + 1})
			if err != nil {
				return nil, fail(ctx, http.StatusInternalServerError, "account list failed", err)
			}
			out := &staffAccountsOutput{}
			if len(rows) > limit {
				rows = rows[:limit]
				out.Body.NextCursor = encodeCursor(rows[limit-1].AccountID)
			}
			out.Body.Data = make([]StaffAccount, len(rows))
			for i, r := range rows {
				out.Body.Data[i] = staffAccount(r)
			}
			return out, nil
		})

	create := staffOp("create-account", http.MethodPost, "/staff/accounts", "Create an account",
		"A shared account for a customer's team. It starts with one admin member.")
	create.DefaultStatus = http.StatusCreated
	huma.Register(api, create, func(ctx context.Context, in *createStaffAccountInput) (*staffAccountOutput, error) {
		name := strings.TrimSpace(in.Body.Name)
		if name == "" {
			return nil, invalid(ctx, "body.name", "must not be blank")
		}
		who := caller(ctx).UserID
		admin := strings.TrimSpace(in.Body.AdminUserID)
		if admin == "" {
			admin = who
		}
		var id int32
		err := d.Tx(ctx, func(q Store) error {
			var err error
			if id, err = q.CreateAccount(ctx, db.CreateAccountParams{Name: name, CreatedBy: who}); err != nil {
				return err
			}
			return q.AddAccountMember(ctx, db.AddAccountMemberParams{AccountID: id, UserID: admin, Role: "admin", AllCameras: true})
		})
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "account insert failed", err)
		}
		return one(ctx, id)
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
