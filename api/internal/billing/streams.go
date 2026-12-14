package billing

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
	"github.com/brandon-relentnet/nationcam/api/internal/restreamer"
)

// Streams is the part of the streaming server a freeze needs: stopping and
// starting a camera's process.
type Streams interface {
	Command(ctx context.Context, streamID, command string) error
}

// ErrStreamGone is what Streams.Command may return (or wrap) when the camera
// has no process on the streaming server any more. A 404 from Restreamer
// counts as the same.
var ErrStreamGone = errors.New("billing: the camera's stream no longer exists")

func streamGone(err error) bool {
	var re *restreamer.Error
	return errors.Is(err, ErrStreamGone) || (errors.As(err, &re) && re.StatusCode == http.StatusNotFound)
}

// StreamStore is what a Syncer reads and writes. *db.Queries satisfies it.
type StreamStore interface {
	LockAccount(ctx context.Context, accountID int32) (int32, error)
	GetCameraStream(ctx context.Context, videoID int32) (db.GetCameraStreamRow, error)
	ListAccountStreams(ctx context.Context, accountID int32) ([]db.ListAccountStreamsRow, error)
	ListStoppedStreams(ctx context.Context) ([]int32, error)
	SetCameraStreamStopped(ctx context.Context, arg db.SetCameraStreamStoppedParams) error
	ListAccountSeatCameras(ctx context.Context, accountID int32) ([]db.ListAccountSeatCamerasRow, error)
}

// StreamResult says what a Syncer did.
type StreamResult struct {
	Stopped, Started, Failed int
	// Gone counts cameras whose process no longer exists: their mark was
	// cleared and they will not be tried again.
	Gone int
}

func (r *StreamResult) add(o StreamResult) {
	r.Stopped += o.Stopped
	r.Started += o.Started
	r.Failed += o.Failed
	r.Gone += o.Gone
}

// Syncer makes camera processes on the streaming server match what billing
// says, one camera at a time. It is the one place a freeze stops a stream and
// the one place a stream a freeze stopped is started again.
//
// The rule, per camera: a private, active camera has its process stopped and
// is marked (videos.billing_stopped_at) when its account's private service is
// off, or when the account has been over its seats for longer than the grace
// and this camera is one of the newest beyond the seat count
// (plans.SeatStopped). A marked camera that is no longer in either position
// (the account is back in service or its seats cover the camera again, the
// camera moved to an account where that is so, or it became public) is
// started and unmarked. Nothing else is
// touched: a public camera is never stopped, an unmarked camera is never
// started, and a camera's status is never changed.
//
// What it acts on is never a row some list returned earlier. For each camera
// it takes the lock a staff billing edit takes (LockAccount, on the camera's
// account), reads the camera and its account's billing state as they are
// then, and sends the command before releasing the lock. So a job pass that
// listed an account as frozen cannot stop the streams of an account staff
// reactivated in the meantime: by the time it has the lock, it reads active.
//
// It is best effort and returns nothing to act on: a streaming server that is
// down or not configured (Streams nil) changes nothing here. Viewing and
// capture are refused by plans.Resolve whatever the streaming server did.
type Syncer struct {
	Store StreamStore
	// Tx runs fn in one database transaction, committing when it returns nil.
	// nil runs fn against Store directly (tests).
	Tx func(ctx context.Context, fn func(q StreamStore) error) error
	// Streams is the streaming server; nil when there is none.
	Streams Streams
	// Now is the clock; nil is time.Now.
	Now func() time.Time
}

func (s Syncer) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Camera settles one camera.
func (s Syncer) Camera(ctx context.Context, videoID int32) StreamResult {
	var res StreamResult
	if s.Streams == nil || s.Store == nil {
		return res
	}
	tx := s.Tx
	if tx == nil {
		tx = func(ctx context.Context, fn func(q StreamStore) error) error { return fn(s.Store) }
	}
	err := tx(ctx, func(q StreamStore) error {
		c, err := q.GetCameraStream(ctx, videoID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // deleted
		}
		if err != nil {
			return err
		}
		if c.AccountID != nil {
			locked := *c.AccountID
			if _, err := q.LockAccount(ctx, locked); err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			// Again, now that no staff edit can be half way through.
			if c, err = q.GetCameraStream(ctx, videoID); errors.Is(err, pgx.ErrNoRows) {
				return nil
			} else if err != nil {
				return err
			}
			if c.AccountID == nil || *c.AccountID != locked {
				return nil // moved this instant; the camera stays marked and is settled next time
			}
		}
		now := s.now()
		off := c.Private && c.AccountID != nil && !Columns{HasAccount: true, Plan: c.Plan, Status: c.BillingStatus,
			GraceEndsAt: c.GraceEndsAt, Override: c.ServiceOverride, OverrideUntil: c.ServiceOverrideUntil}.Resolve(now).PrivateOn
		// Beyond its account's seats, past the grace. Read from the account's
		// cameras as they are under the lock, so a camera is covered again as
		// soon as seats are added or an older camera goes.
		if !off && c.Private && c.AccountID != nil && c.OverSeatsSince.Valid && !now.Before(plans.SeatGraceEnd(c.OverSeatsSince.Time)) {
			rows, err := q.ListAccountSeatCameras(ctx, *c.AccountID)
			if err != nil {
				return err
			}
			cams := make([]plans.SeatCamera, len(rows))
			for i, r := range rows {
				cams[i] = plans.SeatCamera{ID: r.VideoID, CreatedAt: r.CreatedAt}
			}
			seats := plans.SeatsOf(c.BillingStatus, c.Personal, c.CameraSeats, len(cams))
			off = plans.SeatStopped(seats, &c.OverSeatsSince.Time, cams, videoID, now)
		}
		running := c.Status == "active" && c.StreamID.Valid
		mark := func(at pgtype.Timestamptz) error {
			return q.SetCameraStreamStopped(ctx, db.SetCameraStreamStoppedParams{VideoID: videoID, StoppedAt: at})
		}
		switch {
		case off && running:
			// Repeated on every call: a stream someone started again, or one
			// the streaming server could not be reached for, is stopped next
			// time. Marked even when the stop failed, so that a later
			// reactivation starts it whatever happened in between.
			if err := s.Streams.Command(ctx, c.StreamID.String, "stop"); err != nil {
				slog.Warn("billing: stop stream failed", "account_id", *c.AccountID, "camera_id", videoID, "error", err)
				res.Failed++
			} else {
				res.Stopped++
			}
			if !c.BillingStoppedAt.Valid {
				return mark(pgtype.Timestamptz{Time: now, Valid: true})
			}
		case off:
			// Paused, rejected or without a process: nothing to stop.
		case c.BillingStoppedAt.Valid:
			// In service again. A camera that is no longer running by its own
			// status (its owner paused it, staff rejected it) is not started:
			// resuming it does that.
			if running {
				err := s.Streams.Command(ctx, c.StreamID.String, "start")
				switch {
				case err == nil:
					res.Started++
				case streamGone(err):
					// It will never start: stop asking, once, and say so.
					slog.Warn("billing: the stream a freeze stopped no longer exists; not retrying",
						"camera_id", videoID, "stream_id", c.StreamID.String, "error", err)
					res.Gone++
				default:
					slog.Warn("billing: start stream failed", "camera_id", videoID, "error", err)
					res.Failed++
					return nil // the mark stays: retried next time, this camera only
				}
			}
			return mark(pgtype.Timestamptz{})
		}
		return nil
	})
	if err != nil {
		slog.Warn("billing: stream sync failed", "camera_id", videoID, "error", err)
		res.Failed++
	}
	return res
}

// Account settles the cameras of one account that a freeze may have to stop
// or has stopped. It is called after a staff billing edit and by the job for
// each account whose private service is off.
func (s Syncer) Account(ctx context.Context, accountID int32) StreamResult {
	return s.account(ctx, accountID, nil)
}

func (s Syncer) account(ctx context.Context, accountID int32, done map[int32]bool) StreamResult {
	var res StreamResult
	if s.Streams == nil || s.Store == nil {
		return res
	}
	cams, err := s.Store.ListAccountStreams(ctx, accountID)
	if err != nil {
		slog.Warn("billing: stream list failed", "account_id", accountID, "error", err)
		res.Failed++
		return res
	}
	for _, c := range cams {
		if !c.Private && !c.Stopped {
			continue
		}
		if done != nil {
			done[c.VideoID] = true
		}
		res.add(s.Camera(ctx, c.VideoID))
	}
	return res
}

// Stopped settles every camera a freeze stopped, wherever it is now: it
// starts the ones that are back in service. It is what the job runs each
// hour, and what is called after a camera or a location is moved to another
// account or changes visibility, so a camera stopped by a freeze does not
// stay stopped in an account that is paid up, or as a public camera.
func (s Syncer) Stopped(ctx context.Context) StreamResult {
	return s.stopped(ctx, nil)
}

func (s Syncer) stopped(ctx context.Context, done map[int32]bool) StreamResult {
	var res StreamResult
	if s.Streams == nil || s.Store == nil {
		return res
	}
	ids, err := s.Store.ListStoppedStreams(ctx)
	if err != nil {
		slog.Warn("billing: stopped-stream list failed", "error", err)
		res.Failed++
		return res
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			return res
		}
		if done[id] {
			continue
		}
		res.add(s.Camera(ctx, id))
	}
	return res
}
