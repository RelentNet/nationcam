package archive

import (
	"errors"
	"io/fs"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Moving a camera's frames between areas (DAN-585).
//
// The one rule: nothing here ever deletes or overwrites a photo. A move is a
// rename on one volume. Where the source and the destination both hold the
// same frame, the destination's is kept, the source's is left where it is,
// and the pair is counted as a collision for the caller to report. The only
// things removed are directories that the move has emptied.
//
// A move may be cut short (a crash, a full disk, a concurrent capture): it is
// safe to run again, and Reconcile does exactly that.

// MoveResult counts what a move did.
type MoveResult struct {
	// Cameras that had at least one day or frame moved.
	Cameras int
	// DaysMoved are days renamed whole; DaysMerged are days that existed on
	// both sides and were merged frame by frame.
	DaysMoved  int
	DaysMerged int
	// FramesMoved counts frames moved one by one, inside merged days.
	FramesMoved int
	// Collisions are frames found on both sides: the destination's is kept
	// and the source's is left in place.
	Collisions int
	// Failed counts directories or files that could not be moved; the next
	// Reconcile tries them again.
	Failed int
}

func (r *MoveResult) add(o MoveResult) {
	r.Cameras += o.Cameras
	r.DaysMoved += o.DaysMoved
	r.DaysMerged += o.DaysMerged
	r.FramesMoved += o.FramesMoved
	r.Collisions += o.Collisions
	r.Failed += o.Failed
}

func (r MoveResult) moved() bool { return r.DaysMoved+r.DaysMerged+r.FramesMoved > 0 }

// Relocate moves camera videoID's frames from account `from`'s area to
// account `to`'s (0 is the public area), thumbnails with their frames. A
// camera with nothing in `from` is not an error. The error, if any, is the
// first thing that could not be moved; what did move stays moved, and the
// next Reconcile finishes the rest.
//
// It waits for a reconcile or retention pass that is running (the area
// lock), so neither can undo it or remove a directory it has just made.
func (s *Store) Relocate(videoID, from, to int32) (MoveResult, error) {
	src, dst := Key{VideoID: videoID, AccountID: from}, Key{VideoID: videoID, AccountID: to}
	if !src.valid() || !dst.valid() {
		return MoveResult{}, ErrBadPath
	}
	if from == to {
		return MoveResult{}, nil
	}
	s.area.Lock()
	defer s.area.Unlock()
	return s.moveCam(videoID, from, to)
}

// moveCam moves one camera between two areas, holding the camera's lock so
// that no capture of it puts a frame in place meanwhile, and records the move
// for captures that still carry the old account. The caller holds area.
func (s *Store) moveCam(videoID, from, to int32) (MoveResult, error) {
	l := s.camLock(videoID)
	l.Lock()
	defer l.Unlock()
	s.noteMove(videoID, from, to)
	return moveCamera(s.camDir(Key{VideoID: videoID, AccountID: from}), s.camDir(Key{VideoID: videoID, AccountID: to}))
}

// MoveCamera is what a handler calls once it has committed a camera's change
// of account: the camera's frames go to account `to`'s area, from its old
// account's (`from`, the row's account_id before the change) or from the
// public area when it had none. The database change stands whatever happens
// here: a move that could not be finished is logged and finished by the next
// reconcile, which runs before every retention pass. A nil Store does
// nothing.
func (s *Store) MoveCamera(videoID int32, from *int32, to int32) {
	if s == nil {
		return
	}
	old := KeyOf(videoID, from).AccountID
	res, err := s.Relocate(videoID, old, to)
	if err != nil {
		slog.Warn("archive: a moved camera's frames could not all be moved to its new account's area; the next archive reconcile finishes it",
			"camera_id", videoID, "from_account", old, "to_account", to, "error", err)
	}
	if res.Collisions > 0 {
		slog.Warn("archive: a moved camera has frames in both its old and its new account's area; the new area's are served, the old ones were left where they are",
			"camera_id", videoID, "from_account", old, "to_account", to, "collisions", res.Collisions)
	}
}

// Exclusive is the archive while nothing else can move or delete its
// directories: Store.Exclusive hands one to its function.
type Exclusive struct{ s *Store }

// Exclusive runs fn while holding the area lock: no Relocate, Reconcile or
// Prune of another caller runs until fn returns.
//
// The job reads who owns each camera inside fn and then reconciles and prunes
// with what it read. A Relocate follows the commit of the change it is for, so
// one that finished before fn began is already in what fn reads, and one that
// comes later waits until fn is done: a reconcile can never put frames back
// where an owner map from before a move says they belong, and retention never
// judges frames by a policy from before they were moved. Capture does not
// take this lock.
func (s *Store) Exclusive(fn func(Exclusive)) {
	s.area.Lock()
	defer s.area.Unlock()
	fn(Exclusive{s})
}

// Reconcile puts every camera's frames where its owner says they belong.
// owners maps each camera that belongs to an account to that account; a
// camera not in it has no account (or no longer exists) and is left alone.
//
//   - A camera in the public area that has an account is moved to its
//     account's area: the frames from before the areas existed, the ones a
//     rolled-back build wrote, and a move that was cut short.
//   - A camera in an account's area that now belongs to another account is
//     moved there: a staff move whose rename did not finish.
//   - A camera in an account's area that has no account now (the account was
//     deleted, or the camera was) stays where it is. Moving it to the public
//     area would hand paid-for photos to the 14-day rule.
//
// Nothing is deleted. It is cheap when there is nothing to do: one directory
// read of the root and one of each account's area.
//
// owners must have been read while the area lock was held (inside the same
// Exclusive call), or a Relocate may have run since and this would undo it.
func (x Exclusive) Reconcile(owners map[int32]int32) MoveResult {
	s := x.s
	var res MoveResult
	move := func(id int32, from, to int32) {
		r, err := s.moveCam(id, from, to)
		if err != nil {
			slog.Warn("archive reconcile: move camera", "video_id", id, "from_account", from, "to_account", to, "error", err)
		}
		res.add(r)
	}

	for _, id := range idDirs(s.Dir) {
		if to := owners[id]; to > 0 {
			move(id, 0, to)
		}
	}
	accountsRoot := filepath.Join(s.Dir, AccountsDir)
	for _, account := range idDirs(accountsRoot) {
		for _, id := range idDirs(filepath.Join(accountsRoot, strconv.Itoa(int(account)))) {
			if to := owners[id]; to > 0 && to != account {
				move(id, account, to)
			}
		}
	}
	return res
}

// Reconcile is Exclusive.Reconcile on its own. owners must be current: no
// camera may have changed account since they were read. The job, which
// cannot promise that, reads them inside Exclusive instead.
func (s *Store) Reconcile(owners map[int32]int32) (res MoveResult) {
	s.Exclusive(func(x Exclusive) { res = x.Reconcile(owners) })
	return res
}

// idDirs lists the directories in dir whose name is a positive int32, as
// numbers. A directory that cannot be read has none.
func idDirs(dir string) []int32 {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			slog.Warn("archive: read directory", "dir", dir, "error", err)
		}
		return nil
	}
	var ids []int32
	for _, e := range entries {
		if !e.IsDir() || !idName.MatchString(e.Name()) {
			continue
		}
		id, err := strconv.ParseInt(e.Name(), 10, 64)
		if err != nil || id > math.MaxInt32 {
			continue
		}
		ids = append(ids, int32(id))
	}
	return ids
}

// moveCamera moves one camera directory into another, day by day.
func moveCamera(src, dst string) (MoveResult, error) {
	var res MoveResult
	days, err := os.ReadDir(src)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return res, nil
		}
		return res, err
	}
	var first error
	made := false
	for _, d := range days {
		if !d.IsDir() || !dayName.MatchString(d.Name()) {
			continue
		}
		if !made {
			if err := os.MkdirAll(dst, 0o755); err != nil {
				res.Failed++
				return res, err
			}
			made = true
		}
		if err := moveDay(filepath.Join(src, d.Name()), filepath.Join(dst, d.Name()), &res); err != nil && first == nil {
			first = err
		}
	}
	if res.moved() {
		res.Cameras = 1
	}
	// Leaves nothing behind when everything moved; fails harmlessly while a
	// collision, a stray file or a failed day is still in there.
	_ = os.Remove(src)
	return res, first
}

// moveDay moves one day directory. A day the destination does not have is
// renamed whole (its thumbnails go with it); a day it does have is merged
// frame by frame.
func moveDay(src, dst string, res *MoveResult) error {
	if _, err := os.Lstat(dst); errors.Is(err, os.ErrNotExist) {
		// Rename refuses to replace a directory that has anything in it, so
		// a day a capture has just started on the other side is never lost:
		// the rename fails and the day is merged below.
		err := os.Rename(src, dst)
		if errors.Is(err, os.ErrNotExist) {
			// Either the day is gone (an earlier pass moved it) or the
			// destination's camera directory is (something tidied it away
			// as empty after it was made). Only the first is "nothing to
			// do"; for the second the directory is made again and the
			// rename tried once more.
			if _, serr := os.Lstat(src); errors.Is(serr, os.ErrNotExist) {
				return nil
			}
			if merr := os.MkdirAll(filepath.Dir(dst), 0o755); merr != nil {
				res.Failed++
				return merr
			}
			if err = os.Rename(src, dst); errors.Is(err, os.ErrNotExist) {
				res.Failed++
				return err
			}
		}
		if err == nil {
			res.DaysMoved++
			return nil
		}
		// Anything else: the day appeared on the other side; merge it.
	}

	// Temp files a dead process left next to the frames would keep the
	// emptied day directory from being removed.
	now := time.Now()
	cleanStaleTemps(src, now)
	cleanStaleTemps(filepath.Join(src, ThumbsDir), now)

	names, err := frameNamesIn(src)
	if err != nil {
		res.Failed++
		return err
	}
	res.DaysMerged++
	var first error
	for _, n := range names {
		exists, err := moveFile(filepath.Join(src, n), filepath.Join(dst, n))
		switch {
		case err != nil:
			res.Failed++
			if first == nil {
				first = err
			}
		case exists:
			res.Collisions++
		default:
			res.FramesMoved++
		}
	}

	// Thumbnails follow their frame. One whose frame is still here (a
	// collision, or a frame that failed to move) stays with it.
	srcThumbs, dstThumbs := filepath.Join(src, ThumbsDir), filepath.Join(dst, ThumbsDir)
	if thumbs, err := os.ReadDir(srcThumbs); err == nil {
		for _, t := range thumbs {
			frame, ok := thumbFrame(t.Name())
			if !ok || !t.Type().IsRegular() {
				continue
			}
			if _, err := os.Lstat(filepath.Join(src, frame)); err == nil {
				continue
			}
			if err := os.MkdirAll(dstThumbs, 0o755); err != nil {
				break
			}
			// A thumbnail the destination already has is left where it is.
			_, _ = moveFile(filepath.Join(srcThumbs, t.Name()), filepath.Join(dstThumbs, t.Name()))
		}
		_ = os.Remove(srcThumbs)
	}
	_ = os.Remove(src)
	return first
}

// thumbFrame maps a thumbnail's name ("HHMM.w320.jpg") to its frame's
// ("HHMM.jpg").
func thumbFrame(name string) (string, bool) {
	stem, rest, ok := strings.Cut(name, ".w")
	if !ok || !strings.HasSuffix(rest, ".jpg") {
		return "", false
	}
	frame := stem + ".jpg"
	return frame, fileName.MatchString(frame)
}

// moveFile moves src to dst without ever replacing dst. exists is true when
// dst was already there and src was left alone.
//
// The move is a hard link under the new name followed by removing the old
// one: unlike rename, link fails when dst exists, so a file written to dst
// at the same moment cannot be overwritten. The photo's bytes are never
// copied, and at no point is there no name for them.
func moveFile(src, dst string) (exists bool, err error) {
	err = os.Link(src, dst)
	switch {
	case err == nil:
		return false, os.Remove(src)
	case errors.Is(err, fs.ErrExist):
		// The two names may be the same file: an earlier move was cut short
		// between the link and the remove. Dropping the old name loses
		// nothing.
		a, errA := os.Lstat(src)
		b, errB := os.Lstat(dst)
		if errA == nil && errB == nil && os.SameFile(a, b) {
			return false, os.Remove(src)
		}
		return true, nil
	case errors.Is(err, fs.ErrNotExist):
		if _, serr := os.Lstat(src); errors.Is(serr, fs.ErrNotExist) {
			return false, nil // already moved
		}
		return false, err
	}
	// A filesystem without hard links: check, then rename.
	if _, serr := os.Lstat(dst); serr == nil {
		return true, nil
	}
	return false, os.Rename(src, dst)
}
