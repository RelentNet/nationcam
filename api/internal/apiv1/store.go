package apiv1

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
)

// Store is the database access v1 needs. *db.Queries satisfies it; tests use
// a fake.
type Store interface {
	GetAccountMember(ctx context.Context, arg db.GetAccountMemberParams) (db.AccountMember, error)
	GetAccountAPIAccess(ctx context.Context, accountID int32) (bool, error)
	SetAccountAPIAccess(ctx context.Context, arg db.SetAccountAPIAccessParams) (int64, error)
	CreateAPIToken(ctx context.Context, arg db.CreateAPITokenParams) (db.CreateAPITokenRow, error)
	ListAPITokens(ctx context.Context, accountID int32) ([]db.ListAPITokensRow, error)
	CountLiveAPITokens(ctx context.Context, accountID int32) (int32, error)
	RevokeAPIToken(ctx context.Context, arg db.RevokeAPITokenParams) (int64, error)
	GetLiveAPITokenByHash(ctx context.Context, tokenHash string) (db.GetLiveAPITokenByHashRow, error)
	TouchAPIToken(ctx context.Context, tokenID int32) error

	ListCamerasV1(ctx context.Context, arg db.ListCamerasV1Params) ([]db.ListCamerasV1Row, error)
}

func isNotFound(err error) bool { return errors.Is(err, pgx.ErrNoRows) }
