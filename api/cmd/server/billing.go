package main

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/brandon-relentnet/nationcam/api/internal/billing"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/restreamer"
)

// billingTx runs one of the billing job's moves in a transaction.
func billingTx(pool *pgxpool.Pool) func(ctx context.Context, fn func(q billing.Store) error) error {
	return func(ctx context.Context, fn func(q billing.Store) error) error {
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

type restreamerCommands struct{ rc *restreamer.Client }

func (s restreamerCommands) Command(ctx context.Context, streamID, command string) error {
	return s.rc.CommandProcess(ctx, restreamer.IngestProcessID(streamID), command)
}

// billingStreams is the streaming server as the billing job uses it: an
// untyped nil when Restreamer is not configured, so the job's nil check holds.
func billingStreams(rc *restreamer.Client) billing.Streams {
	if rc == nil {
		return nil
	}
	return restreamerCommands{rc}
}
