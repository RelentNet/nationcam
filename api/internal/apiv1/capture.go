package apiv1

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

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
		Since time.Time            `json:"since" doc:"When counting started: the last time the server started. The numbers are not kept across a restart"`
		Data  []ArchiveCameraStats `json:"data" doc:"One entry per camera the job has tried to photograph since then, by camera id"`
	}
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
				EffectiveMinutes: effectiveCaptureMinutes(row),
			}}, nil
		})

	huma.Register(api, staffOp("get-archive-stats", http.MethodGet, "/staff/archive/stats", "See what photographing the cameras costs",
		"What the capture job has measured for each camera since the server last started: how many photos it stored and how big they are, how long one takes, "+
			"and how many failed, were skipped for being late, or came out identical to the one before. In memory only: a restart starts the count again. "+
			"Use it to judge a camera set to every 1 or 5 minutes before more are."),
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
			return out, nil
		})
}
