package apiv1

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/brandon-relentnet/nationcam/api/internal/archive"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
)

// How often a camera is photographed for the archive (DAN-208), and what the
// capture job has measured.

type captureIntervalInput struct {
	CameraID int32 `path:"camera_id" minimum:"1" doc:"The camera"`
	Body     struct {
		Minutes int `json:"minutes" enum:"1,5,15" doc:"Minutes between two photos. 15 is the standard every camera has; 1 and 5 need a plan that allows them"`
	}
}

// CaptureInterval is how often a camera is photographed.
type CaptureInterval struct {
	CameraID               int32 `json:"camera_id"`
	CaptureIntervalMinutes int   `json:"capture_interval_minutes" enum:"1,5,15" doc:"What is set for the camera"`
	EffectiveMinutes       int   `json:"effective_minutes" enum:"1,5,15" doc:"How often it is really photographed: the setting, or the fastest its account's plan allows when that is slower"`
}

type captureIntervalOutput struct{ Body CaptureInterval }

// ArchiveCameraStats is what the capture job has measured for one camera
// since the server started.
type ArchiveCameraStats struct {
	CameraID        int32      `json:"camera_id"`
	IntervalMinutes int        `json:"interval_minutes" doc:"How often the camera was last photographed, in minutes"`
	Frames          int64      `json:"frames" doc:"Photos stored"`
	Bytes           int64      `json:"bytes" doc:"Their total size"`
	AvgBytes        int64      `json:"avg_bytes" doc:"The average photo's size"`
	MaxBytes        int64      `json:"max_bytes" doc:"The largest photo's size"`
	AvgMs           int64      `json:"avg_ms" doc:"How long taking and storing a photo took on average, in milliseconds"`
	MaxMs           int64      `json:"max_ms" doc:"The slowest one, in milliseconds"`
	Failed          int64      `json:"failed" doc:"Photos that could not be taken or stored"`
	Late            int64      `json:"late" doc:"Photos skipped because the job could not start them within 30 seconds of their minute. Only cameras photographed every 1 or 5 minutes can have these; a growing number means the job or the streaming server cannot keep up"`
	Unchanged       int64      `json:"unchanged" doc:"Photos stored that were identical to the camera's previous one: the streaming server had not produced a new picture in between. Close to frames means photographing this often gains nothing"`
	LastCaptureAt   *time.Time `json:"last_capture_at,omitempty" doc:"The minute of the last photo stored; absent if none was"`
}

type archiveStatsOutput struct {
	Body struct {
		Since           time.Time            `json:"since" doc:"When counting started: the last time the server started. The numbers are not kept across a restart"`
		Data            []ArchiveCameraStats `json:"data" doc:"One entry per camera the job has tried to photograph since then, by camera id"`
		UsageMeasuredAt *time.Time           `json:"usage_measured_at,omitempty" doc:"When the archive's disk use was last measured (daily, and a few minutes after a start); public_area and orphans are from then. Absent before the first measurement"`
		PublicArea      *StorageSize         `json:"public_area,omitempty" doc:"The photos of every camera that belongs to no account, together. Absent before the first measurement"`
		Orphans         []StorageOrphan      `json:"orphans" doc:"Storage areas nothing points at any more: a deleted account's, or a camera's that is no longer in the account whose area holds it. They are never removed automatically. Empty before the first measurement"`
	}
}

// StorageSize is how much disk a set of archived photos takes.
type StorageSize struct {
	Bytes      int64 `json:"bytes" doc:"The size of the photos themselves"`
	Frames     int64 `json:"frames" doc:"How many photos"`
	ThumbBytes int64 `json:"thumb_bytes" doc:"The size of the smaller copies made of them, on top of bytes"`
}

func storageSize(a archive.AreaUsage) StorageSize {
	return StorageSize{Bytes: a.Bytes, Frames: a.Frames, ThumbBytes: a.ThumbBytes}
}

// StorageOrphan is a storage area nothing points at.
type StorageOrphan struct {
	Path      string `json:"path" doc:"The directory, relative to the archive's root" example:"accounts/12/40"`
	AccountID int32  `json:"account_id" doc:"The account whose storage area it is in"`
	CameraID  *int32 `json:"camera_id,omitempty" doc:"The camera; absent when the whole account's area is the orphan"`
	Reason    string `json:"reason" enum:"account_deleted,camera_not_in_account" doc:"account_deleted: the account no longer exists. camera_not_in_account: the camera was deleted or no longer belongs to that account"`
	StorageSize
}

// CameraStorage is one camera's share of an account's storage area.
type CameraStorage struct {
	CameraID  int32  `json:"camera_id"`
	Bytes     int64  `json:"bytes" doc:"The size of its photos"`
	Frames    int64  `json:"frames" doc:"How many photos"`
	OldestDay string `json:"oldest_day,omitempty" doc:"The first day it has a photo for, YYYY-MM-DD on the archive's clock; absent with none"`
	NewestDay string `json:"newest_day,omitempty" doc:"The last day it has a photo for; absent with none"`
}

// AccountStorage is how much disk an account's archived photos take.
type AccountStorage struct {
	MeasuredAt time.Time       `json:"measured_at" doc:"When the archive was measured: daily at 03:00 on the archive's clock, and a few minutes after the server starts"`
	Bytes      int64           `json:"bytes" doc:"The size of the account's photos"`
	Frames     int64           `json:"frames" doc:"How many photos"`
	ThumbBytes int64           `json:"thumb_bytes" doc:"The size of the smaller copies made of them, on top of bytes"`
	Cameras    []CameraStorage `json:"cameras" doc:"One entry per camera with photos in the account's storage area, by camera id. A camera deleted since still counts while its photos are there"`
}

type accountStorageOutput struct{ Body AccountStorage }

type accountStorageInput struct {
	AccountID int32 `path:"account_id" minimum:"1" doc:"The account"`
}

func registerCapture(api huma.API, d Deps) {
	store := d.Store

	huma.Register(api, staffOp("set-camera-capture-interval", http.MethodPut, "/cameras/{camera_id}/capture-interval", "Set how often a camera is photographed",
		"Every camera is photographed for the archive every 15 minutes. A camera whose account is on a plan that allows it can be set to every 5 minutes or every minute. "+
			"Anything faster than 15 is a paid setting and answers 403 when the camera is not entitled to it: it has no account, its account has no plan, or the plan does not go that fast (see the list of plans). "+
			"Setting 15 is always allowed. If the account later loses the plan the setting is kept, the camera goes back to every 15 minutes (`effective_minutes`), and the setting applies again when the plan returns. "+
			"The account's webhooks get `camera.updated`."),
		func(ctx context.Context, in *captureIntervalInput) (*captureIntervalOutput, error) {
			row, err := oneCamera(ctx, store, in.CameraID)
			if err != nil {
				return nil, err
			}
			if in.Body.Minutes < plans.StandardCaptureMinutes {
				if _, err := d.entitled(ctx, row, plans.Need{CaptureMinutes: in.Body.Minutes}); err != nil {
					return nil, err
				}
			}
			n, err := store.SetVideoCaptureInterval(ctx, db.SetVideoCaptureIntervalParams{
				VideoID: in.CameraID, CaptureIntervalMinutes: int16(in.Body.Minutes),
			})
			if err != nil {
				return nil, fail(ctx, http.StatusInternalServerError, "camera update failed", err)
			}
			if n == 0 {
				return nil, fail(ctx, http.StatusNotFound, "camera not found")
			}
			row, err = cameraRow(ctx, store, in.CameraID)
			if err != nil {
				return nil, err
			}
			d.emit(ctx, row.AccountID, "camera.updated", d.camera(row))
			return &captureIntervalOutput{Body: CaptureInterval{
				CameraID: row.VideoID, CaptureIntervalMinutes: int(row.CaptureIntervalMinutes),
				EffectiveMinutes: d.effectiveCaptureMinutes(row),
			}}, nil
		})

	huma.Register(api, staffOp("get-archive-stats", http.MethodGet, "/staff/archive/stats", "See what photographing the cameras costs",
		"What the capture job has measured for each camera since the server last started: how many photos it stored and how big they are, how long one takes, "+
			"and how many failed, were skipped for being late, or came out identical to the one before. In memory only: a restart starts the count again. "+
			"Use it to judge a camera set to every 1 or 5 minutes before more are. "+
			"`public_area` and `orphans` are not from the capture job but from the archive's daily disk-use measurement (`usage_measured_at`): the size of the photos of cameras with no account, and the storage areas nothing points at any more."),
		func(ctx context.Context, _ *struct{}) (*archiveStatsOutput, error) {
			if d.ArchiveStats == nil {
				return nil, fail(ctx, http.StatusServiceUnavailable, "the capture job's measurements are not available on this server")
			}
			snap := d.ArchiveStats()
			out := &archiveStatsOutput{}
			out.Body.Since = snap.Since.UTC()
			out.Body.Data = make([]ArchiveCameraStats, 0, len(snap.Cameras))
			for _, c := range snap.Cameras {
				s := ArchiveCameraStats{
					CameraID: c.CameraID, IntervalMinutes: c.IntervalMinutes, Frames: c.Frames, Bytes: c.Bytes,
					AvgBytes: c.AvgBytes, MaxBytes: c.MaxBytes, AvgMs: c.AvgMs, MaxMs: c.MaxMs,
					Failed: c.Failed, Late: c.Late, Unchanged: c.Unchanged,
				}
				if !c.LastCaptureAt.IsZero() {
					at := c.LastCaptureAt.UTC()
					s.LastCaptureAt = &at
				}
				out.Body.Data = append(out.Body.Data, s)
			}
			out.Body.Orphans = []StorageOrphan{}
			if d.ArchiveUsage != nil {
				if u, ok := d.ArchiveUsage(); ok {
					at, public := u.MeasuredAt.UTC(), storageSize(u.Public)
					out.Body.UsageMeasuredAt, out.Body.PublicArea = &at, &public
					for _, o := range u.Orphans {
						so := StorageOrphan{Path: o.Path, AccountID: o.AccountID, Reason: o.Reason, StorageSize: storageSize(o.AreaUsage)}
						if o.CameraID != 0 {
							id := o.CameraID
							so.CameraID = &id
						}
						out.Body.Orphans = append(out.Body.Orphans, so)
					}
				}
			}
			return out, nil
		})

	huma.Register(api, staffOp("get-account-storage", http.MethodGet, "/staff/accounts/{account_id}/storage", "See how much disk an account's photos take",
		"The size of the account's storage area in the photo archive, in total and per camera, as of the last measurement. "+
			"The archive is measured once a day at 03:00 on its clock and a few minutes after the server starts, so the figures can be up to a day old (`measured_at`). "+
			"An account with no photos answers zeros. 404 for an account that does not exist; 503 `unavailable` until the first measurement has been taken."),
		func(ctx context.Context, in *accountStorageInput) (*accountStorageOutput, error) {
			if _, err := store.GetAccountV1(ctx, in.AccountID); isNotFound(err) {
				return nil, fail(ctx, http.StatusNotFound, "account not found")
			} else if err != nil {
				return nil, fail(ctx, http.StatusInternalServerError, "account lookup failed", err)
			}
			if d.ArchiveUsage == nil {
				return nil, fail(ctx, http.StatusServiceUnavailable, "the archive's disk use is not measured on this server")
			}
			u, ok := d.ArchiveUsage()
			if !ok {
				return nil, fail(ctx, http.StatusServiceUnavailable, "the archive's disk use has not been measured yet; try again in a few minutes")
			}
			acct := u.Accounts[in.AccountID]
			out := &accountStorageOutput{Body: AccountStorage{
				MeasuredAt: u.MeasuredAt.UTC(), Bytes: acct.Bytes, Frames: acct.Frames, ThumbBytes: acct.ThumbBytes,
				Cameras: make([]CameraStorage, 0, len(acct.Cameras)),
			}}
			for _, c := range acct.Cameras {
				out.Body.Cameras = append(out.Body.Cameras, CameraStorage{
					CameraID: c.CameraID, Bytes: c.Bytes, Frames: c.Frames, OldestDay: c.OldestDay, NewestDay: c.NewestDay,
				})
			}
			return out, nil
		})
}
