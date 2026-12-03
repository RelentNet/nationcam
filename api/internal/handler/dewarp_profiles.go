package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/brandon-relentnet/nationcam/api/internal/cache"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/dewarp"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
)

// Dewarp profiles: the camera models a videos.projection names by slug. They
// are rows of dewarp_profiles that admins create, edit, import and export;
// internal/dewarp keeps the table every still is resolved against, and the
// player fetches the same list (GET /dewarp-profiles) to resolve a camera's
// projection in the browser.

// dewarpProfileStore is the queries these handlers need; *db.Queries
// satisfies it.
type dewarpProfileStore interface {
	ListDewarpProfiles(ctx context.Context) ([]db.DewarpProfile, error)
	CreateDewarpProfile(ctx context.Context, arg db.CreateDewarpProfileParams) (db.DewarpProfile, error)
	UpdateDewarpProfile(ctx context.Context, arg db.UpdateDewarpProfileParams) (db.DewarpProfile, error)
	DeleteDewarpProfile(ctx context.Context, slug string) (int64, error)
	CountVideosUsingDewarpProfile(ctx context.Context, slug string) (int64, error)
	CountVideosByDewarpProfile(ctx context.Context) ([]db.CountVideosByDewarpProfileRow, error)
}

const dewarpProfilesCacheKey = "dewarp-profiles:list"

// maxProfileBody bounds a create/update/import body; a profile is ~300 bytes.
const maxProfileBody = 16 << 10

func profileFromRow(r db.DewarpProfile) dewarp.Profile {
	return dewarp.Profile{
		Slug: r.Slug, Label: r.Label, Sensors: int(r.Sensors), PanelAspect: r.PanelAspect,
		Spacing: r.Spacing, Focal: r.Focal, K1: r.K1, K2: r.K2, SensorPitch: r.SensorPitch,
		CenterY: r.CenterY, Blend: r.Blend, HFov: r.Hfov, VFov: r.Vfov, VShift: r.Vshift,
	}
}

// profileOut is a profile in a response: the profile itself plus where it
// comes from. Builtin = the API has a compiled-in copy of this slug; Stored =
// there is a dewarp_profiles row. A built-in that is not stored is the
// fallback in use (the row was deleted, or the table could not be read).
type profileOut struct {
	dewarp.Profile
	Builtin bool `json:"builtin"`
	Stored  bool `json:"stored"`
}

// SyncDewarpProfiles loads dewarp_profiles into internal/dewarp's active
// table and returns the stored slugs. On a database error the table is left
// as it was, so stills keep the profiles last read (or the built-ins).
func SyncDewarpProfiles(ctx context.Context, store dewarpProfileStore) (map[string]bool, error) {
	rows, err := store.ListDewarpProfiles(ctx)
	if err != nil {
		return nil, err
	}
	stored := make(map[string]bool, len(rows))
	list := make([]dewarp.Profile, 0, len(rows))
	for _, r := range rows {
		stored[r.Slug] = true
		list = append(list, profileFromRow(r))
	}
	for _, err := range dewarp.SetProfiles(list) {
		slog.Warn("dewarp profiles: stored profile is invalid, ignored", "error", err)
	}
	return stored, nil
}

// RunDewarpProfileSync keeps the active table in step with the database until
// ctx ends, reloading it every interval (main loads it once before this). Writes through this API refresh
// the table at once; the loop is for a second replica and for rows changed
// behind the API's back.
func RunDewarpProfileSync(ctx context.Context, store dewarpProfileStore, interval time.Duration) {
	sync := func() {
		if _, err := SyncDewarpProfiles(ctx, store); err != nil && ctx.Err() == nil {
			slog.Warn("dewarp profiles: sync failed, keeping the profiles already loaded", "error", err)
		}
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			sync()
		}
	}
}

// ListDewarpProfiles handles GET /dewarp-profiles — public, because the
// player needs a camera's profile to dewarp it:
// { "profiles": [ {slug, label, ...numbers, builtin, stored} ] }, sorted by
// slug. It is the table stills are resolved against: the stored rows over the
// built-ins. If the database cannot be read it answers with the profiles
// already loaded (never an error), uncached.
func ListDewarpProfiles(store dewarpProfileStore, c *cache.Cache) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if cached, err := c.Get(ctx, dewarpProfilesCacheKey); err == nil && cached != "" {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Cache", "HIT")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(cached))
			return
		}
		stored, err := SyncDewarpProfiles(ctx, store)
		if err != nil {
			slog.Warn("dewarp profiles: list failed, serving the profiles already loaded", "error", err)
		}
		active := dewarp.Profiles()
		out := make([]profileOut, 0, len(active))
		for _, p := range active {
			out = append(out, profileOut{Profile: p, Builtin: dewarp.IsBuiltin(p.Slug), Stored: stored[p.Slug]})
		}
		body, mErr := json.Marshal(map[string]any{"profiles": out})
		if mErr != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": mErr.Error()})
			return
		}
		if err == nil {
			if err := c.Set(ctx, dewarpProfilesCacheKey, string(body), cache.DefaultTTL); err != nil {
				slog.Warn("dewarp profiles cache write failed", "error", err)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Cache", "MISS")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(body)
	}
}

// DewarpProfileUsage handles GET /dewarp-profiles/usage (admin) —
// { "usage": { "<slug>": <cameras> } }, counting cameras of every status and
// visibility. A profile no camera uses is absent.
func DewarpProfileUsage(store dewarpProfileStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rows, err := store.CountVideosByDewarpProfile(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		usage := make(map[string]int64, len(rows))
		for _, row := range rows {
			usage[row.Slug] = row.Cameras
		}
		writeJSON(w, http.StatusOK, map[string]any{"usage": usage})
	}
}

// readProfile decodes and validates a profile body (dewarp.ParseProfile:
// every field required, unknown fields rejected, numbers in range). ok is
// false after it has written the 400.
func readProfile(w http.ResponseWriter, r *http.Request) (dewarp.Profile, bool) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxProfileBody))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "profile: body is too large or unreadable"})
		return dewarp.Profile{}, false
	}
	p, err := dewarp.ParseProfile(raw)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return dewarp.Profile{}, false
	}
	return p, true
}

// profilesChanged reloads the active table and drops what was computed from
// the old one: the cached list, and the catalog caches, which hold every
// cached still of every camera.
func profilesChanged(ctx context.Context, store dewarpProfileStore, c *cache.Cache) {
	if _, err := SyncDewarpProfiles(ctx, store); err != nil {
		slog.Warn("dewarp profiles: reload after a write failed; the sync loop will retry", "error", err)
	}
	if err := c.Invalidate(ctx, "dewarp-profiles:*"); err != nil {
		slog.Warn("cache invalidation failed", "pattern", "dewarp-profiles:*", "error", err)
	}
	invalidateCatalog(ctx, c)
}

func createParams(p dewarp.Profile) db.CreateDewarpProfileParams {
	return db.CreateDewarpProfileParams{
		Slug: p.Slug, Label: p.Label, Sensors: int32(p.Sensors), PanelAspect: p.PanelAspect,
		Spacing: p.Spacing, Focal: p.Focal, K1: p.K1, K2: p.K2, SensorPitch: p.SensorPitch,
		CenterY: p.CenterY, Blend: p.Blend, Hfov: p.HFov, Vfov: p.VFov, Vshift: p.VShift,
	}
}

func stored(row db.DewarpProfile) profileOut {
	return profileOut{Profile: profileFromRow(row), Builtin: dewarp.IsBuiltin(row.Slug), Stored: true}
}

// CreateDewarpProfile handles POST /dewarp-profiles (admin) — the body is a
// whole profile (also what an exported file holds). 201 with the profile;
// 400 with the reason when it is invalid; 409 when the slug is already
// stored (use PUT to replace it).
func CreateDewarpProfile(store dewarpProfileStore, c *cache.Cache) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := readProfile(w, r)
		if !ok {
			return
		}
		row, err := store.CreateDewarpProfile(r.Context(), createParams(p))
		if errors.Is(err, pgx.ErrNoRows) {
			writeJSON(w, http.StatusConflict, map[string]string{"error": fmt.Sprintf("a profile with the slug %q already exists", p.Slug)})
			return
		}
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		profilesChanged(r.Context(), store, c)
		writeJSON(w, http.StatusCreated, stored(row))
	}
}

// UpdateDewarpProfile handles PUT /dewarp-profiles/{slug} (admin) — replaces
// the label and every number of a stored profile; every camera that names it
// follows. The body is a whole profile whose slug must be the one in the
// path (a slug is what cameras store, so it cannot be renamed). 404 when the
// slug is not stored, except a built-in's, which is stored by this call.
func UpdateDewarpProfile(store dewarpProfileStore, c *cache.Cache) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		slug := chi.URLParam(r, "slug")
		p, ok := readProfile(w, r)
		if !ok {
			return
		}
		if p.Slug != slug {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("profile: slug %q does not match the profile being saved (%q); a slug cannot be changed", p.Slug, slug)})
			return
		}
		cp := createParams(p)
		row, err := store.UpdateDewarpProfile(r.Context(), db.UpdateDewarpProfileParams(cp))
		if errors.Is(err, pgx.ErrNoRows) && dewarp.IsBuiltin(slug) {
			row, err = store.CreateDewarpProfile(r.Context(), cp)
		}
		if errors.Is(err, pgx.ErrNoRows) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "profile not found"})
			return
		}
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		profilesChanged(r.Context(), store, c)
		writeJSON(w, http.StatusOK, stored(row))
	}
}

// DeleteDewarpProfile handles DELETE /dewarp-profiles/{slug} (admin). A
// profile a camera still uses is not deleted: 409 with the number of cameras.
// 404 when the slug is not stored. Deleting a built-in's row puts its
// compiled-in numbers back in effect (and the next boot seeds the row again).
func DeleteDewarpProfile(store dewarpProfileStore, c *cache.Cache) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		slug := chi.URLParam(r, "slug")
		n, err := store.DeleteDewarpProfile(r.Context(), slug)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if n == 0 {
			cameras, err := store.CountVideosUsingDewarpProfile(r.Context(), slug)
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
			if cameras > 0 {
				noun := "cameras use"
				if cameras == 1 {
					noun = "camera uses"
				}
				writeJSON(w, http.StatusConflict, map[string]any{
					"error":   fmt.Sprintf("%d %s this profile; give them another profile or turn their dewarp off first", cameras, noun),
					"cameras": cameras,
				})
				return
			}
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "profile not found"})
			return
		}
		profilesChanged(r.Context(), store, c)
		writeJSON(w, http.StatusOK, map[string]any{"deleted": slug, "builtin": dewarp.IsBuiltin(slug)})
	}
}
