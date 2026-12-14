package apiv1

import (
	"context"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
)

// The billing half of the fake store. sql/billing_test.go holds the real
// queries to the same behaviour.

// billingLocked is an account's billing columns: what a test set, or the
// database default (exempt). The caller holds f.mu.
func (f *fakeStore) billingLocked(id int32) db.GetAccountBillingRow {
	if b := f.billing[id]; b != nil {
		return *b
	}
	return db.GetAccountBillingRow{AccountID: id, BillingStatus: plans.StatusExempt}
}

// setBilling puts an account in a billing state.
func (f *fakeStore) setBilling(id int32, mut func(*db.GetAccountBillingRow)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b := f.billingLocked(id)
	mut(&b)
	if f.billing == nil {
		f.billing = map[int32]*db.GetAccountBillingRow{}
	}
	f.billing[id] = &b
}

func (f *fakeStore) GetAccountBilling(_ context.Context, id int32) (db.GetAccountBillingRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.apiAccess[id]; !ok {
		return db.GetAccountBillingRow{}, pgx.ErrNoRows
	}
	b := f.billingLocked(id)
	b.AccountID, b.Personal = id, f.personal[id]
	b.Plan, b.PhotoRetention = f.plans[id].Plan, f.plans[id].PhotoRetention
	b.CamerasUsed = 0
	for _, c := range f.cameras {
		if c.AccountID != nil && *c.AccountID == id {
			b.CamerasUsed++
		}
	}
	return b, nil
}

// SetAccountBilling refuses what the table's CHECKs refuse, so a test of the
// operation fails here if the operation let such a row through.
func (f *fakeStore) SetAccountBilling(_ context.Context, arg db.SetAccountBillingParams) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.apiAccess[arg.AccountID]; !ok {
		return 0, nil
	}
	switch {
	case !plans.ValidStatus(arg.BillingStatus),
		arg.BillingSource.Valid && arg.BillingSource.String != "stripe" && arg.BillingSource.String != "invoice",
		arg.BillingStatus != plans.StatusExempt && arg.BillingStatus != plans.StatusUnpaid && !arg.BillingSource.Valid,
		arg.BillingStatus == plans.StatusPastDue && !arg.GraceEndsAt.Valid,
		arg.BillingStatus == plans.StatusFrozen && !arg.HoldEndsAt.Valid,
		arg.ServiceOverride.Valid && arg.ServiceOverride.String != plans.OverrideActive && arg.ServiceOverride.String != plans.OverrideFrozen,
		arg.CameraSeats != nil && (*arg.CameraSeats < 1 || *arg.CameraSeats > 500):
		return 0, checkViolation()
	}
	b := f.billingLocked(arg.AccountID)
	b.BillingStatus, b.BillingSource, b.CameraSeats, b.PaidThrough = arg.BillingStatus, arg.BillingSource, arg.CameraSeats, arg.PaidThrough
	b.GraceEndsAt, b.FrozenAt, b.HoldEndsAt = arg.GraceEndsAt, arg.FrozenAt, arg.HoldEndsAt
	b.ServiceOverride, b.ServiceOverrideUntil, b.ServiceOverrideNote = arg.ServiceOverride, arg.ServiceOverrideUntil, arg.ServiceOverrideNote
	if f.billing == nil {
		f.billing = map[int32]*db.GetAccountBillingRow{}
	}
	f.billing[arg.AccountID] = &b
	return 1, nil
}

func (f *fakeStore) InsertBillingEvent(_ context.Context, arg db.InsertBillingEventParams) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if arg.ProviderEventID.Valid {
		for _, e := range f.ledger {
			if e.Provider == arg.Provider && e.ProviderEventID == arg.ProviderEventID {
				return 0, pgx.ErrNoRows
			}
		}
	}
	id := int64(len(f.ledger) + 1)
	f.ledger = append(f.ledger, db.BillingEvent{EventID: id, AccountID: arg.AccountID, Provider: arg.Provider,
		ProviderEventID: arg.ProviderEventID, Kind: arg.Kind, FromStatus: arg.FromStatus, ToStatus: arg.ToStatus,
		Detail: arg.Detail, Actor: arg.Actor, CreatedAt: testNow})
	return id, nil
}

func (f *fakeStore) ListBillingEvents(_ context.Context, arg db.ListBillingEventsParams) ([]db.BillingEvent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	rows := []db.BillingEvent{}
	for _, e := range f.ledger {
		if e.AccountID != nil && *e.AccountID == arg.AccountID && (arg.BeforeID == 0 || e.EventID < arg.BeforeID) {
			rows = append(rows, e)
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].EventID > rows[j].EventID })
	if len(rows) > int(arg.RowLimit) {
		rows = rows[:arg.RowLimit]
	}
	return rows, nil
}

func (f *fakeStore) ListAccountStreams(_ context.Context, id int32) ([]db.ListAccountStreamsRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	rows := []db.ListAccountStreamsRow{}
	for _, c := range f.cameras {
		if c.AccountID != nil && *c.AccountID == id && c.Status == "active" && c.StreamID.Valid {
			rows = append(rows, db.ListAccountStreamsRow{VideoID: c.VideoID, StreamID: c.StreamID.String, Private: cameraPrivate(c)})
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].VideoID < rows[j].VideoID })
	return rows, nil
}

func (f *fakeStore) SetAccountStreamsStopped(_ context.Context, arg db.SetAccountStreamsStoppedParams) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	b := f.billingLocked(arg.AccountID)
	b.StreamsStoppedAt = arg.StreamsStoppedAt
	if f.billing == nil {
		f.billing = map[int32]*db.GetAccountBillingRow{}
	}
	f.billing[arg.AccountID] = &b
	return nil
}

// testNow is the clock of the billing tests.
var testNow = time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)

func checkViolation() error {
	return &pgconn.PgError{Code: "23514", Message: "check constraint violation"}
}
