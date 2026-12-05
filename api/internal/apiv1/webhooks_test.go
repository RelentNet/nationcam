package apiv1

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
)

type fakeHook struct {
	db.ListWebhooksRow
	secret string
}

type fakeDelivery struct {
	hook    int32
	event   string
	payload json.RawMessage
}

func (f *fakeStore) CreateWebhook(_ context.Context, arg db.CreateWebhookParams) (db.CreateWebhookRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hookSeq++
	now := time.Now()
	f.hooks = append(f.hooks, &fakeHook{secret: arg.Secret, ListWebhooksRow: db.ListWebhooksRow{
		WebhookID: f.hookSeq, AccountID: arg.AccountID, Url: arg.Url, Events: arg.Events,
		Description: arg.Description, CreatedBy: arg.CreatedBy, CreatedAt: now, LastDeliveredAt: time.Unix(0, 0),
	}})
	return db.CreateWebhookRow{WebhookID: f.hookSeq, CreatedAt: now}, nil
}

func (f *fakeStore) ListWebhooks(_ context.Context, account int32) ([]db.ListWebhooksRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []db.ListWebhooksRow
	for _, h := range f.hooks {
		if h.AccountID == account {
			out = append(out, h.ListWebhooksRow)
		}
	}
	return out, nil
}

func (f *fakeStore) CountWebhooks(ctx context.Context, account int32) (int32, error) {
	rows, _ := f.ListWebhooks(ctx, account)
	return int32(len(rows)), nil
}

func (f *fakeStore) DeleteWebhook(_ context.Context, arg db.DeleteWebhookParams) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := len(f.hooks)
	f.hooks = slices.DeleteFunc(f.hooks, func(h *fakeHook) bool {
		return h.AccountID == arg.AccountID && h.WebhookID == arg.WebhookID
	})
	return int64(n - len(f.hooks)), nil
}

func (f *fakeStore) EnqueueWebhookEvent(_ context.Context, arg db.EnqueueWebhookEventParams) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var n int64
	for _, h := range f.hooks {
		if h.AccountID == arg.AccountID && slices.Contains(h.Events, arg.Event) {
			f.deliveries = append(f.deliveries, fakeDelivery{h.WebhookID, arg.Event, arg.Payload})
			n++
		}
	}
	return n, nil
}

func (f *fakeStore) EnqueueWebhookDelivery(_ context.Context, arg db.EnqueueWebhookDeliveryParams) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, h := range f.hooks {
		if h.AccountID == arg.AccountID && h.WebhookID == arg.WebhookID {
			f.deliveries = append(f.deliveries, fakeDelivery{h.WebhookID, arg.Event, arg.Payload})
			return 1, nil
		}
	}
	return 0, nil
}

func (f *fakeStore) ListWebhookDeliveries(_ context.Context, arg db.ListWebhookDeliveriesParams) ([]db.ListWebhookDeliveriesRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []db.ListWebhookDeliveriesRow
	for i, d := range f.deliveries {
		for _, h := range f.hooks {
			if h.WebhookID == d.hook && h.AccountID == arg.AccountID && d.hook == arg.WebhookID {
				out = append(out, db.ListWebhookDeliveriesRow{DeliveryID: int64(i + 1), Event: d.event, NextAttemptAt: time.Now(), CreatedAt: time.Now()})
			}
		}
	}
	return out, nil
}

type createdHook struct {
	Webhook
	Secret string `json:"secret"`
}

func TestWebhooks(t *testing.T) {
	h, _, store := testRouterWithStore(t)
	tok := mustCreate(t, h, "read:webhooks", "write:webhooks").Token
	readOnly := mustCreate(t, h, "read:webhooks").Token
	create := func(headers map[string]string, account int, body any) (int, createdHook, ErrorBody) {
		rec := call(t, h, http.MethodPost, fmt.Sprintf("/v1/accounts/%d/webhooks", account), headers, body)
		if rec.Code != 201 {
			return rec.Code, createdHook{}, decodeError(t, rec)
		}
		return rec.Code, decode[createdHook](t, rec.Body.Bytes()), ErrorBody{}
	}
	good := map[string]any{"url": "https://example.com/hook", "events": []string{"camera.paused", "camera.created", "camera.paused"}, "description": " ops "}

	s, hook, _ := create(as("alice"), 1, good)
	if s != 201 || !strings.HasPrefix(hook.Secret, "whsec_") || len(hook.Secret) < 40 ||
		!slices.Equal(hook.Events, []string{"camera.created", "camera.paused"}) || hook.Description != "ops" || hook.CreatedBy != "alice" {
		t.Fatalf("create: %d %+v", s, hook)
	}
	if s, byTok, _ := create(bearer(tok), 1, good); s != 201 || !strings.HasPrefix(byTok.CreatedBy, "api-token:") || byTok.Secret == hook.Secret {
		t.Errorf("create by token: %d %+v", s, byTok)
	}

	for name, tc := range map[string]struct {
		headers map[string]string
		account int
		body    any
		status  int
		field   string
	}{
		"http":            {as("alice"), 1, map[string]any{"url": "http://example.com/h", "events": []string{"camera.created"}}, 422, "body.url"},
		"private address": {as("alice"), 1, map[string]any{"url": "https://10.0.0.5/h", "events": []string{"camera.created"}}, 422, "body.url"},
		"localhost":       {as("alice"), 1, map[string]any{"url": "https://localhost/h", "events": []string{"camera.created"}}, 422, "body.url"},
		"unknown event":   {as("alice"), 1, map[string]any{"url": "https://example.com/h", "events": []string{"camera.exploded"}}, 422, "body.events"},
		"test event":      {as("alice"), 1, map[string]any{"url": "https://example.com/h", "events": []string{"webhook.test"}}, 422, "body.events"},
		"no events":       {as("alice"), 1, map[string]any{"url": "https://example.com/h", "events": []string{}}, 422, ""},
		"viewer":          {as("victor"), 1, good, 403, ""},
		"another account": {as("bob"), 1, good, 404, ""},
		"token elsewhere": {bearer(tok), 2, good, 404, ""},
		"read-only token": {bearer(readOnly), 1, good, 403, ""},
		"nobody":          {nil, 1, good, 401, ""},
	} {
		s, _, e := create(tc.headers, tc.account, tc.body)
		if s != tc.status {
			t.Errorf("create, %s: %d, want %d", name, s, tc.status)
		}
		if tc.field != "" && (len(e.Fields) == 0 || e.Fields[0].Field != tc.field) {
			t.Errorf("create, %s: fields %+v, want %s", name, e.Fields, tc.field)
		}
	}

	// The list never shows the secret.
	rec := call(t, h, http.MethodGet, "/v1/accounts/1/webhooks", bearer(readOnly), nil)
	if rec.Code != 200 || strings.Contains(rec.Body.String(), "whsec_") || strings.Contains(rec.Body.String(), "secret") {
		t.Errorf("list: %d %s", rec.Code, rec.Body.String())
	}
	list := decode[struct{ Data []Webhook }](t, rec.Body.Bytes())
	if len(list.Data) != 2 || list.Data[0].LastDeliveredAt != nil {
		t.Errorf("list: %+v", list)
	}
	if rec := call(t, h, http.MethodGet, "/v1/accounts/1/webhooks", as("victor"), nil); rec.Code != 403 {
		t.Errorf("list as viewer: %d", rec.Code)
	}

	// Test event, then the delivery list.
	path := fmt.Sprintf("/v1/accounts/1/webhooks/%d", hook.ID)
	if rec := call(t, h, http.MethodPost, path+"/test", as("alice"), nil); rec.Code != 202 {
		t.Errorf("test: %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(t, h, http.MethodPost, "/v1/accounts/1/webhooks/999/test", as("alice"), nil); rec.Code != 404 {
		t.Errorf("test, no such webhook: %d", rec.Code)
	}
	if rec := call(t, h, http.MethodPost, fmt.Sprintf("/v1/accounts/2/webhooks/%d/test", hook.ID), staff(), nil); rec.Code != 404 {
		t.Errorf("test through another account: %d", rec.Code)
	}
	rec = call(t, h, http.MethodGet, path+"/deliveries", bearer(readOnly), nil)
	dl := decode[struct{ Data []WebhookDelivery }](t, rec.Body.Bytes())
	if rec.Code != 200 || len(dl.Data) != 1 || dl.Data[0].Event != "webhook.test" || dl.Data[0].Status != "pending" || dl.Data[0].NextAttemptAt == nil {
		t.Errorf("deliveries: %d %+v", rec.Code, dl)
	}

	// The limit.
	for i := len(store.hooks); i < maxWebhooks; i++ {
		if s, _, _ := create(as("alice"), 1, good); s != 201 {
			t.Fatalf("create %d: %d", i, s)
		}
	}
	if s, _, _ := create(as("alice"), 1, good); s != 409 {
		t.Errorf("past the limit: %d", s)
	}

	if rec := call(t, h, http.MethodDelete, path, bearer(readOnly), nil); rec.Code != 403 {
		t.Errorf("delete, read-only: %d", rec.Code)
	}
	if rec := call(t, h, http.MethodDelete, path, bearer(tok), nil); rec.Code != 204 {
		t.Errorf("delete: %d", rec.Code)
	}
	if rec := call(t, h, http.MethodDelete, path, bearer(tok), nil); rec.Code != 404 {
		t.Errorf("delete twice: %d", rec.Code)
	}

	rec = call(t, h, http.MethodGet, "/v1/webhook-events", bearer(readOnly), nil)
	ev := decode[struct{ Data []WebhookEvent }](t, rec.Body.Bytes())
	if rec.Code != 200 || len(ev.Data) != len(WebhookEvents) {
		t.Errorf("events: %d %+v", rec.Code, ev)
	}
}

// Writes queue an event for the webhooks that asked for it, and only those.
func TestWritesEmitEvents(t *testing.T) {
	h, _, store := testRouterWithStore(t)
	seedCameras(store)
	all := make([]string, len(WebhookEvents))
	for i, e := range WebhookEvents {
		all[i] = e.Type
	}
	for _, body := range []map[string]any{
		{"url": "https://example.com/all", "events": all},
		{"url": "https://example.com/pauses", "events": []string{"camera.paused"}},
	} {
		if rec := call(t, h, http.MethodPost, "/v1/accounts/1/webhooks", as("alice"), body); rec.Code != 201 {
			t.Fatalf("webhook: %d %s", rec.Code, rec.Body.String())
		}
	}
	steps := []struct {
		method, path string
		headers      map[string]string
		body         any
		event        string
	}{
		{http.MethodPost, "/v1/cameras/10/pause", as("alice"), nil, "camera.paused"},
		{http.MethodPost, "/v1/cameras/10/resume", as("alice"), nil, "camera.resumed"},
		{http.MethodPatch, "/v1/cameras/10", as("alice"), map[string]any{"name": "Dock"}, "camera.updated"},
		{http.MethodDelete, "/v1/cameras/10", as("alice"), nil, "camera.deleted"},
		{http.MethodPut, "/v1/accounts/1/members/victor", as("alice"), map[string]any{"role": "admin"}, "member.updated"},
		{http.MethodDelete, "/v1/accounts/1/members/victor", as("alice"), nil, "member.removed"},
	}
	for _, st := range steps {
		before := len(store.deliveries)
		rec := call(t, h, st.method, st.path, st.headers, st.body)
		if rec.Code >= 300 {
			t.Fatalf("%s %s: %d %s", st.method, st.path, rec.Code, rec.Body.String())
		}
		got := store.deliveries[before:]
		want := 1
		if st.event == "camera.paused" {
			want = 2
		}
		if len(got) != want {
			t.Fatalf("%s: %d deliveries, want %d", st.event, len(got), want)
		}
		var p struct {
			ID        string          `json:"id"`
			Type      string          `json:"type"`
			CreatedAt time.Time       `json:"created_at"`
			AccountID int32           `json:"account_id"`
			Data      json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(got[0].payload, &p); err != nil || !strings.HasPrefix(p.ID, "evt_") || p.Type != st.event ||
			p.AccountID != 1 || p.CreatedAt.IsZero() || len(p.Data) < 3 {
			t.Errorf("%s payload: %v %s", st.event, err, got[0].payload)
		}
	}

	// A refused write queues nothing; nor does a change in another account.
	before := len(store.deliveries)
	call(t, h, http.MethodPost, "/v1/cameras/12/pause", as("alice"), nil) // already paused: 409
	call(t, h, http.MethodPost, "/v1/cameras/20/pause", as("bob"), nil)
	if len(store.deliveries) != before {
		t.Errorf("unexpected deliveries: %+v", store.deliveries[before:])
	}
}
