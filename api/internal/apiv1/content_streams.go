package apiv1

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	mw "github.com/brandon-relentnet/nationcam/api/internal/middleware"
	"github.com/brandon-relentnet/nationcam/api/internal/restreamer"
)

// Streams on the streaming server, managed directly (DAN-584). A camera added
// through the Cameras operations gets its stream made for it; these are for
// staff setting one up or repairing one by hand.

// StreamAdmin is the streaming server as staff drive it. The server passes
// one that runs the unversioned /streams handlers, so a stream made through
// either surface is identical. nil when no streaming server is configured:
// every operation then answers 503.
type StreamAdmin interface {
	List(ctx context.Context) ([]Stream, error)
	Get(ctx context.Context, streamID string) (Stream, error)
	Create(ctx context.Context, name, rtspURL string) (Stream, error)
	Delete(ctx context.Context, streamID string) error
	Restart(ctx context.Context, streamID string) (Stream, error)
}

// What a StreamAdmin reports besides "the streaming server failed".
var (
	ErrStreamNotFound = errors.New("stream not found")
	ErrStreamExists   = errors.New("stream already exists")
)

// Stream is one RTSP-to-HLS stream on the streaming server.
type Stream struct {
	ID             string  `json:"id" doc:"The stream's id on the streaming server; a camera made from it carries this as stream_id"`
	Name           string  `json:"name" doc:"The name shown in the streaming server's own interface; empty right after a restart"`
	HLSURL         string  `json:"hls_url" doc:"The stream's manifest on the streaming server: what a camera's source is set to"`
	Status         string  `json:"status" doc:"What the streaming server says: running, finished, failed and the like; created or restarting right after those calls; unknown if it could not be asked" example:"running"`
	RuntimeSeconds int     `json:"runtime_seconds" doc:"How long it has been running"`
	FPS            float64 `json:"fps,omitempty"`
	BitrateKbit    float64 `json:"bitrate_kbit,omitempty"`
	MemoryMB       float64 `json:"memory_mb,omitempty"`
	CPUUsage       float64 `json:"cpu_usage,omitempty"`
}

type streamPath struct {
	StreamID string `path:"stream_id" pattern:"^[A-Za-z0-9-]{1,64}$" doc:"The stream's id"`
}

type streamsOutput struct {
	Body struct {
		Data []Stream `json:"data"`
	}
}

type streamOutput struct{ Body Stream }

type createStreamInput struct {
	Body struct {
		Name    string `json:"name" minLength:"1" maxLength:"120" doc:"Shown in the streaming server's own interface"`
		RTSPURL string `json:"rtsp_url" minLength:"1" maxLength:"2000" doc:"Where the video is read from: an rtsp:// or rtsps:// address"`
	}
}

func registerContentStreams(api huma.API, d Deps) {
	creates := mw.NewRateLimiter(createsPerMinute, time.Minute)
	const whenOff = " Answers 503 when no streaming server is set up, and 502 when it cannot be reached."

	admin := func(ctx context.Context) (StreamAdmin, error) {
		if d.StreamAdmin == nil {
			return nil, noStreams(ctx)
		}
		return d.StreamAdmin, nil
	}
	failed := func(ctx context.Context, what string, err error) error {
		switch {
		case errors.Is(err, ErrStreamNotFound):
			return fail(ctx, http.StatusNotFound, "stream not found")
		case errors.Is(err, ErrStreamExists):
			return fail(ctx, http.StatusConflict, "a stream with that id already exists")
		}
		slog.Error("v1 streams: streaming server call failed", "request_id", mw.RequestIDFrom(ctx), "action", what, "error", err)
		return fail(ctx, http.StatusBadGateway, "the streaming server could not "+what)
	}

	huma.Register(api, contentOp("list-streams", http.MethodGet, "/staff/streams", "List the streams on the streaming server",
		"Every ingest stream with how it is running. A stream the server could not report on is listed with status `unknown`. Not paged: the streaming server returns them all at once."+whenOff),
		func(ctx context.Context, _ *struct{}) (*streamsOutput, error) {
			a, err := admin(ctx)
			if err != nil {
				return nil, err
			}
			streams, err := a.List(ctx)
			if err != nil {
				return nil, failed(ctx, "list its streams", err)
			}
			out := &streamsOutput{}
			if out.Body.Data = streams; streams == nil {
				out.Body.Data = []Stream{}
			}
			return out, nil
		})

	create := contentOp("create-stream", http.MethodPost, "/staff/streams", "Start a stream",
		"Starts reading an RTSP source and publishing it as HLS, with the video passed through untouched and automatic reconnects. "+
			"This makes only the stream: to show it, create a camera whose source is the stream's `hls_url`. At most 10 a minute."+whenOff)
	create.DefaultStatus = http.StatusCreated
	huma.Register(api, create, func(ctx context.Context, in *createStreamInput) (*streamOutput, error) {
		a, err := admin(ctx)
		if err != nil {
			return nil, err
		}
		name := strings.TrimSpace(in.Body.Name)
		if name == "" {
			return nil, invalid(ctx, "body.name", "must not be blank")
		}
		if err := restreamer.ValidateRTSPURL(in.Body.RTSPURL); err != nil {
			return nil, invalid(ctx, "body.rtsp_url", err.Error())
		}
		if !creates.Allow() {
			return nil, fail(ctx, http.StatusTooManyRequests, "too many streams are being started right now; try again in a minute")
		}
		s, err := a.Create(ctx, name, in.Body.RTSPURL)
		if err != nil {
			return nil, failed(ctx, "start the stream", err)
		}
		return &streamOutput{Body: s}, nil
	})

	huma.Register(api, contentOp("get-stream", http.MethodGet, "/staff/streams/{stream_id}", "Get a stream",
		"One stream with how it is running."+whenOff),
		func(ctx context.Context, in *streamPath) (*streamOutput, error) {
			a, err := admin(ctx)
			if err != nil {
				return nil, err
			}
			s, err := a.Get(ctx, in.StreamID)
			if err != nil {
				return nil, failed(ctx, "report on the stream", err)
			}
			return &streamOutput{Body: s}, nil
		})

	del := contentOp("delete-stream", http.MethodDelete, "/staff/streams/{stream_id}", "Remove a stream",
		"Stops and removes the stream. A camera still pointing at it goes offline; the camera itself is not touched. This cannot be undone."+whenOff)
	del.DefaultStatus = http.StatusNoContent
	huma.Register(api, del, func(ctx context.Context, in *streamPath) (*struct{}, error) {
		a, err := admin(ctx)
		if err != nil {
			return nil, err
		}
		if err := a.Delete(ctx, in.StreamID); err != nil {
			return nil, failed(ctx, "remove the stream", err)
		}
		return nil, nil
	})

	huma.Register(api, contentOp("restart-stream", http.MethodPost, "/staff/streams/{stream_id}/restart", "Restart a stream",
		"Stops the stream, waits a second, and starts it again. The answer comes back once it has been told to start, with status `restarting`."+whenOff),
		func(ctx context.Context, in *streamPath) (*streamOutput, error) {
			a, err := admin(ctx)
			if err != nil {
				return nil, err
			}
			s, err := a.Restart(ctx, in.StreamID)
			if err != nil {
				return nil, failed(ctx, "restart the stream", err)
			}
			return &streamOutput{Body: s}, nil
		})
}
