package billing

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
)

// CameraStore is what AddCamera reads and writes. *db.Queries satisfies it.
type CameraStore interface {
	LockAccount(ctx context.Context, accountID int32) (int32, error)
	GetAccountPlan(ctx context.Context, accountID int32) (db.GetAccountPlanRow, error)
	CountAccountVideos(ctx context.Context, accountID *int32) (int32, error)
	CountAccountVideosSince(ctx context.Context, arg db.CountAccountVideosSinceParams) (int32, error)
	CreateOwnerVideo(ctx context.Context, arg db.CreateOwnerVideoParams) (int32, error)
	BlockStore
}

// Refused is why AddCamera stored nothing: the account's limit, its seats, or
// its billing state. It is the caller's 429 (or 403 when Forbidden).
type Refused struct {
	Why       string
	Forbidden bool
}

func (r *Refused) Error() string { return r.Why }

// NewCamera is a camera to store: where it goes and what it is read from.
type NewCamera struct {
	// LocationVisibility and LocationStatus are its location's.
	LocationVisibility, LocationStatus string
	// SourceAddress is the address its video is read from; only its
	// plans.SourceKey is stored.
	SourceAddress string
	// Row is the camera; its Status, Visibility, AutoApproved, SourceKey and
	// ReviewReason are filled in here.
	Row db.CreateOwnerVideoParams
	// Staff is true for NationCam staff, who may add to a frozen account.
	Staff bool
}

// AddCamera stores a new camera of an account, and is the one place that
// decides whether it may be stored and how. Call it inside a transaction:
// it takes the account's lock first, so that of several cameras added at once
// each is counted against the ones before it and the account's limit cannot
// be passed by adding in parallel (counting before the insert, with no lock,
// let every parallel call see the same count). The caller has already started
// the camera's stream, having checked the same rule without the lock; on a
// *Refused or any error it takes the stream down again.
//
// Under the lock: the account may add (plans.Creating), is within its limits
// and its seats, and the camera is stored pending or live as the review rule
// says, held for a review when the account's switch or a block says so.
func AddCamera(ctx context.Context, q CameraStore, base plans.Limits, now time.Time, cam NewCamera) (int32, error) {
	rule := plans.Creation{Limits: base}
	if id := cam.Row.AccountID; id != nil {
		if _, err := q.LockAccount(ctx, *id); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return 0, err
		}
		row, err := q.GetAccountPlan(ctx, *id)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
		case err != nil:
			return 0, err
		default:
			rule = CreationOf(row, base, now)
		}
		if rule.Refusal != "" && !(cam.Staff && rule.Refusal == plans.RefuseFrozen) {
			return 0, &Refused{Why: rule.Refusal, Forbidden: true}
		}
		rule.Refusal = ""
		total, err := q.CountAccountVideos(ctx, id)
		if err != nil {
			return 0, err
		}
		recent, err := q.CountAccountVideosSince(ctx, db.CountAccountVideosSinceParams{AccountID: id, CreatedAt: now.Add(-24 * time.Hour)})
		if err != nil {
			return 0, err
		}
		if why := rule.OverSeats(); why != "" {
			return 0, &Refused{Why: why}
		}
		if why := rule.OverLimit(int(total), int(recent)); why != "" {
			return 0, &Refused{Why: why}
		}
	}
	key := plans.SourceKey(cam.SourceAddress)
	stored := rule.Camera(cam.LocationVisibility, cam.LocationStatus)
	if id := cam.Row.AccountID; id != nil {
		var err error
		if stored, err = Reviewed(ctx, q, *id, BlockCamera, key, stored); err != nil {
			return 0, err
		}
	}
	arg := cam.Row
	arg.Status, arg.Visibility, arg.AutoApproved = stored.Status, stored.Visibility, stored.AutoApproved
	arg.SourceKey, arg.ReviewReason = key, stored.ReviewReason
	return q.CreateOwnerVideo(ctx, arg)
}
