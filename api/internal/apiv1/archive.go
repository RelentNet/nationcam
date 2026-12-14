package apiv1

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/brandon-relentnet/nationcam/api/internal/archive"
	"github.com/brandon-relentnet/nationcam/api/internal/siteweather"
)

const scopeReadArchive = "read:archive"

// ErrNoStill is what Deps.Still returns for a camera that has no picture to
// take a still from (no stream on the streaming server).
var ErrNoStill = errors.New("no still for this camera")

// Frame is one archived still.
type Frame struct {
	TakenAt   time.Time `json:"taken_at" doc:"When it was captured"`
	LocalTime string    `json:"local_time" doc:"The same moment on the archive's clock, HH:MM" example:"14:30"`
	URL       string    `json:"url" doc:"Where to get the JPEG: a path on this API, fetched with the same credential. Add ?w=320 or ?w=640 for a smaller copy"`
	// The two below are only ever set when conditions were asked for; a
	// frame without them marshals exactly as it did before they existed.
	Conditions     frameConditionsRefsField `json:"conditions,omitzero"`
	ConditionsNote string                   `json:"conditions_note,omitempty" doc:"With include=conditions: why conditions is null, or that every source was unavailable. Absent when there is nothing to say"`
}

// frameOf builds the frame taken at a wall-clock time (HH:MM) of an archive
// day, and at, the moment it was taken: the frame's taken_at and the time
// its conditions are linked by, always the same value.
//
// In the one hour a year the archive's clock is set back, a wall time happens
// twice and the file name cannot say which. The capture writes a frame under
// its name moments after the moment it is for (and the second pass replaces
// the first's), so modTime, the file's modification time, picks the nearer of
// the two; without it the later one is taken (siteweather.LocalInstant).
// modTime is called only for such a name, so listing any other day costs no
// extra call. Every other name gives exactly the taken_at it always did.
func frameOf(cameraID int32, day, clock, file string, modTime func() (time.Time, bool)) (f Frame, at time.Time, ok bool) {
	first, second, twice, ok := siteweather.LocalCandidates(day, clock, archive.Location)
	if !ok {
		return Frame{}, time.Time{}, false
	}
	at = first
	if twice {
		at = second
		if modTime != nil {
			if mt, known := modTime(); known {
				at = siteweather.Closest(mt, first, second)
			}
		}
	}
	return Frame{TakenAt: at.UTC(), LocalTime: clock,
		URL: fmt.Sprintf("%s/cameras/%d/frames/%s/%s", PublicPath, cameraID, day, file)}, at, true
}

type cameraFramesInput struct {
	CameraID int32  `path:"camera_id" minimum:"1" doc:"The camera"`
	Day      string `query:"day" doc:"A day on the archive's clock, YYYY-MM-DD; leave out for today" example:"2026-12-04"`
	Include  string `query:"include" enum:"conditions" doc:"conditions: add to each frame the weather, lightning status and alerts stored for the place and time it was taken"`
}

type cameraFramesOutput struct {
	Body struct {
		Day      string  `json:"day" doc:"The day listed"`
		Timezone string  `json:"timezone" doc:"The archive's clock: days and local times are in it" example:"America/Chicago"`
		Data     []Frame `json:"data"`
		// Only with include=conditions: absent otherwise, so the plain list
		// is what it always was.
		Conditions *FrameConditionsTable `json:"conditions,omitempty" doc:"With include=conditions: every distinct stored reading, lightning status, gap and alert the frames refer to, once each; each frame's conditions holds indexes into these lists and its own offset_seconds. Absent otherwise"`
	}
}

type cameraFrameDaysOutput struct {
	Body struct {
		Timezone string   `json:"timezone" example:"America/Chicago"`
		Data     []string `json:"data" doc:"Days that have at least one frame, newest first, YYYY-MM-DD"`
	}
}

type frameFileInput struct {
	CameraID int32  `path:"camera_id" minimum:"1" doc:"The camera"`
	Day      string `path:"day" doc:"YYYY-MM-DD" example:"2026-12-04"`
	File     string `path:"file" doc:"The frame, HHMM.jpg" example:"1430.jpg"`
	Width    int    `query:"w" enum:"320,640" doc:"A smaller copy this many pixels wide; leave out for full size"`
}

type stillInput struct {
	CameraID int32 `path:"camera_id" minimum:"1" doc:"The camera"`
	Width    int   `query:"w" enum:"320,640" doc:"A smaller copy this many pixels wide; leave out for full size"`
}

type jpegOutput struct {
	ContentType  string `header:"Content-Type"`
	CacheControl string `header:"Cache-Control"`
	Body         []byte
}

func jpeg(b []byte, cache string) *jpegOutput {
	return &jpegOutput{ContentType: "image/jpeg", CacheControl: cache, Body: b}
}

// jpegResponse documents an operation that answers with a picture.
func jpegResponse(desc string) map[string]*huma.Response {
	return map[string]*huma.Response{"200": {
		Description: desc,
		Content:     map[string]*huma.MediaType{"image/jpeg": {Schema: &huma.Schema{Type: "string", Format: "binary"}}},
	}}
}

// frozenNote is added to the description of every operation that serves a
// camera's pictures.
const frozenNote = " A private camera whose account is frozen for non-payment answers 403 until the bill is paid (see the camera's `service`); nothing is deleted meanwhile."

func registerArchive(api huma.API, d Deps) {
	store := d.Store
	tags := []string{"Archive"}
	tz := archive.Location.String()

	huma.Register(api, huma.Operation{
		OperationID: "list-camera-frame-days",
		Method:      http.MethodGet,
		Path:        "/cameras/{camera_id}/frames/days",
		Summary:     "List the days a camera has archived frames for",
		Description: "How far back the archive goes depends on the plan; days that have been cleared out are not listed." + frozenNote,
		Tags:        tags,
		Security:    requires(scopeReadArchive),
	}, func(ctx context.Context, in *cameraPath) (*cameraFrameDaysOutput, error) {
		row, err := oneCamera(ctx, store, in.CameraID)
		if err != nil {
			return nil, err
		}
		if err := d.mediaAllowed(ctx, row); err != nil {
			return nil, err
		}
		out := &cameraFrameDaysOutput{}
		out.Body.Timezone, out.Body.Data = tz, []string{}
		if d.Snapshots != nil {
			if out.Body.Data, err = d.Snapshots.Days(archive.KeyOf(row.VideoID, row.AccountID)); err != nil {
				return nil, fail(ctx, http.StatusInternalServerError, "archive read failed", err)
			}
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "list-camera-frames",
		Method:      http.MethodGet,
		Path:        "/cameras/{camera_id}/frames",
		Summary:     "List a camera's archived frames for one day",
		Description: "Every still the archive holds for that day, oldest first. A day with none answers an empty list. " +
			"With `include=conditions` each frame also has `conditions` and, where there is something to say, `conditions_note`; without it neither is present. " + conditionsNote + frozenNote,
		Tags:     tags,
		Security: requires(scopeReadArchive),
	}, func(ctx context.Context, in *cameraFramesInput) (*cameraFramesOutput, error) {
		row, err := oneCamera(ctx, store, in.CameraID)
		if err != nil {
			return nil, err
		}
		if err := d.mediaAllowed(ctx, row); err != nil {
			return nil, err
		}
		day := in.Day
		if day == "" {
			day = archive.Today()
		} else if day, err = archive.ParseDay(day); err != nil {
			return nil, fail(ctx, http.StatusUnprocessableEntity, "validation failed",
				&huma.ErrorDetail{Location: "query.day", Message: "must be a day, YYYY-MM-DD"})
		}
		out := &cameraFramesOutput{}
		out.Body.Day, out.Body.Timezone, out.Body.Data = day, tz, []Frame{}
		if d.Snapshots == nil {
			return out, nil
		}
		frames, err := d.Snapshots.Frames(archive.KeyOf(row.VideoID, row.AccountID), day)
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "archive read failed", err)
		}
		key := archive.KeyOf(row.VideoID, row.AccountID)
		var times []time.Time
		for _, f := range frames {
			name := path.Base(f.URL)
			frame, at, ok := frameOf(row.VideoID, day, f.Time, name, func() (time.Time, bool) {
				return d.Snapshots.ModTime(key, day, name)
			})
			if !ok {
				continue
			}
			out.Body.Data = append(out.Body.Data, frame)
			times = append(times, at)
		}
		if in.Include != "conditions" {
			return out, nil
		}
		// One lookup for the whole day, never one per frame.
		linked, err := d.frameConditions(ctx, row, times)
		if err != nil {
			return nil, err
		}
		table := newConditionsTable()
		for i := range out.Body.Data {
			out.Body.Data[i].Conditions = frameConditionsRefsField{asked: true, v: table.refs(linked[i].conditions)}
			out.Body.Data[i].ConditionsNote = linked[i].note
		}
		out.Body.Conditions = &table.t
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "get-camera-frame",
		Method:      http.MethodGet,
		Path:        "/cameras/{camera_id}/frames/{day}/{file}",
		Summary:     "Get one archived frame",
		Description: "The JPEG itself. Use the `url` from the frame list rather than building this address. " + imageRateNote + frozenNote,
		Tags:        tags,
		Security:    requires(scopeReadArchive),
		Metadata:    map[string]any{metaSessionUncounted: true},
		Responses:   jpegResponse("The frame, as a JPEG"),
	}, func(ctx context.Context, in *frameFileInput) (*jpegOutput, error) {
		row, err := oneCamera(ctx, store, in.CameraID)
		if err != nil {
			return nil, err
		}
		if err := d.mediaAllowed(ctx, row); err != nil {
			return nil, err
		}
		notFound := fail(ctx, http.StatusNotFound, "frame not found")
		if d.Snapshots == nil {
			return nil, notFound
		}
		// The camera's part of the path comes from the row's ids; Resolve
		// checks the day and the file against the exact shape the archive
		// writes, so nothing else reaches the filesystem.
		file, err := d.Snapshots.Resolve(archive.KeyOf(row.VideoID, row.AccountID), in.Day, in.File)
		if err != nil {
			return nil, notFound
		}
		const cache = "private, max-age=3600"
		if in.Width != 0 && d.Resize != nil {
			thumb := archive.ThumbPath(file, in.Width)
			if b, err := os.ReadFile(thumb); err == nil {
				return jpeg(b, cache), nil
			}
			orig, err := os.ReadFile(file)
			if err != nil {
				return nil, notFound
			}
			b, err := d.Resize(orig, in.Width)
			if err != nil {
				return nil, fail(ctx, http.StatusInternalServerError, "frame resize failed", err)
			}
			if err := d.Snapshots.WriteThumb(thumb, b); err != nil {
				slog.Warn("v1 archive: write thumb failed", "path", thumb, "error", err)
			}
			return jpeg(b, cache), nil
		}
		b, err := os.ReadFile(file)
		if err != nil {
			return nil, notFound
		}
		return jpeg(b, cache), nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "get-camera-still",
		Method:      http.MethodGet,
		Path:        "/cameras/{camera_id}/still.jpg",
		Summary:     "Get a camera's latest still",
		Description: "A JPEG of what the camera shows now, refreshed about once a minute. 404 if the camera has no picture to take one from; 502 if the streaming server could not supply it. " + imageRateNote + frozenNote,
		Tags:        tags,
		Security:    requires(scopeReadArchive),
		Metadata:    map[string]any{metaSessionUncounted: true},
		Responses:   jpegResponse("The still, as a JPEG"),
	}, func(ctx context.Context, in *stillInput) (*jpegOutput, error) {
		row, err := oneCamera(ctx, store, in.CameraID)
		if err != nil {
			return nil, err
		}
		if err := d.mediaAllowed(ctx, row); err != nil {
			return nil, err
		}
		if d.Still == nil {
			return nil, fail(ctx, http.StatusNotFound, "no still for this camera")
		}
		b, err := d.Still(ctx, row.VideoID, in.Width)
		if errors.Is(err, ErrNoStill) {
			return nil, fail(ctx, http.StatusNotFound, "no still for this camera")
		}
		if err != nil {
			slog.Warn("v1 archive: still failed", "camera_id", row.VideoID, "error", err)
			return nil, fail(ctx, http.StatusBadGateway, "the streaming server could not supply a still")
		}
		return jpeg(b, "private, max-age=60"), nil
	})
}

// imageRateNote ends the description of the operations marked
// metaSessionUncounted.
const imageRateNote = "For a sign-in session this request does not count against the requests-a-minute limit, and carries no RateLimit headers; for an account token it counts like any other."
