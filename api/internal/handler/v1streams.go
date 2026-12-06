package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/brandon-relentnet/nationcam/api/internal/apiv1"
	"github.com/brandon-relentnet/nationcam/api/internal/cache"
	"github.com/brandon-relentnet/nationcam/api/internal/logtoadmin"
	"github.com/brandon-relentnet/nationcam/api/internal/restreamer"
)

// restreamerStreams is Restreamer as /api/v1 drives it: the same process
// config, commands and delete the /me routes use, so a camera made through
// either is identical.
type restreamerStreams struct{ rc *restreamer.Client }

// v1Streams returns nil (no streaming server) when Restreamer is not
// configured, as an untyped nil so apiv1's nil check holds.
func v1Streams(rc *restreamer.Client) apiv1.Streams {
	if rc == nil {
		return nil
	}
	return restreamerStreams{rc}
}

func (s restreamerStreams) Create(ctx context.Context, name, rtspURL string) (string, string, error) {
	id, err := createIngestStream(ctx, s.rc, name, rtspURL)
	if err != nil {
		return "", "", err
	}
	return id, s.rc.HLSURL(id), nil
}

func (s restreamerStreams) Command(ctx context.Context, streamID, command string) error {
	return s.rc.CommandProcess(ctx, restreamer.IngestProcessID(streamID), command)
}

func (s restreamerStreams) Delete(ctx context.Context, streamID string) error {
	return deleteIngestStream(ctx, s.rc, streamID)
}

// v1Tx runs /api/v1's multi-step writes in one transaction.
func v1Tx(pool *pgxpool.Pool) func(ctx context.Context, fn func(q apiv1.Store) error) error {
	return func(ctx context.Context, fn func(q apiv1.Store) error) error {
		tx, err := pool.Begin(ctx)
		if err != nil {
			return fmt.Errorf("begin: %w", err)
		}
		defer tx.Rollback(ctx) //nolint:errcheck // no-op after Commit
		if err := fn(db.New(pool).WithTx(tx)); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
}

// v1RateCounter counts /api/v1 requests in Redis. nil (no limiting) when
// there is no cache.
func v1RateCounter(c *cache.Cache) func(ctx context.Context, key string, window time.Duration, now time.Time) (int64, error) {
	if c == nil {
		return nil
	}
	return c.HitWindow
}

// logtoDirectory is the Logto management connection as /api/v1's staff
// operations read it: the same lookups and the same 60-second cache entries
// as the /admin/* routes.
type logtoDirectory struct {
	la *logtoadmin.Client
	c  *cache.Cache
}

// v1Directory returns nil (not configured) without the management
// connection, as an untyped nil so apiv1's nil check holds.
func v1Directory(la *logtoadmin.Client, c *cache.Cache) apiv1.Directory {
	if la == nil || !la.Configured() {
		return nil
	}
	return logtoDirectory{la, c}
}

// adminCached reads key from the cache, or loads the value and caches it.
func adminCached[T any](ctx context.Context, c *cache.Cache, key string, load func() (T, error)) (T, error) {
	var v T
	if cached, err := c.Get(ctx, key); err == nil && cached != "" && json.Unmarshal([]byte(cached), &v) == nil {
		return v, nil
	}
	v, err := load()
	if err == nil {
		adminCacheSet(ctx, c, key, v)
	}
	return v, err
}

func rfc3339Ptr(s string) *time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return nil
	}
	return &t
}

func (d logtoDirectory) Users(ctx context.Context, page, pageSize int) ([]apiv1.StaffUser, int, error) {
	resp, err := adminCached(ctx, d.c, adminUsersKey(page, pageSize), func() (adminUsersResponse, error) {
		return loadAdminUsers(ctx, d.la, page, pageSize)
	})
	if err != nil {
		return nil, 0, err
	}
	out := make([]apiv1.StaffUser, len(resp.Users))
	for i, u := range resp.Users {
		out[i] = apiv1.StaffUser{ID: u.ID, Name: u.Name, Email: u.PrimaryEmail, CreatedAt: rfc3339Ptr(u.CreatedAt), Roles: u.Roles}
		if u.LastSignInAt != nil {
			out[i].LastSignInAt = rfc3339Ptr(*u.LastSignInAt)
		}
		if out[i].Roles == nil {
			out[i].Roles = []string{}
		}
	}
	return out, resp.Total, nil
}

func (d logtoDirectory) Stats(ctx context.Context) (apiv1.StaffUserStats, error) {
	resp, err := adminCached(ctx, d.c, adminStatsKey, func() (adminUserStatsResponse, error) {
		return loadAdminUserStats(ctx, d.la)
	})
	return apiv1.StaffUserStats{Total: resp.Total, New7d: resp.New7d, New30d: resp.New30d, Admins: resp.Admins}, err
}

func (d logtoDirectory) Roles(ctx context.Context) ([]apiv1.StaffRole, error) {
	resp, err := adminCached(ctx, d.c, adminRolesKey, func() (adminRolesResponse, error) {
		return loadAdminRoles(ctx, d.la)
	})
	if err != nil {
		return nil, err
	}
	out := make([]apiv1.StaffRole, len(resp.Roles))
	for i, r := range resp.Roles {
		out[i] = apiv1.StaffRole{ID: r.ID, Name: r.Name, Description: r.Description, IsDefault: r.IsDefault, UserCount: r.UserCount, Scopes: r.Scopes}
		if out[i].Scopes == nil {
			out[i].Scopes = []string{}
		}
	}
	return out, nil
}
