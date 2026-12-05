package sql

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
)

// TestWebhookQueue runs the webhook queries against a real Postgres: which
// webhooks an event is queued for, that a claim leases a delivery so it is
// not picked up twice, the three outcomes, the list's summary columns, and
// that deleting a webhook takes its queue with it.
//
// Set TEST_DATABASE_URL to run it. Everything runs in one transaction that is
// rolled back.
func TestWebhookQueue(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer conn.Close(ctx)
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, Schema); err != nil {
		t.Fatalf("apply schema: %v", err)
	}
	q := db.New(tx)

	var a, b int32
	if err := tx.QueryRow(ctx, `INSERT INTO accounts (name) VALUES ('A') RETURNING account_id`).Scan(&a); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(ctx, `INSERT INTO accounts (name) VALUES ('B') RETURNING account_id`).Scan(&b); err != nil {
		t.Fatal(err)
	}
	hook := func(account int32, events ...string) int32 {
		t.Helper()
		row, err := q.CreateWebhook(ctx, db.CreateWebhookParams{AccountID: account, Url: "https://example.com/h", Events: events, Secret: "whsec_x", CreatedBy: "u"})
		if err != nil {
			t.Fatalf("create: %v", err)
		}
		return row.WebhookID
	}
	all := hook(a, "camera.paused", "camera.created")
	pauses := hook(a, "camera.paused")
	other := hook(b, "camera.paused")

	if n, _ := q.CountWebhooks(ctx, a); n != 2 {
		t.Errorf("count: %d", n)
	}
	payload := []byte(`{"type":"camera.paused"}`)
	if n, err := q.EnqueueWebhookEvent(ctx, db.EnqueueWebhookEventParams{AccountID: a, Event: "camera.paused", Payload: payload}); err != nil || n != 2 {
		t.Fatalf("enqueue paused: %d %v", n, err)
	}
	if n, _ := q.EnqueueWebhookEvent(ctx, db.EnqueueWebhookEventParams{AccountID: a, Event: "camera.created", Payload: payload}); n != 1 {
		t.Errorf("enqueue created: %d", n)
	}
	if n, _ := q.EnqueueWebhookEvent(ctx, db.EnqueueWebhookEventParams{AccountID: a, Event: "location.created", Payload: payload}); n != 0 {
		t.Errorf("an event nobody asked for was queued %d times", n)
	}
	// The test event reaches one webhook, and not through another account.
	if n, _ := q.EnqueueWebhookDelivery(ctx, db.EnqueueWebhookDeliveryParams{AccountID: b, WebhookID: all, Event: "webhook.test", Payload: payload}); n != 0 {
		t.Errorf("test event through another account: %d", n)
	}
	if n, _ := q.EnqueueWebhookDelivery(ctx, db.EnqueueWebhookDeliveryParams{AccountID: a, WebhookID: pauses, Event: "webhook.test", Payload: payload}); n != 1 {
		t.Errorf("test event: %d", n)
	}

	claimed, err := q.ClaimWebhookDeliveries(ctx, 3)
	if err != nil || len(claimed) != 3 {
		t.Fatalf("claim: %d %v", len(claimed), err)
	}
	for _, c := range claimed {
		if c.Attempts != 1 || c.Url == "" || c.Secret != "whsec_x" || string(c.Payload) == "" {
			t.Errorf("claimed row: %+v", c)
		}
	}
	rest, _ := q.ClaimWebhookDeliveries(ctx, 10)
	if len(rest) != 1 {
		t.Errorf("second claim took %d; leased rows must not be taken again", len(rest))
	}
	if again, _ := q.ClaimWebhookDeliveries(ctx, 10); len(again) != 0 {
		t.Errorf("everything is leased, yet %d were claimed", len(again))
	}

	ok, gone, bad := int32(200), int32(410), int32(500)
	if err := q.MarkWebhookDelivered(ctx, db.MarkWebhookDeliveredParams{DeliveryID: claimed[0].DeliveryID, LastStatus: &ok}); err != nil {
		t.Fatal(err)
	}
	if err := q.MarkWebhookFailed(ctx, db.MarkWebhookFailedParams{DeliveryID: claimed[1].DeliveryID, LastStatus: &gone, LastError: "HTTP 410"}); err != nil {
		t.Fatal(err)
	}
	// A retry that is already due is claimed again, with the attempt counted.
	if err := q.MarkWebhookRetry(ctx, db.MarkWebhookRetryParams{DeliveryID: claimed[2].DeliveryID, LastStatus: &bad, LastError: "HTTP 500", NextAttemptAt: time.Now().Add(-time.Second)}); err != nil {
		t.Fatal(err)
	}
	retry, _ := q.ClaimWebhookDeliveries(ctx, 10)
	if len(retry) != 1 || retry[0].DeliveryID != claimed[2].DeliveryID || retry[0].Attempts != 2 {
		t.Errorf("retry: %+v", retry)
	}

	hooks, err := q.ListWebhooks(ctx, a)
	if err != nil || len(hooks) != 2 {
		t.Fatalf("list: %d %v", len(hooks), err)
	}
	var delivered, failed int
	for _, h := range hooks {
		if h.LastDeliveredAt.Unix() > 0 {
			delivered++
		}
		failed += int(h.FailedLastDay)
	}
	if delivered != 1 || failed != 1 {
		t.Errorf("summary columns: %d delivered, %d failed; %+v", delivered, failed, hooks)
	}
	if rows, _ := q.ListWebhookDeliveries(ctx, db.ListWebhookDeliveriesParams{AccountID: b, WebhookID: all}); len(rows) != 0 {
		t.Errorf("deliveries read through another account: %d", len(rows))
	}
	if rows, _ := q.ListWebhookDeliveries(ctx, db.ListWebhookDeliveriesParams{AccountID: a, WebhookID: all}); len(rows) != 2 || rows[0].DeliveryID < rows[1].DeliveryID {
		t.Errorf("deliveries: %+v", rows)
	}

	// Finished and old rows are pruned; unfinished ones are not.
	if _, err := tx.Exec(ctx, `UPDATE webhook_deliveries SET created_at = now() - interval '8 days'`); err != nil {
		t.Fatal(err)
	}
	if n, _ := q.PruneWebhookDeliveries(ctx); n != 2 {
		t.Errorf("pruned %d, want the delivered and the failed one", n)
	}

	if n, _ := q.DeleteWebhook(ctx, db.DeleteWebhookParams{AccountID: b, WebhookID: all}); n != 0 {
		t.Errorf("deleted through another account")
	}
	if n, _ := q.DeleteWebhook(ctx, db.DeleteWebhookParams{AccountID: a, WebhookID: all}); n != 1 {
		t.Errorf("delete: %d", n)
	}
	var left int
	_ = tx.QueryRow(ctx, `SELECT COUNT(*) FROM webhook_deliveries WHERE webhook_id = $1`, all).Scan(&left)
	if left != 0 {
		t.Errorf("%d deliveries outlived their webhook", left)
	}
	_ = other
}
