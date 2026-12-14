package apiv1

import (
	"context"
	"encoding/json"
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
	LockSublocation(ctx context.Context, sublocationID int32) (int32, error)

	// Site conditions (DAN-588): what the weather recorder stored.
	ListLatestSiteObservations(ctx context.Context, arg db.ListLatestSiteObservationsParams) ([]db.ListLatestSiteObservationsRow, error)
	CountSiteAlertsInForce(ctx context.Context, arg db.CountSiteAlertsInForceParams) ([]db.CountSiteAlertsInForceRow, error)
	CanViewACameraAt(ctx context.Context, arg db.CanViewACameraAtParams) (bool, error)
	ViewableCameraAccountAt(ctx context.Context, arg db.ViewableCameraAccountAtParams) (int32, error)
	// Conditions on frames (DAN-577 step 3).
	ListCameraPlacements(ctx context.Context, videoID int32) ([]db.CameraPlacement, error)
	ListSiteObservationsBetween(ctx context.Context, arg db.ListSiteObservationsBetweenParams) ([]db.ListSiteObservationsBetweenRow, error)
	ListSiteAlertsBetween(ctx context.Context, arg db.ListSiteAlertsBetweenParams) ([]db.ListSiteAlertsBetweenRow, error)
	SublocationHasCoordinates(ctx context.Context, sublocationID int32) (bool, error)
	// History and days (DAN-577 step 4).
	GetSiteWeatherMeta(ctx context.Context, sublocationID int32) (db.GetSiteWeatherMetaRow, error)
	ListSiteObservationsPage(ctx context.Context, arg db.ListSiteObservationsPageParams) ([]db.ListSiteObservationsPageRow, error)
	ListSiteAlertHistory(ctx context.Context, arg db.ListSiteAlertHistoryParams) ([]db.SiteAlert, error)
	ListSiteDays(ctx context.Context, arg db.ListSiteDaysParams) ([]db.SiteDay, error)
	GetAccountWeatherDayRules(ctx context.Context, accountID int32) (json.RawMessage, error)
	SetAccountWeatherDayRules(ctx context.Context, arg db.SetAccountWeatherDayRulesParams) (int64, error)

	GetAccountV1(ctx context.Context, accountID int32) (db.GetAccountV1Row, error)
	GetAccountPlan(ctx context.Context, accountID int32) (db.GetAccountPlanRow, error)
	// Billing state (DAN-627).
	GetAccountBilling(ctx context.Context, accountID int32) (db.GetAccountBillingRow, error)
	SetAccountBilling(ctx context.Context, arg db.SetAccountBillingParams) (int64, error)
	InsertBillingEvent(ctx context.Context, arg db.InsertBillingEventParams) (int64, error)
	ListBillingEvents(ctx context.Context, arg db.ListBillingEventsParams) ([]db.BillingEvent, error)
	ListAccountStreams(ctx context.Context, accountID int32) ([]db.ListAccountStreamsRow, error)
	// Card payments (DAN-627, the payment step): billing.ReconcileStore.
	GetAccountByStripeCustomer(ctx context.Context, customer string) (int32, error)
	SetAccountStripeCustomer(ctx context.Context, arg db.SetAccountStripeCustomerParams) (int64, error)
	ListStripeAccounts(ctx context.Context) ([]int32, error)
	ApplyAccountSubscription(ctx context.Context, arg db.ApplyAccountSubscriptionParams) (int64, error)
	BillingEventSeen(ctx context.Context, arg db.BillingEventSeenParams) (bool, error)
	CountBillingEventsSince(ctx context.Context, arg db.CountBillingEventsSinceParams) (int32, error)
	// What billing.Syncer reads and writes to stop and start one camera's stream.
	GetCameraStream(ctx context.Context, videoID int32) (db.GetCameraStreamRow, error)
	ListStoppedStreams(ctx context.Context) ([]int32, error)
	SetCameraStreamStopped(ctx context.Context, arg db.SetCameraStreamStoppedParams) error
	// Seats and review (DAN-627, the review findings).
	ListAccountSeatCameras(ctx context.Context, accountID int32) ([]db.ListAccountSeatCamerasRow, error)
	SetAccountAlwaysReview(ctx context.Context, arg db.SetAccountAlwaysReviewParams) (int64, error)
	AddReviewBlock(ctx context.Context, arg db.AddReviewBlockParams) error
	GetReviewBlock(ctx context.Context, arg db.GetReviewBlockParams) (db.AccountReviewBlock, error)
	RejectUnreviewedVideosInSublocation(ctx context.Context, arg db.RejectUnreviewedVideosInSublocationParams) ([]db.RejectUnreviewedVideosInSublocationRow, error)
	// LockUser makes one person's account-making one at a time.
	LockUser(ctx context.Context, userID string) error
	// Company accounts a customer makes, and their limits (DAN-627).
	CreateCompanyAccount(ctx context.Context, arg db.CreateCompanyAccountParams) (int32, error)
	CountAccountsCreatedBy(ctx context.Context, arg db.CountAccountsCreatedByParams) (db.CountAccountsCreatedByRow, error)
	CountPendingInvites(ctx context.Context, accountID int32) (int32, error)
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
	IsVideoUnreviewed(ctx context.Context, videoID int32) (bool, error)
	IsSublocationUnreviewed(ctx context.Context, sublocationID int32) (bool, error)
	SetVideoProjection(ctx context.Context, arg db.SetVideoProjectionParams) (int64, error)
	SetVideoStillSrc(ctx context.Context, arg db.SetVideoStillSrcParams) (int64, error)
	SetVideoCaptureInterval(ctx context.Context, arg db.SetVideoCaptureIntervalParams) (int64, error)
	AssignVideoAccount(ctx context.Context, arg db.AssignVideoAccountParams) error
	AssignSublocationAccount(ctx context.Context, arg db.AssignSublocationAccountParams) error
	AssignSublocationVideosAccount(ctx context.Context, arg db.AssignSublocationVideosAccountParams) error
	ListSublocationVideoOwners(ctx context.Context, sublocationID *int32) ([]db.ListSublocationVideoOwnersRow, error)
	DropStaleVideoPicks(ctx context.Context) error
	ListAccountsStaffV1(ctx context.Context, arg db.ListAccountsStaffV1Params) ([]db.ListAccountsStaffV1Row, error)
	CreateAccount(ctx context.Context, arg db.CreateAccountParams) (int32, error)
	RenameAccount(ctx context.Context, arg db.RenameAccountParams) (int64, error)
	DeleteAccount(ctx context.Context, accountID int32) (int64, error)
	SetAccountPlan(ctx context.Context, arg db.SetAccountPlanParams) (int64, error)
	SetSublocationProjectEnd(ctx context.Context, arg db.SetSublocationProjectEndParams) (int64, error)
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
	GetVideoArchiveOwner(ctx context.Context, videoID int32) (db.GetVideoArchiveOwnerRow, error)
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

	// Content admin: the unversioned admin routes' own queries.
	ListAds(ctx context.Context) ([]db.ListAdsRow, error)
	CreateAd(ctx context.Context, arg db.CreateAdParams) (db.Ad, error)
	UpdateAd(ctx context.Context, arg db.UpdateAdParams) (db.Ad, error)
	DeleteAd(ctx context.Context, adID int32) error
	ListAllPosts(ctx context.Context) ([]db.ListAllPostsRow, error)
	CreatePost(ctx context.Context, arg db.CreatePostParams) (db.Post, error)
	UpdatePost(ctx context.Context, arg db.UpdatePostParams) (db.Post, error)
	DeletePost(ctx context.Context, postID int32) error
	ListAllEvents(ctx context.Context) ([]db.ListAllEventsRow, error)
	CreateEvent(ctx context.Context, arg db.CreateEventParams) (db.Event, error)
	UpdateEvent(ctx context.Context, arg db.UpdateEventParams) (db.Event, error)
	DeleteEvent(ctx context.Context, eventID int32) error
	ListAudioStations(ctx context.Context) ([]db.ListAudioStationsRow, error)
	CreateAudioStation(ctx context.Context, arg db.CreateAudioStationParams) (db.AudioStation, error)
	UpdateAudioStation(ctx context.Context, arg db.UpdateAudioStationParams) (db.AudioStation, error)
	DeleteAudioStation(ctx context.Context, audioStationID int32) error
	ListSubmissions(ctx context.Context) ([]db.Submission, error)
	ListSubmissionsByKind(ctx context.Context, kinds []string) ([]db.Submission, error)
	SetSubmissionHandled(ctx context.Context, arg db.SetSubmissionHandledParams) (db.Submission, error)
}

func isNotFound(err error) bool { return errors.Is(err, pgx.ErrNoRows) }
