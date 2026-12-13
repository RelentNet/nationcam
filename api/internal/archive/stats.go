package archive

import (
	"crypto/sha256"
	"sort"
	"sync"
	"time"
)

// CameraStats is what the capture job has measured for one camera since the
// process started (DAN-208). It exists to answer, from production, what one
// photo a minute really costs: how big a frame is, how long a capture takes,
// how many are lost, and whether the streaming server hands out a new still
// each time.
type CameraStats struct {
	CameraID int32
	// IntervalMinutes is the interval the camera was last captured (or
	// dropped) at: the effective one, not what is stored.
	IntervalMinutes int
	// Frames written, and their sizes in bytes.
	Frames   int64
	Bytes    int64
	AvgBytes int64
	MaxBytes int64
	// AvgMs and MaxMs are how long a capture that worked took, from asking
	// for the still to the frame being on disk.
	AvgMs int64
	MaxMs int64
	// Failed captures (the still could not be fetched, decoded or written).
	Failed int64
	// Late captures: dropped because they could not start in time after
	// their tick. Nothing was written for that minute.
	Late int64
	// Unchanged frames: written, but byte-identical to the camera's previous
	// one, so the streaming server had not produced a new still in between.
	Unchanged int64
	// LastCaptureAt is the tick of the last frame written; zero for none.
	LastCaptureAt time.Time
}

// StatsSnapshot is every camera's counters at one moment.
type StatsSnapshot struct {
	// Since is when counting started (process start).
	Since   time.Time
	Cameras []CameraStats // by camera id
}

// Stats holds the capture counters. In memory only: a restart starts again.
// Safe for use by both capture lanes and the API at once.
type Stats struct {
	mu    sync.Mutex
	since time.Time
	cams  map[int32]*cameraCounters
}

type cameraCounters struct {
	CameraStats
	msTotal  int64
	lastHash [sha256.Size]byte
	hashed   bool
}

// NewStats starts counting now.
func NewStats() *Stats {
	return &Stats{since: time.Now(), cams: map[int32]*cameraCounters{}}
}

func (s *Stats) cam(id int32, interval int) *cameraCounters {
	c := s.cams[id]
	if c == nil {
		c = &cameraCounters{CameraStats: CameraStats{CameraID: id}}
		s.cams[id] = c
	}
	c.IntervalMinutes = interval
	return c
}

// captured records one frame written and reports whether it was identical to
// the camera's previous one.
func (s *Stats) captured(id int32, interval int, at time.Time, jpeg []byte, took time.Duration) (unchanged bool) {
	sum := sha256.Sum256(jpeg)
	n, ms := int64(len(jpeg)), took.Milliseconds()
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.cam(id, interval)
	c.Frames++
	c.Bytes += n
	c.MaxBytes = max(c.MaxBytes, n)
	c.msTotal += ms
	c.MaxMs = max(c.MaxMs, ms)
	c.LastCaptureAt = at
	unchanged = c.hashed && c.lastHash == sum
	if unchanged {
		c.Unchanged++
	}
	c.lastHash, c.hashed = sum, true
	return unchanged
}

func (s *Stats) failed(id int32, interval int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cam(id, interval).Failed++
}

func (s *Stats) late(id int32, interval int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cam(id, interval).Late++
}

// Snapshot copies the counters out, by camera id. A nil Stats is empty.
func (s *Stats) Snapshot() StatsSnapshot {
	if s == nil {
		return StatsSnapshot{Cameras: []CameraStats{}}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := StatsSnapshot{Since: s.since, Cameras: make([]CameraStats, 0, len(s.cams))}
	for _, c := range s.cams {
		cs := c.CameraStats
		if cs.Frames > 0 {
			cs.AvgBytes = cs.Bytes / cs.Frames
			cs.AvgMs = c.msTotal / cs.Frames
		}
		out.Cameras = append(out.Cameras, cs)
	}
	sort.Slice(out.Cameras, func(i, j int) bool { return out.Cameras[i].CameraID < out.Cameras[j].CameraID })
	return out
}
