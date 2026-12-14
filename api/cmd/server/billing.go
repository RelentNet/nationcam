package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/brandon-relentnet/nationcam/api/internal/apiv1"
	"github.com/brandon-relentnet/nationcam/api/internal/billing"
	"github.com/brandon-relentnet/nationcam/api/internal/config"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/restreamer"
)

// billingTx runs one of the billing job's moves in a transaction.
func billingTx(pool *pgxpool.Pool) func(ctx context.Context, fn func(q billing.Store) error) error {
	return func(ctx context.Context, fn func(q billing.Store) error) error {
		tx, err := pool.Begin(ctx)
		if err != nil {
			return fmt.Errorf("begin: %w", err)
		}
		defer tx.Rollback(ctx) //nolint:errcheck // no-op after Commit
		if err := fn(db.New(pool).WithTx(tx)); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
}

type restreamerCommands struct{ rc *restreamer.Client }

func (s restreamerCommands) Command(ctx context.Context, streamID, command string) error {
	return s.rc.CommandProcess(ctx, restreamer.IngestProcessID(streamID), command)
}

// billingStreams is the streaming server as the billing job uses it: an
// untyped nil when Restreamer is not configured, so the job's nil check holds.
func billingStreams(rc *restreamer.Client) billing.Streams {
	if rc == nil {
		return nil
	}
	return restreamerCommands{rc}
}

// reconcileTx runs one account's re-read from the payment provider in a
// transaction.
func reconcileTx(pool *pgxpool.Pool) func(ctx context.Context, fn func(q billing.ReconcileStore) error) error {
	return func(ctx context.Context, fn func(q billing.ReconcileStore) error) error {
		tx, err := pool.Begin(ctx)
		if err != nil {
			return fmt.Errorf("begin: %w", err)
		}
		defer tx.Rollback(ctx) //nolint:errcheck // no-op after Commit
		if err := fn(db.New(pool).WithTx(tx)); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
}

// newPayments builds the card-payment seam from the environment. It returns
// nil, after one log line, unless STRIPE_SECRET_KEY, STRIPE_WEBHOOK_SECRET
// and STRIPE_PRICES are all set and readable: "card payment is not set up" is
// the state the server ships in, and nothing else about it changes. The
// values themselves are never logged, only which names are missing.
func newPayments(cfg *config.Config) *billing.Payments {
	var missing []string
	for _, v := range [][2]string{
		{"STRIPE_SECRET_KEY", cfg.StripeSecretKey},
		{"STRIPE_WEBHOOK_SECRET", cfg.StripeWebhookSecret},
		{"STRIPE_PRICES", cfg.StripePrices},
	} {
		if v[1] == "" {
			missing = append(missing, v[0])
		}
	}
	if len(missing) > 0 {
		slog.Info("card payment is not set up: self-serve is off and plans are arranged with NationCam", "unset", strings.Join(missing, ", "))
		return nil
	}
	prices, err := billing.ParseStripePrices(cfg.StripePrices)
	if err == nil {
		var s *billing.Stripe
		if s, err = billing.NewStripe(billing.StripeConfig{
			SecretKey: cfg.StripeSecretKey, WebhookSecret: cfg.StripeWebhookSecret,
			Prices: prices, AutomaticTax: cfg.StripeAutomaticTax,
		}); err == nil {
			slog.Info("card payment configured: checking prices before self-serve is turned on", "automatic_tax", cfg.StripeAutomaticTax)
			return &billing.Payments{Provider: s}
		}
	}
	slog.Error("card payment is not set up: the STRIPE_* settings cannot be used", "error", err)
	return nil
}

// billingReturnOrigin is BILLING_RETURN_ORIGIN as the API uses it: an
// https origin (http only for localhost) with nothing after the host. Anything
// else is refused with one WARN line and the default is used: a customer is
// never sent back to an address that is not plainly the website.
func billingReturnOrigin(raw string) string {
	if raw == "" {
		return apiv1.DefaultReturnOrigin
	}
	u, err := url.Parse(raw)
	local := err == nil && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1")
	if err != nil || u.Host == "" || u.User != nil || strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" ||
		!(u.Scheme == "https" || (u.Scheme == "http" && local)) {
		slog.Warn("BILLING_RETURN_ORIGIN is not an https origin; using the default", "default", apiv1.DefaultReturnOrigin)
		return apiv1.DefaultReturnOrigin
	}
	return u.Scheme + "://" + u.Host
}

// startPayments checks the provider's prices against the plan table, which
// is what turns self-serve on, and then re-reads every card account once.
//
//   - Prices match: one info line, self-serve is on.
//   - Prices differ (a missing price, one that is not monthly, another
//     amount): one ERROR line and self-serve stays off until the settings are
//     fixed and the server restarted. Charging a price the site does not show
//     is worse than not selling.
//   - The provider could not be asked: one WARN line, and it is asked again
//     every `retry` until it answers.
//
// Events, the customer's own page and re-reads work in all three cases: an
// existing customer's payments are followed whatever the price check said.
func startPayments(ctx context.Context, p *billing.Payments, rec billing.Reconciler, retry time.Duration) {
	synced := false
	for {
		vctx, cancel := context.WithTimeout(ctx, time.Minute)
		err := p.Verify(vctx)
		cancel()
		switch {
		case err == nil:
			slog.Info("card payment is on: the payment provider's prices match the plan table")
		case errors.Is(err, billing.ErrPriceMismatch):
			slog.Error("card payment: self-serve stays OFF until the prices are fixed and the server restarted", "error", err)
		default:
			slog.Warn("card payment: the payment provider's prices could not be checked; self-serve is off until they are", "error", err, "retry_in", retry.String())
		}
		if !synced {
			rec.All(ctx)
			synced = true
		}
		if err == nil || errors.Is(err, billing.ErrPriceMismatch) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(retry):
		}
	}
}
