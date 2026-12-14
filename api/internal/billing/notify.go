package billing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
)

// Notice kinds: what an account is told about its billing.
const (
	NoticePaymentFailed = "payment_failed"
	NoticeGraceEnding   = "grace_ending"
	NoticeFrozen        = "frozen"
	NoticeHoldEnding    = "hold_ending"
	NoticeReactivated   = "reactivated"
	NoticeWelcome       = "welcome"
	// NoticeOverSeats: the account has more private cameras in service than
	// it pays for; the newest ones stop when the grace runs out.
	NoticeOverSeats = "over_seats"
)

// OnceKey is a key of a notice's data. A notice that carries it is sent at
// most once per account for that value: the job sees the same "ending soon"
// account every hour and must tell it once.
const OnceKey = "once"

// Notifier tells an account something about its billing. Today that is a row
// in the ledger and a log line; the mail sender (phase 5) goes behind the
// same interface.
type Notifier interface {
	// Notify reports whether the account was told: false when it had been
	// told this before (OnceKey), or the notice could not be recorded.
	Notify(ctx context.Context, accountID int32, kind string, data map[string]any) bool
}

// EventWriter is the one query LogNotifier needs.
type EventWriter interface {
	InsertBillingEvent(ctx context.Context, arg db.InsertBillingEventParams) (int64, error)
}

// LogNotifier records a notice in billing_events and logs it. It sends
// nothing.
type LogNotifier struct {
	Q EventWriter
}

// Notify never fails its caller: a notice that cannot be recorded is logged.
func (n LogNotifier) Notify(ctx context.Context, accountID int32, kind string, data map[string]any) bool {
	arg := db.InsertBillingEventParams{AccountID: &accountID, Provider: ProviderJob, Kind: KindNotice + kind}
	if once, ok := data[OnceKey].(string); ok && once != "" {
		arg.ProviderEventID = pgtype.Text{String: fmt.Sprintf("notice:%s:%d:%s", kind, accountID, once), Valid: true}
	}
	if data == nil {
		data = map[string]any{}
	}
	detail, err := json.Marshal(data)
	if err != nil {
		slog.Warn("billing: notice not recorded", "account_id", accountID, "kind", kind, "error", err)
		return false
	}
	arg.Detail = detail
	if n.Q != nil {
		if _, err := n.Q.InsertBillingEvent(ctx, arg); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return false // told before
			}
			slog.Warn("billing: notice not recorded", "account_id", accountID, "kind", kind, "error", err)
			return false
		}
	}
	slog.Info("billing notice", "account_id", accountID, "kind", kind, "data", string(detail))
	return true
}
