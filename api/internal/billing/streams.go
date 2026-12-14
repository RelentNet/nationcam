package billing

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
)

// Streams is the part of the streaming server a freeze needs: stopping and
// starting a camera's process.
type Streams interface {
	Command(ctx context.Context, streamID, command string) error
}

// StreamStore is what SyncStreams reads and writes.
type StreamStore interface {
	ListAccountStreams(ctx context.Context, accountID int32) ([]db.ListAccountStreamsRow, error)
	SetAccountStreamsStopped(ctx context.Context, arg db.SetAccountStreamsStoppedParams) error
}

// StreamResult says what one SyncStreams did.
type StreamResult struct {
	Stopped, Started, Failed int
}

// SyncStreams makes an account's streams match its service.
//
// privateOn false (frozen): the process of every private, active camera is
// stopped, and the account is marked (streams_stopped_at) the first time. The
// stop is repeated on every call, so a stream someone started again, or one
// the streaming server could not be reached for, is stopped next time. The
// camera's status is not touched: it is still "active", so nothing else needs
// to remember it was running.
//
// privateOn true with the mark set (reactivated): every active camera's
// process is started, and the mark is cleared only when all of them started,
// so a failure is retried by the next call. Paused cameras are left alone
// either way, and so are public ones while frozen.
//
// It is best effort and returns nothing to act on: a streaming server that is
// down or not configured (streams nil) changes nothing here and nothing in
// the database. Viewing and capture are refused by plans.Resolve whatever
// the streaming server did.
func SyncStreams(ctx context.Context, q StreamStore, streams Streams, accountID int32, privateOn bool, stoppedAt pgtype.Timestamptz, now time.Time) StreamResult {
	var res StreamResult
	if streams == nil || (privateOn && !stoppedAt.Valid) {
		return res
	}
	cams, err := q.ListAccountStreams(ctx, accountID)
	if err != nil {
		slog.Warn("billing: stream list failed", "account_id", accountID, "error", err)
		res.Failed++
		return res
	}
	if !privateOn {
		for _, c := range cams {
			if !c.Private {
				continue
			}
			if err := streams.Command(ctx, c.StreamID, "stop"); err != nil {
				slog.Warn("billing: stop stream failed", "account_id", accountID, "camera_id", c.VideoID, "error", err)
				res.Failed++
				continue
			}
			res.Stopped++
		}
		if !stoppedAt.Valid && res.Stopped+res.Failed > 0 {
			if err := q.SetAccountStreamsStopped(ctx, db.SetAccountStreamsStoppedParams{
				AccountID: accountID, StreamsStoppedAt: pgtype.Timestamptz{Time: now, Valid: true},
			}); err != nil {
				slog.Warn("billing: could not mark streams stopped", "account_id", accountID, "error", err)
			}
		}
		return res
	}
	for _, c := range cams {
		if err := streams.Command(ctx, c.StreamID, "start"); err != nil {
			slog.Warn("billing: start stream failed", "account_id", accountID, "camera_id", c.VideoID, "error", err)
			res.Failed++
			continue
		}
		res.Started++
	}
	if res.Failed == 0 {
		if err := q.SetAccountStreamsStopped(ctx, db.SetAccountStreamsStoppedParams{AccountID: accountID}); err != nil {
			slog.Warn("billing: could not clear the streams-stopped mark", "account_id", accountID, "error", err)
		}
	}
	return res
}
