package handler

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/brandon-relentnet/nationcam/api/internal/billing"
	"github.com/brandon-relentnet/nationcam/api/internal/cache"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/middleware"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
	"github.com/brandon-relentnet/nationcam/api/internal/restreamer"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// Owner endpoints (DAN-39, accounts DAN-381): everything under /me, mounted
// behind middleware.RequireUser. Rows belong to an account; the token's
// `sub` is matched against the account's members. Every row write goes
// through loadOwnedSublocation / loadOwnedVideo, which answer 404 on no row
// and 403 unless the caller is an admin of the row's account (a viewer is
// told viewers cannot change it). owner_id stays the creating user. Admin-
// owned legacy rows have no account and are therefore never reachable here.
//
// Nothing here is Redis-cached (responses are per user), but every write
// flushes the public catalog caches: a sublocation edit changes the public
// page once approved, and every status transition changes what the public
// lists return.

// ── GET /me ──────────────────────────────────────────────────────────

type meLimits struct {
	MaxCameras int `json:"max_cameras"`
	PerDay     int `json:"per_day"`
}

type meCounts struct {
	Sublocations int32 `json:"sublocations"`
	Videos       int32 `json:"videos"`
}

type meResponse struct {
	UserID  string   `json:"user_id"`
	IsAdmin bool     `json:"is_admin"`
	Limits  meLimits `json:"limits"`
	Counts  meCounts `json:"counts"`
	// Added by DAN-381 (GET /me only gains fields): the caller's personal
	// account (null until they create their first location) and every
	// account they belong to with their role. limits apply per account.
	PersonalAccountID *int32                 `json:"personal_account_id"`
	Accounts          []db.ListMyAccountsRow `json:"accounts"`
}

// GetMe handles GET /me — who the caller is, whether the token carries the
// admin scope, the per-account limits, and the counts of their personal
// account (for a migrated owner exactly the rows they owned before
// accounts), plus every account they belong to. Works for admins too.
func GetMe(store ownerStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		user := middleware.UserID(ctx)

		accounts, err := store.ListMyAccounts(ctx, user)
		if err != nil {
			writeInternalError(w, r, err)
			return
		}
		resp := meResponse{
			UserID:   user,
			IsAdmin:  middleware.IsAdmin(ctx),
			Limits:   meLimits{MaxCameras: ownerMaxCameras, PerDay: ownerCamerasPerDay},
			Accounts: accounts,
		}
		for _, a := range accounts {
			if a.Personal {
				id := a.AccountID
				resp.PersonalAccountID = &id
				resp.Counts = meCounts{Sublocations: a.SublocationCount, Videos: a.VideoCount}
			}
		}
		writeJSON(w, http.StatusOK, resp)
	}
}

// ── Sublocations ─────────────────────────────────────────────────────

// ownerSublocationRequest is the body of POST and PUT /me/sublocations. It is
// the host/visit subset of the admin body — no branding, no editorial copy,
// no conditions overrides; those stay admin-only.
type ownerSublocationRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	StateID     int32  `json:"state_id"`
	// AccountID (create only, optional) files the location under an account
	// the caller administers; omitted means their personal account. Ignored
	// on update — moving a location between accounts is a NationCam admin
	// action (PUT /sublocations/{id}/account).
	AccountID *int32 `json:"account_id,omitempty"`
	// Visibility (create only, optional): public or private. Left out it is
	// private on an account that pays for private cameras and public on any
	// other; private on an account that does not pay for it is a 403.
	Visibility string `json:"visibility,omitempty"`
	hostInput
}

// ownerSublocationMaxName bounds the free-text fields an owner can write.
const (
	ownerSublocationMaxName = 120
	ownerMaxDescription     = 2000
)

func (req *ownerSublocationRequest) normalize() string {
	req.Name = strings.TrimSpace(req.Name)
	req.Description = strings.TrimSpace(req.Description)
	if req.Name == "" || req.StateID == 0 {
		return "name and state_id are required"
	}
	if len(req.Name) > ownerSublocationMaxName {
		return "name must be at most 120 characters"
	}
	if len(req.Description) > ownerMaxDescription {
		return "description must be at most 2000 characters"
	}
	if v := req.Visibility; v != "" && v != visibilityPublic && v != visibilityPrivate {
		return "visibility must be public or private"
	}
	return req.normalizeHost()
}

// ListMySublocations handles GET /me/sublocations — every sublocation the
// caller can see through their accounts, any status, with its review note.
func ListMySublocations(store ownerStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rows, err := store.ListOwnerSublocations(r.Context(), middleware.UserID(r.Context()))
		if err != nil {
			writeInternalError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, rows)
	}
}

// CreateMySublocation handles POST /me/sublocations — a new sublocation in
// status pending, created by the caller, in their personal account (made on
// first use) or in the account_id they administer.
func CreateMySublocation(store ownerStore, c *cache.Cache) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req ownerSublocationRequest
		if err := readJSON(r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if msg := req.normalize(); msg != "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg})
			return
		}

		ctx := r.Context()
		accountID := req.AccountID
		if accountID == nil {
			id, err := ensurePersonalAccount(ctx, store, middleware.UserID(ctx))
			if err != nil {
				writeInternalError(w, r, err)
				return
			}
			accountID = &id
		}
		if !requireAccountAdmin(w, r, store, accountID, "account") {
			return
		}
		rule, ok := accountCreating(w, r, store, accountID, time.Now())
		if !ok {
			return
		}
		stored, refusal := rule.Location(req.Visibility)
		if refusal != "" {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": refusal})
			return
		}
		// A location staff turned down on this account before is held for a
		// review instead of going live (as /api/v1).
		stored, err := billing.Reviewed(ctx, store, *accountID, billing.BlockLocation, plans.LocationKey(req.Name), stored)
		if err != nil {
			writeInternalError(w, r, err)
			return
		}
		id, err := store.CreateOwnerSublocation(ctx, db.CreateOwnerSublocationParams{
			Status:       stored.Status,
			Visibility:   stored.Visibility,
			AutoApproved: stored.AutoApproved,
			ReviewReason: stored.ReviewReason,
			Name:         req.Name,
			Description:  req.Description,
			StateID:      req.StateID,
			Address:      req.Address,
			Lat:          req.Lat,
			Lng:          req.Lng,
			HostName:     req.HostName,
			HostUrl:      req.HostURL,
			HostSince:    req.HostSince,
			OwnerID:      middleware.UserID(ctx),
			AccountID:    accountID,
		})
		if err != nil {
			if isForeignKeyViolation(err) {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown state_id"})
				return
			}
			writeInternalError(w, r, err)
			return
		}

		row, err := store.GetSublocationForOwner(ctx, id)
		if err != nil {
			writeInternalError(w, r, err)
			return
		}
		invalidateCatalog(ctx, c)
		writeJSON(w, http.StatusCreated, row)
	}
}

// UpdateMySublocation handles PUT /me/sublocations/{id} — same fields as
// create; status and review note are left as they are.
func UpdateMySublocation(store ownerStore, c *cache.Cache) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sub, ok := loadOwnedSublocation(w, r, store)
		if !ok {
			return
		}
		var req ownerSublocationRequest
		if err := readJSON(r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if msg := req.normalize(); msg != "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg})
			return
		}

		ctx := r.Context()
		if err := store.UpdateOwnerSublocation(ctx, db.UpdateOwnerSublocationParams{
			SublocationID: sub.SublocationID,
			Name:          req.Name,
			Description:   req.Description,
			StateID:       req.StateID,
			Address:       req.Address,
			Lat:           req.Lat,
			Lng:           req.Lng,
			HostName:      req.HostName,
			HostUrl:       req.HostURL,
			HostSince:     req.HostSince,
		}); err != nil {
			if isForeignKeyViolation(err) {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown state_id"})
				return
			}
			writeInternalError(w, r, err)
			return
		}

		row, err := store.GetSublocationForOwner(ctx, sub.SublocationID)
		if err != nil {
			writeInternalError(w, r, err)
			return
		}
		invalidateCatalog(ctx, c)
		writeJSON(w, http.StatusOK, row)
	}
}

// DeleteMySublocation handles DELETE /me/sublocations/{id} — only while it
// has no cameras (any status); 409 otherwise, so a camera is never orphaned
// or silently detached.
func DeleteMySublocation(store ownerStore, c *cache.Cache) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sub, ok := loadOwnedSublocation(w, r, store)
		if !ok {
			return
		}
		ctx := r.Context()
		id := sub.SublocationID
		n, err := store.CountVideosInSublocation(ctx, &id)
		if err != nil {
			writeInternalError(w, r, err)
			return
		}
		if n > 0 {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "delete or move its cameras first"})
			return
		}
		if err := store.DeleteSublocation(ctx, id); err != nil {
			writeInternalError(w, r, err)
			return
		}
		invalidateCatalog(ctx, c)
		w.WriteHeader(http.StatusNoContent)
	}
}

// ── Videos ───────────────────────────────────────────────────────────

type createMyVideoRequest struct {
	Title         string `json:"title"`
	RTSPURL       string `json:"rtsp_url"`
	SublocationID int32  `json:"sublocation_id"`
	aboutInput
}

type updateMyVideoRequest struct {
	Title string `json:"title"`
	aboutInput
}

// ownerVideoMaxTitle bounds a camera title (it becomes the slug too).
const ownerVideoMaxTitle = 120

// ListMyVideos handles GET /me/videos — every camera the caller can see
// through their accounts (see CanViewCamera), any
// status, with its review note and sublocation.
func ListMyVideos(store ownerStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rows, err := store.ListOwnerVideos(r.Context(), middleware.UserID(r.Context()))
		if err != nil {
			writeInternalError(w, r, err)
			return
		}
		out, err := memberVideosOf(r.Context(), store, rows)
		if err != nil {
			writeInternalError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}
}

// CreateMyVideo handles POST /me/videos — validates the RTSP URL, creates
// the Restreamer ingest (same process config as POST /streams), and stores
// the camera in status pending with its stream id and HLS URL. The two
// owner limits are checked first so no process is created for a request
// that will be refused. rc may be nil (Restreamer not configured): 503.
func CreateMyVideo(store ownerStore, c *cache.Cache, rc *restreamer.Client) http.HandlerFunc {
	return createMyVideo(store, c, rc, time.Now)
}

func createMyVideo(store ownerStore, c *cache.Cache, rc *restreamer.Client, now func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if rc == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "stream management is not configured"})
			return
		}

		var req createMyVideoRequest
		if err := readJSON(r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		req.Title = strings.TrimSpace(req.Title)
		if req.Title == "" || req.SublocationID == 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "title and sublocation_id are required"})
			return
		}
		if len(req.Title) > ownerVideoMaxTitle {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "title must be at most 120 characters"})
			return
		}
		if err := restreamer.ValidateRTSPURL(req.RTSPURL); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if msg := req.normalizeAbout(); msg != "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg})
			return
		}

		ctx := r.Context()
		owner := middleware.UserID(ctx)

		// The sublocation must belong to an account the caller administers —
		// the camera joins that same account.
		sub, err := store.GetSublocationForOwner(ctx, req.SublocationID)
		if err != nil {
			if isNotFound(err) {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "sublocation not found"})
				return
			}
			writeInternalError(w, r, err)
			return
		}
		if !requireAccountAdmin(w, r, store, sub.AccountID, "sublocation") {
			return
		}
		rule, ok := accountCreating(w, r, store, sub.AccountID, now())
		if !ok {
			return
		}
		if sub.Status == statusRejected {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "this sublocation was rejected"})
			return
		}

		// Limits, per account, before anything is created on Restreamer.
		total, err := store.CountAccountVideos(ctx, sub.AccountID)
		if err != nil {
			writeInternalError(w, r, err)
			return
		}
		today, err := store.CountAccountVideosSince(ctx, db.CountAccountVideosSinceParams{
			AccountID: sub.AccountID,
			CreatedAt: now().Add(-24 * time.Hour),
		})
		if err != nil {
			writeInternalError(w, r, err)
			return
		}
		// Over its seats: nothing is added until it is back within them.
		if why := rule.OverSeats(); why != "" {
			writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": why})
			return
		}
		if why := rule.OverLimit(int(total), int(today)); why != "" {
			writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": why})
			return
		}

		streamID, err := createIngestStream(ctx, rc, req.Title, req.RTSPURL)
		if err != nil {
			status, msg := mapRestreamerError(err)
			writeJSON(w, status, map[string]string{"error": msg})
			return
		}

		// The row, under the account's lock (billing.AddCamera, the same as
		// /api/v1): the checks above were made without it, so cameras added
		// in parallel could each have passed them. It counts again and
		// decides how the camera is stored: pending, or live at once in a
		// private location of a paying account, unless the account's switch
		// or a block holds it for review.
		subID := sub.SublocationID
		var id int32
		err = store.Tx(ctx, func(q ownerQueries) error {
			var err error
			id, err = billing.AddCamera(ctx, q, ownerLimits, now(), billing.NewCamera{
				LocationVisibility: sub.Visibility, LocationStatus: sub.Status, SourceAddress: req.RTSPURL,
				Row: db.CreateOwnerVideoParams{
					Title:         req.Title,
					Src:           rc.HLSURL(streamID),
					Type:          "application/x-mpegURL",
					StateID:       sub.StateID,
					SublocationID: &subID,
					About:         req.About,
					OwnerID:       owner,
					AccountID:     sub.AccountID,
					StreamID:      pgtype.Text{String: streamID, Valid: true},
					CreatedBy:     owner,
				},
			})
			return err
		})
		if err != nil {
			// The row was not stored after the process was created: take the
			// process back down so it does not run unowned.
			if derr := deleteIngestStream(ctx, rc, streamID); derr != nil {
				slog.Error("orphaned stream after failed camera insert", "stream_id", streamID, "error", derr)
			}
			var refused *billing.Refused
			if errors.As(err, &refused) {
				status := http.StatusTooManyRequests
				if refused.Forbidden {
					status = http.StatusForbidden
				}
				writeJSON(w, status, map[string]string{"error": refused.Why})
				return
			}
			writeInternalError(w, r, err)
			return
		}

		row, err := store.GetVideoForOwner(ctx, id)
		if err != nil {
			writeInternalError(w, r, err)
			return
		}
		invalidateCatalog(ctx, c)
		out, err := memberVideoOf(ctx, store, row)
		if err != nil {
			writeInternalError(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, out)
	}
}

// UpdateMyVideo handles PUT /me/videos/{id} — title and about only. The
// source, sublocation and status are not the owner's to change here.
func UpdateMyVideo(store ownerStore, c *cache.Cache) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v, ok := loadOwnedVideo(w, r, store)
		if !ok {
			return
		}
		var req updateMyVideoRequest
		if err := readJSON(r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		req.Title = strings.TrimSpace(req.Title)
		if req.Title == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "title is required"})
			return
		}
		if len(req.Title) > ownerVideoMaxTitle {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "title must be at most 120 characters"})
			return
		}
		if msg := req.normalizeAbout(); msg != "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg})
			return
		}

		ctx := r.Context()
		if err := store.UpdateOwnerVideo(ctx, db.UpdateOwnerVideoParams{
			VideoID: v.VideoID, Title: req.Title, About: req.About,
		}); err != nil {
			writeInternalError(w, r, err)
			return
		}
		row, err := store.GetVideoForOwner(ctx, v.VideoID)
		if err != nil {
			writeInternalError(w, r, err)
			return
		}
		invalidateCatalog(ctx, c)
		out, err := memberVideoOf(ctx, store, row)
		if err != nil {
			writeInternalError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}
}

// PauseMyVideo handles POST /me/videos/{id}/pause — active → paused, and
// the Restreamer process is stopped. The camera stays public with a
// placeholder (DAN-40).
func PauseMyVideo(store ownerStore, c *cache.Cache, rc *restreamer.Client) http.HandlerFunc {
	return ownerVideoAction(store, c, rc, actionPause, "stop")
}

// ResumeMyVideo handles POST /me/videos/{id}/resume — paused → active, and
// the Restreamer process is started again.
func ResumeMyVideo(store ownerStore, c *cache.Cache, rc *restreamer.Client) http.HandlerFunc {
	return ownerVideoAction(store, c, rc, actionResume, "start")
}

// ownerVideoAction is pause/resume: check the transition, drive the process
// (the command must succeed before the row changes, so the row never claims
// a state Restreamer is not in), then update the row.
func ownerVideoAction(store ownerStore, c *cache.Cache, rc *restreamer.Client, action, command string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v, ok := loadOwnedVideo(w, r, store)
		if !ok {
			return
		}
		to, err := videoTransition(v.Status, action)
		if err != nil {
			writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
			return
		}

		// Resuming a private camera would start the stream a freeze stopped
		// (DAN-627). Pausing, and resuming a public camera, are not affected.
		if action == actionResume && isPrivateVisibility(v.Visibility, v.SublocationVisibility) &&
			!accountServiceOn(w, r, store, v.AccountID) {
			return
		}

		ctx := r.Context()
		if v.StreamID.Valid {
			if rc == nil {
				writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "stream management is not configured"})
				return
			}
			if err := rc.CommandProcess(ctx, restreamer.IngestProcessID(v.StreamID.String), command); err != nil {
				status, msg := mapRestreamerError(err)
				slog.Error("owner video action: restreamer command failed",
					"video_id", v.VideoID, "stream_id", v.StreamID.String, "command", command, "error", err)
				writeJSON(w, status, map[string]string{"error": msg})
				return
			}
		}

		if err := store.SetVideoStatus(ctx, db.SetVideoStatusParams{VideoID: v.VideoID, Status: to, ReviewNote: v.ReviewNote}); err != nil {
			writeInternalError(w, r, err)
			return
		}
		row, err := store.GetVideoForOwner(ctx, v.VideoID)
		if err != nil {
			writeInternalError(w, r, err)
			return
		}
		invalidateCatalog(ctx, c)
		out, err := memberVideoOf(ctx, store, row)
		if err != nil {
			writeInternalError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}
}

// DeleteMyVideo handles DELETE /me/videos/{id} — removes the Restreamer
// process when the camera has one (a 404 from Restreamer means it is
// already gone and is fine), then the row.
func DeleteMyVideo(store ownerStore, c *cache.Cache, rc *restreamer.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v, ok := loadOwnedVideo(w, r, store)
		if !ok {
			return
		}
		ctx := r.Context()
		if v.StreamID.Valid {
			if rc == nil {
				writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "stream management is not configured"})
				return
			}
			if err := deleteIngestStream(ctx, rc, v.StreamID.String); err != nil {
				status, msg := mapRestreamerError(err)
				writeJSON(w, status, map[string]string{"error": msg})
				return
			}
		}
		if err := store.DeleteVideo(ctx, v.VideoID); err != nil {
			writeInternalError(w, r, err)
			return
		}
		invalidateCatalog(ctx, c)
		w.WriteHeader(http.StatusNoContent)
	}
}

// ── Helpers ──────────────────────────────────────────────────────────

// loadOwnedSublocation resolves {id} to a sublocation the caller owns,
// answering 400/404/403 itself when it cannot.
func loadOwnedSublocation(w http.ResponseWriter, r *http.Request, store ownerStore) (db.GetSublocationForOwnerRow, bool) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid sublocation id"})
		return db.GetSublocationForOwnerRow{}, false
	}
	row, err := store.GetSublocationForOwner(r.Context(), int32(id))
	if err != nil {
		if isNotFound(err) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "sublocation not found"})
		} else {
			writeInternalError(w, r, err)
		}
		return db.GetSublocationForOwnerRow{}, false
	}
	if !requireAccountAdmin(w, r, store, row.AccountID, "sublocation") {
		return db.GetSublocationForOwnerRow{}, false
	}
	return row, true
}

// loadOwnedVideo is loadOwnedSublocation for cameras.
func loadOwnedVideo(w http.ResponseWriter, r *http.Request, store ownerStore) (db.GetVideoForOwnerRow, bool) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid video id"})
		return db.GetVideoForOwnerRow{}, false
	}
	row, err := store.GetVideoForOwner(r.Context(), int32(id))
	if err != nil {
		if isNotFound(err) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "camera not found"})
		} else {
			writeInternalError(w, r, err)
		}
		return db.GetVideoForOwnerRow{}, false
	}
	if !requireAccountAdmin(w, r, store, row.AccountID, "camera") {
		return db.GetVideoForOwnerRow{}, false
	}
	return row, true
}

// deleteIngestStream removes a camera's Restreamer process (and its
// snapshot sidecar, best-effort). A 404 means it is already gone — not an
// error for a delete.
func deleteIngestStream(ctx context.Context, rc *restreamer.Client, streamID string) error {
	processID := restreamer.IngestProcessID(streamID)
	if err := rc.DeleteProcess(ctx, processID); err != nil {
		var re *restreamer.Error
		if !(errors.As(err, &re) && re.StatusCode == http.StatusNotFound) {
			return err
		}
	}
	_ = rc.DeleteProcess(ctx, processID+"_snapshot")
	return nil
}

// stopIngestStream stops a camera's Restreamer process on a best-effort
// basis — used by reject, where the moderation decision must land even if
// Restreamer is down; the failure is logged, and the process (if any) keeps
// running until someone deletes it. rc may be nil.
func stopIngestStream(ctx context.Context, rc *restreamer.Client, videoID int32, streamID pgtype.Text) {
	if !streamID.Valid {
		return
	}
	if rc == nil {
		slog.Warn("cannot stop stream: restreamer not configured", "video_id", videoID, "stream_id", streamID.String)
		return
	}
	if err := rc.CommandProcess(ctx, restreamer.IngestProcessID(streamID.String), "stop"); err != nil {
		slog.Warn("stop stream failed", "video_id", videoID, "stream_id", streamID.String, "error", err)
	}
}

// invalidateCatalog flushes every public cache an ownership or status change
// can affect: the video lists (all sorts, per state/sublocation, the camera
// page, frames, snapshots), the sublocation pages, and the state counts.
func invalidateCatalog(ctx context.Context, c *cache.Cache) {
	for _, pattern := range []string{"videos:*", "sublocations:*", "states:*"} {
		if err := c.Invalidate(ctx, pattern); err != nil {
			slog.Warn("cache invalidation failed", "pattern", pattern, "error", err)
		}
	}
}
