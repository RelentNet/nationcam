package archive

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"time"
)

// Disk use per account (DAN-585): what one walk of the archive found. There
// is no table; the figures are held in memory and mirrored to Redis so a
// restart does not blank them.

// AreaUsage is the size of a set of frames.
type AreaUsage struct {
	// Bytes is the size of the frames themselves; ThumbBytes that of the
	// resized copies made of them, which is extra.
	Bytes      int64 `json:"bytes"`
	Frames     int64 `json:"frames"`
	ThumbBytes int64 `json:"thumb_bytes"`
}

func (a *AreaUsage) add(o AreaUsage) {
	a.Bytes += o.Bytes
	a.Frames += o.Frames
	a.ThumbBytes += o.ThumbBytes
}

// CameraUsage is one camera directory's size.
type CameraUsage struct {
	CameraID int32 `json:"camera_id"`
	AreaUsage
	// OldestDay and NewestDay are the first and last days that hold a frame,
	// "YYYY-MM-DD"; empty when there is none.
	OldestDay string `json:"oldest_day,omitempty"`
	NewestDay string `json:"newest_day,omitempty"`
}

// AccountUsage is one account area's size: every camera directory in it.
type AccountUsage struct {
	AccountID int32 `json:"account_id"`
	AreaUsage
	Cameras []CameraUsage `json:"cameras"` // by camera id
}

// Orphan reasons.
const (
	// OrphanAccountGone: the directory's account does not exist.
	OrphanAccountGone = "account_deleted"
	// OrphanCameraGone: the account exists, but the camera is not its camera
	// any more (deleted, or left without an account).
	OrphanCameraGone = "camera_not_in_account"
)

// Orphan is a directory under accounts/ that nothing in the database points
// at. It is never removed automatically.
type Orphan struct {
	// Path is the directory, relative to the archive root.
	Path      string `json:"path"`
	AccountID int32  `json:"account_id"`
	// CameraID is 0 when the whole account directory is the orphan.
	CameraID int32  `json:"camera_id,omitempty"`
	Reason   string `json:"reason"`
	AreaUsage
}

// Usage is one measurement of the archive.
type Usage struct {
	MeasuredAt time.Time `json:"measured_at"`
	// TookMs is how long the walk took.
	TookMs int64 `json:"took_ms"`
	// Accounts holds every directory under accounts/, by account id.
	Accounts map[int32]AccountUsage `json:"accounts"`
	// Public is the public area: every camera with no account, together.
	Public AreaUsage `json:"public"`
	// Orphans are the directories under accounts/ with no owner. Empty when
	// OrphansKnown is false: the accounts could not be read, so it is not
	// known which directories are orphans.
	Orphans      []Orphan `json:"orphans"`
	OrphansKnown bool     `json:"orphans_known"`
}

// Measure walks the archive and adds it up. known says which accounts exist
// and which camera belongs to which (for the orphan list); nil means that
// could not be read. It only reads, takes no lock, and tolerates files that
// appear or vanish under it.
func (s *Store) Measure(now time.Time, known *Policies) Usage {
	start := time.Now()
	u := Usage{MeasuredAt: now.UTC(), Accounts: map[int32]AccountUsage{}, Orphans: []Orphan{}, OrphansKnown: known != nil}

	for _, id := range idDirs(s.Dir) {
		u.Public.add(measureCamera(filepath.Join(s.Dir, strconv.Itoa(int(id))), id).AreaUsage)
	}

	accountsRoot := filepath.Join(s.Dir, AccountsDir)
	for _, a := range idDirs(accountsRoot) {
		rel := filepath.Join(AccountsDir, strconv.Itoa(int(a)))
		acct := AccountUsage{AccountID: a, Cameras: []CameraUsage{}}
		ids := idDirs(filepath.Join(s.Dir, rel))
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		_, exists := known.account(a)
		for _, id := range ids {
			cam := measureCamera(filepath.Join(s.Dir, rel, strconv.Itoa(int(id))), id)
			acct.Cameras = append(acct.Cameras, cam)
			acct.add(cam.AreaUsage)
			if known != nil && exists && known.Cameras[id].AccountID != a {
				u.Orphans = append(u.Orphans, Orphan{
					Path: filepath.ToSlash(filepath.Join(rel, strconv.Itoa(int(id)))), AccountID: a, CameraID: id,
					Reason: OrphanCameraGone, AreaUsage: cam.AreaUsage,
				})
			}
		}
		u.Accounts[a] = acct
		if known != nil && !exists {
			u.Orphans = append(u.Orphans, Orphan{
				Path: filepath.ToSlash(rel), AccountID: a, Reason: OrphanAccountGone, AreaUsage: acct.AreaUsage,
			})
		}
	}
	u.TookMs = time.Since(start).Milliseconds()
	return u
}

func (p *Policies) account(id int32) (AccountPolicy, bool) {
	if p == nil {
		return AccountPolicy{}, false
	}
	a, ok := p.Accounts[id]
	return a, ok
}

// measureCamera adds up one camera directory.
func measureCamera(dir string, id int32) CameraUsage {
	cam := CameraUsage{CameraID: id}
	days, err := os.ReadDir(dir)
	if err != nil {
		return cam
	}
	for _, d := range days {
		if !d.IsDir() || !dayName.MatchString(d.Name()) {
			continue
		}
		dayDir := filepath.Join(dir, d.Name())
		entries, err := os.ReadDir(dayDir)
		if err != nil {
			continue
		}
		frames := int64(0)
		for _, e := range entries {
			if !e.Type().IsRegular() || !fileName.MatchString(e.Name()) {
				continue
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			frames++
			cam.Bytes += info.Size()
		}
		cam.Frames += frames
		if frames > 0 {
			if cam.OldestDay == "" || d.Name() < cam.OldestDay {
				cam.OldestDay = d.Name()
			}
			if d.Name() > cam.NewestDay {
				cam.NewestDay = d.Name()
			}
		}
		if thumbs, err := os.ReadDir(filepath.Join(dayDir, ThumbsDir)); err == nil {
			for _, t := range thumbs {
				if info, err := t.Info(); err == nil && info.Mode().IsRegular() {
					cam.ThumbBytes += info.Size()
				}
			}
		}
	}
	return cam
}

// UsageTracker holds the latest measurement. Safe for the job and the API at
// once; nothing but a pointer swap happens under its lock, so reading it
// never waits on a walk.
type UsageTracker struct {
	mu sync.RWMutex
	u  Usage
	ok bool
}

// NewUsageTracker starts with no measurement.
func NewUsageTracker() *UsageTracker { return &UsageTracker{} }

// Get returns the latest measurement; false when there has been none. A nil
// tracker has none.
func (t *UsageTracker) Get() (Usage, bool) {
	if t == nil {
		return Usage{}, false
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.u, t.ok
}

// Set replaces the measurement.
func (t *UsageTracker) Set(u Usage) {
	t.mu.Lock()
	t.u, t.ok = u, true
	t.mu.Unlock()
}

// Mirror is the slice of cache.Cache the tracker needs to survive a restart.
type Mirror interface {
	Get(ctx context.Context, key string) (string, error)
	Set(ctx context.Context, key string, value string, ttl time.Duration) error
}

const (
	// UsageMirrorKey is the one Redis key the measurement is mirrored to.
	UsageMirrorKey = "archive:usage"
	// UsageMirrorTTL is a little over two days: a measurement is taken daily,
	// so a restart always finds the last one, and a figure from a server
	// that stopped measuring long ago does not live on.
	UsageMirrorTTL = 50 * time.Hour
)

// Save writes the measurement to the mirror as one JSON value.
func (t *UsageTracker) Save(ctx context.Context, m Mirror) error {
	u, ok := t.Get()
	if !ok {
		return nil
	}
	body, err := json.Marshal(u)
	if err != nil {
		return err
	}
	return m.Set(ctx, UsageMirrorKey, string(body), UsageMirrorTTL)
}

// Load restores a measurement written by Save, unless a newer one is already
// held. A missing key loads nothing and is not an error.
func (t *UsageTracker) Load(ctx context.Context, m Mirror) (bool, error) {
	raw, err := m.Get(ctx, UsageMirrorKey)
	if err != nil || raw == "" {
		return false, err
	}
	var u Usage
	if err := json.Unmarshal([]byte(raw), &u); err != nil {
		return false, err
	}
	if u.Accounts == nil {
		u.Accounts = map[int32]AccountUsage{}
	}
	if cur, ok := t.Get(); ok && !cur.MeasuredAt.Before(u.MeasuredAt) {
		return false, nil
	}
	t.Set(u)
	return true, nil
}
