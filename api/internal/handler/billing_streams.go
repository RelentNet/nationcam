package handler

import (
	"context"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/brandon-relentnet/nationcam/api/internal/billing"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/restreamer"
)

// streamsFollow returns the call made after a camera or a location moved to
// another account or changed visibility (DAN-627): every camera a billing
// freeze had stopped is looked at again, and one that is now in service (in
// an account that is paid up, or public) has its stream started. It is
// billing.Syncer.Stopped, the same thing the hourly billing job runs, so a
// failure here is retried there. With no streaming server it does nothing.
func streamsFollow(pool *pgxpool.Pool, rc *restreamer.Client) func(ctx context.Context) {
	if pool == nil || rc == nil {
		return func(context.Context) {}
	}
	s := billing.Syncer{
		Store:   db.New(pool),
		Streams: restreamerStreams{rc},
		Tx: func(ctx context.Context, fn func(q billing.StreamStore) error) error {
			tx, err := pool.Begin(ctx)
			if err != nil {
				return err
			}
			defer tx.Rollback(ctx) //nolint:errcheck // no-op after Commit
			if err := fn(db.New(pool).WithTx(tx)); err != nil {
				return err
			}
			return tx.Commit(ctx)
		},
	}
	return func(ctx context.Context) { s.Stopped(ctx) }
}

// thenStreamsFollow runs h and then follow. follow is idempotent and reads
// what is in the database, so it is run whatever h answered: a request h
// refused changed nothing, and follow then finds nothing to do. A nil follow
// (tests) is skipped.
func thenStreamsFollow(h http.HandlerFunc, follow func(ctx context.Context)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		h(w, r)
		if follow != nil {
			follow(r.Context())
		}
	}
}
