package apiv1

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
	mw "github.com/brandon-relentnet/nationcam/api/internal/middleware"
)

// maxLiveTokens caps how many working tokens one account can hold.
const maxLiveTokens = 25

// Token is an account API token as the API shows it. The secret itself is
// never part of this: it is returned once, when the token is created.
type Token struct {
	ID         int32      `json:"id"`
	Name       string     `json:"name" doc:"What the token is for, as its creator named it"`
	Hint       string     `json:"hint" doc:"The first characters of the token, to tell tokens apart" example:"nc_live_a1B2"`
	Scopes     []string   `json:"scopes" doc:"What the token may do"`
	Status     string     `json:"status" enum:"active,expired,revoked"`
	CreatedBy  string     `json:"created_by" doc:"The person who created it"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty" doc:"When it stops working; absent if it does not expire"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty" doc:"Recorded at most once a minute"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
}

func utcPtr(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	u := t.Time.UTC()
	return &u
}

func tokenFromRow(r db.ListAPITokensRow, now time.Time) Token {
	t := Token{
		ID: r.TokenID, Name: r.Name, Hint: r.Hint, Scopes: r.Scopes, Status: "active",
		CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt.UTC(),
		ExpiresAt: utcPtr(r.ExpiresAt), LastUsedAt: utcPtr(r.LastUsedAt), RevokedAt: utcPtr(r.RevokedAt),
	}
	if t.Scopes == nil {
		t.Scopes = []string{}
	}
	switch {
	case t.RevokedAt != nil:
		t.Status = "revoked"
	case t.ExpiresAt != nil && !t.ExpiresAt.After(now):
		t.Status = "expired"
	}
	return t
}

// newToken makes a token: the prefix, then 32 random bytes. Only its hash is
// stored.
func newToken() (token, hint string, err error) {
	var b [32]byte
	if _, err = rand.Read(b[:]); err != nil {
		return "", "", err
	}
	token = mw.APITokenPrefix + base64.RawURLEncoding.EncodeToString(b[:])
	return token, token[:len(mw.APITokenPrefix)+4], nil
}

// accountAccess says what the caller may do with an account's tokens.
type accountAccess int

const (
	accessNone  accountAccess = iota // not a member: the account is not shown to exist
	accessRead                       // may see
	accessAdmin                      // may change
)

func accessTo(ctx context.Context, store Store, p *Principal, accountID int32) (accountAccess, error) {
	if p.Kind == "token" {
		if p.AccountID == accountID {
			return accessRead, nil // a token never manages tokens
		}
		return accessNone, nil
	}
	if p.Admin {
		return accessAdmin, nil
	}
	m, err := store.GetAccountMember(ctx, db.GetAccountMemberParams{AccountID: accountID, UserID: p.UserID})
	if isNotFound(err) {
		return accessNone, nil
	}
	if err != nil {
		return accessNone, err
	}
	if m.Role == "admin" {
		return accessAdmin, nil
	}
	return accessRead, nil
}

// needAccountAdmin is the check for the operations that change tokens: a
// signed-in admin of the account (or NationCam staff), never a token.
func needAccountAdmin(ctx context.Context, store Store, accountID int32) error {
	p := caller(ctx)
	if p.Kind != "session" {
		return fail(ctx, http.StatusForbidden, "tokens are managed by a signed-in account admin, not by another token")
	}
	access, err := accessTo(ctx, store, p, accountID)
	switch {
	case err != nil:
		return fail(ctx, http.StatusInternalServerError, "membership lookup failed", err)
	case access == accessNone:
		return fail(ctx, http.StatusNotFound, "account not found")
	case access != accessAdmin:
		return fail(ctx, http.StatusForbidden, "only an admin of this account can manage its tokens")
	}
	return nil
}

// accountPath is the input of operations addressed to an account. Inputs with
// more fields repeat AccountID instead of embedding this: Huma does not read
// parameters from an embedded struct.
type accountPath struct {
	AccountID int32 `path:"account_id" minimum:"1" doc:"The account"`
}

type listTokensOutput struct {
	Body struct {
		Data []Token `json:"data"`
	}
}

type createTokenInput struct {
	AccountID int32 `path:"account_id" minimum:"1" doc:"The account"`
	Body      struct {
		Name      string     `json:"name" minLength:"1" maxLength:"80" doc:"What the token is for"`
		Scopes    []string   `json:"scopes" minItems:"1" maxItems:"20" doc:"What the token may do; see the scopes list"`
		ExpiresAt *time.Time `json:"expires_at,omitempty" doc:"When it should stop working; leave out for a token that does not expire"`
	}
}

type createTokenOutput struct {
	Body struct {
		Token
		Secret string `json:"token" doc:"The token itself. Shown only in this response: store it now, it cannot be read again"`
	}
}

type tokenPath struct {
	AccountID int32 `path:"account_id" minimum:"1" doc:"The account"`
	TokenID   int32 `path:"token_id" minimum:"1" doc:"The token's id"`
}

type apiAccessBody struct {
	Enabled bool `json:"enabled" doc:"Whether this account may hold API tokens"`
}

type apiAccessOutput struct {
	Body apiAccessBody
}

type setAPIAccessInput struct {
	AccountID int32 `path:"account_id" minimum:"1" doc:"The account"`
	Body      apiAccessBody
}

func registerTokens(api huma.API, store Store) {
	const tag = "Tokens"
	scopeList := "`" + strings.Join(TokenScopes, "`, `") + "`"

	huma.Register(api, huma.Operation{
		OperationID: "list-account-tokens",
		Method:      http.MethodGet,
		Path:        "/accounts/{account_id}/tokens",
		Summary:     "List an account's API tokens",
		Description: "Every token of the account, newest first, including expired and revoked ones. The secret is never included.",
		Tags:        []string{tag},
		Security:    requires("read:tokens"),
	}, func(ctx context.Context, in *accountPath) (*listTokensOutput, error) {
		access, err := accessTo(ctx, store, caller(ctx), in.AccountID)
		switch {
		case err != nil:
			return nil, fail(ctx, http.StatusInternalServerError, "membership lookup failed", err)
		case access == accessNone:
			return nil, fail(ctx, http.StatusNotFound, "account not found")
		case caller(ctx).Kind == "session" && access != accessAdmin:
			return nil, fail(ctx, http.StatusForbidden, "only an admin of this account can see its tokens")
		}
		rows, err := store.ListAPITokens(ctx, in.AccountID)
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "could not list tokens", err)
		}
		out := &listTokensOutput{}
		out.Body.Data = make([]Token, 0, len(rows))
		now := time.Now()
		for _, r := range rows {
			out.Body.Data = append(out.Body.Data, tokenFromRow(r, now))
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "create-account-token",
		Method:        http.MethodPost,
		Path:          "/accounts/{account_id}/tokens",
		Summary:       "Create an API token",
		Description:   "Creates a token for the account and returns it once. Needs a signed-in admin of the account: a token cannot create tokens. The account must have API access. Scopes: " + scopeList + ".",
		Tags:          []string{tag},
		Security:      requires(),
		DefaultStatus: http.StatusCreated,
		Metadata:      map[string]any{"session_only": true},
	}, func(ctx context.Context, in *createTokenInput) (*createTokenOutput, error) {
		if err := needAccountAdmin(ctx, store, in.AccountID); err != nil {
			return nil, err
		}
		name := strings.TrimSpace(in.Body.Name)
		if name == "" {
			return nil, fail(ctx, http.StatusUnprocessableEntity, "validation failed",
				&huma.ErrorDetail{Location: "body.name", Message: "must not be blank"})
		}
		scopes := slices.Clone(in.Body.Scopes)
		slices.Sort(scopes)
		scopes = slices.Compact(scopes)
		for _, s := range scopes {
			if !slices.Contains(TokenScopes, s) {
				return nil, fail(ctx, http.StatusUnprocessableEntity, "validation failed",
					&huma.ErrorDetail{Location: "body.scopes", Message: "unknown scope " + s})
			}
		}
		var expires pgtype.Timestamptz
		if in.Body.ExpiresAt != nil {
			if !in.Body.ExpiresAt.After(time.Now()) {
				return nil, fail(ctx, http.StatusUnprocessableEntity, "validation failed",
					&huma.ErrorDetail{Location: "body.expires_at", Message: "must be in the future"})
			}
			expires = pgtype.Timestamptz{Time: in.Body.ExpiresAt.UTC(), Valid: true}
		}

		enabled, err := store.GetAccountAPIAccess(ctx, in.AccountID)
		switch {
		case isNotFound(err):
			return nil, fail(ctx, http.StatusNotFound, "account not found")
		case err != nil:
			return nil, fail(ctx, http.StatusInternalServerError, "could not read the account", err)
		case !enabled:
			return nil, fail(ctx, http.StatusForbidden, "API access is not enabled for this account")
		}
		live, err := store.CountLiveAPITokens(ctx, in.AccountID)
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "could not count tokens", err)
		}
		if live >= maxLiveTokens {
			return nil, fail(ctx, http.StatusConflict, "this account already has the maximum number of working tokens; revoke one first")
		}

		secret, hint, err := newToken()
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "could not generate a token", err)
		}
		p := caller(ctx)
		row, err := store.CreateAPIToken(ctx, db.CreateAPITokenParams{
			AccountID: in.AccountID, Name: name, TokenHash: hashToken(secret), Hint: hint,
			Scopes: scopes, CreatedBy: p.UserID, ExpiresAt: expires,
		})
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "could not save the token", err)
		}
		out := &createTokenOutput{}
		out.Body.Token = Token{
			ID: row.TokenID, Name: name, Hint: hint, Scopes: scopes, Status: "active",
			CreatedBy: p.UserID, CreatedAt: row.CreatedAt.UTC(), ExpiresAt: utcPtr(expires),
		}
		out.Body.Secret = secret
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "revoke-account-token",
		Method:      http.MethodDelete,
		Path:        "/accounts/{account_id}/tokens/{token_id}",
		Summary:     "Revoke an API token",
		Description: "The token stops working at once and cannot be restored. It stays in the list, marked revoked. Needs a signed-in admin of the account.",
		Tags:        []string{tag},
		Security:    requires(),
		Metadata:    map[string]any{"session_only": true},
	}, func(ctx context.Context, in *tokenPath) (*struct{}, error) {
		if err := needAccountAdmin(ctx, store, in.AccountID); err != nil {
			return nil, err
		}
		n, err := store.RevokeAPIToken(ctx, db.RevokeAPITokenParams{
			AccountID: in.AccountID, TokenID: in.TokenID,
			RevokedBy: pgtype.Text{String: caller(ctx).UserID, Valid: true},
		})
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "could not revoke the token", err)
		}
		if n == 0 {
			return nil, fail(ctx, http.StatusNotFound, "no working token with that id in this account")
		}
		return nil, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "get-account-api-access",
		Method:      http.MethodGet,
		Path:        "/accounts/{account_id}/api-access",
		Summary:     "See whether an account has API access",
		Description: "API access is part of a paid plan. While it is off the account cannot create tokens and its existing tokens do not work.",
		Tags:        []string{tag},
		Security:    requires("read:tokens"),
	}, func(ctx context.Context, in *accountPath) (*apiAccessOutput, error) {
		access, err := accessTo(ctx, store, caller(ctx), in.AccountID)
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "membership lookup failed", err)
		}
		if access == accessNone {
			return nil, fail(ctx, http.StatusNotFound, "account not found")
		}
		enabled, err := store.GetAccountAPIAccess(ctx, in.AccountID)
		if isNotFound(err) {
			return nil, fail(ctx, http.StatusNotFound, "account not found")
		}
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "could not read the account", err)
		}
		return &apiAccessOutput{Body: apiAccessBody{Enabled: enabled}}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "set-account-api-access",
		Method:      http.MethodPut,
		Path:        "/accounts/{account_id}/api-access",
		Summary:     "Turn an account's API access on or off",
		Description: "NationCam staff only. Turning it off stops every token of the account from working; turning it back on restores the ones that were not revoked.",
		Tags:        []string{"Staff"},
		Security:    requires(ScopeAdmin),
		Metadata:    map[string]any{"session_only": true},
	}, func(ctx context.Context, in *setAPIAccessInput) (*apiAccessOutput, error) {
		n, err := store.SetAccountAPIAccess(ctx, db.SetAccountAPIAccessParams{AccountID: in.AccountID, ApiAccess: in.Body.Enabled})
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "could not update the account", err)
		}
		if n == 0 {
			return nil, fail(ctx, http.StatusNotFound, "account not found")
		}
		return &apiAccessOutput{Body: in.Body}, nil
	})
}
