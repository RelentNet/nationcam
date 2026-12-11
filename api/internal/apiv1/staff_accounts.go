package apiv1

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
)

// StaffAccount is an account as NationCam staff see it.
type StaffAccount struct {
	ID              int32     `json:"id"`
	Name            string    `json:"name"`
	Personal        bool      `json:"personal" doc:"A person's own account; it cannot be renamed or deleted"`
	PersonalOwnerID string    `json:"personal_owner_id,omitempty" doc:"The person a personal account belongs to"`
	APIAccess       bool      `json:"api_access" doc:"Whether the account may hold API tokens"`
	MemberCount     int32     `json:"member_count"`
	LocationCount   int32     `json:"location_count"`
	CameraCount     int32     `json:"camera_count"`
	CreatedBy       string    `json:"created_by"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

func staffAccount(r db.ListAccountsStaffV1Row) StaffAccount {
	return StaffAccount{
		ID: r.AccountID, Name: r.Name, Personal: r.PersonalOwnerID.Valid, PersonalOwnerID: r.PersonalOwnerID.String,
		APIAccess: r.ApiAccess, MemberCount: r.MemberCount, LocationCount: r.SublocationCount, CameraCount: r.VideoCount,
		CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt.UTC(), UpdatedAt: r.UpdatedAt.UTC(),
	}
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

type renameStaffAccountInput struct {
	AccountID int32 `path:"account_id" minimum:"1" doc:"The account"`
	Body      struct {
		Name string `json:"name" minLength:"1" maxLength:"120"`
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
		"Every account, personal ones included, oldest first, with how many members, locations and cameras each has."),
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

	huma.Register(api, staffOp("rename-account", http.MethodPatch, "/staff/accounts/{account_id}", "Rename an account",
		"A personal account cannot be renamed (409): every screen shows it as \"Personal\"."),
		func(ctx context.Context, in *renameStaffAccountInput) (*staffAccountOutput, error) {
			name := strings.TrimSpace(in.Body.Name)
			if name == "" {
				return nil, invalid(ctx, "body.name", "must not be blank")
			}
			cur, err := store.GetAccountV1(ctx, in.AccountID)
			switch {
			case isNotFound(err):
				return nil, fail(ctx, http.StatusNotFound, "account not found")
			case err != nil:
				return nil, fail(ctx, http.StatusInternalServerError, "account lookup failed", err)
			case cur.Personal:
				return nil, fail(ctx, http.StatusConflict, `a personal account cannot be renamed: it is shown as "Personal" to its user`)
			}
			n, err := store.RenameAccount(ctx, db.RenameAccountParams{AccountID: in.AccountID, Name: name})
			if err != nil {
				return nil, fail(ctx, http.StatusInternalServerError, "account update failed", err)
			}
			if n == 0 {
				return nil, fail(ctx, http.StatusNotFound, "account not found")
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
