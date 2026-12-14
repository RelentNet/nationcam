package apiv1

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/billing"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/dewarp"
	mw "github.com/brandon-relentnet/nationcam/api/internal/middleware"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
)

// Staff operations (DAN-584): what only NationCam staff do. Every one needs
// the admin scope, which no token can hold, so all are sign-in only.

// CameraTransitions is the whole camera status machine: every legal
// (status, action) pair and the status it leads to. Anything not listed is a
// 409. The unversioned handlers read this same table (handler/status.go).
//
//	pending ──approve──▶ active ◀──resume── paused
//	   │                   │  └──pause──▶ paused
//	   └──reject──▶ rejected ◀──reject── active | paused
//
// 'inactive' is the staff switch-off; only a staff edit produces or leaves it.
var CameraTransitions = map[[2]string]string{
	{"pending", "approve"}: "active",
	{"pending", "reject"}:  "rejected",
	{"active", "pause"}:    "paused",
	{"active", "reject"}:   "rejected",
	{"paused", "resume"}:   "active",
	{"paused", "reject"}:   "rejected",
}

// LocationTransitions: a location only ever leaves review once.
var LocationTransitions = map[[2]string]string{
	{"pending", "approve"}: "approved",
	{"pending", "reject"}:  "rejected",
}

// IsHTTPURL reports whether s is an http or https address with a host.
func IsHTTPURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// ValidBrandURL is the rule for a branding picture or link: empty, an http(s)
// address, or a local asset path this site serves. Path traversal is refused.
func ValidBrandURL(s string) bool {
	if s == "" || IsHTTPURL(s) {
		return true
	}
	if strings.Contains(s, "..") {
		return false
	}
	for _, p := range []string{"/api/uploads/", "/videos/", "/logos/", "/buttons/"} {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// staffOp is the registration every staff operation shares.
func staffOp(id, method, path, summary, description string) huma.Operation {
	return huma.Operation{
		OperationID: id, Method: method, Path: path, Summary: summary,
		Description: "NationCam staff only. " + description,
		Tags:        []string{"Staff"},
		Security:    requires(ScopeAdmin),
		Metadata:    map[string]any{"session_only": true},
	}
}

func (d Deps) catalogChanged(ctx context.Context) {
	if d.CatalogChanged != nil {
		d.CatalogChanged(ctx)
	}
}

// stopStream stops a camera's stream on a best-effort basis: a review
// decision lands even when the streaming server is down.
func (d Deps) stopStream(ctx context.Context, cameraID int32, streamID pgtype.Text) {
	if !streamID.Valid {
		return
	}
	if d.Streams == nil {
		slog.Warn("v1 staff: cannot stop stream, no streaming server", "camera_id", cameraID)
		return
	}
	if err := d.Streams.Command(ctx, streamID.String, "stop"); err != nil {
		slog.Warn("v1 staff: stop stream failed", "request_id", mw.RequestIDFrom(ctx), "camera_id", cameraID, "error", err)
	}
}

// ── Shapes ───────────────────────────────────────────────────────────

// StaffCamera is a camera with what only staff see: where its video is read
// from and how it is set up.
type StaffCamera struct {
	Camera
	Source             string `json:"source" doc:"Where the video is read from, as stored"`
	StillSource        string `json:"still_source,omitempty" doc:"Where the camera's still picture is read from; absent when none is set. Used only for a camera that is not on NationCam's streaming server"`
	StreamID           string `json:"stream_id,omitempty" doc:"The camera's process on the streaming server; absent when NationCam did not start one"`
	CameraVisibility   string `json:"camera_visibility" enum:"public,private" doc:"The camera's own setting; visibility is the effective one, which a private location overrides"`
	LocationVisibility string `json:"location_visibility,omitempty" enum:"public,private" doc:"The location's setting; absent without a location"`
	OwnerID            string `json:"owner_id,omitempty" doc:"The person or token that added the camera; absent for one staff added"`
	CaptureIntervalSet int    `json:"capture_interval_set_minutes" enum:"1,5,15" doc:"The capture interval as set for the camera; capture_interval_minutes is the effective one, which is slower when the account's plan does not allow the setting"`
	Unreviewed         bool   `json:"unreviewed" doc:"true for a private camera of a paying account that went live without a review. Making it public needs confirm_unreviewed, which is its review and clears this. Turning one down (reject-camera) also keeps the account from adding the same camera again without a review"`
	ReviewReason       string `json:"review_reason,omitempty" doc:"Why a camera that would have gone live without a review is waiting for one instead: the account is set to have everything reviewed, or NationCam turned the same camera down on this account before (with that note). Absent otherwise"`
}

// Branding is the pictures and links shown on a state's or location's page.
type Branding struct {
	HeroURL     string `json:"hero_url,omitempty" maxLength:"1000" doc:"An http(s) address or a local asset path"`
	HeroKind    string `json:"hero_kind,omitempty" enum:"image,video" doc:"video when left out"`
	LogoURL     string `json:"logo_url,omitempty" maxLength:"1000"`
	SponsorURL  string `json:"sponsor_url,omitempty" maxLength:"1000"`
	SponsorLink string `json:"sponsor_link,omitempty" maxLength:"1000"`
	TitleURL    string `json:"title_url,omitempty" maxLength:"1000"`
	TourismName string `json:"tourism_name,omitempty" maxLength:"200"`
	TourismURL  string `json:"tourism_url,omitempty" maxLength:"1000" doc:"An http(s) address"`
}

// check fills the default and applies the branding rules.
func (b *Branding) check(ctx context.Context) error {
	if b.HeroKind == "" {
		b.HeroKind = "video"
	}
	for _, f := range []struct{ field, val string }{
		{"hero_url", b.HeroURL}, {"logo_url", b.LogoURL}, {"sponsor_url", b.SponsorURL},
		{"sponsor_link", b.SponsorLink}, {"title_url", b.TitleURL},
	} {
		if !ValidBrandURL(f.val) {
			return invalid(ctx, "body.branding."+f.field, "must be empty, an http(s) address, or a local /api/uploads, /videos, /logos or /buttons path")
		}
	}
	if b.TourismURL != "" && !IsHTTPURL(b.TourismURL) {
		return invalid(ctx, "body.branding.tourism_url", "must be empty or an http(s) address")
	}
	return nil
}

// StaffLocation is a location with the fields only staff set.
type StaffLocation struct {
	Location
	About         string   `json:"about" doc:"The editorial copy on the location's page; may be empty"`
	Branding      Branding `json:"branding"`
	NOAAStationID string   `json:"noaa_station_id" doc:"The tide station to use. Empty: the nearest. none: no tides"`
	USGSSiteID    string   `json:"usgs_site_id" doc:"The river gauge to use. Empty: the nearest. none: no river stage"`
	OwnerID       string   `json:"owner_id,omitempty" doc:"The person or token that added the location; absent for one staff added"`
	Unreviewed    bool     `json:"unreviewed" doc:"true for a private location of a paying account that was approved without a review. Making it public needs confirm_unreviewed, which is its review and clears this. It can be turned down (reject-location) although it is approved"`
	ReviewReason  string   `json:"review_reason,omitempty" doc:"Why a location that would have been approved without a review is waiting for one instead: the account is set to have everything reviewed, or NationCam turned a location of this name down on this account before (with that note). Absent otherwise"`
}

func (d Deps) staffCamera(r db.ListCamerasV1Row) StaffCamera {
	c := StaffCamera{
		Camera: d.camera(r), Source: r.Src, StillSource: r.StillSrc, CameraVisibility: r.Visibility, OwnerID: r.OwnerID,
		LocationVisibility: r.SublocationVisibility, Unreviewed: r.AutoApproved, ReviewReason: r.ReviewReason,
		// The stored value with no plan applied (an empty Spec limits nothing).
		CaptureIntervalSet: plans.EffectiveCaptureMinutes(int(r.CaptureIntervalMinutes), plans.Spec{}),
	}
	if r.StreamID.Valid {
		c.StreamID = r.StreamID.String
	}
	return c
}

func staffLocation(r db.ListLocationsV1Row) StaffLocation {
	return StaffLocation{
		Location: location(r), About: r.About, OwnerID: r.OwnerID, Unreviewed: r.AutoApproved, ReviewReason: r.ReviewReason,
		NOAAStationID: r.NoaaStationID, USGSSiteID: r.UsgsSiteID,
		Branding: Branding{
			HeroURL: r.HeroUrl, HeroKind: r.HeroKind, LogoURL: r.LogoUrl, SponsorURL: r.SponsorUrl,
			SponsorLink: r.SponsorLink, TitleURL: r.TitleUrl, TourismName: r.TourismName, TourismURL: r.TourismUrl,
		},
	}
}

// cameraRow loads any camera by id, or 404.
func cameraRow(ctx context.Context, q Store, id int32) (db.ListCamerasV1Row, error) {
	rows, err := q.ListCamerasV1(ctx, db.ListCamerasV1Params{CameraID: &id, RowLimit: 1})
	if err != nil {
		return db.ListCamerasV1Row{}, fail(ctx, http.StatusInternalServerError, "camera lookup failed", err)
	}
	if len(rows) == 0 {
		return db.ListCamerasV1Row{}, fail(ctx, http.StatusNotFound, "camera not found")
	}
	return rows[0], nil
}

// locationRow loads any location by id, or 404.
func locationRow(ctx context.Context, q Store, id int32) (db.ListLocationsV1Row, error) {
	rows, err := q.ListLocationsV1(ctx, db.ListLocationsV1Params{LocationID: &id, RowLimit: 1})
	if err != nil {
		return db.ListLocationsV1Row{}, fail(ctx, http.StatusInternalServerError, "location lookup failed", err)
	}
	if len(rows) == 0 {
		return db.ListLocationsV1Row{}, fail(ctx, http.StatusNotFound, "location not found")
	}
	return rows[0], nil
}

// cameraChanged re-reads a camera after a staff change, tells its account's
// webhooks, and returns it in the staff shape. The event carries the ordinary
// camera shape: the source never leaves in a webhook.
func (d Deps) cameraChanged(ctx context.Context, id int32) (*staffCameraOutput, error) {
	row, err := cameraRow(ctx, d.Store, id)
	if err != nil {
		return nil, err
	}
	d.emit(ctx, row.AccountID, "camera.updated", d.camera(row))
	return &staffCameraOutput{Body: d.staffCamera(row)}, nil
}

func (d Deps) locationChanged(ctx context.Context, id int32) (*staffLocationOutput, error) {
	row, err := locationRow(ctx, d.Store, id)
	if err != nil {
		return nil, err
	}
	d.emit(ctx, row.AccountID, "location.updated", location(row))
	return &staffLocationOutput{Body: staffLocation(row)}, nil
}

// ── Inputs and outputs ───────────────────────────────────────────────

type staffCameraOutput struct{ Body StaffCamera }
type staffLocationOutput struct{ Body StaffLocation }

// RejectBody is the optional note of a rejection.
type RejectBody struct {
	Note string `json:"note,omitempty" maxLength:"2000" doc:"Shown to the account as the reason"`
}

type rejectCameraInput struct {
	CameraID int32 `path:"camera_id" minimum:"1" doc:"The camera"`
	Body     *RejectBody
}

type rejectLocationInput struct {
	LocationID int32 `path:"location_id" minimum:"1" doc:"The location"`
	Body       *RejectBody
}

func (b *RejectBody) note() string {
	if b == nil {
		return ""
	}
	return strings.TrimSpace(b.Note)
}

// VisibilityBody sets who can see a camera or location.
type VisibilityBody struct {
	Visibility string `json:"visibility" enum:"public,private"`
	// ConfirmUnreviewed is the second key on publishing something nobody at
	// NationCam has looked at.
	ConfirmUnreviewed bool `json:"confirm_unreviewed,omitempty" doc:"Send true to make public a camera or location that is unreviewed (it went live privately, on a paying account, with no review). Doing so is the review: look at it first. Without it such a row answers 422"`
}

// unreviewedRefusal is the 422 for making an unreviewed row public without
// saying so.
func unreviewedRefusal(ctx context.Context, what string) error {
	return invalid(ctx, "body.confirm_unreviewed",
		"this "+what+" went live privately without a review; look at it, then send confirm_unreviewed: true to make it public")
}

type cameraVisibilityInput struct {
	CameraID int32 `path:"camera_id" minimum:"1" doc:"The camera"`
	Body     VisibilityBody
}

type locationVisibilityInput struct {
	LocationID int32 `path:"location_id" minimum:"1" doc:"The location"`
	Body       VisibilityBody
}

// MoveBody names the account something moves to.
type MoveBody struct {
	AccountID int32 `json:"account_id" minimum:"1" doc:"The account it should belong to"`
}

type moveCameraInput struct {
	CameraID int32 `path:"camera_id" minimum:"1" doc:"The camera"`
	Body     MoveBody
}

type moveLocationInput struct {
	LocationID int32 `path:"location_id" minimum:"1" doc:"The location"`
	Body       MoveBody
}

// projectionValue is the projection as sent: an object, or null.
type projectionValue struct{ raw json.RawMessage }

func (p *projectionValue) UnmarshalJSON(b []byte) error {
	p.raw = bytes.Clone(b)
	return nil
}

func (projectionValue) Schema(huma.Registry) *huma.Schema {
	return &huma.Schema{
		Type: huma.TypeObject, Nullable: true, AdditionalProperties: true,
		Description: "A profile name plus optional tuning, for example {\"profile\":\"axis-p3807-pve\",\"tilt\":-45}; null turns the dewarp off",
	}
}

type projectionInput struct {
	CameraID int32 `path:"camera_id" minimum:"1" doc:"The camera"`
	Body     struct {
		Projection projectionValue `json:"projection"`
	}
}

type reviewQueueOutput struct {
	Body struct {
		Locations []StaffLocation `json:"locations" doc:"Pending locations, oldest first"`
		Cameras   []StaffCamera   `json:"cameras" doc:"Pending cameras, oldest first"`
	}
}

func pgText(s string) pgtype.Text {
	if s == "" {
		return pgtype.Text{}
	}
	return pgtype.Text{String: s, Valid: true}
}

// blockCamera records that staff turned down a camera which had gone live
// with no review: the account adding a camera at the same source address
// again gets it pending. A camera with no account, or one whose address was
// never recorded (added before the column, or by staff), has nothing to
// match on and is skipped.
func blockCamera(ctx context.Context, q Store, accountID *int32, sourceKey, note string) error {
	if accountID == nil || sourceKey == "" {
		return nil
	}
	if err := q.AddReviewBlock(ctx, db.AddReviewBlockParams{AccountID: *accountID, Kind: billing.BlockCamera,
		MatchKey: sourceKey, Note: note, CreatedBy: caller(ctx).UserID}); err != nil {
		return fail(ctx, http.StatusInternalServerError, "review block insert failed", err)
	}
	return nil
}

func registerStaff(api huma.API, d Deps) {
	store := d.Store
	pending := pgtype.Text{String: "pending", Valid: true}

	huma.Register(api, staffOp("get-review-queue", http.MethodGet, "/review-queue", "See what is waiting for review",
		"Every pending location and camera, oldest first, at most 200 of each: work the queue and ask again. "+
			"The staff lists with `status=pending` page through all of them."),
		func(ctx context.Context, _ *struct{}) (*reviewQueueOutput, error) {
			locs, err := store.ListLocationsV1(ctx, db.ListLocationsV1Params{Status: pending, RowLimit: maxPageSize})
			if err != nil {
				return nil, fail(ctx, http.StatusInternalServerError, "location list failed", err)
			}
			cams, err := store.ListCamerasV1(ctx, db.ListCamerasV1Params{Status: pending, RowLimit: maxPageSize})
			if err != nil {
				return nil, fail(ctx, http.StatusInternalServerError, "camera list failed", err)
			}
			out := &reviewQueueOutput{}
			out.Body.Locations = make([]StaffLocation, len(locs))
			for i, l := range locs {
				out.Body.Locations[i] = staffLocation(l)
			}
			out.Body.Cameras = make([]StaffCamera, len(cams))
			for i, c := range cams {
				out.Body.Cameras[i] = d.staffCamera(c)
			}
			return out, nil
		})

	// ── Review ───────────────────────────────────────────────────────

	huma.Register(api, staffOp("approve-camera", http.MethodPost, "/cameras/{camera_id}/approve", "Approve a camera",
		"A `pending` camera becomes `active`; any other status answers 409. If its location is still pending, the location is approved in the same step. "+
			"A camera at a location that was turned down cannot be approved (409)."),
		func(ctx context.Context, in *cameraPath) (*staffCameraOutput, error) {
			var approvedLocation *int32
			err := d.Tx(ctx, func(q Store) error {
				row, err := cameraRow(ctx, q, in.CameraID)
				if err != nil {
					return err
				}
				to, ok := CameraTransitions[[2]string{row.Status, "approve"}]
				if !ok {
					return fail(ctx, http.StatusConflict, fmt.Sprintf("a %s camera cannot be approved", row.Status))
				}
				if row.SublocationID != nil {
					switch row.SublocationStatus {
					case "pending":
						if err := q.SetSublocationStatus(ctx, db.SetSublocationStatusParams{SublocationID: *row.SublocationID, Status: "approved"}); err != nil {
							return fail(ctx, http.StatusInternalServerError, "location status update failed", err)
						}
						approvedLocation = row.SublocationID
					case "rejected":
						return fail(ctx, http.StatusConflict, "its location was turned down in review; the camera cannot be approved")
					}
				}
				if err := q.SetVideoStatus(ctx, db.SetVideoStatusParams{VideoID: row.VideoID, Status: to}); err != nil {
					return fail(ctx, http.StatusInternalServerError, "camera status update failed", err)
				}
				return nil
			})
			if err != nil {
				return nil, err
			}
			d.catalogChanged(ctx)
			if approvedLocation != nil {
				if _, err := d.locationChanged(ctx, *approvedLocation); err != nil {
					return nil, err
				}
			}
			return d.cameraChanged(ctx, in.CameraID)
		})

	huma.Register(api, staffOp("reject-camera", http.MethodPost, "/cameras/{camera_id}/reject", "Turn a camera down",
		"A `pending`, `active` or `paused` camera becomes `rejected`, with the note if one is given; any other status answers 409. "+
			"Its stream is stopped, not removed; if the streaming server cannot be reached the decision still stands.\n\n"+
			"Turning down a camera that is `unreviewed` (a paying account's private camera, live with no review) also records a block on its account for that camera's source address: "+
			"if the account adds a camera at the same address again, it is stored `pending` with `review_reason` set, for a normal review, instead of going live. "+
			"To have everything an account adds reviewed, set `always_review` in its billing."),
		func(ctx context.Context, in *rejectCameraInput) (*staffCameraOutput, error) {
			note := in.Body.note()
			var row db.ListCamerasV1Row
			err := d.Tx(ctx, func(q Store) error {
				var err error
				if row, err = cameraRow(ctx, q, in.CameraID); err != nil {
					return err
				}
				to, ok := CameraTransitions[[2]string{row.Status, "reject"}]
				if !ok {
					return fail(ctx, http.StatusConflict, fmt.Sprintf("a %s camera cannot be rejected", row.Status))
				}
				if err := q.SetVideoStatus(ctx, db.SetVideoStatusParams{VideoID: row.VideoID, Status: to, ReviewNote: note}); err != nil {
					return fail(ctx, http.StatusInternalServerError, "camera status update failed", err)
				}
				// It went live with no review: the account must not be able
				// to put the same camera back the same way.
				if row.AutoApproved {
					return blockCamera(ctx, q, row.AccountID, row.SourceKey, note)
				}
				return nil
			})
			if err != nil {
				return nil, err
			}
			d.stopStream(ctx, row.VideoID, row.StreamID)
			d.catalogChanged(ctx)
			return d.cameraChanged(ctx, in.CameraID)
		})

	huma.Register(api, staffOp("approve-location", http.MethodPost, "/locations/{location_id}/approve", "Approve a location",
		"A `pending` location becomes `approved`; any other status answers 409. Its cameras stay pending: each is approved on its own."),
		func(ctx context.Context, in *locationPath) (*staffLocationOutput, error) {
			row, err := locationRow(ctx, store, in.LocationID)
			if err != nil {
				return nil, err
			}
			to, ok := LocationTransitions[[2]string{row.Status, "approve"}]
			if !ok {
				return nil, fail(ctx, http.StatusConflict, fmt.Sprintf("a location that is %s cannot be approved", row.Status))
			}
			if err := store.SetSublocationStatus(ctx, db.SetSublocationStatusParams{SublocationID: row.SublocationID, Status: to}); err != nil {
				return nil, fail(ctx, http.StatusInternalServerError, "location status update failed", err)
			}
			d.catalogChanged(ctx)
			return d.locationChanged(ctx, in.LocationID)
		})

	huma.Register(api, staffOp("reject-location", http.MethodPost, "/locations/{location_id}/reject", "Turn a location down",
		"A `pending` location becomes `rejected`, with the note if one is given. "+
			"Its cameras that are still pending are rejected with the same note in the same step and their streams stopped; its active cameras are left alone.\n\n"+
			"An `approved` location can be turned down only while it is `unreviewed` (a paying account's private location, approved with no review). "+
			"Then its cameras that nobody reviewed either (pending ones, and active or paused ones that are `unreviewed`) are rejected with it and their streams stopped; a camera staff approved is left alone. "+
			"A block is recorded on the account for the location's name and for each of those cameras' source addresses, so that the account adding the same again gets it `pending`, for a normal review. "+
			"Any other status answers 409."),
		func(ctx context.Context, in *rejectLocationInput) (*staffLocationOutput, error) {
			note := in.Body.note()
			type stopped struct {
				id     int32
				stream pgtype.Text
			}
			var cascaded []stopped
			err := d.Tx(ctx, func(q Store) error {
				row, err := locationRow(ctx, q, in.LocationID)
				if err != nil {
					return err
				}
				to, ok := LocationTransitions[[2]string{row.Status, "reject"}]
				unreviewed := row.Status == "approved" && row.AutoApproved
				if unreviewed {
					to, ok = "rejected", true
				}
				if !ok {
					return fail(ctx, http.StatusConflict, fmt.Sprintf("a location that is %s cannot be rejected", row.Status))
				}
				if err := q.SetSublocationStatus(ctx, db.SetSublocationStatusParams{SublocationID: row.SublocationID, Status: to, ReviewNote: note}); err != nil {
					return fail(ctx, http.StatusInternalServerError, "location status update failed", err)
				}
				id := row.SublocationID
				if !unreviewed {
					rows, err := q.RejectPendingVideosInSublocation(ctx, db.RejectPendingVideosInSublocationParams{SublocationID: &id, ReviewNote: note})
					if err != nil {
						return fail(ctx, http.StatusInternalServerError, "camera status update failed", err)
					}
					for _, v := range rows {
						cascaded = append(cascaded, stopped{v.VideoID, v.StreamID})
					}
					return nil
				}
				// A location that was never reviewed: its unreviewed cameras
				// go with it, and neither can come back without a review.
				rows, err := q.RejectUnreviewedVideosInSublocation(ctx, db.RejectUnreviewedVideosInSublocationParams{SublocationID: &id, ReviewNote: note})
				if err != nil {
					return fail(ctx, http.StatusInternalServerError, "camera status update failed", err)
				}
				for _, v := range rows {
					cascaded = append(cascaded, stopped{v.VideoID, v.StreamID})
					if err := blockCamera(ctx, q, v.AccountID, v.SourceKey, note); err != nil {
						return err
					}
				}
				if key := plans.LocationKey(row.Name); row.AccountID != nil && key != "" {
					if err := q.AddReviewBlock(ctx, db.AddReviewBlockParams{AccountID: *row.AccountID, Kind: billing.BlockLocation,
						MatchKey: key, Note: note, CreatedBy: caller(ctx).UserID}); err != nil {
						return fail(ctx, http.StatusInternalServerError, "review block insert failed", err)
					}
				}
				return nil
			})
			if err != nil {
				return nil, err
			}
			d.catalogChanged(ctx)
			for _, v := range cascaded {
				d.stopStream(ctx, v.id, v.stream)
				if _, err := d.cameraChanged(ctx, v.id); err != nil {
					return nil, err
				}
			}
			return d.locationChanged(ctx, in.LocationID)
		})

	// ── Visibility and dewarp ────────────────────────────────────────

	huma.Register(api, staffOp("set-camera-visibility", http.MethodPut, "/cameras/{camera_id}/visibility", "Make a camera public or private",
		"A private camera leaves every public page, list and still at once; only its account's members can watch it. "+
			"A camera at a private location stays private whatever is set here. "+
			"Making public a camera that is `unreviewed` (a paying account's private camera, which went live with no review) answers 422 unless `confirm_unreviewed: true` is sent; that is its review, and the camera is no longer unreviewed afterwards."),
		func(ctx context.Context, in *cameraVisibilityInput) (*staffCameraOutput, error) {
			n, err := store.SetVideoVisibility(ctx, db.SetVideoVisibilityParams{
				VideoID: in.CameraID, Visibility: in.Body.Visibility, ConfirmUnreviewed: in.Body.ConfirmUnreviewed})
			if err != nil {
				return nil, fail(ctx, http.StatusInternalServerError, "camera update failed", err)
			}
			if n == 0 {
				// No such camera, or an unreviewed one not confirmed.
				if _, err := store.IsVideoUnreviewed(ctx, in.CameraID); isNotFound(err) {
					return nil, fail(ctx, http.StatusNotFound, "camera not found")
				} else if err != nil {
					return nil, fail(ctx, http.StatusInternalServerError, "camera lookup failed", err)
				}
				return nil, unreviewedRefusal(ctx, "camera")
			}
			d.streamsFollow(ctx) // a camera a freeze stopped may be in service now (DAN-627)
			d.catalogChanged(ctx)
			return d.cameraChanged(ctx, in.CameraID)
		})

	huma.Register(api, staffOp("set-location-visibility", http.MethodPut, "/locations/{location_id}/visibility", "Make a location public or private",
		"A private location hides itself and every camera in it. "+
			"Making public a location that is `unreviewed` (a paying account's private location, approved with no review) answers 422 unless `confirm_unreviewed: true` is sent. "+
			"Its cameras keep their own setting: a camera that went live without a review is private itself and stays so until its own visibility is changed."),
		func(ctx context.Context, in *locationVisibilityInput) (*staffLocationOutput, error) {
			n, err := store.SetSublocationVisibility(ctx, db.SetSublocationVisibilityParams{
				SublocationID: in.LocationID, Visibility: in.Body.Visibility, ConfirmUnreviewed: in.Body.ConfirmUnreviewed})
			if err != nil {
				return nil, fail(ctx, http.StatusInternalServerError, "location update failed", err)
			}
			if n == 0 {
				if _, err := store.IsSublocationUnreviewed(ctx, in.LocationID); isNotFound(err) {
					return nil, fail(ctx, http.StatusNotFound, "location not found")
				} else if err != nil {
					return nil, fail(ctx, http.StatusInternalServerError, "location lookup failed", err)
				}
				return nil, unreviewedRefusal(ctx, "location")
			}
			d.streamsFollow(ctx) // a camera a freeze stopped may be in service now (DAN-627)
			d.catalogChanged(ctx)
			return d.locationChanged(ctx, in.LocationID)
		})

	huma.Register(api, staffOp("set-camera-projection", http.MethodPut, "/cameras/{camera_id}/projection", "Set or clear a camera's dewarp",
		"For a multi-sensor camera whose frame has to be corrected by the viewer. The object is checked (unknown profile, unknown key or a value out of range answers 422) "+
			"and stored in a fixed form; null turns the dewarp off. The camera's stills are dewarped from then on."),
		func(ctx context.Context, in *projectionInput) (*staffCameraOutput, error) {
			p, err := dewarp.Parse(in.Body.Projection.raw)
			if err != nil {
				return nil, invalid(ctx, "body.projection", err.Error())
			}
			var stored json.RawMessage // nil is SQL NULL
			if p != nil {
				stored = p.Canonical()
			}
			n, err := store.SetVideoProjection(ctx, db.SetVideoProjectionParams{VideoID: in.CameraID, Projection: stored})
			if err != nil {
				return nil, fail(ctx, http.StatusInternalServerError, "camera update failed", err)
			}
			if n == 0 {
				return nil, fail(ctx, http.StatusNotFound, "camera not found")
			}
			d.catalogChanged(ctx)
			return d.cameraChanged(ctx, in.CameraID)
		})

	// ── Moves between accounts ───────────────────────────────────────

	target := func(ctx context.Context, accountID int32) error {
		if _, err := store.GetAccountV1(ctx, accountID); isNotFound(err) {
			return invalid(ctx, "body.account_id", "is not an account")
		} else if err != nil {
			return fail(ctx, http.StatusInternalServerError, "account lookup failed", err)
		}
		return nil
	}

	huma.Register(api, staffOp("move-camera", http.MethodPut, "/cameras/{camera_id}/account", "Move a camera to another account",
		"The camera now belongs to that account; who added it is not changed. Viewers of the old account who had it picked lose the pick. "+
			"Its archived photos move to the new account's storage area in the same step, keep their addresses, and from then on are kept for as long as the new account's plan says. "+
			"The new account's webhooks get `camera.updated`."),
		func(ctx context.Context, in *moveCameraInput) (*staffCameraOutput, error) {
			before, err := cameraRow(ctx, store, in.CameraID)
			if err != nil {
				return nil, err
			}
			if err := target(ctx, in.Body.AccountID); err != nil {
				return nil, err
			}
			account := in.Body.AccountID
			err = d.Tx(ctx, func(q Store) error {
				if err := q.AssignVideoAccount(ctx, db.AssignVideoAccountParams{VideoID: in.CameraID, AccountID: &account}); err != nil {
					return err
				}
				return q.DropStaleVideoPicks(ctx)
			})
			if err != nil {
				return nil, fail(ctx, http.StatusInternalServerError, "camera move failed", err)
			}
			d.relocateFrames(in.CameraID, before.AccountID, account)
			d.streamsFollow(ctx) // a camera a freeze stopped may be in service now (DAN-627)
			d.catalogChanged(ctx)
			return d.cameraChanged(ctx, in.CameraID)
		})

	huma.Register(api, staffOp("move-location", http.MethodPut, "/locations/{location_id}/account", "Move a location to another account",
		"The location and every camera in it now belong to that account, in one step. Viewers of the old account lose their picks of those cameras. "+
			"The cameras' archived photos move to the new account's storage area, keep their addresses, and from then on are kept for as long as the new account's plan says. "+
			"The new account's webhooks get `location.updated`."),
		func(ctx context.Context, in *moveLocationInput) (*staffLocationOutput, error) {
			if _, err := locationRow(ctx, store, in.LocationID); err != nil {
				return nil, err
			}
			if err := target(ctx, in.Body.AccountID); err != nil {
				return nil, err
			}
			account, loc := in.Body.AccountID, in.LocationID
			// Who each camera belongs to now: where its frames are moved from.
			before, err := store.ListSublocationVideoOwners(ctx, &loc)
			if err != nil {
				return nil, fail(ctx, http.StatusInternalServerError, "location move failed", err)
			}
			err = d.Tx(ctx, func(q Store) error {
				if err := q.AssignSublocationAccount(ctx, db.AssignSublocationAccountParams{SublocationID: loc, AccountID: &account}); err != nil {
					return err
				}
				if err := q.AssignSublocationVideosAccount(ctx, db.AssignSublocationVideosAccountParams{SublocationID: &loc, AccountID: &account}); err != nil {
					return err
				}
				return q.DropStaleVideoPicks(ctx)
			})
			if err != nil {
				return nil, fail(ctx, http.StatusInternalServerError, "location move failed", err)
			}
			for _, cam := range before {
				d.relocateFrames(cam.VideoID, cam.AccountID, account)
			}
			d.streamsFollow(ctx) // a camera a freeze stopped may be in service now (DAN-627)
			d.catalogChanged(ctx)
			return d.locationChanged(ctx, in.LocationID)
		})
}

// relocateFrames moves a camera's archived frames to the area of the account
// it has just been given (DAN-585). The unversioned move routes call the same
// archive.Store.MoveCamera; see there for what a failure means.
func (d Deps) relocateFrames(videoID int32, from *int32, to int32) {
	d.Snapshots.MoveCamera(videoID, from, to)
}
