package handler

import (
	"context"
	"fmt"
	"time"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/brandon-relentnet/nationcam/api/internal/apiv1"
	"github.com/brandon-relentnet/nationcam/api/internal/cache"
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
