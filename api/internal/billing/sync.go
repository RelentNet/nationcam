package billing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
)

// ReconcileStore is the database access a Reconciler needs. *db.Queries
// satisfies it.
type ReconcileStore interface {
	GetAccountBilling(ctx context.Context, accountID int32) (db.GetAccountBillingRow, error)
	GetAccountByStripeCustomer(ctx context.Context, customer string) (int32, error)
	ListStripeAccounts(ctx context.Context) ([]int32, error)
	ApplyAccountSubscription(ctx context.Context, arg db.ApplyAccountSubscriptionParams) (int64, error)
	BillingEventSeen(ctx context.Context, arg db.BillingEventSeenParams) (bool, error)
	InsertBillingEvent(ctx context.Context, arg db.InsertBillingEventParams) (int64, error)
	EnqueueWebhookEvent(ctx context.Context, arg db.EnqueueWebhookEventParams) (int64, error)
	StreamStore
}

// Reconciler makes an account's billing columns say what the payment
// provider says. It is the only writer of a card account's status besides the
// hourly job, and everything that hears from the provider goes through it:
// an event (Event), an account admin asking for a re-read (Account) and the
// pass at boot (All).
//
// It never believes an event. An event names a customer; the account is the
// one that customer was made for by start-account-checkout, found by
// accounts.stripe_customer_id and by nothing else. Nothing an event carries
// can attach a customer to an account: a customer no account has is a
// customer of some other thing sold on the same Stripe account, and its
// events are recorded and change nothing. The Reconciler takes the account's
// lock, asks the provider what that customer's standing is now (Stand: the
// one subscription the account follows), and applies that (Apply). So an event that arrives late, twice, or
// before the one it follows does exactly what any other would: the account
// ends up as the provider has it at that moment. The fetch is made while the
// account's row is locked, so two events for one account cannot apply an
// older answer over a newer one.
type Reconciler struct {
	Store ReconcileStore
	// Tx runs fn in one database transaction, committing when it returns nil.
	// nil runs fn against Store directly (tests).
	Tx       func(ctx context.Context, fn func(q ReconcileStore) error) error
	Provider Provider
	// Streams is the streaming server; nil when there is none.
	Streams  Streams
	Notifier Notifier
	// Now is the clock; nil is time.Now.
	Now func() time.Time
	// CatalogChanged is called when an account's private cameras went off or
	// came back. May be nil.
	CatalogChanged func(ctx context.Context)
}

// Outcome is what a reconcile did.
type Outcome struct {
	AccountID int32
	// Duplicate: the event was recorded before; nothing was done.
	Duplicate bool
	// Unknown: the event is about no account of ours. It was recorded.
	Unknown bool
	// Changed: the account's columns were written.
	Changed  bool
	From, To string
	Flags    []string
}

func (r Reconciler) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r Reconciler) tx() func(ctx context.Context, fn func(q ReconcileStore) error) error {
	if r.Tx != nil {
		return r.Tx
	}
	return func(ctx context.Context, fn func(q ReconcileStore) error) error { return fn(r.Store) }
}

func (r Reconciler) syncer() Syncer {
	s := Syncer{Store: r.Store, Streams: r.Streams, Now: r.Now}
	if r.Tx != nil {
		s.Tx = func(ctx context.Context, fn func(q StreamStore) error) error {
			return r.Tx(ctx, func(q ReconcileStore) error { return fn(q) })
		}
	}
	return s
}

// Event handles one event the provider sent, already checked by
// Provider.ParseEvent. A nil error means the event is dealt with (and
// recorded, so it is dealt with once); an error means it is not, nothing was
// written, and the provider should send it again.
func (r Reconciler) Event(ctx context.Context, ev Event) (Outcome, error) {
	if ev.ID == "" {
		return Outcome{}, ErrBadEvent
	}
	seen, err := r.Store.BillingEventSeen(ctx, db.BillingEventSeenParams{Provider: ProviderStripe, ProviderEventID: ev.ID})
	if err != nil {
		return Outcome{}, fmt.Errorf("billing: event lookup: %w", err)
	}
	if seen {
		return Outcome{Duplicate: true}, nil
	}

	// Whose is it? The customer decides, and only the customer: we made it
	// for one account, wrote it on that account before the customer was sent
	// to pay, and it is never moved.
	var accountID int32
	if ev.CustomerRef != "" {
		id, err := r.Store.GetAccountByStripeCustomer(ctx, ev.CustomerRef)
		switch {
		case err == nil:
			accountID = id
		case !errors.Is(err, pgx.ErrNoRows):
			return Outcome{}, fmt.Errorf("billing: customer lookup: %w", err)
		}
	}
	if accountID == 0 {
		detail, _ := json.Marshal(map[string]any{"customer": ev.CustomerRef})
		_, err := r.Store.InsertBillingEvent(ctx, db.InsertBillingEventParams{
			Provider: ProviderStripe, ProviderEventID: pgtype.Text{String: ev.ID, Valid: true},
			Kind: ev.Type, Detail: detail, Actor: ProviderStripe,
		})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return Outcome{}, fmt.Errorf("billing: event insert: %w", err)
		}
		slog.Warn("billing: event for a customer no account has", "event_id", ev.ID, "type", ev.Type, "customer", ev.CustomerRef)
		return Outcome{Unknown: true, Duplicate: err != nil}, nil
	}
	// A checkout that says it was for another account than its customer's is
	// not one we started. Written down for staff; nothing is read or changed.
	if ev.Type == EventCheckoutCompleted && ev.AccountID > 0 && ev.AccountID != accountID {
		detail, _ := json.Marshal(map[string]any{"customer": ev.CustomerRef, "referenced_account": ev.AccountID,
			"flags": []string{FlagAccountMismatch}})
		_, err := r.Store.InsertBillingEvent(ctx, db.InsertBillingEventParams{
			AccountID: &accountID, Provider: ProviderStripe, ProviderEventID: pgtype.Text{String: ev.ID, Valid: true},
			Kind: ev.Type, Detail: detail, Actor: ProviderStripe,
		})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return Outcome{}, fmt.Errorf("billing: event insert: %w", err)
		}
		slog.Warn("billing: a checkout names another account than its customer's; nothing changed",
			"event_id", ev.ID, "account_id", accountID, "referenced_account", ev.AccountID)
		return Outcome{AccountID: accountID, Duplicate: err != nil, Flags: []string{FlagAccountMismatch}}, nil
	}
	return r.reconcile(ctx, accountID, &ev, ev.Type, ProviderStripe)
}

// Account re-reads one account's subscription and applies it: what an
// account admin's "check again" does, and what All does for each account.
// actor is who asked. An account with no customer at the provider is left as
// it is.
func (r Reconciler) Account(ctx context.Context, accountID int32, actor string) (Outcome, error) {
	return r.reconcile(ctx, accountID, nil, KindSubscriptionSynced, actor)
}

// All re-reads every account that has a customer at the provider. It is run
// once at boot, so events missed while the server was down or rolled back
// are caught up with. One account failing is logged and does not stop the
// rest.
func (r Reconciler) All(ctx context.Context) (changed, failed int) {
	ids, err := r.Store.ListStripeAccounts(ctx)
	if err != nil {
		slog.Warn("billing: could not list card accounts for the boot pass", "error", err)
		return 0, 1
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			break
		}
		out, err := r.Account(ctx, id, "boot")
		switch {
		case err != nil:
			slog.Warn("billing: boot pass could not re-read an account", "account_id", id, "error", err)
			failed++
		case out.Changed:
			changed++
		}
	}
	if len(ids) > 0 {
		slog.Info("billing: boot pass over card accounts", "accounts", len(ids), "changed", changed, "failed", failed)
	}
	return changed, failed
}

// errDuplicate ends the transaction of an event that turned out to have been
// recorded by a concurrent delivery.
var errDuplicate = errors.New("billing: event already recorded")

func (r Reconciler) reconcile(ctx context.Context, accountID int32, ev *Event, kind, actor string) (Outcome, error) {
	now := r.now()
	out := Outcome{AccountID: accountID}
	var before, after db.GetAccountBillingRow
	err := r.tx()(ctx, func(q ReconcileStore) error {
		if _, err := q.LockAccount(ctx, accountID); err != nil {
			return fmt.Errorf("account lock: %w", err)
		}
		cur, err := q.GetAccountBilling(ctx, accountID)
		if err != nil {
			return fmt.Errorf("account read: %w", err)
		}
		before = cur

		// The account's customer is the one recorded on it, and the
		// subscription it follows is the one recorded on it. Asked while the
		// account is locked: see the type's comment.
		customer := cur.StripeCustomerID.String
		st, err := Stand(ctx, r.Provider, customer, cur.StripeSubscriptionID.String)
		if err != nil {
			return fmt.Errorf("subscription read: %w", err)
		}
		sub := st.Sub
		applied := Apply(cur, st, now)
		out.From, out.To, out.Flags = applied.From, applied.To, applied.Flags

		// The ledger row. For an event it is also what makes the event
		// happen once: no row inserted means another delivery recorded it.
		if ev != nil || applied.Changed {
			row := db.InsertBillingEventParams{AccountID: &accountID, Provider: ProviderStripe, Kind: kind, Actor: actor,
				Detail: eventDetail(customer, sub, applied, now)}
			if ev != nil {
				row.ProviderEventID = pgtype.Text{String: ev.ID, Valid: true}
			}
			if applied.From != applied.To {
				row.FromStatus = pgtype.Text{String: applied.From, Valid: true}
				row.ToStatus = pgtype.Text{String: applied.To, Valid: true}
			}
			if _, err := q.InsertBillingEvent(ctx, row); errors.Is(err, pgx.ErrNoRows) {
				return errDuplicate
			} else if err != nil {
				return fmt.Errorf("event insert: %w", err)
			}
		}
		if applied.Changed {
			n, err := q.ApplyAccountSubscription(ctx, applied.Next)
			if err != nil {
				return fmt.Errorf("account write: %w", err)
			}
			if n == 0 {
				return errors.New("account write: refused")
			}
			out.Changed = true
		}
		if after, err = q.GetAccountBilling(ctx, accountID); err != nil {
			return fmt.Errorf("account read: %w", err)
		}
		return nil
	})
	if errors.Is(err, errDuplicate) {
		return Outcome{AccountID: accountID, Duplicate: true}, nil
	}
	if err != nil {
		return Outcome{AccountID: accountID}, fmt.Errorf("billing: account %d: %w", accountID, err)
	}
	if !out.Changed {
		return out, nil
	}

	// What the change means outside the row. None of it can undo the change,
	// which is committed; the hourly job repeats the stream work.
	was, is := ColumnsOf(before).Resolve(now), ColumnsOf(after).Resolve(now)
	slog.Info("billing: subscription applied", "account_id", accountID, "kind", kind, "from", out.From, "to", out.To,
		"state", is.State, "flags", out.Flags)
	// Streams are settled from the account as it is under its lock: a camera
	// a freeze stopped is started again when the account is back in service.
	r.syncer().Account(ctx, accountID)
	if was.State != is.State || out.From != out.To {
		Changed(ctx, r.Store, accountID, now)
	}
	if r.Notifier != nil {
		switch {
		case out.From == plans.StatusUnpaid && out.To == plans.StatusActive:
			r.Notifier.Notify(ctx, accountID, NoticeWelcome, map[string]any{"state": is.State})
		case !was.PrivateOn && is.PrivateOn:
			r.Notifier.Notify(ctx, accountID, NoticeReactivated, map[string]any{"state": is.State})
		case out.From != out.To && out.To == plans.StatusPastDue:
			r.Notifier.Notify(ctx, accountID, NoticePaymentFailed, map[string]any{"grace_ends_at": rfc3339(after.GraceEndsAt)})
		case out.From != out.To && out.To == plans.StatusFrozen:
			r.Notifier.Notify(ctx, accountID, NoticeFrozen, map[string]any{"hold_ends_at": rfc3339(after.HoldEndsAt)})
		}
	}
	if was.PrivateOn != is.PrivateOn && r.CatalogChanged != nil {
		r.CatalogChanged(ctx)
	}
	return out, nil
}

func rfc3339(t pgtype.Timestamptz) any {
	if !t.Valid {
		return nil
	}
	return t.Time.UTC().Format(time.RFC3339)
}

// eventDetail is what a ledger row keeps of a reconcile: the provider's ids,
// the plan, the camera count and the price in cents, the subscription's
// status word, the dates this server set and Apply's flags. Never the
// event's payload, and nothing about a card or a person.
func eventDetail(customer string, sub *Subscription, a Applied, now time.Time) []byte {
	d := map[string]any{}
	if customer != "" {
		d["customer"] = customer
	}
	if sub != nil {
		d["subscription"], d["subscription_status"] = sub.Ref, sub.Status
		if sub.PriceRef != "" {
			d["price"] = sub.PriceRef
		}
		if sub.Plan != "" {
			d["plan"] = sub.Plan
		}
		if sub.Quantity > 0 {
			d["quantity"] = sub.Quantity
			d["monthly_cents"] = sub.MonthlyCents * sub.Quantity
		}
		if sub.CancelAtPeriodEnd {
			d["cancel_at_period_end"] = true
		}
	}
	if a.From != a.To {
		switch a.To {
		case plans.StatusPastDue:
			d["grace_ends_at"] = rfc3339(a.Next.GraceEndsAt)
		case plans.StatusFrozen:
			d["hold_ends_at"] = rfc3339(a.Next.HoldEndsAt)
		}
	}
	if len(a.Flags) > 0 {
		d["flags"] = a.Flags
	}
	body, err := json.Marshal(d)
	if err != nil {
		return []byte("{}")
	}
	return body
}
