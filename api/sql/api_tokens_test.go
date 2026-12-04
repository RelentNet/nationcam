package sql

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// TestAPITokens runs the DAN-584 token queries against a real database: the
// schema applies twice, a token is found by its hash only while it is live
// and its account has API access, revoking is once-only and account-scoped,
// and deleting the account removes its tokens.
//
// Set TEST_DATABASE_URL to run it. Everything runs in one transaction that is
// rolled back.
func TestAPITokens(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer conn.Close(ctx)
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer tx.Rollback(ctx)

	for i := 0; i < 2; i++ { // the schema runs on every boot
		if _, err := tx.Exec(ctx, Schema); err != nil {
			t.Fatalf("apply schema (run %d): %v", i+1, err)
		}
	}
	q := db.New(tx)

	a, err := q.CreateAccount(ctx, db.CreateAccountParams{Name: "Tokens Co", CreatedBy: "alice"})
	if err != nil {
		t.Fatalf("create account: %v", err)
	}
	b, err := q.CreateAccount(ctx, db.CreateAccountParams{Name: "Other Co", CreatedBy: "bob"})
	if err != nil {
		t.Fatalf("create account: %v", err)
	}

	// API access is off until staff turn it on.
	if on, err := q.GetAccountAPIAccess(ctx, a); err != nil || on {
		t.Fatalf("new account api_access = %v, %v; want false", on, err)
	}
	if _, err := q.GetAccountAPIAccess(ctx, 2147483000); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("missing account: err = %v, want no rows", err)
	}

	create := func(account int32, hash string, expires pgtype.Timestamptz) int32 {
		t.Helper()
		row, err := q.CreateAPIToken(ctx, db.CreateAPITokenParams{
			AccountID: account, Name: "CI", TokenHash: hash, Hint: "nc_live_abcd",
			Scopes: []string{"read:cameras", "read:tokens"}, CreatedBy: "alice", ExpiresAt: expires,
		})
		if err != nil {
			t.Fatalf("create token: %v", err)
		}
		return row.TokenID
	}
	id := create(a, "hash-live", pgtype.Timestamptz{})
	create(a, "hash-expired", pgtype.Timestamptz{Time: time.Now().Add(-time.Minute), Valid: true})

	// Not usable while the account has no API access.
	if _, err := q.GetLiveAPITokenByHash(ctx, "hash-live"); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("token on an account without API access: err = %v, want no rows", err)
	}
	if n, err := q.SetAccountAPIAccess(ctx, db.SetAccountAPIAccessParams{AccountID: a, ApiAccess: true}); err != nil || n != 1 {
		t.Fatalf("set api access: %d, %v", n, err)
	}

	row, err := q.GetLiveAPITokenByHash(ctx, "hash-live")
	if err != nil {
		t.Fatalf("live token: %v", err)
	}
	if row.TokenID != id || row.AccountID != a || len(row.Scopes) != 2 || row.LastUsedAt.Valid {
		t.Fatalf("live token row = %+v", row)
	}
	if _, err := q.GetLiveAPITokenByHash(ctx, "hash-expired"); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("expired token: err = %v, want no rows", err)
	}
	if n, err := q.CountLiveAPITokens(ctx, a); err != nil || n != 1 {
		t.Fatalf("live count = %d, %v; want 1", n, err)
	}

	if err := q.TouchAPIToken(ctx, id); err != nil {
		t.Fatalf("touch: %v", err)
	}
	if row, _ := q.GetLiveAPITokenByHash(ctx, "hash-live"); !row.LastUsedAt.Valid {
		t.Fatal("touch did not record a use")
	}

	// The same hash cannot be stored twice.
	if _, err := tx.Exec(ctx, `SAVEPOINT dup`); err != nil {
		t.Fatal(err)
	}
	if _, err := q.CreateAPIToken(ctx, db.CreateAPITokenParams{AccountID: b, Name: "dup", TokenHash: "hash-live", Hint: "x", Scopes: []string{}}); err == nil {
		t.Fatal("a duplicate token hash was accepted")
	}
	if _, err := tx.Exec(ctx, `ROLLBACK TO SAVEPOINT dup`); err != nil {
		t.Fatal(err)
	}

	// Revoking is scoped to the account and happens once.
	revoke := func(account int32) int64 {
		n, err := q.RevokeAPIToken(ctx, db.RevokeAPITokenParams{AccountID: account, TokenID: id, RevokedBy: pgtype.Text{String: "alice", Valid: true}})
		if err != nil {
			t.Fatalf("revoke: %v", err)
		}
		return n
	}
	if revoke(b) != 0 {
		t.Fatal("another account revoked the token")
	}
	if revoke(a) != 1 || revoke(a) != 0 {
		t.Fatal("revoke should succeed once, then report nothing to do")
	}
	if _, err := q.GetLiveAPITokenByHash(ctx, "hash-live"); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("revoked token: err = %v, want no rows", err)
	}

	list, err := q.ListAPITokens(ctx, a)
	if err != nil || len(list) != 2 {
		t.Fatalf("list = %d rows, %v; want 2", len(list), err)
	}
	if other, _ := q.ListAPITokens(ctx, b); len(other) != 0 {
		t.Fatalf("other account lists %d tokens", len(other))
	}

	// Deleting the account takes its tokens with it.
	if _, err := q.DeleteAccount(ctx, a); err != nil {
		t.Fatalf("delete account: %v", err)
	}
	var left int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM api_tokens WHERE account_id = $1`, a).Scan(&left); err != nil || left != 0 {
		t.Fatalf("tokens left after account delete = %d, %v", left, err)
	}
}
