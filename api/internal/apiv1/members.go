package apiv1

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
)

const (
	scopeReadMembers  = "read:members"
	scopeWriteMembers = "write:members"
)

// inviteTTL is how long an invite link stays valid.
const inviteTTL = 7 * 24 * time.Hour

// maxPickedCameras bounds a restricted viewer's camera list.
const maxPickedCameras = 100

// Bounds on the company accounts one person makes for themselves (DAN-627).
// Sign-up is open, so these are what stands between a script and a pile of
// accounts. Staff making accounts for customers are not bound by them.
const (
	// maxIdleCompanyAccounts: accounts the person made that were never paid
	// for (unpaid, or not billed and with no plan), at once.
	maxIdleCompanyAccounts = 3
	// companyAccountsPerDay: accounts the person made in any 24 hours.
	companyAccountsPerDay = 3
	// maxUnpaidInvites: invitations an account that has not been paid for may
	// have waiting at once.
	maxUnpaidInvites = 20
	// maxAccountName is the longest an account's name may be.
	maxAccountName = 120
)

// Account is an account as its members and tokens see it.
type Account struct {
	ID            int32  `json:"id"`
	Name          string `json:"name"`
	Personal      bool   `json:"personal" doc:"A person's own account, made for them the first time they add a location"`
	Role          string `json:"role,omitempty" enum:"admin,viewer" doc:"The signed-in person's role in it; absent for a token and for staff who are not members"`
	AllCameras    bool   `json:"all_cameras" doc:"Whether the caller sees every camera of the account; false only for a restricted viewer"`
	LocationCount int32  `json:"location_count"`
	CameraCount   int32  `json:"camera_count"`
	// Limits are plans.Creating's answer for the account.
	Limits *AccountLimits `json:"limits,omitempty" doc:"How many cameras the account may hold and add: the number its plan covers when it is billed for a number of cameras, otherwise the fixed limit. Absent when it has no bound"`
	Plan   *AccountPlan   `json:"plan,omitempty" doc:"The plan the account is on and what it gives; absent with no plan. Only NationCam staff change it"`
	// Billing is always there: an account nobody bills says exempt.
	Billing AccountBillingSummary `json:"billing" doc:"Where the account stands with its payments, and so whether its private cameras are in service"`
}

// AccountLimits bounds an account's cameras. Past either, adding a camera
// answers 429.
type AccountLimits struct {
	MaxCameras    int  `json:"max_cameras" doc:"Cameras at once, in any status; 0 for no bound"`
	CamerasPerDay int  `json:"cameras_per_day" doc:"Cameras added in any 24 hours; 0 for no bound"`
	FromPlan      bool `json:"from_plan" doc:"true when max_cameras is the number of cameras the account pays for, so paying for more raises it"`
}

// accountLimits is an account's Limits, or nil with no bound set.
func accountLimits(c plans.Creation) *AccountLimits {
	if c.Limits.MaxCameras == 0 && c.Limits.CamerasPerDay == 0 {
		return nil
	}
	return &AccountLimits{MaxCameras: c.Limits.MaxCameras, CamerasPerDay: c.Limits.CamerasPerDay, FromPlan: c.BySeats}
}

type accountOutput struct{ Body Account }

// Member is one person in an account.
type Member struct {
	UserID     string    `json:"user_id" doc:"The person, as the sign-in system identifies them"`
	Role       string    `json:"role" enum:"admin,viewer" doc:"admin: manages the account and sees every camera. viewer: only watches"`
	AllCameras bool      `json:"all_cameras" doc:"false for a viewer limited to camera_ids"`
	CameraIDs  []int32   `json:"camera_ids" doc:"The cameras a restricted viewer may watch; empty for everyone else"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// MemberSelection is a role and what it may watch: the body of a member
// update and of an invite.
type MemberSelection struct {
	Role       string  `json:"role" enum:"admin,viewer"`
	AllCameras *bool   `json:"all_cameras,omitempty" doc:"Leave out, or true, for every camera. false limits a viewer to camera_ids. An admin always sees every camera"`
	CameraIDs  []int32 `json:"camera_ids,omitempty" maxItems:"100" doc:"With all_cameras false: the account's cameras this viewer may watch"`
}

// Invite is an invitation to join an account.
type Invite struct {
	ID         int32     `json:"id"`
	Role       string    `json:"role" enum:"admin,viewer"`
	AllCameras bool      `json:"all_cameras"`
	CameraIDs  []int32   `json:"camera_ids"`
	ExpiresAt  time.Time `json:"expires_at"`
}

func (d Deps) memberAccount(a db.ListMyAccountsRow) Account {
	return Account{ID: a.AccountID, Name: a.Name, Personal: a.Personal, Role: a.Role,
		AllCameras: a.AllCameras, LocationCount: a.SublocationCount, CameraCount: a.VideoCount}
}

func member(r db.ListAccountMembersRow) Member {
	ids := r.VideoIds
	if ids == nil {
		ids = []int32{}
	}
	return Member{UserID: r.UserID, Role: r.Role, AllCameras: r.AllCameras, CameraIDs: ids,
		CreatedAt: r.CreatedAt.UTC(), UpdatedAt: r.UpdatedAt.UTC()}
}

// resolve checks a selection against the account and returns what to store:
// an admin and an unrestricted viewer have no picks; a restricted viewer's
// picks must all be cameras of the account.
func (s MemberSelection) resolve(ctx context.Context, q Store, accountID int32) (all bool, ids []int32, err error) {
	all = s.AllCameras == nil || *s.AllCameras
	if s.Role == "admin" && !all {
		return false, nil, invalid(ctx, "body.all_cameras", "an admin always sees every camera")
	}
	if all {
		return true, []int32{}, nil
	}
	ids = slices.Clone(s.CameraIDs)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	if ids == nil {
		ids = []int32{}
	}
	if len(ids) > 0 {
		n, err := q.CountAccountVideosIn(ctx, db.CountAccountVideosInParams{AccountID: accountID, VideoIds: ids})
		if err != nil {
			return false, nil, fail(ctx, http.StatusInternalServerError, "camera lookup failed", err)
		}
		if int(n) != len(ids) {
			return false, nil, invalid(ctx, "body.camera_ids", "every id must be a camera of this account")
		}
	}
	return false, ids, nil
}

// mayManageMembers is the rule for an account's members and invites: a token
// of the account, an admin of it, or NationCam staff. A viewer gets 403;
// anyone else, or an account that does not exist, 404.
func mayManageMembers(ctx context.Context, store Store, accountID int32) error {
	return mayManage(ctx, store, accountID, "only an admin of this account can see or change its members")
}

// mayManage is the rule for the parts of an account only its admins handle
// (members, invites, webhooks); refusal is what a viewer is told.
func mayManage(ctx context.Context, store Store, accountID int32, refusal string) error {
	p := caller(ctx)
	access, err := accessTo(ctx, store, p, accountID)
	switch {
	case err != nil:
		return fail(ctx, http.StatusInternalServerError, "membership lookup failed", err)
	case access == accessNone:
		return fail(ctx, http.StatusNotFound, "account not found")
	case p.Kind != "token" && access != accessAdmin:
		return fail(ctx, http.StatusForbidden, refusal)
	}
	if p.Admin { // staff pass for any id: make sure there is an account
		if _, err := store.GetAccountV1(ctx, accountID); isNotFound(err) {
			return fail(ctx, http.StatusNotFound, "account not found")
		} else if err != nil {
			return fail(ctx, http.StatusInternalServerError, "account lookup failed", err)
		}
	}
	return nil
}

func findMember(ctx context.Context, q Store, accountID int32, userID string) (Member, error) {
	rows, err := q.ListAccountMembers(ctx, accountID)
	if err != nil {
		return Member{}, fail(ctx, http.StatusInternalServerError, "member lookup failed", err)
	}
	for _, r := range rows {
		if r.UserID == userID {
			return member(r), nil
		}
	}
	return Member{}, fail(ctx, http.StatusNotFound, "member not found")
}

// lockedMember locks the account and returns the member, inside a
// transaction, so two changes cannot both pass the last-admin check.
func lockedMember(ctx context.Context, q Store, accountID int32, userID string) (db.AccountMember, error) {
	if _, err := q.LockAccount(ctx, accountID); err != nil {
		if isNotFound(err) {
			return db.AccountMember{}, fail(ctx, http.StatusNotFound, "member not found")
		}
		return db.AccountMember{}, fail(ctx, http.StatusInternalServerError, "account lock failed", err)
	}
	cur, err := q.GetAccountMember(ctx, db.GetAccountMemberParams{AccountID: accountID, UserID: userID})
	if isNotFound(err) {
		return cur, fail(ctx, http.StatusNotFound, "member not found")
	}
	if err != nil {
		return cur, fail(ctx, http.StatusInternalServerError, "member lookup failed", err)
	}
	return cur, nil
}

// keepsAnAdmin refuses a change that would leave the account with no admin.
func keepsAnAdmin(ctx context.Context, q Store, accountID int32) error {
	n, err := q.CountAccountAdmins(ctx, accountID)
	if err != nil {
		return fail(ctx, http.StatusInternalServerError, "admin count failed", err)
	}
	if n <= 1 {
		return fail(ctx, http.StatusConflict, "an account must keep at least one admin")
	}
	return nil
}

func hashInvite(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// ── Operations ───────────────────────────────────────────────────────

type listAccountsOutput struct {
	Body struct {
		Data []Account `json:"data"`
	}
}

type createCompanyAccountInput struct {
	Body struct {
		Name string `json:"name" minLength:"1" maxLength:"120" doc:"The company's name, as its members will see it"`
	}
}

type listMembersOutput struct {
	Body struct {
		Data []Member `json:"data"`
	}
}

type memberPath struct {
	AccountID int32  `path:"account_id" minimum:"1" doc:"The account"`
	UserID    string `path:"user_id" minLength:"1" maxLength:"200" doc:"The member"`
}

type updateMemberInput struct {
	AccountID int32  `path:"account_id" minimum:"1" doc:"The account"`
	UserID    string `path:"user_id" minLength:"1" maxLength:"200" doc:"The member"`
	Body      MemberSelection
}

type memberOutput struct{ Body Member }

type createInviteInput struct {
	AccountID int32 `path:"account_id" minimum:"1" doc:"The account"`
	Body      MemberSelection
}

type createInviteOutput struct {
	Body struct {
		Invite
		Secret string `json:"token" doc:"The invitation itself. Shown only in this response; give it to the person, who accepts it once signed in"`
	}
}

type acceptInviteInput struct {
	Body struct {
		Token string `json:"token" minLength:"1" maxLength:"200" doc:"The invitation, as its creator received it"`
	}
}

type acceptInviteOutput struct {
	Body struct {
		AccountID int32 `json:"account_id" doc:"The account that was joined"`
		Member
	}
}

func registerMembers(api huma.API, d Deps) {
	store := d.Store

	huma.Register(api, huma.Operation{
		OperationID: "list-accounts",
		Method:      http.MethodGet,
		Path:        "/accounts",
		Summary:     "List the accounts this credential can use",
		Description: "For a signed-in person: every account they are a member of, their own first. For a token: its one account. Each says which plan it is on, if any. Needs a credential but no particular scope.",
		Tags:        []string{"Accounts"},
		Security:    requires(),
	}, func(ctx context.Context, _ *struct{}) (*listAccountsOutput, error) {
		p := caller(ctx)
		out := &listAccountsOutput{}
		out.Body.Data = []Account{}
		if p.Kind == "token" {
			a, err := store.GetAccountV1(ctx, p.AccountID)
			if err != nil {
				return nil, fail(ctx, http.StatusInternalServerError, "account lookup failed", err)
			}
			acct := Account{ID: a.AccountID, Name: a.Name, Personal: a.Personal,
				AllCameras: true, LocationCount: a.SublocationCount, CameraCount: a.VideoCount}
			if err := d.planOf(ctx, store, a.AccountID, &acct); err != nil {
				return nil, err
			}
			out.Body.Data = append(out.Body.Data, acct)
			return out, nil
		}
		rows, err := store.ListMyAccounts(ctx, p.UserID)
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "account list failed", err)
		}
		for _, a := range rows {
			acct := d.memberAccount(a)
			if err := d.planOf(ctx, store, a.AccountID, &acct); err != nil {
				return nil, err
			}
			out.Body.Data = append(out.Body.Data, acct)
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "ensure-personal-account",
		Method:      http.MethodPost,
		Path:        "/accounts/personal",
		Summary:     "Get your own account, making it if needed",
		Description: "Every person can have one account of their own, with themselves as its admin. This returns it, creating it the first time; calling it again changes nothing. " +
			"Use it before adding a first location when the list of accounts has no personal one. Only a signed-in person has a personal account; a token cannot call this.",
		Tags:     []string{"Accounts"},
		Security: requires(),
		Metadata: map[string]any{"session_only": true},
	}, func(ctx context.Context, _ *struct{}) (*accountOutput, error) {
		p := caller(ctx)
		if p.Kind != "session" {
			return nil, fail(ctx, http.StatusForbidden, "a personal account belongs to a signed-in person, not to a token")
		}
		if d.PersonalAccount == nil {
			return nil, fail(ctx, http.StatusServiceUnavailable, "personal accounts are not set up on this server")
		}
		id, err := d.PersonalAccount(ctx, p.UserID)
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "personal account lookup failed", err)
		}
		rows, err := store.ListMyAccounts(ctx, p.UserID)
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "account list failed", err)
		}
		for _, a := range rows {
			if a.AccountID == id {
				acct := d.memberAccount(a)
				if err := d.planOf(ctx, store, id, &acct); err != nil {
					return nil, err
				}
				return &accountOutput{Body: acct}, nil
			}
		}
		// The account exists but the person is no longer a member of it
		// (they left, or were removed): it is not theirs to use.
		return nil, fail(ctx, http.StatusConflict, "you are no longer a member of your personal account; ask NationCam to restore it")
	})

	huma.Register(api, huma.Operation{
		OperationID:   "create-company-account",
		Method:        http.MethodPost,
		Path:          "/accounts",
		Summary:       "Make an account for a company",
		DefaultStatus: http.StatusCreated,
		Description: "Makes a shared account with the signed-in person as its admin, who can then invite the rest of the team. " +
			"Where the server takes payment itself, the account starts `unpaid`: it can have members and invitations, but no location or camera until a plan is paid for. " +
			"Where it does not (today), the account is not billed: it can hold public cameras, each reviewed by NationCam before it is shown, and NationCam puts it on a plan. The account's `billing.state` says which. " +
			"One person may have at most 3 accounts they made that were never paid for, and may make at most 3 in 24 hours; past either, the answer is 429. Only a signed-in person can make an account; a token cannot.",
		Tags:     []string{"Accounts"},
		Security: requires(),
		Metadata: map[string]any{"session_only": true},
	}, func(ctx context.Context, in *createCompanyAccountInput) (*accountOutput, error) {
		p := caller(ctx)
		if p.Kind != "session" {
			return nil, fail(ctx, http.StatusForbidden, "an account is made by a signed-in person, not by a token")
		}
		name := strings.TrimSpace(in.Body.Name)
		if name == "" {
			return nil, invalid(ctx, "body.name", "must not be blank")
		}
		status := plans.StatusExempt
		if d.selfServe() {
			status = plans.StatusUnpaid
		}
		var id int32
		err := d.Tx(ctx, func(q Store) error {
			if !p.Admin {
				// One at a time per person: without this, calls made in
				// parallel all counted before any of them had inserted, and
				// every one of them passed the limit.
				if err := q.LockUser(ctx, p.UserID); err != nil {
					return fail(ctx, http.StatusInternalServerError, "account limit lock failed", err)
				}
				n, err := q.CountAccountsCreatedBy(ctx, db.CountAccountsCreatedByParams{CreatedBy: p.UserID, Since: d.now().Add(-24 * time.Hour)})
				if err != nil {
					return fail(ctx, http.StatusInternalServerError, "account count failed", err)
				}
				if n.Idle >= maxIdleCompanyAccounts {
					return fail(ctx, http.StatusTooManyRequests,
						fmt.Sprintf("you already have %d accounts that are not on a plan; put one of them on a plan, or ask NationCam to remove one, before making another", maxIdleCompanyAccounts))
				}
				if n.Recent >= companyAccountsPerDay {
					return fail(ctx, http.StatusTooManyRequests,
						fmt.Sprintf("at most %d accounts may be made in 24 hours; try again tomorrow", companyAccountsPerDay))
				}
			}
			var err error
			if id, err = q.CreateCompanyAccount(ctx, db.CreateCompanyAccountParams{Name: name, CreatedBy: p.UserID, BillingStatus: status}); err != nil {
				return fail(ctx, http.StatusInternalServerError, "account insert failed", err)
			}
			if err := q.AddAccountMember(ctx, db.AddAccountMemberParams{AccountID: id, UserID: p.UserID, Role: "admin", AllCameras: true}); err != nil {
				return fail(ctx, http.StatusInternalServerError, "member insert failed", err)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		acct := Account{ID: id, Name: name, Role: "admin", AllCameras: true}
		if err := d.planOf(ctx, store, id, &acct); err != nil {
			return nil, err
		}
		return &accountOutput{Body: acct}, nil
	})

	tags := []string{"Members"}

	huma.Register(api, huma.Operation{
		OperationID: "list-account-members",
		Method:      http.MethodGet,
		Path:        "/accounts/{account_id}/members",
		Summary:     "List an account's members",
		Description: "Everyone in the account, with their role and, for a restricted viewer, the cameras picked for them. For account admins and tokens; a viewer cannot see the member list.",
		Tags:        tags,
		Security:    requires(scopeReadMembers),
	}, func(ctx context.Context, in *accountPath) (*listMembersOutput, error) {
		if err := mayManageMembers(ctx, store, in.AccountID); err != nil {
			return nil, err
		}
		rows, err := store.ListAccountMembers(ctx, in.AccountID)
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "member list failed", err)
		}
		out := &listMembersOutput{}
		out.Body.Data = make([]Member, len(rows))
		for i, r := range rows {
			out.Body.Data[i] = member(r)
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "update-account-member",
		Method:      http.MethodPut,
		Path:        "/accounts/{account_id}/members/{user_id}",
		Summary:     "Change a member's role and cameras",
		Description: "Replaces the member's role and what they may watch. An account must keep at least one admin: demoting the last one answers 409.",
		Tags:        tags,
		Security:    requires(scopeWriteMembers),
	}, func(ctx context.Context, in *updateMemberInput) (*memberOutput, error) {
		if err := mayManageMembers(ctx, store, in.AccountID); err != nil {
			return nil, err
		}
		all, ids, err := in.Body.resolve(ctx, store, in.AccountID)
		if err != nil {
			return nil, err
		}
		err = d.Tx(ctx, func(q Store) error {
			cur, err := lockedMember(ctx, q, in.AccountID, in.UserID)
			if err != nil {
				return err
			}
			if cur.Role == "admin" && in.Body.Role != "admin" {
				if err := keepsAnAdmin(ctx, q, in.AccountID); err != nil {
					return err
				}
			}
			if err := q.UpdateAccountMember(ctx, db.UpdateAccountMemberParams{
				AccountID: in.AccountID, UserID: in.UserID, Role: in.Body.Role, AllCameras: all,
			}); err != nil {
				return fail(ctx, http.StatusInternalServerError, "member update failed", err)
			}
			if err := q.ClearMemberVideos(ctx, db.ClearMemberVideosParams{AccountID: in.AccountID, UserID: in.UserID}); err != nil {
				return fail(ctx, http.StatusInternalServerError, "member update failed", err)
			}
			if len(ids) > 0 {
				if err := q.AddMemberVideos(ctx, db.AddMemberVideosParams{AccountID: in.AccountID, UserID: in.UserID, VideoIds: ids}); err != nil {
					return fail(ctx, http.StatusInternalServerError, "member update failed", err)
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		m, err := findMember(ctx, store, in.AccountID, in.UserID)
		if err != nil {
			return nil, err
		}
		d.emit(ctx, &in.AccountID, "member.updated", m)
		return &memberOutput{Body: m}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "remove-account-member",
		Method:        http.MethodDelete,
		Path:          "/accounts/{account_id}/members/{user_id}",
		Summary:       "Remove a member",
		DefaultStatus: http.StatusNoContent,
		Description: "Takes a person out of the account. An account admin or a token removes anyone; any signed-in member may remove themselves. " +
			"Removing the last admin answers 409.",
		Tags:     tags,
		Security: requires(scopeWriteMembers),
	}, func(ctx context.Context, in *memberPath) (*struct{}, error) {
		p := caller(ctx)
		if leaving := p.Kind == "session" && p.UserID == in.UserID; !leaving {
			if err := mayManageMembers(ctx, store, in.AccountID); err != nil {
				return nil, err
			}
		}
		err := d.Tx(ctx, func(q Store) error {
			cur, err := lockedMember(ctx, q, in.AccountID, in.UserID)
			if err != nil {
				return err
			}
			if cur.Role == "admin" {
				if err := keepsAnAdmin(ctx, q, in.AccountID); err != nil {
					return err
				}
			}
			if err := q.DeleteAccountMember(ctx, db.DeleteAccountMemberParams{AccountID: in.AccountID, UserID: in.UserID}); err != nil {
				return fail(ctx, http.StatusInternalServerError, "member delete failed", err)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		d.emit(ctx, &in.AccountID, "member.removed", map[string]any{"user_id": in.UserID})
		return nil, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "create-account-invite",
		Method:        http.MethodPost,
		Path:          "/accounts/{account_id}/invites",
		Summary:       "Invite someone to an account",
		DefaultStatus: http.StatusCreated,
		Description: "Makes a single-use invitation carrying a role and what it may watch, valid for 7 days. " +
			"The token is in this response only: it is stored hashed, so a lost one cannot be shown again; make a new one. " +
			"An account that has not been paid for yet may have at most 20 invitations waiting; past that, the answer is 429.",
		Tags:     tags,
		Security: requires(scopeWriteMembers),
	}, func(ctx context.Context, in *createInviteInput) (*createInviteOutput, error) {
		if err := mayManageMembers(ctx, store, in.AccountID); err != nil {
			return nil, err
		}
		all, ids, err := in.Body.resolve(ctx, store, in.AccountID)
		if err != nil {
			return nil, err
		}
		// An unpaid account is a shell anyone can make: bound what it can send out.
		if r, err := store.GetAccountPlan(ctx, in.AccountID); err == nil && r.BillingStatus == plans.StatusUnpaid {
			n, err := store.CountPendingInvites(ctx, in.AccountID)
			if err != nil {
				return nil, fail(ctx, http.StatusInternalServerError, "invite count failed", err)
			}
			if n >= maxUnpaidInvites {
				return nil, fail(ctx, http.StatusTooManyRequests,
					fmt.Sprintf("this account has %d invitations waiting, the most it can have before it is on a plan", maxUnpaidInvites))
			}
		} else if err != nil && !isNotFound(err) {
			return nil, fail(ctx, http.StatusInternalServerError, "account plan lookup failed", err)
		}
		var b [32]byte
		if _, err := rand.Read(b[:]); err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "could not make an invite", err)
		}
		token := base64.RawURLEncoding.EncodeToString(b[:])
		expires := time.Now().Add(inviteTTL)
		id, err := store.CreateInvite(ctx, db.CreateInviteParams{
			AccountID: in.AccountID, TokenHash: hashInvite(token), Role: in.Body.Role, AllCameras: all,
			VideoIds: ids, CreatedBy: actor(caller(ctx)), ExpiresAt: expires,
		})
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "invite insert failed", err)
		}
		out := &createInviteOutput{}
		out.Body.Invite = Invite{ID: id, Role: in.Body.Role, AllCameras: all, CameraIDs: ids, ExpiresAt: expires.UTC()}
		out.Body.Secret = token
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "accept-invite",
		Method:      http.MethodPost,
		Path:        "/invites/accept",
		Summary:     "Accept an invitation",
		Description: "Joins the signed-in person to the account the invitation is for. Only a signed-in person can accept; a token cannot. " +
			"404 for an unknown invitation, 409 if it was already used or the person is already a member, 410 if it has expired.",
		Tags:     tags,
		Security: requires(),
		Metadata: map[string]any{"session_only": true},
	}, func(ctx context.Context, in *acceptInviteInput) (*acceptInviteOutput, error) {
		p := caller(ctx)
		if p.Kind != "session" {
			return nil, fail(ctx, http.StatusForbidden, "an invitation is accepted by a signed-in person, not by a token")
		}
		inv, err := store.GetInviteByHash(ctx, hashInvite(strings.TrimSpace(in.Body.Token)))
		switch {
		case isNotFound(err):
			return nil, fail(ctx, http.StatusNotFound, "invitation not found")
		case err != nil:
			return nil, fail(ctx, http.StatusInternalServerError, "invite lookup failed", err)
		case inv.AcceptedAt.Valid:
			return nil, fail(ctx, http.StatusConflict, "this invitation has already been used")
		case !time.Now().Before(inv.ExpiresAt):
			return nil, fail(ctx, http.StatusGone, "this invitation has expired")
		}
		err = d.Tx(ctx, func(q Store) error {
			if _, err := q.LockAccount(ctx, inv.AccountID); err != nil {
				return fail(ctx, http.StatusInternalServerError, "account lock failed", err)
			}
			_, err := q.GetAccountMember(ctx, db.GetAccountMemberParams{AccountID: inv.AccountID, UserID: p.UserID})
			if err == nil {
				return fail(ctx, http.StatusConflict, "you are already a member of this account")
			}
			if !isNotFound(err) {
				return fail(ctx, http.StatusInternalServerError, "member lookup failed", err)
			}
			n, err := q.MarkInviteAccepted(ctx, db.MarkInviteAcceptedParams{InviteID: inv.InviteID, AcceptedBy: p.UserID})
			if err != nil {
				return fail(ctx, http.StatusInternalServerError, "invite update failed", err)
			}
			if n == 0 {
				return fail(ctx, http.StatusConflict, "this invitation has already been used")
			}
			if err := q.AddAccountMember(ctx, db.AddAccountMemberParams{
				AccountID: inv.AccountID, UserID: p.UserID, Role: inv.Role, AllCameras: inv.AllCameras,
			}); err != nil {
				return fail(ctx, http.StatusInternalServerError, "member insert failed", err)
			}
			if !inv.AllCameras && len(inv.VideoIds) > 0 {
				if err := q.AddMemberVideos(ctx, db.AddMemberVideosParams{AccountID: inv.AccountID, UserID: p.UserID, VideoIds: inv.VideoIds}); err != nil {
					return fail(ctx, http.StatusInternalServerError, "member insert failed", err)
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		m, err := findMember(ctx, store, inv.AccountID, p.UserID)
		if err != nil {
			return nil, err
		}
		d.emit(ctx, &inv.AccountID, "member.joined", m)
		out := &acceptInviteOutput{}
		out.Body.AccountID, out.Body.Member = inv.AccountID, m
		return out, nil
	})
}
