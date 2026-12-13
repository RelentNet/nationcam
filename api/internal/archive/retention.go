package archive

import (
	"errors"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Retention windows. A day's frames are all kept for KeepAllDays; after that
// only the day's noon frame survives, and it is dropped after KeepNoonDays.
const (
	KeepAllDays  = 14
	KeepNoonDays = 365
)

// noonMinute is the target the surviving frame is measured against (12:00).
const noonMinute = 12 * 60

// Rule is a photo retention rule (DAN-586). The values are the ones
// internal/plans hands out and accounts.photo_retention stores.
type Rule string

const (
	// RuleStandard: every frame for KeepAllDays, then the noon frame until
	// the day is KeepNoonDays old. Every camera with no account, and every
	// account with no plan.
	RuleStandard Rule = "standard"
	// RuleProjectPlus1Y: every frame until one year after the project's end
	// date (or after the day itself, for frames taken later). With no end
	// date the project is still running and everything is kept.
	RuleProjectPlus1Y Rule = "project_plus_1y"
	// Rule3Y: every frame for three years, no thinning.
	Rule3Y Rule = "3y"
	// RulePermanent: every frame, for good.
	RulePermanent Rule = "permanent"
)

// Decision is what retention does with one day of one camera.
type Decision int

const (
	// KeepAll leaves the day untouched.
	KeepAll Decision = iota
	// KeepNoon keeps only the frame nearest 12:00.
	KeepNoon
	// DeleteDay removes the day.
	DeleteDay
)

// Decide says what rule does with the frames of `day` as of `today`. It is
// pure: no clock, no disk.
//
// today is read in the archive's zone. day and projectEnd are calendar dates
// and are read as written (their own year, month and day); projectEnd nil
// means no end date is set. A rule this build does not know keeps everything.
func Decide(rule Rule, day, today time.Time, projectEnd *time.Time) Decision {
	return decide(rule, day.Format(DayLayout), today, projectEnd)
}

// decide is Decide on a day directory's name. Days are compared as
// YYYY-MM-DD strings, exactly as Prune always has, so a directory whose name
// has the shape of a day but is not a real date sorts the way it used to.
func decide(rule Rule, day string, today time.Time, projectEnd *time.Time) Decision {
	today = today.In(Location)
	switch rule {
	case RuleStandard:
		switch {
		case day < today.AddDate(0, 0, -KeepNoonDays).Format(DayLayout):
			return DeleteDay
		case day < today.AddDate(0, 0, -KeepAllDays).Format(DayLayout):
			return KeepNoon
		}
		return KeepAll
	case Rule3Y:
		if day < today.AddDate(-3, 0, 0).Format(DayLayout) {
			return DeleteDay
		}
		return KeepAll
	case RuleProjectPlus1Y:
		if projectEnd == nil {
			return KeepAll
		}
		// The year runs from the later of the day and the end date.
		from, err := time.Parse(DayLayout, day)
		if err != nil {
			return KeepAll // not a real date: nothing to reason from
		}
		if end := projectEnd.Format(DayLayout); end > day {
			from, _ = time.Parse(DayLayout, end)
		}
		if today.Format(DayLayout) > from.AddDate(1, 0, 0).Format(DayLayout) {
			return DeleteDay
		}
		return KeepAll
	}
	return KeepAll
}

// Policy is the retention of one camera that belongs to an account.
type Policy struct {
	Rule Rule
	// ProjectEnd is the camera's project end date (its location's, else its
	// account's); nil when none is set. Only RuleProjectPlus1Y reads it.
	ProjectEnd *time.Time
}

// Policies is what one retention pass is told about the cameras.
//
// The zero value is "no camera belongs to an account": every camera gets
// RuleStandard, which is what Prune did before plans existed.
type Policies struct {
	// Cameras holds every camera that belongs to an account, by video id.
	// A camera not listed gets RuleStandard.
	Cameras map[int32]Policy
	// Hold lists cameras whose frames must not be touched in this pass: the
	// account-owned cameras as last known, when their policies could not be
	// read.
	Hold map[int32]bool
	// HoldAll leaves the whole archive untouched: the policies could not be
	// read and it is not known which cameras belong to an account.
	HoldAll bool
}

// PruneResult reports what one retention pass did.
type PruneResult struct {
	FramesDeleted int
	// DaysDeleted counts day directories removed.
	DaysDeleted int
	// DaysKept counts days left whole; DaysThinned days held to their noon
	// frame (whether or not this pass had anything to remove from them).
	DaysKept    int
	DaysThinned int
	// CamerasSkipped counts camera directories left untouched because their
	// policy was not known (Policies.Hold / HoldAll).
	CamerasSkipped int
	// UnknownRules counts cameras whose rule this build does not know; all
	// their frames are kept.
	UnknownRules int
}

// Prune applies retention to the whole tree as of now. Each camera directory
// is handled under its Policy (RuleStandard when it has none): a day is left
// whole, thinned to the frame closest to 12:00 local, or removed, as Decide
// says. Empty day and camera directories are removed. Errors on one entry are
// logged and never stop the pass.
func (s *Store) Prune(now time.Time, p Policies) PruneResult {
	var res PruneResult
	today := now.In(Location)

	cams, err := os.ReadDir(s.Dir)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			slog.Warn("archive prune: read root", "dir", s.Dir, "error", err)
		}
		return res
	}
	for _, cam := range cams {
		if !cam.IsDir() || !idName.MatchString(cam.Name()) {
			continue
		}
		// idName allows ten digits, which can exceed an int32; such a
		// directory is no camera's, and is handled as one with no account.
		id64, _ := strconv.ParseInt(cam.Name(), 10, 64)
		id := int32(id64)
		known := id64 <= math.MaxInt32
		if p.HoldAll || (known && p.Hold[id]) {
			res.CamerasSkipped++
			continue
		}
		policy := Policy{Rule: RuleStandard}
		if owned, ok := p.Cameras[id]; ok && known {
			policy = owned
		}
		switch policy.Rule {
		case RuleStandard, RuleProjectPlus1Y, Rule3Y, RulePermanent:
		default:
			res.UnknownRules++
		}
		camDir := filepath.Join(s.Dir, cam.Name())
		days, err := os.ReadDir(camDir)
		if err != nil {
			slog.Warn("archive prune: read camera", "dir", camDir, "error", err)
			continue
		}
		for _, day := range days {
			if !day.IsDir() || !dayName.MatchString(day.Name()) {
				continue
			}
			dayDir := filepath.Join(camDir, day.Name())
			switch decide(policy.Rule, day.Name(), today, policy.ProjectEnd) {
			case KeepAll:
				res.DaysKept++
			case DeleteDay:
				n, err := removeDay(dayDir)
				res.FramesDeleted += n
				if err != nil {
					slog.Warn("archive prune: remove day", "dir", dayDir, "error", err)
					continue
				}
				res.DaysDeleted++
			case KeepNoon:
				names, err := frameNamesIn(dayDir)
				if err != nil {
					slog.Warn("archive prune: read day", "dir", dayDir, "error", err)
					continue
				}
				keep := NoonFrame(names)
				for _, n := range names {
					if n == keep {
						continue
					}
					if err := os.Remove(filepath.Join(dayDir, n)); err != nil {
						slog.Warn("archive prune: remove frame", "file", n, "dir", dayDir, "error", err)
						continue
					}
					removeThumbs(dayDir, n)
					res.FramesDeleted++
				}
				if keep == "" {
					// Nothing to keep: only stray files, or nothing at all.
					_ = os.RemoveAll(filepath.Join(dayDir, ThumbsDir))
					if err := os.Remove(dayDir); err == nil {
						res.DaysDeleted++
					}
					continue
				}
				res.DaysThinned++
			}
		}
		// A camera whose archive has been emptied leaves no directory behind
		// (Remove fails harmlessly on a non-empty directory).
		_ = os.Remove(camDir)
	}
	return res
}

// NoonFrame picks, from a day's frame names ("HHMM.jpg"), the one closest to
// 12:00 local. Ties go to the earlier frame. "" when names has no frame.
func NoonFrame(names []string) string {
	best, bestDist := "", -1
	for _, n := range names {
		if !fileName.MatchString(n) {
			continue
		}
		h, _ := strconv.Atoi(n[:2])
		m, _ := strconv.Atoi(n[2:4])
		d := h*60 + m - noonMinute
		if d < 0 {
			d = -d
		}
		if bestDist < 0 || d < bestDist || (d == bestDist && n < best) {
			best, bestDist = n, d
		}
	}
	return best
}

// removeThumbs deletes every resized copy of the frame named n ("HHMM.jpg") in
// dayDir, and the thumbs directory once it is empty.
func removeThumbs(dayDir, n string) {
	dir := filepath.Join(dayDir, ThumbsDir)
	matches, _ := filepath.Glob(filepath.Join(dir, strings.TrimSuffix(n, ".jpg")+".w*.jpg"))
	for _, m := range matches {
		_ = os.Remove(m)
	}
	_ = os.Remove(dir) // fails harmlessly while other thumbs remain
}

// removeDay deletes a whole day directory, returning how many frames it held.
func removeDay(dir string) (int, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, e := range entries {
		if e.Type().IsRegular() && fileName.MatchString(e.Name()) {
			n++
		}
	}
	return n, os.RemoveAll(dir)
}
