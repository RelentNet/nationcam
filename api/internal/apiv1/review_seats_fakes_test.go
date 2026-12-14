package apiv1

import (
	"context"
	"sort"
	"sync"

	"github.com/jackc/pgx/v5"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
)

// The seats, review-block and lock half of the fake store (DAN-627, the
// review findings). sql/review_findings_test.go holds the real queries to
// the same behaviour.

// seatCamsLocked is the account's cameras that count against its seats, as
// account_seat_cameras has it: private (own or location), active or paused;
// oldest first. The caller holds f.mu.
func (f *fakeStore) seatCamsLocked(account int32) []db.ListAccountSeatCamerasRow {
	rows := []db.ListAccountSeatCamerasRow{}
	for _, c := range f.cameras {
		if c.AccountID != nil && *c.AccountID == account && cameraPrivate(c) && (c.Status == "active" || c.Status == "paused") {
			rows = append(rows, db.ListAccountSeatCamerasRow{VideoID: c.VideoID, CreatedAt: c.CreatedAt})
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if !rows[i].CreatedAt.Equal(rows[j].CreatedAt) {
			return rows[i].CreatedAt.Before(rows[j].CreatedAt)
		}
		return rows[i].VideoID < rows[j].VideoID
	})
	return rows
}

func (f *fakeStore) ListAccountSeatCameras(_ context.Context, account int32) ([]db.ListAccountSeatCamerasRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.seatCamsLocked(account), nil
}

func (f *fakeStore) SetAccountAlwaysReview(_ context.Context, arg db.SetAccountAlwaysReviewParams) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.apiAccess[arg.AccountID]; !ok {
		return 0, nil
	}
	b := f.billingLocked(arg.AccountID)
	b.AlwaysReview = arg.AlwaysReview
	if f.billing == nil {
		f.billing = map[int32]*db.GetAccountBillingRow{}
	}
	f.billing[arg.AccountID] = &b
	return 1, nil
}

func blockKey(account int32, kind, key string) string {
	return string(rune(account)) + "|" + kind + "|" + key
}

func (f *fakeStore) AddReviewBlock(_ context.Context, arg db.AddReviewBlockParams) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.blocks == nil {
		f.blocks = map[string]db.AccountReviewBlock{}
	}
	at := testNow
	if f.clock != nil {
		at = f.clock()
	}
	f.blocks[blockKey(arg.AccountID, arg.Kind, arg.MatchKey)] = db.AccountReviewBlock{
		BlockID: int64(len(f.blocks) + 1), AccountID: arg.AccountID, Kind: arg.Kind, MatchKey: arg.MatchKey,
		Note: arg.Note, CreatedBy: arg.CreatedBy, CreatedAt: at}
	return nil
}

func (f *fakeStore) GetReviewBlock(_ context.Context, arg db.GetReviewBlockParams) (db.AccountReviewBlock, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.blocks[blockKey(arg.AccountID, arg.Kind, arg.MatchKey)]
	if !ok {
		return db.AccountReviewBlock{}, pgx.ErrNoRows
	}
	return b, nil
}

func (f *fakeStore) RejectUnreviewedVideosInSublocation(_ context.Context, arg db.RejectUnreviewedVideosInSublocationParams) ([]db.RejectUnreviewedVideosInSublocationRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []db.RejectUnreviewedVideosInSublocationRow{}
	for i := range f.cameras {
		c := &f.cameras[i]
		if c.SublocationID == nil || *c.SublocationID != *arg.SublocationID {
			continue
		}
		if c.Status == "pending" || (c.AutoApproved && (c.Status == "active" || c.Status == "paused")) {
			c.Status, c.ReviewNote = "rejected", arg.ReviewNote
			out = append(out, db.RejectUnreviewedVideosInSublocationRow{VideoID: c.VideoID, StreamID: c.StreamID, SourceKey: c.SourceKey, AccountID: c.AccountID})
		}
	}
	return out, nil
}

// LockUser on the bare fake only records the call: there is no transaction
// to hold a lock for. lockingTx gives it one.
func (f *fakeStore) LockUser(_ context.Context, userID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.userLocks = append(f.userLocks, userID)
	return nil
}

// fakeLocks is the locks a database would hold: one per person (LockUser)
// and one per account row (LockAccount), each held until its transaction
// ends.
type fakeLocks struct {
	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

func (l *fakeLocks) get(key string) *sync.Mutex {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.locks == nil {
		l.locks = map[string]*sync.Mutex{}
	}
	if l.locks[key] == nil {
		l.locks[key] = &sync.Mutex{}
	}
	return l.locks[key]
}

// fakeTx is the fake store inside one transaction: LockUser and LockAccount
// block as the real ones do, until the transaction ends.
type fakeTx struct {
	*fakeStore
	locks *fakeLocks
	held  map[string]*sync.Mutex
}

func (t *fakeTx) take(key string) {
	if t.held[key] != nil {
		return
	}
	m := t.locks.get(key)
	m.Lock()
	t.held[key] = m
}

func (t *fakeTx) LockUser(ctx context.Context, userID string) error {
	t.take("user:" + userID)
	return t.fakeStore.LockUser(ctx, userID)
}

func (t *fakeTx) LockAccount(ctx context.Context, id int32) (int32, error) {
	got, err := t.fakeStore.LockAccount(ctx, id)
	if err == nil {
		t.take("account:" + string(rune(id)))
	}
	return got, err
}

// lockingTx is a Deps.Tx over the fake store that holds LockUser and
// LockAccount until fn returns, so a test can run calls in parallel and see
// what the locks (and only the locks) keep apart.
func lockingTx(store *fakeStore) func(context.Context, func(Store) error) error {
	locks := &fakeLocks{}
	return func(_ context.Context, fn func(q Store) error) error {
		tx := &fakeTx{fakeStore: store, locks: locks, held: map[string]*sync.Mutex{}}
		defer func() {
			for _, m := range tx.held {
				m.Unlock()
			}
		}()
		return fn(tx)
	}
}
