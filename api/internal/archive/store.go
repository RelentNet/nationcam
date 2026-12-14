// Package archive keeps a per-camera archive of watermarked stills on local
// disk and prunes it on a fixed retention schedule.
//
// Layout, with the day and time in America/Chicago:
//
//	{Dir}/{video_id}/{YYYY-MM-DD}/{HHMM}.jpg                        the public area: cameras with no account
//	{Dir}/accounts/{account_id}/{video_id}/{YYYY-MM-DD}/{HHMM}.jpg  an account's area: every camera it owns
//
// A Key says which of the two a camera's frames are in. The tree is the only
// index — listing a camera's days or a day's frames is a directory read, so no
// database table backs it. Frames change area only by rename (move.go): both
// areas are on one volume, so a move is never a copy.
//
// ponytail: host-local disk (a Docker volume), same as uploads. Ceiling: one
// host, not backed up, not shared across replicas. Upgrade path: put the same
// layout on object storage behind the same /snapshots URL.
package archive

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	_ "time/tzdata" // America/Chicago must resolve even on a runtime image without tzdata.
)

const (
	// DayLayout is the directory name of one local day.
	DayLayout = "2006-01-02"
	// FileLayout is the file name of one frame (local time, no separator).
	FileLayout = "1504.jpg"

	// URLPrefix is where the frames are fetched from, as the browser sees it
	// through the web-next /api proxy (same convention as /api/uploads/).
	URLPrefix = "/api/snapshots/"

	// AccountsDir is the top-level directory that holds the accounts' areas.
	// Its name is not a number on purpose: a build from before the areas
	// existed only ever walks all-digit top-level entries, so after a rollback
	// its retention pass cannot touch a customer's photos.
	AccountsDir = "accounts"
)

var (
	dayName  = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	fileName = regexp.MustCompile(`^([01]\d|2[0-3])[0-5]\d\.jpg$`)
	idName   = regexp.MustCompile(`^[1-9]\d{0,9}$`)
)

// ErrBadPath is returned for any archive path component that is not exactly
// the shape the archive writes. It makes traversal impossible by construction:
// the camera and account parts of a path are printed from integers, and only
// a real "{YYYY-MM-DD}/{HHMM}.jpg" is ever joined to them.
var ErrBadPath = errors.New("archive: malformed path")

// Location is the archive's wall clock. Day boundaries, file names and the
// "noon" retention pick all use it.
var Location = mustLoad("America/Chicago")

func mustLoad(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(fmt.Sprintf("archive: load %s: %v", name, err))
	}
	return loc
}

// Frame is one archived still.
type Frame struct {
	// Time is the local capture time, "HH:MM".
	Time string `json:"time"`
	// URL is the public path the browser fetches the JPEG from.
	URL string `json:"url"`
}

// Store is a root directory of archived frames.
//
// Two kinds of lock keep moves, retention and capture apart (DAN-585):
//
//   - area is held by everything that moves or deletes directories: Relocate,
//     Reconcile and Prune, and by the job across "read who owns what, then
//     reconcile, then prune" (Exclusive). So a reconcile never acts on owners
//     read before a Relocate that has since run, and retention never removes
//     a directory a move has just made.
//   - one small lock per camera is held while that camera's directory is
//     moved and while a capture puts its finished frame in place. Capture
//     never takes area, so a long reconcile or retention pass does not hold
//     it up: it waits only for a move of its own camera, which is a few
//     renames.
type Store struct {
	Dir string

	area sync.Mutex

	// mu guards cams and moved.
	mu sync.Mutex
	// cams holds the per-camera locks. Entries are never removed: there are
	// only as many as there are cameras.
	cams map[int32]*sync.Mutex
	// moved is the last move of each camera in this process, so a capture
	// that was started with the camera's old account files its frame in the
	// new area (current).
	moved map[int32]redirect

	// beforePlace, in tests, runs between making a frame's day directory and
	// renaming the frame into it.
	beforePlace func()
}

// redirect is one camera's last move.
type redirect struct {
	from, to int32
	at       time.Time
}

// redirectFor is how long a move redirects captures keyed by the old
// account. A capture's key is as old as its lane's source list, which is read
// again on every tick, so an hour is far more than is needed; the bound only
// stops a very old move from misdirecting a frame after the camera's account
// was changed by another process.
const redirectFor = time.Hour

// camLock is the lock of one camera's directories.
func (s *Store) camLock(videoID int32) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cams == nil {
		s.cams = map[int32]*sync.Mutex{}
	}
	l := s.cams[videoID]
	if l == nil {
		l = &sync.Mutex{}
		s.cams[videoID] = l
	}
	return l
}

// noteMove records that a camera's frames were moved from one area to
// another. The caller holds the camera's lock.
func (s *Store) noteMove(videoID, from, to int32) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.moved == nil {
		s.moved = map[int32]redirect{}
	}
	s.moved[videoID] = redirect{from: from, to: to, at: time.Now()}
}

// current is where camera k's frames are written now: k itself, unless this
// process has since moved the camera out of k's area.
func (s *Store) current(k Key) Key {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r, ok := s.moved[k.VideoID]; ok && r.from == k.AccountID && time.Since(r.at) < redirectFor {
		k.AccountID = r.to
	}
	return k
}

// Key names one camera's frames: the camera, and the account whose area they
// are in. AccountID 0 is the public area (a camera with no account).
type Key struct {
	VideoID   int32
	AccountID int32
}

// KeyOf is the Key of a camera row: accountID is the row's nullable
// account_id.
func KeyOf(videoID int32, accountID *int32) Key {
	k := Key{VideoID: videoID}
	if accountID != nil {
		k.AccountID = *accountID
	}
	return k
}

func (k Key) valid() bool { return k.VideoID > 0 && k.AccountID >= 0 }

// camDir is the directory of one camera's frames. The path is built from the
// two integers and nothing else.
func (s *Store) camDir(k Key) string {
	id := strconv.Itoa(int(k.VideoID))
	if k.AccountID == 0 {
		return filepath.Join(s.Dir, id)
	}
	return filepath.Join(s.Dir, AccountsDir, strconv.Itoa(int(k.AccountID)), id)
}

// ResolveDir returns a writable archive directory, creating it if needed. It
// uses `configured` (env SNAPSHOTS_DIR, default /app/data/snapshots) when that
// can be created; otherwise ./snapshots for local dev where /app/data does not
// exist. Mirrors handler.ResolveUploadsDir.
func ResolveDir(configured string) string {
	if configured == "" {
		configured = "/app/data/snapshots"
	}
	if err := os.MkdirAll(configured, 0o755); err == nil {
		return configured
	}
	_ = os.MkdirAll("snapshots", 0o755)
	return "snapshots"
}

// Day returns the archive day that t falls in.
func Day(t time.Time) string { return t.In(Location).Format(DayLayout) }

// Today returns the current archive day.
func Today() string { return Day(time.Now()) }

// ParseDay validates a YYYY-MM-DD day string (a real calendar date).
func ParseDay(s string) (string, error) {
	t, err := time.ParseInLocation(DayLayout, s, Location)
	if err != nil || t.Format(DayLayout) != s {
		return "", ErrBadPath
	}
	return s, nil
}

// FramePath is where the still for camera k taken at t lives.
func (s *Store) FramePath(k Key, t time.Time) string {
	local := t.In(Location)
	return filepath.Join(s.camDir(k), local.Format(DayLayout), local.Format(FileLayout))
}

// Write stores a still for camera k at t and returns its path. The write is
// atomic (temp file + rename) so a reader never sees a half-written JPEG.
//
// The temp file is made in the staging directory, never in the day directory,
// so a day that is moved while the frame is being written cannot carry a
// half-written file away with it. Putting the frame in place takes the
// camera's lock, which every move of that camera takes too: the frame lands
// either before the move (and is moved with its day) or after it, in the
// camera's new area even though k still names the old one. If the directory
// is removed under it all the same (retention tidying an empty directory,
// another process), it is made again and the frame placed once more: one
// retry, then the error. No temp file is left behind either way.
func (s *Store) Write(k Key, t time.Time, jpeg []byte) (string, error) {
	if !k.valid() {
		return "", ErrBadPath
	}
	tmp, err := s.stage(jpeg)
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp) // gone already once it is renamed into place
	path, err := s.place(tmp, k, t)
	if errors.Is(err, os.ErrNotExist) {
		path, err = s.place(tmp, k, t)
	}
	if err != nil {
		return "", err
	}
	return path, nil
}

// place renames a staged frame to where camera k's frame for t belongs now.
func (s *Store) place(tmp string, k Key, t time.Time) (string, error) {
	l := s.camLock(k.VideoID)
	l.Lock()
	defer l.Unlock()
	path := s.FramePath(s.current(k), t)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	if s.beforePlace != nil {
		s.beforePlace()
	}
	if err := os.Rename(tmp, path); err != nil {
		return "", err
	}
	return path, nil
}

// StagingDir is the directory, under the root, where files are written
// before they are renamed into place. Its name is not a number, so no walk
// of the archive (this build's or an older one's) takes it for a camera.
const StagingDir = ".tmp"

// tempPrefix starts the name of every temp file the archive makes.
const tempPrefix = ".tmp-"

// staleTemp is how old a temp file must be before a move or a retention pass
// removes it. A write takes well under a second; a temp file this old was
// left by a process that died.
const staleTemp = 10 * time.Minute

// stage writes data to a new temp file in the staging directory and returns
// its path. On any failure the temp file is removed.
func (s *Store) stage(data []byte) (string, error) {
	dir := filepath.Join(s.Dir, StagingDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, tempPrefix+"*")
	if err != nil {
		return "", err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		_ = os.Remove(tmp.Name())
		return "", err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmp.Name())
		return "", err
	}
	return tmp.Name(), nil
}

// WriteThumb stores a resized copy at path (ThumbPath of a frame), atomically.
// It is staged like a frame, so no temp file is ever left in a day directory.
// It makes the thumbs directory but never the day: if the day has been moved
// away in the meantime the write fails, and the copy is made again the next
// time it is asked for.
func (s *Store) WriteThumb(path string, data []byte) error {
	tmp, err := s.stage(data)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	if err := os.Mkdir(filepath.Dir(path), 0o755); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return os.Rename(tmp, path)
}

// cleanStaleTemps removes the temp files in dir that are older than
// staleTemp as of now: what a process that died mid-write left behind (a
// build from before the staging directory wrote them next to the frames). It
// touches nothing else; a temp file is never a frame.
func cleanStaleTemps(dir string, now time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.Type().IsRegular() || !strings.HasPrefix(e.Name(), tempPrefix) {
			continue
		}
		if info, err := e.Info(); err == nil && now.Sub(info.ModTime()) > staleTemp {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

// ThumbsDir is the per-day directory holding resized copies of that day's
// frames, a sibling of the originals: {day}/thumbs/{HHMM}.w{width}.jpg.
const ThumbsDir = "thumbs"

// ThumbPath is where the width-w copy of the frame at framePath lives.
func ThumbPath(framePath string, w int) string {
	dir, file := filepath.Split(framePath)
	return filepath.Join(dir, ThumbsDir, strings.TrimSuffix(file, ".jpg")+".w"+strconv.Itoa(w)+".jpg")
}

// Days lists the days that hold at least one frame for camera k, newest first.
// A camera with no archive yields an empty (non-nil) slice.
//
// It stops at the first frame of each day rather than reading the day whole:
// a camera at one photo a minute has 1,440 frames (and as many thumbnails) a
// day, and years of those are over a million directory entries.
func (s *Store) Days(k Key) ([]string, error) {
	if !k.valid() {
		return nil, ErrBadPath
	}
	root := s.camDir(k)
	entries, err := os.ReadDir(root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []string{}, nil
		}
		return nil, err
	}
	days := []string{}
	for _, e := range entries {
		if !e.IsDir() || !dayName.MatchString(e.Name()) {
			continue
		}
		if ok, _ := hasFrame(filepath.Join(root, e.Name())); ok {
			days = append(days, e.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(days)))
	return days, nil
}

// daysBatch is how many directory entries hasFrame reads at a time.
const daysBatch = 16

// hasFrame reports whether a day directory holds at least one frame, reading
// it a few entries at a time and stopping at the first. read is how many
// entries it looked at (for the test). A directory that cannot be read has
// none.
func hasFrame(dayDir string) (found bool, read int) {
	d, err := os.Open(dayDir)
	if err != nil {
		return false, 0
	}
	defer d.Close()
	for {
		entries, err := d.ReadDir(daysBatch)
		for _, e := range entries {
			read++
			if e.Type().IsRegular() && fileName.MatchString(e.Name()) {
				return true, read
			}
		}
		if err != nil || len(entries) == 0 {
			return false, read
		}
	}
}

// Frames lists the frames for camera k on day, sorted by time. A day with no
// frames yields an empty (non-nil) slice; a malformed day is ErrBadPath. The
// URLs name the camera only, so they are the same in either area.
func (s *Store) Frames(k Key, day string) ([]Frame, error) {
	if _, err := ParseDay(day); err != nil {
		return nil, err
	}
	if !k.valid() {
		return nil, ErrBadPath
	}
	names, err := frameNamesIn(filepath.Join(s.camDir(k), day))
	if err != nil {
		return nil, err
	}
	id := strconv.Itoa(int(k.VideoID))
	frames := make([]Frame, 0, len(names))
	for _, n := range names {
		frames = append(frames, Frame{
			Time: n[:2] + ":" + n[2:4],
			URL:  URLPrefix + id + "/" + day + "/" + n,
		})
	}
	return frames, nil
}

// ModTime is when a frame's file was last written: one stat. ok is false
// for a frame that is not there (or a name that is not a frame's).
func (s *Store) ModTime(k Key, day, file string) (time.Time, bool) {
	p, err := s.Resolve(k, day, file)
	if err != nil {
		return time.Time{}, false
	}
	st, err := os.Stat(p)
	if err != nil || !st.Mode().IsRegular() {
		return time.Time{}, false
	}
	return st.ModTime(), true
}

// frameNamesIn returns the sorted frame file names ("HHMM.jpg") of a day
// directory, ignoring anything that is not a frame (temp files, stray
// entries).
func frameNamesIn(dayDir string) ([]string, error) {
	entries, err := os.ReadDir(dayDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []string{}, nil
		}
		return nil, err
	}
	names := []string{}
	for _, e := range entries {
		if e.Type().IsRegular() && fileName.MatchString(e.Name()) {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return names, nil
}

// ParseRel splits a request path "{video_id}/{YYYY-MM-DD}/{HHMM}.jpg" into the
// camera id, the day and the file name. Every component is matched against
// the exact shape the archive writes, so "..", absolute paths, encoded
// slashes and anything else is ErrBadPath. It touches no file: the caller
// looks the camera up and hands the parts to Resolve.
func ParseRel(rel string) (videoID int32, day, file string, err error) {
	parts := strings.Split(rel, "/")
	if len(parts) != 3 || !idName.MatchString(parts[0]) {
		return 0, "", "", ErrBadPath
	}
	id, err := strconv.ParseInt(parts[0], 10, 32)
	if err != nil || id <= 0 {
		return 0, "", "", ErrBadPath
	}
	if !fileName.MatchString(parts[2]) {
		return 0, "", "", ErrBadPath
	}
	if _, err := ParseDay(parts[1]); err != nil {
		return 0, "", "", ErrBadPath
	}
	return int32(id), parts[1], parts[2], nil
}

// Resolve maps one frame of camera k, day "YYYY-MM-DD" and file "HHMM.jpg",
// to a file under Dir. The camera and account parts of the path come from
// the Key's integers; day and file are matched against the exact shape the
// archive writes, so "..", absolute paths, slashes and anything else is
// ErrBadPath before the filesystem is touched.
func (s *Store) Resolve(k Key, day, file string) (string, error) {
	if !k.valid() || !fileName.MatchString(file) {
		return "", ErrBadPath
	}
	if _, err := ParseDay(day); err != nil {
		return "", ErrBadPath
	}
	return filepath.Join(s.camDir(k), day, file), nil
}
