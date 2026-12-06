package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/apiv1"
	"github.com/brandon-relentnet/nationcam/api/internal/cache"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/restreamer"
)

// What /api/v1's content admin borrows from the unversioned admin routes
// (DAN-584). As in v1catalogue.go nothing here is a second implementation:
// the checks are the request types' own validate methods and the streams are
// served by the /streams handlers themselves.

func timePtr(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	return &t.Time
}

// v1ContentRules are the unversioned routes' checks, run on the row v1 is
// about to write. Each copies back what validate tidied.
func v1ContentRules() apiv1.ContentRules {
	return apiv1.ContentRules{
		Ad: func(p *db.CreateAdParams) string {
			req := adRequest{
				Name: p.Name, Type: p.Type, VideoURL: p.VideoUrl, HTMLCode: p.HtmlCode, Placement: p.Placement,
				ClickURL: p.ClickUrl, Weight: p.Weight, StartsAt: timePtr(p.StartsAt), EndsAt: timePtr(p.EndsAt),
				Enabled: &p.Enabled, IsOverride: &p.IsOverride,
				StateID: p.StateID, SublocationID: p.SublocationID, VideoID: p.VideoID,
			}
			if msg := req.validate(); msg != "" {
				return msg
			}
			p.Type, p.VideoUrl, p.HtmlCode, p.Placement, p.Weight = req.Type, req.VideoURL, req.HTMLCode, req.Placement, req.Weight
			return ""
		},
		Post: func(p *db.CreatePostParams) string {
			req := postRequest{
				Title: p.Title, BodyMD: p.BodyMd, Excerpt: p.Excerpt, CoverURL: p.CoverUrl, Status: p.Status,
				StateID: p.StateID, SublocationID: p.SublocationID, VideoID: p.VideoID,
			}
			if msg := req.validate(); msg != "" {
				return msg
			}
			p.Title, p.Excerpt, p.Status = req.Title, req.Excerpt, req.Status
			p.PublishedAt = publishedAtFor(req.Status, p.PublishedAt)
			return ""
		},
		Event: func(p *db.CreateEventParams) string {
			req := eventRequest{
				Title: p.Title, DescriptionMD: p.DescriptionMd, StartsAt: &p.StartsAt, EndsAt: timePtr(p.EndsAt),
				URL: p.Url.String, SublocationID: &p.SublocationID, VideoID: p.VideoID,
			}
			if p.StartsAt.IsZero() {
				req.StartsAt = nil
			}
			if msg := req.validate(); msg != "" {
				return msg
			}
			p.Title, p.Url = req.Title, nullText(req.URL)
			return ""
		},
		AudioStation: func(p *db.CreateAudioStationParams) string {
			req := audioStationRequest{
				Name: p.Name, StreamURL: p.StreamUrl, Enabled: &p.Enabled, SortOrder: p.SortOrder,
				StateID: p.StateID, SublocationID: p.SublocationID,
			}
			if msg := req.validate(); msg != "" {
				return msg
			}
			p.Name = req.Name
			return ""
		},
	}
}

// v1ContentChanged drops the cached public answers of one content family,
// the same flush the unversioned write does (ads:*, posts:*, events:*,
// audio:*). v1's own catalogue entries sit under the same prefixes.
func v1ContentChanged(c *cache.Cache) func(ctx context.Context, family string) {
	return func(ctx context.Context, family string) {
		pattern := family + ":*"
		if err := c.Invalidate(ctx, pattern); err != nil {
			slog.Warn("cache invalidation failed", "pattern", pattern, "error", err)
		}
	}
}

// callLegacyWith is callLegacy for any method, with an optional JSON body.
func callLegacyWith(ctx context.Context, method string, h http.HandlerFunc, params map[string]string, query url.Values, body any) (int, []byte) {
	rctx := chi.NewRouteContext()
	for k, v := range params {
		rctx.URLParams.Add(k, v)
	}
	target := "/"
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	var payload bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&payload).Encode(body); err != nil {
			return http.StatusInternalServerError, nil
		}
	}
	req, err := http.NewRequestWithContext(context.WithValue(ctx, chi.RouteCtxKey, rctx), method, target, &payload)
	if err != nil {
		return http.StatusInternalServerError, nil
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec.Code, rec.Body.Bytes()
}

// legacyStreams is the streaming server as /api/v1's staff drive it: the
// /streams handlers themselves, run in this process, so a stream made or
// removed through either surface goes through the same code.
type legacyStreams struct {
	list, get, create, del, restart http.HandlerFunc
}

// v1StreamAdmin returns nil (no streaming server) when Restreamer is not
// configured, as an untyped nil so apiv1's nil check holds. Unlike the
// unversioned /streams it does not depend on STREAMER_API_KEY: v1 streams
// are sign-in only.
func v1StreamAdmin(rc *restreamer.Client) apiv1.StreamAdmin {
	if rc == nil {
		return nil
	}
	return legacyStreams{
		list: ListStreams(rc), get: GetStream(rc), create: CreateStream(rc),
		del: DeleteStream(rc), restart: RestartStream(rc),
	}
}

// streamError turns a /streams handler's refusal into what apiv1 expects.
func streamError(status int, body []byte) error {
	switch status {
	case http.StatusNotFound:
		return apiv1.ErrStreamNotFound
	case http.StatusConflict:
		return apiv1.ErrStreamExists
	}
	var e struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(body, &e)
	return fmt.Errorf("streams handler answered %d: %s", status, e.Error)
}

func v1StreamFromDetail(s restreamer.StreamDetail) apiv1.Stream {
	return apiv1.Stream{
		ID: s.StreamID, Name: s.Name, HLSURL: s.HlsURL, Status: s.Status, RuntimeSeconds: s.RuntimeSeconds,
		FPS: s.FPS, BitrateKbit: s.BitrateKbit, MemoryMB: s.MemoryMB, CPUUsage: s.CPUUsage,
	}
}

// one decodes a handler's single-stream answer; StreamResponse (create,
// restart) is the first four fields of StreamDetail.
func (l legacyStreams) one(status int, body []byte, okStatus int) (apiv1.Stream, error) {
	if status != okStatus {
		return apiv1.Stream{}, streamError(status, body)
	}
	var s restreamer.StreamDetail
	if err := json.Unmarshal(body, &s); err != nil {
		return apiv1.Stream{}, fmt.Errorf("streams handler answer: %w", err)
	}
	return v1StreamFromDetail(s), nil
}

func (l legacyStreams) List(ctx context.Context) ([]apiv1.Stream, error) {
	status, body := callLegacy(ctx, l.list, nil, nil)
	if status != http.StatusOK {
		return nil, streamError(status, body)
	}
	var rows []restreamer.StreamDetail
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, fmt.Errorf("streams handler answer: %w", err)
	}
	out := make([]apiv1.Stream, len(rows))
	for i, r := range rows {
		out[i] = v1StreamFromDetail(r)
	}
	return out, nil
}

func (l legacyStreams) Get(ctx context.Context, id string) (apiv1.Stream, error) {
	status, body := callLegacy(ctx, l.get, map[string]string{"id": id}, nil)
	return l.one(status, body, http.StatusOK)
}

func (l legacyStreams) Create(ctx context.Context, name, rtspURL string) (apiv1.Stream, error) {
	status, body := callLegacyWith(ctx, http.MethodPost, l.create, nil, nil, createStreamRequest{Name: name, RTSPURL: rtspURL})
	return l.one(status, body, http.StatusCreated)
}

func (l legacyStreams) Delete(ctx context.Context, id string) error {
	status, body := callLegacyWith(ctx, http.MethodDelete, l.del, map[string]string{"id": id}, nil, nil)
	if status != http.StatusNoContent {
		return streamError(status, body)
	}
	return nil
}

func (l legacyStreams) Restart(ctx context.Context, id string) (apiv1.Stream, error) {
	status, body := callLegacyWith(ctx, http.MethodPost, l.restart, map[string]string{"id": id}, nil, nil)
	return l.one(status, body, http.StatusOK)
}
