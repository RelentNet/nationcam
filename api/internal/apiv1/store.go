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
	GetSublocationForOwner(ctx context.Context, sublocationID int32) (db.GetSublocationForOwnerRow, error)
	CountAccountVideos(ctx context.Context, accountID *int32) (int32, error)
	CountAccountVideosSince(ctx context.Context, arg db.CountAccountVideosSinceParams) (int32, error)
	CreateOwnerVideo(ctx context.Context, arg db.CreateOwnerVideoParams) (int32, error)
	UpdateOwnerVideo(ctx context.Context, arg db.UpdateOwnerVideoParams) error
	SetVideoStatus(ctx context.Context, arg db.SetVideoStatusParams) error
	DeleteVideo(ctx context.Context, videoID int32) error

	ListLocationsV1(ctx context.Context, arg db.ListLocationsV1Params) ([]db.ListLocationsV1Row, error)
	ListStatesV1(ctx context.Context) ([]db.ListStatesV1Row, error)
	CreateOwnerSublocation(ctx context.Context, arg db.CreateOwnerSublocationParams) (int32, error)
	UpdateOwnerSublocation(ctx context.Context, arg db.UpdateOwnerSublocationParams) error
	CountVideosInSublocation(ctx context.Context, sublocationID *int32) (int32, error)
	DeleteSublocation(ctx context.Context, sublocationID int32) error

	GetAccountV1(ctx context.Context, accountID int32) (db.GetAccountV1Row, error)
	ListMyAccounts(ctx context.Context, userID string) ([]db.ListMyAccountsRow, error)
	ListAccountMembers(ctx context.Context, accountID int32) ([]db.ListAccountMembersRow, error)
	LockAccount(ctx context.Context, accountID int32) (int32, error)
	CountAccountAdmins(ctx context.Context, accountID int32) (int32, error)
	AddAccountMember(ctx context.Context, arg db.AddAccountMemberParams) error
	UpdateAccountMember(ctx context.Context, arg db.UpdateAccountMemberParams) error
	DeleteAccountMember(ctx context.Context, arg db.DeleteAccountMemberParams) error
	ClearMemberVideos(ctx context.Context, arg db.ClearMemberVideosParams) error
	AddMemberVideos(ctx context.Context, arg db.AddMemberVideosParams) error
	CountAccountVideosIn(ctx context.Context, arg db.CountAccountVideosInParams) (int32, error)
	CreateInvite(ctx context.Context, arg db.CreateInviteParams) (int32, error)
	GetInviteByHash(ctx context.Context, tokenHash string) (db.AccountInvite, error)
	MarkInviteAccepted(ctx context.Context, arg db.MarkInviteAcceptedParams) (int64, error)

	CreateWebhook(ctx context.Context, arg db.CreateWebhookParams) (db.CreateWebhookRow, error)
	ListWebhooks(ctx context.Context, accountID int32) ([]db.ListWebhooksRow, error)
	CountWebhooks(ctx context.Context, accountID int32) (int32, error)
	DeleteWebhook(ctx context.Context, arg db.DeleteWebhookParams) (int64, error)
	EnqueueWebhookEvent(ctx context.Context, arg db.EnqueueWebhookEventParams) (int64, error)
	EnqueueWebhookDelivery(ctx context.Context, arg db.EnqueueWebhookDeliveryParams) (int64, error)
	ListWebhookDeliveries(ctx context.Context, arg db.ListWebhookDeliveriesParams) ([]db.ListWebhookDeliveriesRow, error)

	// Staff operations.
	SetSublocationStatus(ctx context.Context, arg db.SetSublocationStatusParams) error
	RejectPendingVideosInSublocation(ctx context.Context, arg db.RejectPendingVideosInSublocationParams) ([]db.RejectPendingVideosInSublocationRow, error)
	SetVideoVisibility(ctx context.Context, arg db.SetVideoVisibilityParams) (int64, error)
	SetSublocationVisibility(ctx context.Context, arg db.SetSublocationVisibilityParams) (int64, error)
	SetVideoProjection(ctx context.Context, arg db.SetVideoProjectionParams) (int64, error)
	AssignVideoAccount(ctx context.Context, arg db.AssignVideoAccountParams) error
	AssignSublocationAccount(ctx context.Context, arg db.AssignSublocationAccountParams) error
	AssignSublocationVideosAccount(ctx context.Context, arg db.AssignSublocationVideosAccountParams) error
	DropStaleVideoPicks(ctx context.Context) error
	ListAccountsStaffV1(ctx context.Context, arg db.ListAccountsStaffV1Params) ([]db.ListAccountsStaffV1Row, error)
	CreateAccount(ctx context.Context, arg db.CreateAccountParams) (int32, error)
	RenameAccount(ctx context.Context, arg db.RenameAccountParams) (int64, error)
	DeleteAccount(ctx context.Context, accountID int32) (int64, error)
	CreateVideo(ctx context.Context, arg db.CreateVideoParams) (db.CreateVideoRow, error)
	UpdateVideo(ctx context.Context, arg db.UpdateVideoParams) error
	CreateSublocation(ctx context.Context, arg db.CreateSublocationParams) (db.CreateSublocationRow, error)
	UpdateSublocation(ctx context.Context, arg db.UpdateSublocationParams) error
	ListStatesStaffV1(ctx context.Context, stateID *int32) ([]db.ListStatesStaffV1Row, error)
	CreateState(ctx context.Context, arg db.CreateStateParams) (db.CreateStateRow, error)
	UpdateState(ctx context.Context, arg db.UpdateStateParams) error
	DeleteStateByID(ctx context.Context, stateID int32) (int64, error)

	// The public catalogue. Apart from the two V1 queries these are the
	// unversioned public routes' own queries; each carries the rule for what
	// is public.
	ListStates(ctx context.Context) ([]db.ListStatesRow, error)
	GetStateBySlug(ctx context.Context, slug string) (db.GetStateBySlugRow, error)
	ListPublicLocationsV1(ctx context.Context, arg db.ListPublicLocationsV1Params) ([]db.ListPublicLocationsV1Row, error)
	ListPublicCamerasV1(ctx context.Context, arg db.ListPublicCamerasV1Params) ([]db.ListPublicCamerasV1Row, error)
	GetVideoBySlug(ctx context.Context, arg db.GetVideoBySlugParams) (db.GetVideoBySlugRow, error)
	ListRelatedVideos(ctx context.Context, arg db.ListRelatedVideosParams) ([]db.ListRelatedVideosRow, error)
	ListPublishedPosts(ctx context.Context, arg db.ListPublishedPostsParams) ([]db.ListPublishedPostsRow, error)
	GetPublishedPostBySlug(ctx context.Context, slug string) (db.GetPublishedPostBySlugRow, error)
	ListPublishedPostsByState(ctx context.Context, arg db.ListPublishedPostsByStateParams) ([]db.Post, error)
	ListPublishedPostsBySublocation(ctx context.Context, arg db.ListPublishedPostsBySublocationParams) ([]db.Post, error)
	ListPublishedPostsByVideo(ctx context.Context, arg db.ListPublishedPostsByVideoParams) ([]db.Post, error)
	ListUpcomingEvents(ctx context.Context) ([]db.ListUpcomingEventsRow, error)
	ListUpcomingEventsBySublocation(ctx context.Context, arg db.ListUpcomingEventsBySublocationParams) ([]db.ListUpcomingEventsBySublocationRow, error)
	ListUpcomingEventsByVideo(ctx context.Context, arg db.ListUpcomingEventsByVideoParams) ([]db.ListUpcomingEventsByVideoRow, error)
	RecordAdEvent(ctx context.Context, arg db.RecordAdEventParams) error
	CreateSubmission(ctx context.Context, arg db.CreateSubmissionParams) error
}

func isNotFound(err error) bool { return errors.Is(err, pgx.ErrNoRows) }
