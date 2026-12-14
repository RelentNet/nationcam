package apiv1

import (
	"context"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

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
	b.CamerasUsed, b.LocationsUsed, b.StreamsStoppedAt = 0, 0, pgtype.Timestamptz{}
	for _, c := range f.cameras {
		if c.AccountID != nil && *c.AccountID == id {
			b.CamerasUsed++
			if at := f.stopped[c.VideoID]; at.Valid && (!b.StreamsStoppedAt.Valid || at.Time.Before(b.StreamsStoppedAt.Time)) {
				b.StreamsStoppedAt = at
			}
		}
	}
	locs := map[int32]bool{} // the fake keeps locations in two shapes
	for _, l := range f.locs {
		if l.AccountID != nil && *l.AccountID == id {
			locs[l.SublocationID] = true
		}
	}
	for _, l := range f.locations {
		if l.AccountID != nil && *l.AccountID == id {
			locs[l.SublocationID] = true
		}
	}
	b.LocationsUsed = int32(len(locs))
	b.SeatCameras = int32(len(f.seatCamsLocked(id)))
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
	at := testNow
	if f.clock != nil {
		at = f.clock()
	}
	f.ledger = append(f.ledger, db.BillingEvent{EventID: id, AccountID: arg.AccountID, Provider: arg.Provider,
		ProviderEventID: arg.ProviderEventID, Kind: arg.Kind, FromStatus: arg.FromStatus, ToStatus: arg.ToStatus,
		Detail: arg.Detail, Actor: arg.Actor, CreatedAt: at})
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
		marked := f.stopped[c.VideoID].Valid
		if c.AccountID != nil && *c.AccountID == id && c.StreamID.Valid && (c.Status == "active" || marked) {
			rows = append(rows, db.ListAccountStreamsRow{VideoID: c.VideoID, StreamID: c.StreamID.String, Private: cameraPrivate(c), Stopped: marked})
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].VideoID < rows[j].VideoID })
	return rows, nil
}

func (f *fakeStore) ListStoppedStreams(context.Context) ([]int32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ids := []int32{}
	for id, at := range f.stopped {
		if at.Valid {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids, nil
}

func (f *fakeStore) GetCameraStream(_ context.Context, id int32) (db.GetCameraStreamRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.camera(id)
	if c == nil {
		return db.GetCameraStreamRow{}, pgx.ErrNoRows
	}
	row := db.GetCameraStreamRow{VideoID: id, AccountID: c.AccountID, Status: c.Status, StreamID: c.StreamID,
		BillingStoppedAt: f.stopped[id], Private: cameraPrivate(*c), BillingStatus: plans.StatusExempt}
	if c.AccountID != nil {
		b := f.billingLocked(*c.AccountID)
		row.Plan, row.BillingStatus, row.GraceEndsAt = f.plans[*c.AccountID].Plan, b.BillingStatus, b.GraceEndsAt
		row.ServiceOverride, row.ServiceOverrideUntil = b.ServiceOverride, b.ServiceOverrideUntil
		row.CameraSeats, row.OverSeatsSince, row.Personal = b.CameraSeats, b.OverSeatsSince, f.personal[*c.AccountID]
	}
	return row, nil
}

func (f *fakeStore) SetCameraStreamStopped(_ context.Context, arg db.SetCameraStreamStoppedParams) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.stopped == nil {
		f.stopped = map[int32]pgtype.Timestamptz{}
	}
	f.stopped[arg.VideoID] = arg.StoppedAt
	return nil
}

// ── Card payments ────────────────────────────────────────────────────

func (f *fakeStore) GetAccountByStripeCustomer(_ context.Context, customer string) (int32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for id, b := range f.billing {
		if _, ok := f.apiAccess[id]; ok && b.StripeCustomerID.Valid && b.StripeCustomerID.String == customer {
			return id, nil
		}
	}
	return 0, pgx.ErrNoRows
}

func (f *fakeStore) SetAccountStripeCustomer(_ context.Context, arg db.SetAccountStripeCustomerParams) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.apiAccess[arg.AccountID]; !ok {
		return 0, nil
	}
	b := f.billingLocked(arg.AccountID)
	if b.StripeCustomerID.Valid {
		return 0, nil
	}
	b.StripeCustomerID = pgtype.Text{String: arg.Customer, Valid: true}
	if f.billing == nil {
		f.billing = map[int32]*db.GetAccountBillingRow{}
	}
	f.billing[arg.AccountID] = &b
	return 1, nil
}

func (f *fakeStore) ListStripeAccounts(context.Context) ([]int32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ids := []int32{}
	for id, b := range f.billing {
		if b.StripeCustomerID.Valid {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids, nil
}

// ApplyAccountSubscription keeps the guards of the SQL (and the table's
// CHECKs): it never writes ended, and never moves a running grace or hold
// earlier.
func (f *fakeStore) ApplyAccountSubscription(_ context.Context, arg db.ApplyAccountSubscriptionParams) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.apiAccess[arg.AccountID]; !ok {
		return 0, nil
	}
	b := f.billingLocked(arg.AccountID)
	if arg.BillingStatus == plans.StatusEnded && b.BillingStatus != plans.StatusEnded {
		return 0, nil
	}
	switch {
	case !plans.ValidStatus(arg.BillingStatus),
		arg.BillingStatus != plans.StatusExempt && arg.BillingStatus != plans.StatusUnpaid && !arg.BillingSource.Valid,
		arg.BillingStatus == plans.StatusPastDue && !arg.GraceEndsAt.Valid,
		arg.BillingStatus == plans.StatusFrozen && !arg.HoldEndsAt.Valid,
		arg.CameraSeats != nil && (*arg.CameraSeats < 1 || *arg.CameraSeats > 500):
		return 0, checkViolation()
	}
	later := func(cur, next pgtype.Timestamptz) pgtype.Timestamptz {
		if cur.Valid && (!next.Valid || cur.Time.After(next.Time)) {
			return cur
		}
		return next
	}
	if b.BillingStatus == plans.StatusPastDue && arg.BillingStatus == plans.StatusPastDue {
		arg.GraceEndsAt = later(b.GraceEndsAt, arg.GraceEndsAt)
	}
	if b.BillingStatus == plans.StatusFrozen && arg.BillingStatus == plans.StatusFrozen {
		arg.HoldEndsAt = later(b.HoldEndsAt, arg.HoldEndsAt)
	}
	b.BillingStatus, b.BillingSource, b.CameraSeats, b.PaidThrough = arg.BillingStatus, arg.BillingSource, arg.CameraSeats, arg.PaidThrough
	b.GraceEndsAt, b.FrozenAt, b.HoldEndsAt = arg.GraceEndsAt, arg.FrozenAt, arg.HoldEndsAt
	b.CancelAtPeriodEnd, b.StripeSubscriptionID = arg.CancelAtPeriodEnd, arg.StripeSubscriptionID
	if f.billing == nil {
		f.billing = map[int32]*db.GetAccountBillingRow{}
	}
	f.billing[arg.AccountID] = &b
	if f.plans == nil {
		f.plans = map[int32]db.GetAccountPlanRow{}
	}
	p := f.plans[arg.AccountID]
	p.Plan, p.PhotoRetention = arg.Plan, arg.PhotoRetention
	f.plans[arg.AccountID] = p
	return 1, nil
}

func (f *fakeStore) BillingEventSeen(_ context.Context, arg db.BillingEventSeenParams) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.eventLookups++
	for _, e := range f.ledger {
		if e.Provider == arg.Provider && e.ProviderEventID.Valid && e.ProviderEventID.String == arg.ProviderEventID {
			return true, nil
		}
	}
	return false, nil
}

func (f *fakeStore) CountBillingEventsSince(_ context.Context, arg db.CountBillingEventsSinceParams) (int32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var n int32
	for _, e := range f.ledger {
		if e.AccountID != nil && *e.AccountID == arg.AccountID && e.Kind == arg.Kind && e.CreatedAt.After(arg.Since) {
			n++
		}
	}
	return n, nil
}

// testNow is the clock of the billing tests.
var testNow = time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)

func checkViolation() error {
	return &pgconn.PgError{Code: "23514", Message: "check constraint violation"}
}
