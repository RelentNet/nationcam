package apiv1

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/billing"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	mw "github.com/brandon-relentnet/nationcam/api/internal/middleware"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
	"github.com/brandon-relentnet/nationcam/api/internal/restreamer"
)

const scopeWriteCameras = "write:cameras"

// Bounds on what a caller may write.
const (
	maxCameraName  = 120   // the name becomes the slug too
	maxCameraAbout = 20000 // same bound as the admin's About copy
)

// createsPerMinute bounds camera creation across the whole server: each one
// starts a process on the streaming server. Per-token limits come with the
// rate-limit work; this is the same guard POST /me/videos has.
const createsPerMinute = 10

// Streams is the streaming server, as far as cameras need it. nil when none
// is configured: creating a camera, and pausing, resuming or deleting one
// that has a stream, then answer 503.
type Streams interface {
	// Create starts ingesting rtspURL and returns the stream's id and the
	// source address to store on the camera.
	Create(ctx context.Context, name, rtspURL string) (streamID, src string, err error)
	// Command sends "start" or "stop" to a stream.
	Command(ctx context.Context, streamID, command string) error
	// Delete removes a stream. One that is already gone is not an error.
	Delete(ctx context.Context, streamID string) error
}

// Limits are the bounds on the cameras of an account that has no number of
// cameras paid for. Zero means no bound. What one account's limits are is
// plans.Creating's answer (Deps.creating).
type Limits = plans.Limits

// streamFailed answers for a streaming-server failure: the cause is logged,
// the caller is told only that the streaming server did not do it.
func streamFailed(ctx context.Context, what string, cameraID int32, err error) error {
	slog.Error("v1 camera: streaming server call failed",
		"request_id", mw.RequestIDFrom(ctx), "action", what, "camera_id", cameraID, "error", err)
	return fail(ctx, http.StatusBadGateway, "the streaming server could not "+what+" this camera; nothing was changed")
}

func noStreams(ctx context.Context) error {
	return fail(ctx, http.StatusServiceUnavailable, "camera streaming is not set up on this server")
}

func invalid(ctx context.Context, field, msg string) error {
	return fail(ctx, http.StatusUnprocessableEntity, "validation failed",
		&huma.ErrorDetail{Location: field, Message: msg})
}

// actor is who a write is recorded against: the signed-in person, or the
// token.
func actor(p *Principal) string {
	if p.Kind == "token" {
		return fmt.Sprintf("api-token:%d", p.TokenID)
	}
	return p.UserID
}

// mayWriteAccount is the rule for changing an account's cameras and
// locations: a token of
// that account, an admin of it, or NationCam staff. A viewer gets 403; anyone
// else 404, so the account is not shown to exist.
func mayWriteAccount(ctx context.Context, store Store, accountID int32) error {
	p := caller(ctx)
	access, err := accessTo(ctx, store, p, accountID)
	switch {
	case err != nil:
		return fail(ctx, http.StatusInternalServerError, "membership lookup failed", err)
	case access == accessNone:
		return fail(ctx, http.StatusNotFound, "account not found")
	case p.Kind == "token", access == accessAdmin:
		return nil
	}
	return fail(ctx, http.StatusForbidden, "viewers of an account cannot change it")
}

// writableCamera loads a camera the caller may change.
func writableCamera(ctx context.Context, store Store, cameraID int32) (db.ListCamerasV1Row, error) {
	row, err := oneCamera(ctx, store, cameraID)
	if err != nil {
		return row, err
	}
	if row.AccountID == nil {
		return row, nil // only staff can see a camera with no account
	}
	return row, mayWriteAccount(ctx, store, *row.AccountID)
}

// ── Inputs ───────────────────────────────────────────────────────────

type createCameraInput struct {
	AccountID int32 `path:"account_id" minimum:"1" doc:"The account"`
	Body      struct {
		Name       string `json:"name" minLength:"1" maxLength:"120"`
		RTSPURL    string `json:"rtsp_url" minLength:"1" maxLength:"2000" doc:"Where the camera's video is read from: an rtsp:// or rtsps:// address. It is stored on the streaming server and never returned by this API" example:"rtsp://user:pass@camera.example.com:554/stream1"`
		LocationID int32  `json:"location_id" minimum:"1" doc:"One of the account's locations; the camera takes its state from it"`
		About      string `json:"about,omitempty" maxLength:"20000" doc:"Plain-text description"`
	}
}

type createCameraOutput struct {
	Location string `header:"Location"`
	Body     Camera
}

type updateCameraInput struct {
	CameraID int32 `path:"camera_id" minimum:"1" doc:"The camera"`
	Body     struct {
		Name  *string `json:"name,omitempty" minLength:"1" maxLength:"120"`
		About *string `json:"about,omitempty" maxLength:"20000" doc:"Plain-text description; an empty string clears it"`
	}
}

func registerCameraWrites(api huma.API, d Deps) {
	store := d.Store
	tags := []string{"Cameras"}
	creates := mw.NewRateLimiter(createsPerMinute, time.Minute)

	reread := func(ctx context.Context, id int32) (*cameraOutput, error) {
		rows, err := store.ListCamerasV1(ctx, db.ListCamerasV1Params{CameraID: &id, RowLimit: 1})
		if err != nil || len(rows) == 0 {
			return nil, fail(ctx, http.StatusInternalServerError, "camera lookup failed", err)
		}
		return &cameraOutput{Body: d.camera(rows[0])}, nil
	}
	changed := func(ctx context.Context) {
		if d.CatalogChanged != nil {
			d.CatalogChanged(ctx)
		}
	}
	rereadAndEmit := func(ctx context.Context, row db.ListCamerasV1Row, event string) (*cameraOutput, error) {
		out, err := reread(ctx, row.VideoID)
		if err == nil {
			d.emit(ctx, row.AccountID, event, out.Body)
		}
		return out, err
	}

	huma.Register(api, huma.Operation{
		OperationID:   "create-account-camera",
		Method:        http.MethodPost,
		Path:          "/accounts/{account_id}/cameras",
		Summary:       "Add a camera",
		DefaultStatus: http.StatusCreated,
		Description: "Starts reading the camera's video and adds the camera to the account at one of its locations. " +
			"A new camera is `pending`: it is not shown publicly until NationCam has reviewed it. " +
			"The one exception: on an account that pays for private cameras, a camera added to one of its private locations is `active` and `private` at once, with no review, and its members can watch it straight away; it is on no public page, and only NationCam staff can make it public. " +
			"An account has a limit on how many cameras it holds and how many it may add in 24 hours (see the account's `limits`: the number of cameras its plan covers when it has one); past either, the answer is 429. " +
			"An account that has not been paid for yet, or is frozen for non-payment, cannot add one (403), and nothing is started on the streaming server for it. " +
			"An account that has more private cameras in service than it pays for (see `over_seats` in its billing) cannot add one either (429) until cameras are removed or seats added. " +
			"A camera NationCam turned down before on this account, or any camera of an account NationCam has set to review everything, is `pending` like any other.",
		Tags:     tags,
		Security: requires(scopeWriteCameras),
	}, func(ctx context.Context, in *createCameraInput) (*createCameraOutput, error) {
		if err := mayWriteAccount(ctx, store, in.AccountID); err != nil {
			return nil, err
		}
		rule, err := d.creating(ctx, in.AccountID)
		if err != nil {
			return nil, err
		}
		if d.Streams == nil {
			return nil, noStreams(ctx)
		}
		name, about := strings.TrimSpace(in.Body.Name), strings.TrimSpace(in.Body.About)
		if name == "" {
			return nil, invalid(ctx, "body.name", "must not be blank")
		}
		if err := restreamer.ValidateRTSPURL(in.Body.RTSPURL); err != nil {
			return nil, invalid(ctx, "body.rtsp_url", err.Error())
		}

		loc, err := store.GetSublocationForOwner(ctx, in.Body.LocationID)
		switch {
		case isNotFound(err), err == nil && (loc.AccountID == nil || *loc.AccountID != in.AccountID):
			return nil, invalid(ctx, "body.location_id", "is not one of this account's locations")
		case err != nil:
			return nil, fail(ctx, http.StatusInternalServerError, "location lookup failed", err)
		case loc.Status == "rejected":
			return nil, fail(ctx, http.StatusConflict, "this location was turned down in review; cameras cannot be added to it")
		}

		// Limits before anything is started on the streaming server.
		account := &in.AccountID
		total, err := store.CountAccountVideos(ctx, account)
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "camera count failed", err)
		}
		lastDay, err := store.CountAccountVideosSince(ctx, db.CountAccountVideosSinceParams{
			AccountID: account, CreatedAt: d.now().Add(-24 * time.Hour),
		})
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "camera count failed", err)
		}
		// Over its seats: nothing is added until it is back within them.
		if why := rule.OverSeats(); why != "" {
			return nil, fail(ctx, http.StatusTooManyRequests, why)
		}
		if why := rule.OverLimit(int(total), int(lastDay)); why != "" {
			return nil, fail(ctx, http.StatusTooManyRequests, why)
		}
		if !creates.Allow() {
			return nil, fail(ctx, http.StatusTooManyRequests, "too many cameras are being added right now; try again in a minute")
		}

		streamID, src, err := d.Streams.Create(ctx, name, in.Body.RTSPURL)
		if err != nil {
			return nil, streamFailed(ctx, "start", 0, err)
		}
		// The row, under the account's lock: the checks above were made
		// without it, so cameras added in parallel could each have passed
		// them. billing.AddCamera counts again and decides how the camera is
		// stored: pending, or live at once in a private location of a paying
		// account, unless the account's switch or a block holds it for review.
		who := actor(caller(ctx))
		locID := loc.SublocationID
		var id int32
		err = d.Tx(ctx, func(q Store) error {
			var err error
			id, err = billing.AddCamera(ctx, q, d.Limits, d.now(), billing.NewCamera{
				LocationVisibility: loc.Visibility, LocationStatus: loc.Status,
				SourceAddress: in.Body.RTSPURL, Staff: caller(ctx).Admin,
				Row: db.CreateOwnerVideoParams{
					Title: name, Src: src, Type: "application/x-mpegURL",
					StateID: loc.StateID, SublocationID: &locID, About: about,
					OwnerID: who, AccountID: account,
					StreamID: pgtype.Text{String: streamID, Valid: true}, CreatedBy: who,
				},
			})
			return err
		})
		if err != nil {
			// The row was not stored after the stream was started: take the
			// stream back down so it does not run unowned.
			if derr := d.Streams.Delete(ctx, streamID); derr != nil {
				slog.Error("orphaned stream after failed camera insert", "stream_id", streamID, "error", derr)
			}
			var refused *billing.Refused
			if errors.As(err, &refused) {
				status := http.StatusTooManyRequests
				if refused.Forbidden {
					status = http.StatusForbidden
				}
				return nil, fail(ctx, status, refused.Why)
			}
			return nil, fail(ctx, http.StatusInternalServerError, "camera insert failed", err)
		}
		changed(ctx)
		out, err := reread(ctx, id)
		if err != nil {
			return nil, err
		}
		d.emit(ctx, account, "camera.created", out.Body)
		return &createCameraOutput{Location: fmt.Sprintf("%s/cameras/%d", PublicPath, id), Body: out.Body}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "update-camera",
		Method:      http.MethodPatch,
		Path:        "/cameras/{camera_id}",
		Summary:     "Edit a camera",
		Description: "Changes the name, the description, or both; a field left out is left alone. " +
			"The video source, the location and the status are not changed here.",
		Tags:     tags,
		Security: requires(scopeWriteCameras),
	}, func(ctx context.Context, in *updateCameraInput) (*cameraOutput, error) {
		row, err := writableCamera(ctx, store, in.CameraID)
		if err != nil {
			return nil, err
		}
		if in.Body.Name == nil && in.Body.About == nil {
			return nil, invalid(ctx, "body", "give name, about, or both")
		}
		arg := db.UpdateOwnerVideoParams{VideoID: row.VideoID, Title: row.Title, About: row.About}
		if in.Body.Name != nil {
			if arg.Title = strings.TrimSpace(*in.Body.Name); arg.Title == "" {
				return nil, invalid(ctx, "body.name", "must not be blank")
			}
		}
		if in.Body.About != nil {
			arg.About = strings.TrimSpace(*in.Body.About)
		}
		if err := store.UpdateOwnerVideo(ctx, arg); err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "camera update failed", err)
		}
		changed(ctx)
		return rereadAndEmit(ctx, row, "camera.updated")
	})

	// Pause and resume: the streaming server must do it before the camera
	// says so, so a camera never claims a state its stream is not in.
	action := func(name, command string) func(context.Context, *cameraPath) (*cameraOutput, error) {
		return func(ctx context.Context, in *cameraPath) (*cameraOutput, error) {
			row, err := writableCamera(ctx, store, in.CameraID)
			if err != nil {
				return nil, err
			}
			to, ok := CameraTransitions[[2]string{row.Status, name}]
			if !ok {
				return nil, fail(ctx, http.StatusConflict, fmt.Sprintf("a %s camera cannot be %sd", row.Status, name))
			}
			// Resuming a private camera would start the stream a freeze
			// stopped (DAN-627). Pausing, and a public camera, are not affected.
			if name == "resume" && row.AccountID != nil && cameraPrivate(row) {
				if err := d.accountInService(ctx, *row.AccountID); err != nil {
					return nil, err
				}
				// An account over its seats resumes no private camera.
				if r, err := store.GetAccountPlan(ctx, *row.AccountID); err == nil {
					if why := billing.CreationOf(r, d.Limits, d.now()).Seats.Message(); why != "" {
						return nil, fail(ctx, http.StatusForbidden, why)
					}
				} else if !isNotFound(err) {
					return nil, fail(ctx, http.StatusInternalServerError, "account plan lookup failed", err)
				}
			}
			if row.StreamID.Valid {
				if d.Streams == nil {
					return nil, noStreams(ctx)
				}
				if err := d.Streams.Command(ctx, row.StreamID.String, command); err != nil {
					return nil, streamFailed(ctx, name, row.VideoID, err)
				}
			}
			if err := store.SetVideoStatus(ctx, db.SetVideoStatusParams{VideoID: row.VideoID, Status: to, ReviewNote: row.ReviewNote}); err != nil {
				return nil, fail(ctx, http.StatusInternalServerError, "camera status update failed", err)
			}
			changed(ctx)
			return rereadAndEmit(ctx, row, "camera."+name+"d") // camera.paused, camera.resumed
		}
	}

	huma.Register(api, huma.Operation{
		OperationID: "pause-camera",
		Method:      http.MethodPost,
		Path:        "/cameras/{camera_id}/pause",
		Summary:     "Pause a camera",
		Description: "Stops reading the camera's video. Only an `active` camera can be paused; any other status answers 409. A public camera stays listed, with a placeholder.",
		Tags:        tags,
		Security:    requires(scopeWriteCameras),
	}, action("pause", "stop"))

	huma.Register(api, huma.Operation{
		OperationID: "resume-camera",
		Method:      http.MethodPost,
		Path:        "/cameras/{camera_id}/resume",
		Summary:     "Resume a camera",
		Description: "Starts reading a paused camera's video again. Only a `paused` camera can be resumed; any other status answers 409. A private camera of an account that is frozen for non-payment, or that has more private cameras in service than it pays for, cannot be resumed (403).",
		Tags:        tags,
		Security:    requires(scopeWriteCameras),
	}, action("resume", "start"))

	huma.Register(api, huma.Operation{
		OperationID:   "delete-camera",
		Method:        http.MethodDelete,
		Path:          "/cameras/{camera_id}",
		Summary:       "Delete a camera",
		DefaultStatus: http.StatusNoContent,
		Description:   "Stops reading the camera's video and removes the camera. This cannot be undone.",
		Tags:          tags,
		Security:      requires(scopeWriteCameras),
	}, func(ctx context.Context, in *cameraPath) (*struct{}, error) {
		row, err := writableCamera(ctx, store, in.CameraID)
		if err != nil {
			return nil, err
		}
		if row.StreamID.Valid {
			if d.Streams == nil {
				return nil, noStreams(ctx)
			}
			if err := d.Streams.Delete(ctx, row.StreamID.String); err != nil {
				return nil, streamFailed(ctx, "stop", row.VideoID, err)
			}
		}
		if err := store.DeleteVideo(ctx, row.VideoID); err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "camera delete failed", err)
		}
		changed(ctx)
		d.emit(ctx, row.AccountID, "camera.deleted", map[string]any{"id": row.VideoID, "name": row.Title})
		return nil, nil
	})
}
