package archive

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"testing"
	"time"
)

// legacyPrune is Store.Prune exactly as it was before plans (DAN-586), kept
// here so the tests can show the new pass leaves the same tree for every
// camera that has no plan.
func legacyPrune(s *Store, now time.Time) (framesDeleted, daysDeleted int) {
	today := now.In(Location)
	keepAllFrom := today.AddDate(0, 0, -KeepAllDays).Format(DayLayout)
	keepNoonFrom := today.AddDate(0, 0, -KeepNoonDays).Format(DayLayout)

	cams, err := os.ReadDir(s.Dir)
	if err != nil {
		return
	}
	for _, cam := range cams {
		if !cam.IsDir() || !idName.MatchString(cam.Name()) {
			continue
		}
		camDir := filepath.Join(s.Dir, cam.Name())
		days, err := os.ReadDir(camDir)
		if err != nil {
			continue
		}
		for _, day := range days {
			if !day.IsDir() || !dayName.MatchString(day.Name()) {
				continue
			}
			dayDir := filepath.Join(camDir, day.Name())
			switch {
			case day.Name() < keepNoonFrom:
				n, err := removeDay(dayDir)
				framesDeleted += n
				if err != nil {
					continue
				}
				daysDeleted++
			case day.Name() < keepAllFrom:
				id, _ := strconv.Atoi(cam.Name())
				names, err := s.frameNames(int32(id), day.Name())
				if err != nil {
					continue
				}
				keep := NoonFrame(names)
				for _, n := range names {
					if n == keep {
						continue
					}
					if err := os.Remove(filepath.Join(dayDir, n)); err != nil {
						continue
					}
					removeThumbs(dayDir, n)
					framesDeleted++
				}
				if keep == "" {
					_ = os.RemoveAll(filepath.Join(dayDir, ThumbsDir))
					if err := os.Remove(dayDir); err == nil {
						daysDeleted++
					}
				}
			}
		}
		_ = os.Remove(camDir)
	}
	return
}

// dirs lists every directory under dir, sorted, so two trees can be compared
// down to the empty directories a pass leaves or removes.
func dirs(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && p != dir {
			rel, _ := filepath.Rel(dir, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

var pruneNow = time.Date(2026, 9, 26, 10, 0, 0, 0, Location)

func ago(days int) string { return pruneNow.AddDate(0, 0, -days).Format(DayLayout) }

// seedArchive fills a root with cameras 1 to 4 holding the same frames, at
// every age the rules turn on, plus thumbs, stray files and a non-camera
// directory.
func seedArchive(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, cam := range []string{"1", "2", "3", "4"} {
		for _, d := range []int{0, 1, 13, 14, 15, 16, 100, 364, 365, 366, 367, 400, 730, 1094, 1095, 1096, 1097, 1500} {
			for _, f := range []string{"0000.jpg", "1145.jpg", "1230.jpg", "2345.jpg"} {
				touch(t, dir, cam, ago(d), f)
			}
			touch(t, dir, cam, ago(d), "thumbs/0000.w320.jpg")
			touch(t, dir, cam, ago(d), "thumbs/1145.w320.jpg")
		}
		touch(t, dir, cam, ago(20), ".tmp-abc")      // a day with no frame: stray file only
		touch(t, dir, cam, ago(500), "notes.txt")    // an old day with no frame
		touch(t, dir, cam, "2026-13-45", "1200.jpg") // day-shaped, not a date
		touch(t, dir, cam, "junk", "1200.jpg")
		if err := os.MkdirAll(filepath.Join(dir, cam, ago(30)), 0o755); err != nil { // empty day
			t.Fatal(err)
		}
	}
	touch(t, dir, "notacam", ago(400), "1200.jpg")
	touch(t, dir, "9999999999", ago(400), "1200.jpg") // digits, but no camera's id
	return dir
}

func TestDecide(t *testing.T) {
	today := time.Date(2026, 9, 26, 10, 0, 0, 0, Location)
	d := func(s string) time.Time {
		v, err := time.Parse(DayLayout, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	end := func(s string) *time.Time { v := d(s); return &v }
	daysAgo := func(n int) time.Time { return d(today.AddDate(0, 0, -n).Format(DayLayout)) }

	for _, tc := range []struct {
		name string
		rule Rule
		day  time.Time
		end  *time.Time
		want Decision
	}{
		// standard: 14 days whole, then noon to 365 days.
		{"standard today", RuleStandard, daysAgo(0), nil, KeepAll},
		{"standard 13 days", RuleStandard, daysAgo(13), nil, KeepAll},
		{"standard 14 days", RuleStandard, daysAgo(14), nil, KeepAll},
		{"standard 15 days", RuleStandard, daysAgo(15), nil, KeepNoon},
		{"standard 364 days", RuleStandard, daysAgo(364), nil, KeepNoon},
		{"standard 365 days", RuleStandard, daysAgo(365), nil, KeepNoon},
		{"standard 366 days", RuleStandard, daysAgo(366), nil, DeleteDay},
		{"standard ignores an end date", RuleStandard, daysAgo(15), end("2030-01-01"), KeepNoon},
		{"standard, a day in the future", RuleStandard, d("2027-01-01"), nil, KeepAll},

		// 3y: everything for three years, no thinning.
		{"3y 15 days", Rule3Y, daysAgo(15), nil, KeepAll},
		{"3y 366 days", Rule3Y, daysAgo(366), nil, KeepAll},
		{"3y one day inside", Rule3Y, d("2023-09-27"), nil, KeepAll},
		{"3y exactly three years", Rule3Y, d("2023-09-26"), nil, KeepAll},
		{"3y one day past", Rule3Y, d("2023-09-25"), nil, DeleteDay},
		{"3y long past", Rule3Y, d("2019-01-01"), nil, DeleteDay},
		{"3y ignores an end date", Rule3Y, d("2023-09-25"), end("2026-09-01"), DeleteDay},

		// project_plus_1y: everything until one year after the end date.
		{"project, no end date, old", RuleProjectPlus1Y, d("2015-01-01"), nil, KeepAll},
		{"project, no end date, new", RuleProjectPlus1Y, daysAgo(0), nil, KeepAll},
		{"project, end in the future", RuleProjectPlus1Y, d("2015-01-01"), end("2027-01-01"), KeepAll},
		{"project, end 1 year less a day ago", RuleProjectPlus1Y, d("2024-01-01"), end("2025-09-27"), KeepAll},
		{"project, end exactly 1 year ago", RuleProjectPlus1Y, d("2024-01-01"), end("2025-09-26"), KeepAll},
		{"project, end 1 year and a day ago", RuleProjectPlus1Y, d("2024-01-01"), end("2025-09-25"), DeleteDay},
		{"project, the end day itself", RuleProjectPlus1Y, d("2025-09-25"), end("2025-09-25"), DeleteDay},
		// A frame taken after the end date lives one year from its own day.
		{"project, after the end, 1 year less a day", RuleProjectPlus1Y, d("2025-09-27"), end("2024-01-01"), KeepAll},
		{"project, after the end, exactly 1 year", RuleProjectPlus1Y, d("2025-09-26"), end("2024-01-01"), KeepAll},
		{"project, after the end, 1 year and a day", RuleProjectPlus1Y, d("2025-09-25"), end("2024-01-01"), DeleteDay},
		{"project, after the end, recent", RuleProjectPlus1Y, daysAgo(15), end("2020-01-01"), KeepAll},

		// permanent, and a rule this build does not know: everything.
		{"permanent, old", RulePermanent, d("2001-01-01"), nil, KeepAll},
		{"permanent ignores an end date", RulePermanent, d("2001-01-01"), end("2002-01-01"), KeepAll},
		{"unknown rule", Rule("10y"), d("2001-01-01"), end("2002-01-01"), KeepAll},
		{"empty rule", Rule(""), d("2001-01-01"), nil, KeepAll},
	} {
		if got := Decide(tc.rule, tc.day, today, tc.end); got != tc.want {
			t.Errorf("%s: Decide = %d, want %d", tc.name, got, tc.want)
		}
	}

	// today is read in the archive's zone: 03:00 UTC on the 27th is still the
	// 26th in Chicago.
	utc := time.Date(2026, 9, 27, 3, 0, 0, 0, time.UTC)
	if got := Decide(RuleStandard, daysAgo(14), utc, nil); got != KeepAll {
		t.Errorf("standard at 03:00 UTC = %d, want KeepAll", got)
	}
	// A date's zone does not move it: midnight UTC (what the database driver
	// returns for a DATE) and midnight Chicago are the same calendar day.
	chicago := time.Date(2025, 9, 26, 0, 0, 0, 0, Location)
	if got := Decide(RuleProjectPlus1Y, d("2024-01-01"), today, &chicago); got != KeepAll {
		t.Errorf("project end in Chicago time = %d, want KeepAll", got)
	}
}

// A camera with no account, and a camera whose account has no plan, are
// pruned exactly as before plans: the old pass and the new one, run over the
// same tree, leave the same files and directories and report the same counts.
func TestPruneWithoutPlanMatchesLegacy(t *testing.T) {
	for name, p := range map[string]Policies{
		"no policies at all": {},
		"cameras with an account and no plan": {Cameras: map[int32]Policy{
			1: {Rule: RuleStandard},
			2: {Rule: RuleStandard, ProjectEnd: &pruneNow},
			// 3 and 4 have no account: not listed.
		}},
	} {
		oldDir, newDir := seedArchive(t), seedArchive(t)
		before := tree(t, oldDir)
		oldFrames, oldDays := legacyPrune(&Store{Dir: oldDir}, pruneNow)
		res := (&Store{Dir: newDir}).Prune(pruneNow, p)

		if got, want := tree(t, newDir), tree(t, oldDir); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: files differ\n new %v\n old %v", name, got, want)
		}
		if got, want := dirs(t, newDir), dirs(t, oldDir); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: directories differ\n new %v\n old %v", name, got, want)
		}
		if res.FramesDeleted != oldFrames || res.DaysDeleted != oldDays {
			t.Errorf("%s: new pass removed %d frames / %d days, old %d / %d", name, res.FramesDeleted, res.DaysDeleted, oldFrames, oldDays)
		}
		if len(tree(t, oldDir)) >= len(before) || oldFrames == 0 {
			t.Fatalf("%s: the old pass removed nothing; the comparison proves nothing", name)
		}
		if res.CamerasSkipped != 0 || res.UnknownRules != 0 {
			t.Errorf("%s: result = %+v", name, res)
		}
	}
}

// frameDays says which of a camera's days still hold all four frames, only
// the noon one, or nothing.
func frameDays(t *testing.T, dir, cam string) (whole, noon, gone []int) {
	t.Helper()
	for _, d := range []int{0, 1, 13, 14, 15, 16, 100, 364, 365, 366, 367, 400, 730, 1094, 1095, 1096, 1097, 1500} {
		names, err := frameNamesIn(filepath.Join(dir, cam, ago(d)))
		if err != nil {
			t.Fatal(err)
		}
		switch {
		case len(names) == 4:
			whole = append(whole, d)
		case len(names) == 1 && names[0] == "1145.jpg":
			noon = append(noon, d)
		case len(names) == 0:
			gone = append(gone, d)
		default:
			t.Fatalf("camera %s, %d days ago: frames = %v", cam, d, names)
		}
	}
	return
}

// Each plan keeps exactly its row of the plan table, camera by camera, in
// one tree.
func TestPrunePerPlan(t *testing.T) {
	dir := seedArchive(t)
	// pruneNow is 2026-09-26; three years back is 2023-09-26 = 1096 days.
	if got := pruneNow.AddDate(-3, 0, 0).Format(DayLayout); got != ago(1096) {
		t.Fatalf("three years ago = %s, want %s", got, ago(1096))
	}
	ended, _ := time.Parse(DayLayout, ago(400+365)) // project ended 400 days + 1 year ago
	res := (&Store{Dir: dir}).Prune(pruneNow, Policies{Cameras: map[int32]Policy{
		1: {Rule: RuleProjectPlus1Y, ProjectEnd: &ended}, // essential, ended
		2: {Rule: Rule3Y},                                // pro
		3: {Rule: RulePermanent},                         // premium
		// 4: no account → standard
	}})

	type kept struct{ whole, noon, gone []int }
	for cam, want := range map[string]kept{
		// end + 1 year is 400 days ago: days up to the end date go once that
		// day has passed; later frames each live a year from their own day
		// (365 days is exactly a year here, no leap day in between).
		"1": {whole: []int{0, 1, 13, 14, 15, 16, 100, 364, 365}, gone: []int{366, 367, 400, 730, 1094, 1095, 1096, 1097, 1500}},
		"2": {whole: []int{0, 1, 13, 14, 15, 16, 100, 364, 365, 366, 367, 400, 730, 1094, 1095, 1096}, gone: []int{1097, 1500}},
		"3": {whole: []int{0, 1, 13, 14, 15, 16, 100, 364, 365, 366, 367, 400, 730, 1094, 1095, 1096, 1097, 1500}},
		"4": {whole: []int{0, 1, 13, 14}, noon: []int{15, 16, 100, 364, 365}, gone: []int{366, 367, 400, 730, 1094, 1095, 1096, 1097, 1500}},
	} {
		var got kept
		got.whole, got.noon, got.gone = frameDays(t, dir, cam)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("camera %s:\n got %+v\nwant %+v", cam, got, want)
		}
	}
	// Thumbs go with their frames and stay with the ones kept.
	if _, err := os.Stat(filepath.Join(dir, "4", ago(15), "thumbs", "0000.w320.jpg")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("thumb of a thinned frame survived: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "4", ago(15), "thumbs", "1145.w320.jpg")); err != nil {
		t.Errorf("thumb of the noon frame: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "2", ago(1096), "thumbs", "0000.w320.jpg")); err != nil {
		t.Errorf("thumb on a kept day: %v", err)
	}
	if res.FramesDeleted == 0 || res.DaysDeleted == 0 || res.DaysKept == 0 || res.DaysThinned != 5 {
		t.Errorf("result = %+v", res)
	}
	// A second pass removes nothing more.
	if again := (&Store{Dir: dir}).Prune(pruneNow, Policies{Cameras: map[int32]Policy{
		1: {Rule: RuleProjectPlus1Y, ProjectEnd: &ended}, 2: {Rule: Rule3Y}, 3: {Rule: RulePermanent},
	}}); again.FramesDeleted != 0 || again.DaysDeleted != 0 {
		t.Errorf("second pass removed %+v", again)
	}
}

// Essential with no end date keeps everything; a rule this build does not
// know keeps everything and is counted.
func TestPruneKeepsEverything(t *testing.T) {
	dir := seedArchive(t)
	before := tree(t, dir)
	res := (&Store{Dir: dir}).Prune(pruneNow, Policies{Cameras: map[int32]Policy{
		1: {Rule: RuleProjectPlus1Y}, 2: {Rule: RulePermanent}, 3: {Rule: Rule("unknown")}, 4: {Rule: Rule("")},
	}})
	var kept []string
	for _, f := range tree(t, dir) {
		if f[0] >= '1' && f[0] <= '4' && f[1] == '/' {
			kept = append(kept, f)
		}
	}
	var want []string
	for _, f := range before {
		if f[0] >= '1' && f[0] <= '4' && f[1] == '/' {
			want = append(want, f)
		}
	}
	if !reflect.DeepEqual(kept, want) {
		t.Errorf("files of cameras 1-4 changed: %d left of %d", len(kept), len(want))
	}
	if res.UnknownRules != 2 {
		t.Errorf("UnknownRules = %d, want 2", res.UnknownRules)
	}
}

// Held cameras are not touched at all; the rest are pruned as standard.
func TestPruneHold(t *testing.T) {
	dir, ref := seedArchive(t), seedArchive(t)
	before := tree(t, dir)
	legacyPrune(&Store{Dir: ref}, pruneNow)
	after := tree(t, ref)

	res := (&Store{Dir: dir}).Prune(pruneNow, Policies{Hold: map[int32]bool{1: true, 2: true}})
	held := func(f string) bool { return f[:2] == "1/" || f[:2] == "2/" }
	var want []string
	for _, f := range before {
		if held(f) {
			want = append(want, f)
		}
	}
	for _, f := range after {
		if !held(f) {
			want = append(want, f)
		}
	}
	sort.Strings(want)
	if got := tree(t, dir); !reflect.DeepEqual(got, want) {
		t.Errorf("held cameras 1 and 2 should be untouched and the rest pruned as before:\n got %d files\nwant %d", len(got), len(want))
	}
	if res.CamerasSkipped != 2 {
		t.Errorf("CamerasSkipped = %d, want 2", res.CamerasSkipped)
	}

	all := seedArchive(t)
	before = tree(t, all)
	res = (&Store{Dir: all}).Prune(pruneNow, Policies{HoldAll: true})
	if got := tree(t, all); !reflect.DeepEqual(got, before) {
		t.Errorf("HoldAll changed the tree")
	}
	if res.FramesDeleted != 0 || res.DaysDeleted != 0 || res.CamerasSkipped != 5 {
		t.Errorf("HoldAll result = %+v", res)
	}
}

// When the policies cannot be read, no account-owned camera loses a frame;
// cameras with no account are pruned as always.
func TestPruneOnceFailedPolicyRead(t *testing.T) {
	dir, ref := seedArchive(t), seedArchive(t)
	before := tree(t, dir)
	legacyPrune(&Store{Dir: ref}, pruneNow)
	standard := tree(t, ref)

	fail := false
	j := &Job{Store: &Store{Dir: dir}, Policies: func(context.Context) (map[int32]Policy, error) {
		if fail {
			return nil, errors.New("database is down")
		}
		// Cameras 1 and 2 belong to accounts that keep everything.
		return map[int32]Policy{1: {Rule: RulePermanent}, 2: {Rule: RuleProjectPlus1Y}}, nil
	}}

	// The process has only just started and the read fails: it is not known
	// which cameras belong to an account, so nothing at all is deleted.
	fail = true
	if res := j.PruneOnce(context.Background(), pruneNow); res.FramesDeleted != 0 || res.DaysDeleted != 0 || res.CamerasSkipped != 5 {
		t.Fatalf("first pass with no policies = %+v", res)
	}
	if got := tree(t, dir); !reflect.DeepEqual(got, before) {
		t.Fatal("a pass with no policies ever read deleted something")
	}

	// A read that works: 1 and 2 keep everything, 3 and 4 get the standard rule.
	fail = false
	j.PruneOnce(context.Background(), pruneNow)
	owned := func(f string) bool { return f[:2] == "1/" || f[:2] == "2/" }
	var want []string
	for _, f := range before {
		if owned(f) {
			want = append(want, f)
		}
	}
	for _, f := range standard {
		if !owned(f) {
			want = append(want, f)
		}
	}
	sort.Strings(want)
	if got := tree(t, dir); !reflect.DeepEqual(got, want) {
		t.Fatalf("after a good read: %d files, want %d", len(got), len(want))
	}

	// New old frames arrive for an owned camera and an unowned one, then the
	// read fails: the owned camera is held, the unowned one is pruned.
	for _, cam := range []string{"1", "3"} {
		touch(t, dir, cam, ago(600), "0900.jpg")
		touch(t, dir, cam, ago(50), "0900.jpg")
		touch(t, dir, cam, ago(50), "1200.jpg")
	}
	fail = true
	res := j.PruneOnce(context.Background(), pruneNow)
	if res.CamerasSkipped != 2 {
		t.Errorf("CamerasSkipped = %d, want 2", res.CamerasSkipped)
	}
	for _, f := range []string{"1/" + ago(600) + "/0900.jpg", "1/" + ago(50) + "/0900.jpg", "1/" + ago(50) + "/1200.jpg", "3/" + ago(50) + "/1200.jpg"} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(f))); err != nil {
			t.Errorf("%s should have survived: %v", f, err)
		}
	}
	for _, f := range []string{"3/" + ago(600) + "/0900.jpg", "3/" + ago(50) + "/0900.jpg"} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(f))); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s should have been pruned as standard: %v", f, err)
		}
	}
}

// With no Policies func the job prunes everything as standard, as before.
func TestPruneOnceWithoutPolicies(t *testing.T) {
	dir, ref := seedArchive(t), seedArchive(t)
	legacyPrune(&Store{Dir: ref}, pruneNow)
	(&Job{Store: &Store{Dir: dir}}).PruneOnce(context.Background(), pruneNow)
	if got, want := tree(t, dir), tree(t, ref); !reflect.DeepEqual(got, want) {
		t.Errorf("job without policies: %d files, legacy %d", len(got), len(want))
	}
}
