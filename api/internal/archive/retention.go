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
	// RuleHold: every frame, while an account is frozen for non-payment
	// (DAN-627, plans.RetentionHold). Never stored; it is what plans.Resolve
	// answers for a frozen account, so a lapse deletes nothing until the
	// billing job has written the account off as ended.
	RuleHold Rule = "hold"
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
	case RuleHold, RulePermanent:
		return KeepAll
	}
	return KeepAll
}

// Policy is the retention of one camera that belongs to an account.
type Policy struct {
	// AccountID is the account the camera belongs to.
	AccountID int32
	// Rule is that account's rule.
	Rule Rule
	// ProjectEnd is the camera's project end date (its location's, else its
	// account's); nil when none is set. Only RuleProjectPlus1Y reads it.
	ProjectEnd *time.Time
}

// AccountPolicy is the retention of one account's area.
type AccountPolicy struct {
	Rule Rule
	// ProjectEnd is the account's own end date. It applies to a directory in
	// the account's area whose camera is not the account's any more (deleted,
	// or left without an account); a camera that is still the account's uses
	// its own Policy.ProjectEnd.
	ProjectEnd *time.Time
}

// Policies is what one retention pass is told about the cameras and accounts.
//
// The zero value is "no camera belongs to an account and no account exists":
// every camera in the public area gets RuleStandard, which is what Prune did
// before plans existed, and every directory under accounts/ is an orphan and
// is kept.
type Policies struct {
	// Cameras holds every camera that belongs to an account, by video id.
	Cameras map[int32]Policy
	// Accounts holds every account that exists, by id.
	Accounts map[int32]AccountPolicy
	// Hold lists cameras whose frames in the public area must not be touched
	// in this pass: the account-owned cameras as last known, when the
	// policies could not be read.
	Hold map[int32]bool
	// HoldAccounts leaves everything under accounts/ untouched: the policies
	// could not be read.
	HoldAccounts bool
	// HoldAll leaves the whole archive untouched: the policies could not be
	// read and it is not known which cameras belong to an account.
	HoldAll bool
}

// Owners is the camera → account map Reconcile takes.
func (p Policies) Owners() map[int32]int32 {
	out := make(map[int32]int32, len(p.Cameras))
	for id, c := range p.Cameras {
		if c.AccountID > 0 {
			out[id] = c.AccountID
		}
	}
	return out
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
	// policy was not known (Policies.Hold / HoldAll / HoldAccounts), or
	// because they are an account camera's frames still in the public area
	// (Reconcile moves those; retention never thins them there).
	CamerasSkipped int
	// UnknownRules counts cameras whose rule this build does not know; all
	// their frames are kept.
	UnknownRules int
	// OrphanAccounts counts directories under accounts/ whose account does
	// not exist. They are kept whole.
	OrphanAccounts int
}

// Prune applies retention to the whole tree as of now.
//
// The public area (the all-digit directories of the root) always gets
// RuleStandard. Each account's area (accounts/{account_id}) gets that
// account's rule, for every camera directory in it, whichever account the
// camera belongs to today: retention goes by the account in the path. A
// directory under accounts/ whose account does not exist is kept and counted.
//
// A day is left whole, thinned to the frame closest to 12:00 local, or
// removed, as Decide says. Empty day and camera directories are removed.
// Errors on one entry are logged and never stop the pass.
//
// It holds the area lock, so it never runs while a Relocate or a Reconcile
// does: its tidying of empty directories cannot remove one a move has just
// made. p must be current, as for Reconcile; the job reads it inside
// Exclusive.
func (s *Store) Prune(now time.Time, p Policies) (res PruneResult) {
	s.Exclusive(func(x Exclusive) { res = x.Prune(now, p) })
	return res
}

// Prune is Store.Prune for a caller that already holds the area lock.
func (x Exclusive) Prune(now time.Time, p Policies) PruneResult {
	s := x.s
	var res PruneResult
	today := now.In(Location)

	// Temp files left in the staging directory by a process that died.
	cleanStaleTemps(filepath.Join(s.Dir, StagingDir), time.Now())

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
		if _, owned := p.Cameras[id]; owned && known {
			// An account camera's frames that are still here: Reconcile has
			// not moved them yet, or could not (a collision). They are not
			// the public area's to thin.
			res.CamerasSkipped++
			continue
		}
		s.pruneCamera(filepath.Join(s.Dir, cam.Name()), RuleStandard, nil, today, &res)
	}

	accountsRoot := filepath.Join(s.Dir, AccountsDir)
	accounts := idDirs(accountsRoot)
	if p.HoldAll || p.HoldAccounts {
		for _, a := range accounts {
			res.CamerasSkipped += len(idDirs(filepath.Join(accountsRoot, strconv.Itoa(int(a)))))
		}
		return res
	}
	for _, a := range accounts {
		policy, ok := p.Accounts[a]
		if !ok {
			res.OrphanAccounts++
			continue
		}
		switch policy.Rule {
		case RuleStandard, RuleProjectPlus1Y, Rule3Y, RulePermanent, RuleHold:
		default:
			res.UnknownRules++
		}
		accountDir := filepath.Join(accountsRoot, strconv.Itoa(int(a)))
		for _, id := range idDirs(accountDir) {
			end := policy.ProjectEnd
			if cam, ok := p.Cameras[id]; ok && cam.AccountID == a {
				end = cam.ProjectEnd
			}
			s.pruneCamera(filepath.Join(accountDir, strconv.Itoa(int(id))), policy.Rule, end, today, &res)
		}
	}
	return res
}

// pruneCamera applies one rule to one camera directory.
func (s *Store) pruneCamera(camDir string, rule Rule, projectEnd *time.Time, today time.Time, res *PruneResult) {
	days, err := os.ReadDir(camDir)
	if err != nil {
		slog.Warn("archive prune: read camera", "dir", camDir, "error", err)
		return
	}
	// Temp files are judged by the real clock (their modification time),
	// whatever "today" the pass was asked to prune as of.
	wall := time.Now()
	recent := today.AddDate(0, 0, -1).Format(DayLayout)
	for _, day := range days {
		if !day.IsDir() || !dayName.MatchString(day.Name()) {
			continue
		}
		dayDir := filepath.Join(camDir, day.Name())
		switch decide(rule, day.Name(), today, projectEnd) {
		case KeepAll:
			res.DaysKept++
			// Only the last two days are looked into: an older day is not
			// being written to, and reading every kept day of every camera
			// each hour would cost far more than a stray temp file does.
			if day.Name() >= recent {
				cleanStaleTemps(dayDir, wall)
				cleanStaleTemps(filepath.Join(dayDir, ThumbsDir), wall)
			}
		case DeleteDay:
			n, err := removeDay(dayDir)
			res.FramesDeleted += n
			if err != nil {
				slog.Warn("archive prune: remove day", "dir", dayDir, "error", err)
				continue
			}
			res.DaysDeleted++
		case KeepNoon:
			cleanStaleTemps(dayDir, wall)
			cleanStaleTemps(filepath.Join(dayDir, ThumbsDir), wall)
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
