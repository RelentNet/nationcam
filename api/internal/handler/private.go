package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/brandon-relentnet/nationcam/api/internal/apiv1"
	"log/slog"
	"net/http"
	"path"
	"strconv"
	"time"

	"github.com/brandon-relentnet/nationcam/api/internal/archive"
	"github.com/brandon-relentnet/nationcam/api/internal/billing"
	"github.com/brandon-relentnet/nationcam/api/internal/cache"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/dewarp"
	mw "github.com/brandon-relentnet/nationcam/api/internal/middleware"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// Private cameras (DAN-205). A camera or a location has a visibility,
// 'public' (default) or 'private'; a private location hides every camera in
// it. A private camera is absent from every public query (the predicate in
// videos.sql/sublocations.sql/states.sql, events.sql and posts.sql), and its
// live stream, latest still and archived frames are reachable only by someone
// CanViewCamera says yes to:
//
//   - the live stream through GET /videos/{id}/stream-token (private-scope
//     token, see hlssign.go) and the same /hls proxy as a public camera;
//   - the still and the archive through the bearer-authenticated
//     /private/videos/{id}/... routes below.
//
// Only NationCam admins change visibility. No public or account-member
// response carries a private camera's raw Restreamer src or stream id.

const (
	visibilityPublic  = "public"
	visibilityPrivate = "private"

	// privatePathPrefix is the browser-facing base of the private routes.
	privatePathPrefix = "/api/private/videos/"
	// privateStillCacheControl keeps a private still out of shared caches.
	privateStillCacheControl = "private, max-age=60"
	// privateFrameCacheControl: an archived frame never changes, but it must
	// never sit in a shared cache, and a revoked member should not keep it
	// for a year.
	privateFrameCacheControl = "private, max-age=3600"
)

// isPrivateVisibility reports whether a camera with these two visibilities
// (its own, and its sublocation's — "" when it has none) is private.
func isPrivateVisibility(video, sublocation string) bool {
	return video == visibilityPrivate || sublocation == visibilityPrivate
}

// privateStore is what the authenticated private routes need; pgHLSStore
// satisfies it.
type privateStore interface {
	PlayableVideoSource(ctx context.Context, videoID int32) (db.GetPlayableVideoSourceRow, error)
	// ArchiveOwner says which account a camera belongs to: where in the
	// archive its frames are (DAN-585). pgx.ErrNoRows for an unknown id.
	ArchiveOwner(ctx context.Context, videoID int32) (db.GetVideoArchiveOwnerRow, error)
	CameraAccessQuerier
}

// privateArchiveKey is where a viewable camera's frames are; it answers 500
// itself when the lookup fails.
func privateArchiveKey(w http.ResponseWriter, r *http.Request, store privateStore, id int32) (archive.Key, bool) {
	row, err := store.ArchiveOwner(r.Context(), id)
	if err != nil && !isNotFound(err) {
		slog.Warn("private: archive owner lookup failed", "video_id", id, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "lookup failed"})
		return archive.Key{}, false
	}
	return archive.KeyOf(id, row.AccountID), true
}

// mountPrivateRoutes wires the bearer-authenticated camera routes. They work
// for any camera the caller CanViewCamera (a member or a NationCam admin),
// public or private; everyone else gets 404, so a non-member cannot tell a
// private camera exists. snapshots may be nil (no archive): the frame routes
// then answer empty lists and 404s.
func mountPrivateRoutes(r chi.Router, store privateStore, c *cache.Cache, snapshots *archive.Store, client *http.Client) {
	r.Route("/private/videos/{id}", func(r chi.Router) {
		r.Use(mw.RequireUser)
		r.Get("/snapshot.jpg", privateSnapshot(store, c, client))
		r.Get("/frames", privateFrames(store, snapshots))
		r.Get("/frames/days", privateFrameDays(store, snapshots))
		r.Get("/frames/{day}/{file}", privateFrameFile(store, snapshots))
	})
}

// viewableCamera parses {id} and answers 404 (or 500) itself unless the
// caller can view that camera.
//
// A member of a private camera's account is refused with 403 and the reason
// while that account's service is off (frozen for non-payment, DAN-627):
// the still and every archive route. NationCam staff are not refused, and a
// public camera is not affected. Nothing is deleted by the refusal; the
// frames are served again the moment the account is paid.
func viewableCamera(w http.ResponseWriter, r *http.Request, store privateStore) (int32, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 32)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "camera not found"})
		return 0, false
	}
	ctx := r.Context()
	ok, err := CanViewCamera(ctx, store, mw.UserID(ctx), mw.IsAdmin(ctx), int32(id))
	if err != nil {
		slog.Warn("private: access check failed", "video_id", id, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "lookup failed"})
		return 0, false
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "camera not found"})
		return 0, false
	}
	if !mw.IsAdmin(ctx) {
		owner, err := store.ArchiveOwner(ctx, int32(id))
		if err != nil && !isNotFound(err) {
			slog.Warn("private: billing lookup failed", "video_id", id, "err", err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "lookup failed"})
			return 0, false
		}
		if err == nil && owner.Private && !archiveOwnerService(owner, hlsNow()).PrivateOn {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden", "detail": billing.FrozenViewing})
			return 0, false
		}
	}
	return int32(id), true
}

// archiveOwnerService is what a camera's account gets right now
// (plans.Resolve), from the columns that come with its archive owner.
func archiveOwnerService(o db.GetVideoArchiveOwnerRow, now time.Time) plans.Service {
	return billing.Columns{HasAccount: o.AccountID != nil, Status: o.BillingStatus, GraceEndsAt: o.GraceEndsAt,
		Override: o.ServiceOverride, OverrideUntil: o.ServiceOverrideUntil}.Resolve(now)
}

// privateSnapshot handles GET /private/videos/{id}/snapshot.jpg — the
// camera's latest watermarked still, same pipeline and ?w= widths as the
// public snapshot.jpg. Cached in Redis under its own key (never the public
// poster's), checked for access before the cache is read.
func privateSnapshot(store privateStore, c *cache.Cache, client *http.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := viewableCamera(w, r, store)
		if !ok {
			return
		}
		tw, ok := parseThumbWidth(r)
		if !ok {
			badWidth(w)
			return
		}
		img, err := privateStill(r.Context(), store, c, client, id, tw)
		switch {
		case errors.Is(err, apiv1.ErrNoStill):
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "no snapshot for this camera"})
		case err != nil:
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "snapshot unavailable"})
		default:
			writePrivateStill(w, img)
		}
	}
}

// privateStill is a camera's latest watermarked still, tw pixels wide (0 for
// full size), through the private Redis keys. apiv1.ErrNoStill when the
// camera has no Restreamer stream; any other error is a fetch or resize
// failure (logged here). The caller has already checked access. Shared by
// the /private route and /api/v1.
func privateStill(ctx context.Context, store privateStore, c *cache.Cache, client *http.Client, id int32, tw int) (string, error) {
	key := fmt.Sprintf("videos:private-snapshot:%d", id)
	thumbKey := key + ":w" + strconv.Itoa(tw)
	if tw != 0 {
		if img := cacheGet(ctx, c, thumbKey); img != "" {
			return img, nil
		}
	}
	img := cacheGet(ctx, c, key)
	if img == "" {
		src, err := store.PlayableVideoSource(ctx, id)
		if err != nil || !HasStill(src.Src, src.StillSrc) {
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				slog.Warn("private: source lookup failed", "video_id", id, "err", err)
			}
			return "", apiv1.ErrNoStill
		}
		b, err := StillFor(ctx, client, src.Src, src.StillSrc, src.Projection)
		if err != nil {
			slog.Warn("private snapshot fetch failed", "video_id", id, "error", err)
			return "", err
		}
		img = string(b)
		cacheSet(ctx, c, key, img)
	}
	if tw != 0 {
		b, err := resizeJPEG([]byte(img), tw)
		if err != nil {
			slog.Warn("private snapshot resize failed", "video_id", id, "error", err)
			return "", err
		}
		img = string(b)
		cacheSet(ctx, c, thumbKey, img)
	}
	return img, nil
}

func writePrivateStill(w http.ResponseWriter, img string) {
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", privateStillCacheControl)
	_, _ = w.Write([]byte(img))
}

func cacheGet(ctx context.Context, c *cache.Cache, key string) string {
	if c == nil {
		return ""
	}
	v, _ := c.Get(ctx, key)
	return v
}

func cacheSet(ctx context.Context, c *cache.Cache, key, val string) {
	if c != nil {
		_ = c.Set(ctx, key, val, snapshotTTL)
	}
}

// privateFrameURL is the browser-facing URL of one archived frame on the
// private route.
func privateFrameURL(videoID int32, day, file string) string {
	return fmt.Sprintf("%s%d/frames/%s/%s", privatePathPrefix, videoID, day, file)
}

// privateFrames handles GET /private/videos/{id}/frames?day= — the same body
// as the public frames listing, with every URL on the private file route.
// Not cached (per caller, and a directory read is cheap).
func privateFrames(store privateStore, snapshots *archive.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := viewableCamera(w, r, store)
		if !ok {
			return
		}
		day, err := resolveDay(r.URL.Query().Get("day"))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "day must be YYYY-MM-DD"})
			return
		}
		frames := []archive.Frame{}
		if snapshots != nil {
			key, ok := privateArchiveKey(w, r, store, id)
			if !ok {
				return
			}
			frames, err = snapshots.Frames(key, day)
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not read archive"})
				return
			}
		}
		for i := range frames {
			frames[i].URL = privateFrameURL(id, day, path.Base(frames[i].URL))
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, framesResponse{Day: day, Frames: frames})
	}
}

// privateFrameDays handles GET /private/videos/{id}/frames/days.
func privateFrameDays(store privateStore, snapshots *archive.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := viewableCamera(w, r, store)
		if !ok {
			return
		}
		days := []string{}
		if snapshots != nil {
			key, ok := privateArchiveKey(w, r, store, id)
			if !ok {
				return
			}
			var err error
			days, err = snapshots.Days(key)
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not read archive"})
				return
			}
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, map[string][]string{"days": days})
	}
}

// privateFrameFile handles GET /private/videos/{id}/frames/{day}/{HHMM}.jpg
// (and ?w=320|640) — one archived frame, validated by the same
// archive.Resolve as the public /snapshots route.
func privateFrameFile(store privateStore, snapshots *archive.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := viewableCamera(w, r, store)
		if !ok {
			return
		}
		if snapshots == nil {
			http.NotFound(w, r)
			return
		}
		key, ok := privateArchiveKey(w, r, store, id)
		if !ok {
			return
		}
		serveArchiveFile(w, r, snapshots, key, chi.URLParam(r, "day"), chi.URLParam(r, "file"), privateFrameCacheControl)
	}
}

// ── Admin visibility switch ───────────────────────────────────────

// visibilityStore is the slice of the queries the two admin switches need;
// *db.Queries satisfies it.
type visibilityStore interface {
	SetVideoVisibility(ctx context.Context, arg db.SetVideoVisibilityParams) (int64, error)
	SetSublocationVisibility(ctx context.Context, arg db.SetSublocationVisibilityParams) (int64, error)
	IsVideoUnreviewed(ctx context.Context, videoID int32) (bool, error)
	IsSublocationUnreviewed(ctx context.Context, sublocationID int32) (bool, error)
}

type visibilityRequest struct {
	Visibility string `json:"visibility"`
	// ConfirmUnreviewed is needed to make public a camera or location that
	// went live privately without a review (DAN-627); 422 without it.
	ConfirmUnreviewed bool `json:"confirm_unreviewed"`
}

// unreviewedMessage is the 422 for publishing an unreviewed row unconfirmed.
const unreviewedMessage = "it went live privately without a review; look at it, then send confirm_unreviewed: true to make it public"

// visibilityMiss answers for a visibility update that matched no row: 404 for
// a row that does not exist, 422 for an unreviewed one not confirmed.
func visibilityMiss(w http.ResponseWriter, r *http.Request, kind string, unreviewed func() (bool, error)) {
	if _, err := unreviewed(); err != nil {
		if isNotFound(err) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": kind + " not found"})
			return
		}
		writeInternalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "this " + kind + " is unreviewed: " + unreviewedMessage})
}

// readVisibility parses {id} and the body, answering 404/400 itself.
func readVisibility(w http.ResponseWriter, r *http.Request, kind string) (int32, visibilityRequest, bool) {
	var req visibilityRequest
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 32)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": kind + " not found"})
		return 0, req, false
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return 0, req, false
	}
	if req.Visibility != visibilityPublic && req.Visibility != visibilityPrivate {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "visibility must be public or private"})
		return 0, req, false
	}
	return int32(id), req, true
}

// SetVideoVisibility handles PUT /videos/{id}/visibility — { visibility:
// public|private }, NationCam admin only. Flushes the catalog caches so the
// camera leaves (or joins) every public list at once.
func SetVideoVisibility(store visibilityStore, c *cache.Cache) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, req, ok := readVisibility(w, r, "camera")
		if !ok {
			return
		}
		vis := req.Visibility
		n, err := store.SetVideoVisibility(r.Context(), db.SetVideoVisibilityParams{
			VideoID: id, Visibility: vis, ConfirmUnreviewed: req.ConfirmUnreviewed})
		if err != nil {
			writeInternalError(w, r, err)
			return
		}
		if n == 0 {
			visibilityMiss(w, r, "camera", func() (bool, error) { return store.IsVideoUnreviewed(r.Context(), id) })
			return
		}
		invalidateCatalog(r.Context(), c)
		writeJSON(w, http.StatusOK, map[string]any{"video_id": id, "visibility": vis})
	}
}

// SetSublocationVisibility handles PUT /sublocations/{id}/visibility — a
// private location hides itself and every camera in it.
func SetSublocationVisibility(store visibilityStore, c *cache.Cache) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, req, ok := readVisibility(w, r, "sublocation")
		if !ok {
			return
		}
		vis := req.Visibility
		n, err := store.SetSublocationVisibility(r.Context(), db.SetSublocationVisibilityParams{
			SublocationID: id, Visibility: vis, ConfirmUnreviewed: req.ConfirmUnreviewed})
		if err != nil {
			writeInternalError(w, r, err)
			return
		}
		if n == 0 {
			visibilityMiss(w, r, "sublocation", func() (bool, error) { return store.IsSublocationUnreviewed(r.Context(), id) })
			return
		}
		invalidateCatalog(r.Context(), c)
		writeJSON(w, http.StatusOK, map[string]any{"sublocation_id": id, "visibility": vis})
	}
}

// ── Admin projection switch (DAN-567) ─────────────────────────────

// projectionStore is the one query the projection switch needs; *db.Queries
// satisfies it.
type projectionStore interface {
	SetVideoProjection(ctx context.Context, arg db.SetVideoProjectionParams) (int64, error)
}

// projectionRequest keeps the raw value so a missing key (nil) and an
// explicit null ("null") can be told apart.
type projectionRequest struct {
	Projection json.RawMessage `json:"projection"`
}

// SetVideoProjection handles PUT /videos/{id}/projection — { projection:
// {profile, ...tuning} | null }, NationCam admin only. The object is validated
// by dewarp.Parse and stored in its canonical form; null clears it (no
// dewarp). Flushes the catalog caches, which hold both the lists that carry
// the projection and every cached still of the camera.
func SetVideoProjection(store projectionStore, c *cache.Cache) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 32)
		if err != nil || id <= 0 {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "camera not found"})
			return
		}
		var req projectionRequest
		if err := readJSON(r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}
		if req.Projection == nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "projection is required (an object, or null to clear)"})
			return
		}
		p, err := dewarp.Parse(req.Projection)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		var stored json.RawMessage // nil = SQL NULL
		if p != nil {
			stored = p.Canonical()
		}
		n, err := store.SetVideoProjection(r.Context(), db.SetVideoProjectionParams{VideoID: int32(id), Projection: stored})
		if err != nil {
			writeInternalError(w, r, err)
			return
		}
		if n == 0 {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "camera not found"})
			return
		}
		invalidateCatalog(r.Context(), c)
		writeJSON(w, http.StatusOK, map[string]any{"video_id": id, "projection": stored})
	}
}

// ── Member responses ──────────────────────────────────────────────

// redactOwnerVideo hides a private camera's raw Restreamer src and stream id
// from an account-member response: the src becomes the /api/hls proxy form
// (played with a stream token), the stream id null. Public cameras are
// returned unchanged.
func redactOwnerVideo(v db.GetVideoForOwnerRow) db.GetVideoForOwnerRow {
	if isPrivateVisibility(v.Visibility, v.SublocationVisibility) {
		v.Src = hlsPublicSrc(v.VideoID, v.Src)
		v.StreamID = pgtype.Text{}
	}
	return v
}

func redactOwnerVideos(rows []db.ListOwnerVideosRow) []db.ListOwnerVideosRow {
	for i := range rows {
		if isPrivateVisibility(rows[i].Visibility, rows[i].SublocationVisibility) {
			rows[i].Src = hlsPublicSrc(rows[i].VideoID, rows[i].Src)
			rows[i].StreamID = pgtype.Text{}
		}
	}
	return rows
}

// ── Member responses while the account is frozen (DAN-627) ────────

// A camera as /me returns it: the row, and whether billing has it switched
// off. service is "frozen" for a private camera of an account whose private
// service is off (see plans.Resolve) and "on" otherwise, as on a /v1 camera.
type memberVideo struct {
	db.GetVideoForOwnerRow
	Service string `json:"service"`
}

type memberListVideo struct {
	db.ListOwnerVideosRow
	Service string `json:"service"`
}

const (
	serviceOn     = "on"
	serviceFrozen = "frozen"
)

// frozenAccounts says which of the accounts have their private service off.
// NationCam staff are told none: they support the account and still see its
// sources.
func frozenAccounts(ctx context.Context, store ownerQueries, ids []*int32) (map[int32]bool, error) {
	off := map[int32]bool{}
	if mw.IsAdmin(ctx) {
		return off, nil
	}
	now := hlsNow()
	for _, id := range ids {
		if id == nil {
			continue
		}
		if _, seen := off[*id]; seen {
			continue
		}
		row, err := store.GetAccountPlan(ctx, *id)
		if isNotFound(err) {
			off[*id] = false
			continue
		}
		if err != nil {
			return nil, err
		}
		off[*id] = !billing.OfPlan(row).Resolve(now).PrivateOn
	}
	return off, nil
}

// memberVideoOf is one camera for an account member: redactOwnerVideo, and
// while the camera's account is frozen its src and stream id are withheld
// altogether. A private camera whose source is outside NationCam's streaming
// server plays straight from that address, so handing it out would leave the
// camera watchable through a freeze.
func memberVideoOf(ctx context.Context, store ownerQueries, v db.GetVideoForOwnerRow) (memberVideo, error) {
	out := memberVideo{GetVideoForOwnerRow: redactOwnerVideo(v), Service: serviceOn}
	if !isPrivateVisibility(v.Visibility, v.SublocationVisibility) {
		return out, nil
	}
	off, err := frozenAccounts(ctx, store, []*int32{v.AccountID})
	if err != nil {
		return out, err
	}
	if v.AccountID != nil && off[*v.AccountID] {
		out.Src, out.StreamID, out.Service = "", pgtype.Text{}, serviceFrozen
	}
	return out, nil
}

func memberVideosOf(ctx context.Context, store ownerQueries, rows []db.ListOwnerVideosRow) ([]memberListVideo, error) {
	rows = redactOwnerVideos(rows)
	ids := make([]*int32, 0, len(rows))
	for _, v := range rows {
		if isPrivateVisibility(v.Visibility, v.SublocationVisibility) {
			ids = append(ids, v.AccountID)
		}
	}
	off, err := frozenAccounts(ctx, store, ids)
	if err != nil {
		return nil, err
	}
	out := make([]memberListVideo, len(rows))
	for i, v := range rows {
		out[i] = memberListVideo{ListOwnerVideosRow: v, Service: serviceOn}
		if v.AccountID != nil && off[*v.AccountID] && isPrivateVisibility(v.Visibility, v.SublocationVisibility) {
			out[i].Src, out[i].StreamID, out[i].Service = "", pgtype.Text{}, serviceFrozen
		}
	}
	return out, nil
}
