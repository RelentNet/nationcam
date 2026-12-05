// Package webhooks delivers queued webhook events (DAN-584): it takes due
// rows from webhook_deliveries, POSTs each to its subscriber with a
// signature, and records the outcome. The queue is filled by /api/v1.
package webhooks

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
)

// Backoff is how long to wait before each retry. A delivery is tried once,
// then once more after each of these; after the last it is given up on.
var Backoff = []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour, 6 * time.Hour}

const (
	pollEvery   = 5 * time.Second
	pruneEvery  = time.Hour
	sendTimeout = 10 * time.Second
	batch       = 20
	// maxErrorLen bounds what is kept of a failure, so a subscriber's error
	// page cannot fill the table.
	maxErrorLen = 300
)

// Queries is the database access the sender needs; *db.Queries satisfies it.
type Queries interface {
	ClaimWebhookDeliveries(ctx context.Context, rowLimit int32) ([]db.ClaimWebhookDeliveriesRow, error)
	MarkWebhookDelivered(ctx context.Context, arg db.MarkWebhookDeliveredParams) error
	MarkWebhookRetry(ctx context.Context, arg db.MarkWebhookRetryParams) error
	MarkWebhookFailed(ctx context.Context, arg db.MarkWebhookFailedParams) error
	PruneWebhookDeliveries(ctx context.Context) (int64, error)
}

// Sender delivers the queue.
type Sender struct {
	Q      Queries
	Client *http.Client     // SafeClient() in production
	Now    func() time.Time // nil means time.Now
}

func (s *Sender) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Run delivers until ctx is done.
func (s *Sender) Run(ctx context.Context) {
	poll := time.NewTicker(pollEvery)
	prune := time.NewTicker(pruneEvery)
	defer poll.Stop()
	defer prune.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-poll.C:
			for s.Process(ctx) == batch { // a full batch: there may be more
			}
		case <-prune.C:
			if n, err := s.Q.PruneWebhookDeliveries(ctx); err != nil {
				slog.Warn("webhooks: prune failed", "error", err)
			} else if n > 0 {
				slog.Info("webhooks: pruned finished deliveries", "count", n)
			}
		}
	}
}

// Process sends every delivery that is due, once, and returns how many it
// took.
func (s *Sender) Process(ctx context.Context) int {
	rows, err := s.Q.ClaimWebhookDeliveries(ctx, batch)
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("webhooks: claim failed", "error", err)
		}
		return 0
	}
	for _, r := range rows {
		status, err := s.send(ctx, r)
		var st *int32
		if status != 0 {
			v := int32(status)
			st = &v
		}
		switch {
		case err == nil:
			err = s.Q.MarkWebhookDelivered(ctx, db.MarkWebhookDeliveredParams{DeliveryID: r.DeliveryID, LastStatus: st})
		case int(r.Attempts) > len(Backoff):
			slog.Warn("webhooks: giving up on a delivery", "delivery_id", r.DeliveryID, "webhook_id", r.WebhookID, "attempts", r.Attempts, "error", err)
			err = s.Q.MarkWebhookFailed(ctx, db.MarkWebhookFailedParams{DeliveryID: r.DeliveryID, LastStatus: st, LastError: clip(err.Error())})
		default:
			err = s.Q.MarkWebhookRetry(ctx, db.MarkWebhookRetryParams{
				DeliveryID: r.DeliveryID, LastStatus: st, LastError: clip(err.Error()),
				NextAttemptAt: s.now().Add(Backoff[r.Attempts-1]),
			})
		}
		if err != nil {
			slog.Warn("webhooks: could not record a delivery's outcome", "delivery_id", r.DeliveryID, "error", err)
		}
	}
	return len(rows)
}

func clip(s string) string {
	if len(s) > maxErrorLen {
		return s[:maxErrorLen]
	}
	return s
}

// send makes one attempt. It returns the subscriber's status (0 if none was
// received) and an error unless the status was 2xx.
func (s *Sender) send(ctx context.Context, r db.ClaimWebhookDeliveriesRow) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	body := []byte(r.Payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.Url, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	at := s.now()
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "NationCam-Webhooks/1")
	req.Header.Set("NationCam-Event", r.Event)
	req.Header.Set("NationCam-Delivery", strconv.FormatInt(r.DeliveryID, 10))
	req.Header.Set("NationCam-Signature", Signature(r.Secret, at, body))
	resp, err := s.Client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return resp.StatusCode, fmt.Errorf("the subscriber answered %d", resp.StatusCode)
	}
	return resp.StatusCode, nil
}

// Signature is the NationCam-Signature header: "t=<unix seconds>,v1=<hex>",
// where the hex is HMAC-SHA256, keyed with the webhook's secret, of
// "<unix seconds>.<body>". The time is signed so a captured delivery cannot
// be replayed later with a fresh one.
func Signature(secret string, at time.Time, body []byte) string {
	t := strconv.FormatInt(at.Unix(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(t))
	mac.Write([]byte{'.'})
	mac.Write(body)
	return "t=" + t + ",v1=" + hex.EncodeToString(mac.Sum(nil))
}

// ValidateURL checks a subscriber address when it is registered: https, a
// host name, no credentials in it. Where the name points is checked again on
// every connection (SafeClient), since that can change.
func ValidateURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return errors.New("is not a web address")
	}
	if u.Scheme != "https" {
		return errors.New("must start with https://")
	}
	if u.Hostname() == "" {
		return errors.New("must name a host")
	}
	if u.User != nil {
		return errors.New("must not contain a user name or password")
	}
	if ip := net.ParseIP(u.Hostname()); ip != nil && !publicIP(ip) {
		return errors.New("must be a public address")
	}
	if h := strings.ToLower(u.Hostname()); h == "localhost" || strings.HasSuffix(h, ".localhost") || strings.HasSuffix(h, ".internal") || strings.HasSuffix(h, ".local") {
		return errors.New("must be a public address")
	}
	return nil
}

// publicIP reports whether ip is somewhere on the public internet: not this
// machine, not a private network, not a link-local or carrier-shared range.
func publicIP(ip net.IP) bool {
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() || ip.IsMulticast() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() {
		return false
	}
	if v4 := ip.To4(); v4 != nil {
		// 100.64.0.0/10 (carrier-grade NAT) and 192.0.0.0/24, 198.18.0.0/15 (reserved).
		if v4[0] == 100 && v4[1]&0xc0 == 64 || v4[0] == 192 && v4[1] == 0 && v4[2] == 0 || v4[0] == 198 && v4[1]&0xfe == 18 || v4[0] == 0 {
			return false
		}
	}
	return true
}

// SafeClient is the HTTP client deliveries go out on. A subscriber's address
// is written by a customer, so the client refuses to connect anywhere but
// the public internet (checked on the address actually dialled, after the
// name is resolved) and does not follow redirects.
func SafeClient() *http.Client {
	dialer := &net.Dialer{
		Timeout: 5 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			if ip := net.ParseIP(host); ip == nil || !publicIP(ip) {
				return fmt.Errorf("webhooks: %s is not a public address", host)
			}
			return nil
		},
	}
	return &http.Client{
		Timeout: sendTimeout,
		Transport: &http.Transport{
			DialContext:           dialer.DialContext,
			TLSHandshakeTimeout:   5 * time.Second,
			ResponseHeaderTimeout: sendTimeout,
			MaxIdleConns:          20,
			IdleConnTimeout:       time.Minute,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}
