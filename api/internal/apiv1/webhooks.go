package apiv1

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/brandon-relentnet/nationcam/api/internal/billing"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	mw "github.com/brandon-relentnet/nationcam/api/internal/middleware"
	"github.com/brandon-relentnet/nationcam/api/internal/webhooks"
)

const (
	scopeReadWebhooks  = "read:webhooks"
	scopeWriteWebhooks = "write:webhooks"
)

// maxWebhooks caps how many subscriptions one account can hold.
const maxWebhooks = 10

// eventTest is the event the test operation sends; a webhook receives it
// whatever it subscribed to.
const eventTest = "webhook.test"

// WebhookEvent names something that can happen in an account.
type WebhookEvent struct {
	Type        string `json:"type"`
	Description string `json:"description"`
}

// WebhookEvents is every event a webhook can subscribe to. An event is sent
// when the change is made through this API.
var WebhookEvents = []WebhookEvent{
	{"camera.created", "A camera was added. data is the camera."},
	{"camera.updated", "A camera's name or description changed. data is the camera."},
	{"camera.paused", "A camera was paused. data is the camera."},
	{"camera.resumed", "A camera was resumed. data is the camera."},
	{"camera.deleted", "A camera was deleted. data is its id and name."},
	{"location.created", "A location was added. data is the location."},
	{"location.updated", "A location was edited. data is the location."},
	{"location.deleted", "A location was deleted. data is its id and name."},
	{"member.joined", "Someone accepted an invitation. data is the member."},
	{"member.updated", "A member's role or cameras changed. data is the member."},
	{"member.removed", "A member was removed or left. data is their user id."},
	{billing.EventChanged, "The account's billing state changed: it was paid, went past due, was frozen or ended. data is {state, plan, camera_seats}. Sent whoever made the change: staff, the payment provider or the hourly job."},
}

func knownEvent(name string) bool {
	return slices.ContainsFunc(WebhookEvents, func(e WebhookEvent) bool { return e.Type == name })
}

// emit queues an event for the account's webhooks. It never fails the
// operation that caused it: the change has already happened, so a queueing
// problem is logged and the caller still gets their answer.
func (d Deps) emit(ctx context.Context, accountID *int32, event string, data any) {
	if accountID == nil {
		return
	}
	payload, err := webhooks.Envelope(event, *accountID, data, time.Now())
	if err == nil {
		_, err = d.Store.EnqueueWebhookEvent(ctx, db.EnqueueWebhookEventParams{AccountID: *accountID, Event: event, Payload: payload})
	}
	if err != nil {
		slog.Error("v1 webhooks: could not queue an event", "request_id", mw.RequestIDFrom(ctx), "event", event, "account_id", *accountID, "error", err)
	}
}

// Webhook is a subscription as the API shows it. Its secret is not part of
// this: it is returned once, when the webhook is created.
type Webhook struct {
	ID              int32      `json:"id"`
	URL             string     `json:"url"`
	Events          []string   `json:"events"`
	Description     string     `json:"description"`
	CreatedBy       string     `json:"created_by"`
	CreatedAt       time.Time  `json:"created_at"`
	LastDeliveredAt *time.Time `json:"last_delivered_at,omitempty" doc:"The last delivery the subscriber accepted; absent if there has been none"`
	FailedLastDay   int32      `json:"failed_last_day" doc:"Deliveries given up on in the last 24 hours"`
}

// WebhookDelivery is one event sent, or being sent, to a webhook.
type WebhookDelivery struct {
	ID            int64      `json:"id"`
	Event         string     `json:"event"`
	Status        string     `json:"status" enum:"pending,delivered,failed" doc:"pending: not accepted yet, will be tried (again). failed: given up on after six tries"`
	Attempts      int32      `json:"attempts"`
	LastStatus    *int32     `json:"last_status,omitempty" doc:"The HTTP status the subscriber last answered"`
	LastError     string     `json:"last_error,omitempty"`
	NextAttemptAt *time.Time `json:"next_attempt_at,omitempty" doc:"When a pending delivery is tried next"`
	DeliveredAt   *time.Time `json:"delivered_at,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
}

type listWebhooksOutput struct {
	Body struct {
		Data []Webhook `json:"data"`
	}
}

type createWebhookInput struct {
	AccountID int32 `path:"account_id" minimum:"1" doc:"The account"`
	Body      struct {
		URL         string   `json:"url" minLength:"1" maxLength:"2000" doc:"Where events are sent: an https address on the public internet" example:"https://example.com/hooks/nationcam"`
		Events      []string `json:"events" minItems:"1" maxItems:"30" doc:"The event types to receive; see the event list"`
		Description string   `json:"description,omitempty" maxLength:"200"`
	}
}

type createWebhookOutput struct {
	Body struct {
		Webhook
		Secret string `json:"secret" doc:"Signs every delivery. Shown only in this response: store it now, it cannot be read again"`
	}
}

type webhookPath struct {
	AccountID int32 `path:"account_id" minimum:"1" doc:"The account"`
	WebhookID int32 `path:"webhook_id" minimum:"1" doc:"The webhook"`
}

type listDeliveriesOutput struct {
	Body struct {
		Data []WebhookDelivery `json:"data"`
	}
}

type listEventsOutput struct {
	Body struct {
		Data []WebhookEvent `json:"data"`
	}
}

type testWebhookOutput struct {
	Body struct {
		Queued bool `json:"queued" doc:"A webhook.test event was queued; see the delivery list for the outcome"`
	}
}

func webhookFromRow(r db.ListWebhooksRow) Webhook {
	w := Webhook{ID: r.WebhookID, URL: r.Url, Events: r.Events, Description: r.Description,
		CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt.UTC(), FailedLastDay: r.FailedLastDay}
	if w.Events == nil {
		w.Events = []string{}
	}
	if r.LastDeliveredAt.Unix() > 0 { // the query's stand-in for "never" is the epoch
		t := r.LastDeliveredAt.UTC()
		w.LastDeliveredAt = &t
	}
	return w
}

func registerWebhooks(api huma.API, d Deps) {
	store := d.Store
	tags := []string{"Webhooks"}
	const what = "only an admin of this account can see or change its webhooks"

	// The events go in the spec's own "webhooks" section, so the developers
	// page and generated clients list them from the same place as operations.
	spec := api.OpenAPI()
	if spec.Webhooks == nil {
		spec.Webhooks = map[string]*huma.PathItem{}
	}
	for _, e := range WebhookEvents {
		spec.Webhooks[e.Type] = &huma.PathItem{Post: &huma.Operation{
			OperationID: "on-" + strings.ReplaceAll(e.Type, ".", "-"),
			Summary:     e.Description,
			Tags:        tags,
			Responses:   map[string]*huma.Response{"200": {Description: "Any 2xx accepts the delivery"}},
		}}
	}

	huma.Register(api, huma.Operation{
		OperationID: "list-webhook-events",
		Method:      http.MethodGet,
		Path:        "/webhook-events",
		Summary:     "List the events a webhook can receive",
		Description: "Every delivery is a POST with a JSON body `{id, type, created_at, account_id, data}`. " +
			"It carries `NationCam-Event`, `NationCam-Delivery` and `NationCam-Signature: t=<unix seconds>,v1=<hex>`, " +
			"where the hex is HMAC-SHA256, keyed with the webhook's secret, of `<t>.<body>`. " +
			"Answer 2xx within 10 seconds to accept it; anything else is retried after 1 minute, 5 minutes, 30 minutes, 2 hours and 6 hours, then given up on. " +
			"Events are sent for changes made through this API; `account.billing_changed` is also sent when the payment provider or the hourly billing job moves the account.",
		Tags:     tags,
		Security: requires(),
	}, func(context.Context, *struct{}) (*listEventsOutput, error) {
		out := &listEventsOutput{}
		out.Body.Data = WebhookEvents
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "list-account-webhooks",
		Method:      http.MethodGet,
		Path:        "/accounts/{account_id}/webhooks",
		Summary:     "List an account's webhooks",
		Tags:        tags,
		Security:    requires(scopeReadWebhooks),
	}, func(ctx context.Context, in *accountPath) (*listWebhooksOutput, error) {
		if err := mayManage(ctx, store, in.AccountID, what); err != nil {
			return nil, err
		}
		rows, err := store.ListWebhooks(ctx, in.AccountID)
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "webhook list failed", err)
		}
		out := &listWebhooksOutput{}
		out.Body.Data = make([]Webhook, len(rows))
		for i, r := range rows {
			out.Body.Data[i] = webhookFromRow(r)
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "create-account-webhook",
		Method:        http.MethodPost,
		Path:          "/accounts/{account_id}/webhooks",
		Summary:       "Add a webhook",
		DefaultStatus: http.StatusCreated,
		Description:   "Subscribes an https address to events in the account. The response carries the signing secret, once. An account can hold 10 webhooks.",
		Tags:          tags,
		Security:      requires(scopeWriteWebhooks),
	}, func(ctx context.Context, in *createWebhookInput) (*createWebhookOutput, error) {
		if err := mayManage(ctx, store, in.AccountID, what); err != nil {
			return nil, err
		}
		link := strings.TrimSpace(in.Body.URL)
		if err := webhooks.ValidateURL(link); err != nil {
			return nil, invalid(ctx, "body.url", err.Error())
		}
		events := slices.Clone(in.Body.Events)
		slices.Sort(events)
		events = slices.Compact(events)
		for _, e := range events {
			if !knownEvent(e) {
				return nil, invalid(ctx, "body.events", fmt.Sprintf("%q is not an event; see the event list", e))
			}
		}
		n, err := store.CountWebhooks(ctx, in.AccountID)
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "webhook count failed", err)
		}
		if n >= maxWebhooks {
			return nil, fail(ctx, http.StatusConflict, fmt.Sprintf("this account already has %d webhooks; delete one first", maxWebhooks))
		}
		var b [32]byte
		if _, err := rand.Read(b[:]); err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "could not make a secret", err)
		}
		secret := "whsec_" + base64.RawURLEncoding.EncodeToString(b[:])
		who := actor(caller(ctx))
		row, err := store.CreateWebhook(ctx, db.CreateWebhookParams{
			AccountID: in.AccountID, Url: link, Events: events, Secret: secret,
			Description: strings.TrimSpace(in.Body.Description), CreatedBy: who,
		})
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "webhook insert failed", err)
		}
		out := &createWebhookOutput{}
		out.Body.Webhook = Webhook{ID: row.WebhookID, URL: link, Events: events,
			Description: strings.TrimSpace(in.Body.Description), CreatedBy: who, CreatedAt: row.CreatedAt.UTC()}
		out.Body.Secret = secret
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "delete-account-webhook",
		Method:        http.MethodDelete,
		Path:          "/accounts/{account_id}/webhooks/{webhook_id}",
		Summary:       "Delete a webhook",
		DefaultStatus: http.StatusNoContent,
		Description:   "Stops deliveries at once, including ones waiting to be retried.",
		Tags:          tags,
		Security:      requires(scopeWriteWebhooks),
	}, func(ctx context.Context, in *webhookPath) (*struct{}, error) {
		if err := mayManage(ctx, store, in.AccountID, what); err != nil {
			return nil, err
		}
		n, err := store.DeleteWebhook(ctx, db.DeleteWebhookParams{AccountID: in.AccountID, WebhookID: in.WebhookID})
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "webhook delete failed", err)
		}
		if n == 0 {
			return nil, fail(ctx, http.StatusNotFound, "webhook not found")
		}
		return nil, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "test-account-webhook",
		Method:        http.MethodPost,
		Path:          "/accounts/{account_id}/webhooks/{webhook_id}/test",
		Summary:       "Send a test event to a webhook",
		DefaultStatus: http.StatusAccepted,
		Description:   "Queues a `webhook.test` event for this webhook, whatever it subscribed to. It is delivered within a few seconds; the delivery list shows what the subscriber answered.",
		Tags:          tags,
		Security:      requires(scopeWriteWebhooks),
	}, func(ctx context.Context, in *webhookPath) (*testWebhookOutput, error) {
		if err := mayManage(ctx, store, in.AccountID, what); err != nil {
			return nil, err
		}
		var id [12]byte
		_, _ = rand.Read(id[:])
		payload, _ := json.Marshal(map[string]any{
			"id": "evt_" + hex.EncodeToString(id[:]), "type": eventTest,
			"created_at": time.Now().UTC().Format(time.RFC3339), "account_id": in.AccountID,
			"data": map[string]any{"webhook_id": in.WebhookID},
		})
		n, err := store.EnqueueWebhookDelivery(ctx, db.EnqueueWebhookDeliveryParams{
			AccountID: in.AccountID, WebhookID: in.WebhookID, Event: eventTest, Payload: payload,
		})
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "webhook test failed", err)
		}
		if n == 0 {
			return nil, fail(ctx, http.StatusNotFound, "webhook not found")
		}
		out := &testWebhookOutput{}
		out.Body.Queued = true
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "list-webhook-deliveries",
		Method:      http.MethodGet,
		Path:        "/accounts/{account_id}/webhooks/{webhook_id}/deliveries",
		Summary:     "List a webhook's recent deliveries",
		Description: "The last 50, newest first, with what the subscriber answered. Finished deliveries are kept for a week.",
		Tags:        tags,
		Security:    requires(scopeReadWebhooks),
	}, func(ctx context.Context, in *webhookPath) (*listDeliveriesOutput, error) {
		if err := mayManage(ctx, store, in.AccountID, what); err != nil {
			return nil, err
		}
		rows, err := store.ListWebhookDeliveries(ctx, db.ListWebhookDeliveriesParams{AccountID: in.AccountID, WebhookID: in.WebhookID})
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "delivery list failed", err)
		}
		out := &listDeliveriesOutput{}
		out.Body.Data = make([]WebhookDelivery, len(rows))
		for i, r := range rows {
			dl := WebhookDelivery{ID: r.DeliveryID, Event: r.Event, Status: "pending", Attempts: r.Attempts,
				LastStatus: r.LastStatus, LastError: r.LastError, DeliveredAt: utcPtr(r.DeliveredAt), CreatedAt: r.CreatedAt.UTC()}
			switch {
			case r.DeliveredAt.Valid:
				dl.Status = "delivered"
			case r.FailedAt.Valid:
				dl.Status = "failed"
			default:
				t := r.NextAttemptAt.UTC()
				dl.NextAttemptAt = &t
			}
			out.Body.Data[i] = dl
		}
		return out, nil
	})
}
