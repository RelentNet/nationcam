package archive

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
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
				// Was s.frameNames(id, day): the same directory read, which
				// took the camera id before a Key existed.
				id, _ := strconv.Atoi(cam.Name())
				names, err := frameNamesIn(filepath.Join(s.Dir, strconv.Itoa(int(int32(id))), day.Name()))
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
// directory. Every camera is in the public area.
func seedArchive(t *testing.T) string {
	t.Helper()
	return seedArchiveIn(t, nil)
}

// seedArchiveIn is seedArchive with some cameras in an account's area:
// owners maps a camera ("1".."4") to its account.
func seedArchiveIn(t *testing.T, owners map[string]int) string {
	t.Helper()
	dir := t.TempDir()
	for _, cam := range []string{"1", "2", "3", "4"} {
		seedCamera(t, dir, camPath(cam, owners))
	}
	touch(t, dir, "notacam", ago(400), "1200.jpg")
	touch(t, dir, "9999999999", ago(400), "1200.jpg") // digits, but no camera's id
	return dir
}

// camPath is a camera's directory relative to the root.
func camPath(cam string, owners map[string]int) string {
	if a := owners[cam]; a != 0 {
		return "accounts/" + strconv.Itoa(a) + "/" + cam
	}
	return cam
}

var seedAges = []int{0, 1, 13, 14, 15, 16, 100, 364, 365, 366, 367, 400, 730, 1094, 1095, 1096, 1097, 1500}

func seedCamera(t *testing.T, dir, cam string) {
	t.Helper()
	for _, d := range seedAges {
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

// flat rewrites paths under accounts/{id}/ as public-area paths, and drops
// the accounts directories themselves, so a tree with account areas can be
// compared with the same cameras in the public area.
func flat(paths []string) []string {
	out := []string{}
	for _, p := range paths {
		parts := strings.Split(p, "/")
		if parts[0] == AccountsDir {
			if len(parts) < 3 {
				continue
			}
			p = strings.Join(parts[2:], "/")
		}
		out = append(out, p)
	}
	sort.Strings(out)
	return out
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
// pruned exactly as before plans and before the account areas: the old pass
// over the cameras in one flat tree and the new one over the same cameras in
// their areas leave the same files and directories and report the same
// counts.
func TestPruneWithoutPlanMatchesLegacy(t *testing.T) {
	type tc struct {
		owners map[string]int
		p      Policies
	}
	for name, c := range map[string]tc{
		"no policies at all": {},
		"cameras with an account and no plan": {
			owners: map[string]int{"1": 11, "2": 12}, // 3 and 4 have no account
			p: Policies{
				Accounts: map[int32]AccountPolicy{11: {Rule: RuleStandard}, 12: {Rule: RuleStandard, ProjectEnd: &pruneNow}},
				Cameras: map[int32]Policy{
					1: {AccountID: 11, Rule: RuleStandard},
					2: {AccountID: 12, Rule: RuleStandard, ProjectEnd: &pruneNow},
				},
			},
		},
	} {
		oldDir, newDir := seedArchive(t), seedArchiveIn(t, c.owners)
		before := tree(t, oldDir)
		oldFrames, oldDays := legacyPrune(&Store{Dir: oldDir}, pruneNow)
		res := (&Store{Dir: newDir}).Prune(pruneNow, c.p)

		if got, want := flat(tree(t, newDir)), tree(t, oldDir); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: files differ\n new %v\n old %v", name, got, want)
		}
		wantDirs := dirs(t, oldDir)
		sort.Strings(wantDirs)
		if got := flat(dirs(t, newDir)); !reflect.DeepEqual(got, wantDirs) {
			t.Errorf("%s: directories differ\n new %v\n old %v", name, got, wantDirs)
		}
		if res.FramesDeleted != oldFrames || res.DaysDeleted != oldDays {
			t.Errorf("%s: new pass removed %d frames / %d days, old %d / %d", name, res.FramesDeleted, res.DaysDeleted, oldFrames, oldDays)
		}
		if len(tree(t, oldDir)) >= len(before) || oldFrames == 0 {
			t.Fatalf("%s: the old pass removed nothing; the comparison proves nothing", name)
		}
		if res.CamerasSkipped != 0 || res.UnknownRules != 0 || res.OrphanAccounts != 0 {
			t.Errorf("%s: result = %+v", name, res)
		}
	}
}

// frameDays says which of a camera's days still hold all four frames, only
// the noon one, or nothing. cam is the camera's directory under dir.
func frameDays(t *testing.T, dir, cam string) (whole, noon, gone []int) {
	t.Helper()
	for _, d := range seedAges {
		names, err := frameNamesIn(filepath.Join(dir, filepath.FromSlash(cam), ago(d)))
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

// Each plan keeps exactly its row of the plan table, account area by account
// area, in one tree; the public area keeps the standard rule.
func TestPrunePerPlan(t *testing.T) {
	owners := map[string]int{"1": 11, "2": 12, "3": 13}
	dir := seedArchiveIn(t, owners)
	// pruneNow is 2026-09-26; three years back is 2023-09-26 = 1096 days.
	if got := pruneNow.AddDate(-3, 0, 0).Format(DayLayout); got != ago(1096) {
		t.Fatalf("three years ago = %s, want %s", got, ago(1096))
	}
	ended, _ := time.Parse(DayLayout, ago(400+365)) // project ended 400 days + 1 year ago
	policies := Policies{
		Accounts: map[int32]AccountPolicy{
			11: {Rule: RuleProjectPlus1Y}, // essential; the account itself has no end date
			12: {Rule: Rule3Y},            // pro
			13: {Rule: RulePermanent},     // premium
		},
		Cameras: map[int32]Policy{
			1: {AccountID: 11, Rule: RuleProjectPlus1Y, ProjectEnd: &ended}, // its location's project has ended
			2: {AccountID: 12, Rule: Rule3Y},
			3: {AccountID: 13, Rule: RulePermanent},
			// 4: no account → the public area → standard
		},
	}
	res := (&Store{Dir: dir}).Prune(pruneNow, policies)

	type kept struct{ whole, noon, gone []int }
	for cam, want := range map[string]kept{
		// end + 1 year is 400 days ago: days up to the end date go once that
		// day has passed; later frames each live a year from their own day
		// (365 days is exactly a year here, no leap day in between).
		"1": {whole: []int{0, 1, 13, 14, 15, 16, 100, 364, 365}, gone: []int{366, 367, 400, 730, 1094, 1095, 1096, 1097, 1500}},
		"2": {whole: []int{0, 1, 13, 14, 15, 16, 100, 364, 365, 366, 367, 400, 730, 1094, 1095, 1096}, gone: []int{1097, 1500}},
		"3": {whole: seedAges},
		"4": {whole: []int{0, 1, 13, 14}, noon: []int{15, 16, 100, 364, 365}, gone: []int{366, 367, 400, 730, 1094, 1095, 1096, 1097, 1500}},
	} {
		var got kept
		got.whole, got.noon, got.gone = frameDays(t, dir, camPath(cam, owners))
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
	if _, err := os.Stat(filepath.Join(dir, "accounts", "12", "2", ago(1096), "thumbs", "0000.w320.jpg")); err != nil {
		t.Errorf("thumb on a kept day: %v", err)
	}
	if res.FramesDeleted == 0 || res.DaysDeleted == 0 || res.DaysKept == 0 || res.DaysThinned != 5 {
		t.Errorf("result = %+v", res)
	}
	// A second pass removes nothing more.
	if again := (&Store{Dir: dir}).Prune(pruneNow, policies); again.FramesDeleted != 0 || again.DaysDeleted != 0 {
		t.Errorf("second pass removed %+v", again)
	}
}

// Retention goes by the account in the path. A camera directory in an
// account's area whose camera is gone (deleted, or left without an account,
// or now another account's and not yet moved) is pruned by that account's
// rule and the account's own end date; a directory whose account does not
// exist is kept whole and counted.
func TestPruneAccountAreas(t *testing.T) {
	dir := t.TempDir()
	for _, cam := range []string{"accounts/11/1", "accounts/11/7", "accounts/12/8", "accounts/99/5", "accounts/99/6"} {
		seedCamera(t, dir, cam)
	}
	touch(t, dir, "accounts/notanaccount/1", ago(400), "1200.jpg")
	touch(t, dir, "accounts/11/notacam", ago(400), "1200.jpg")
	touch(t, dir, "accounts", "stray.txt", "x")
	before := tree(t, dir)

	camEnd, _ := time.Parse(DayLayout, ago(400+365)) // camera 1's own project: over, a year and 400 days ago
	acctEnd, _ := time.Parse(DayLayout, ago(100+365))
	res := (&Store{Dir: dir}).Prune(pruneNow, Policies{
		Accounts: map[int32]AccountPolicy{
			11: {Rule: RuleProjectPlus1Y, ProjectEnd: &acctEnd},
			12: {Rule: RuleStandard},
		},
		Cameras: map[int32]Policy{
			1: {AccountID: 11, Rule: RuleProjectPlus1Y, ProjectEnd: &camEnd},
			// 7 was deleted: its directory in account 11's area remains.
			// 8 now belongs to account 13 (which keeps everything), but its
			// frames are still in account 12's area: 12's rule applies there.
			8: {AccountID: 13, Rule: RulePermanent},
		},
	})

	type kept struct{ whole, noon, gone []int }
	for cam, want := range map[string]kept{
		"accounts/11/1": {whole: []int{0, 1, 13, 14, 15, 16, 100, 364, 365}, gone: []int{366, 367, 400, 730, 1094, 1095, 1096, 1097, 1500}},
		// The account's end date: end + 1 year is 100 days ago.
		"accounts/11/7": {whole: []int{0, 1, 13, 14, 15, 16, 100, 364, 365}, gone: []int{366, 367, 400, 730, 1094, 1095, 1096, 1097, 1500}},
		"accounts/12/8": {whole: []int{0, 1, 13, 14}, noon: []int{15, 16, 100, 364, 365}, gone: []int{366, 367, 400, 730, 1094, 1095, 1096, 1097, 1500}},
		"accounts/99/5": {whole: seedAges},
		"accounts/99/6": {whole: seedAges},
	} {
		var got kept
		got.whole, got.noon, got.gone = frameDays(t, dir, cam)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s:\n got %+v\nwant %+v", cam, got, want)
		}
	}
	if res.OrphanAccounts != 1 {
		t.Errorf("OrphanAccounts = %d, want 1", res.OrphanAccounts)
	}
	// Nothing under the orphan, and nothing that is not a camera directory,
	// was touched.
	for _, f := range before {
		if strings.HasPrefix(f, "accounts/99/") || strings.HasPrefix(f, "accounts/not") || strings.HasPrefix(f, "accounts/11/notacam/") || strings.HasPrefix(f, "accounts/stray") {
			if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(f))); err != nil {
				t.Errorf("%s should have been left alone: %v", f, err)
			}
		}
	}

	// The zero Policies knows no account: every account directory is an
	// orphan and nothing under accounts/ changes.
	dir = seedArchiveIn(t, map[string]int{"1": 11, "2": 12})
	var want []string
	for _, f := range tree(t, dir) {
		if strings.HasPrefix(f, "accounts/") {
			want = append(want, f)
		}
	}
	res = (&Store{Dir: dir}).Prune(pruneNow, Policies{})
	var got []string
	for _, f := range tree(t, dir) {
		if strings.HasPrefix(f, "accounts/") {
			got = append(got, f)
		}
	}
	if !reflect.DeepEqual(got, want) || res.OrphanAccounts != 2 {
		t.Errorf("zero Policies: %d files under accounts/ of %d, result %+v", len(got), len(want), res)
	}
}

// Essential with no end date keeps everything; a rule this build does not
// know keeps everything and is counted.
func TestPruneKeepsEverything(t *testing.T) {
	dir := seedArchiveIn(t, map[string]int{"1": 11, "2": 12, "3": 13, "4": 14})
	before := tree(t, dir)
	res := (&Store{Dir: dir}).Prune(pruneNow, Policies{
		Accounts: map[int32]AccountPolicy{11: {Rule: RuleProjectPlus1Y}, 12: {Rule: RulePermanent}, 13: {Rule: Rule("unknown")}, 14: {Rule: Rule("")}},
		Cameras:  map[int32]Policy{1: {AccountID: 11}, 2: {AccountID: 12}, 3: {AccountID: 13}, 4: {AccountID: 14}},
	})
	owned := func(all []string) (out []string) {
		for _, f := range all {
			if strings.HasPrefix(f, "accounts/") {
				out = append(out, f)
			}
		}
		return
	}
	if kept, want := owned(tree(t, dir)), owned(before); !reflect.DeepEqual(kept, want) || len(want) == 0 {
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
	res := (&Store{Dir: dir}).Prune(pruneNow, Policies{Hold: map[int32]bool{1: true, 2: true}})
	if got := tree(t, dir); !reflect.DeepEqual(got, want) {
		t.Errorf("held cameras 1 and 2 should be untouched and the rest pruned as before:\n got %d files\nwant %d", len(got), len(want))
	}
	if res.CamerasSkipped != 2 {
		t.Errorf("CamerasSkipped = %d, want 2", res.CamerasSkipped)
	}

	// An account camera's frames that are still in the public area (not yet
	// moved, or left behind by a collision) are never thinned there, whatever
	// its account's rule.
	dir = seedArchive(t)
	res = (&Store{Dir: dir}).Prune(pruneNow, Policies{
		Accounts: map[int32]AccountPolicy{11: {Rule: RuleStandard}},
		Cameras:  map[int32]Policy{1: {AccountID: 11, Rule: RuleStandard}, 2: {AccountID: 11, Rule: RuleStandard}},
	})
	if got := tree(t, dir); !reflect.DeepEqual(got, want) {
		t.Errorf("account cameras' frames in the public area should be untouched:\n got %d files\nwant %d", len(got), len(want))
	}
	if res.CamerasSkipped != 2 {
		t.Errorf("CamerasSkipped = %d, want 2", res.CamerasSkipped)
	}

	all := seedArchiveIn(t, map[string]int{"3": 13})
	before = tree(t, all)
	res = (&Store{Dir: all}).Prune(pruneNow, Policies{HoldAll: true, Accounts: map[int32]AccountPolicy{13: {Rule: RuleStandard}}})
	if got := tree(t, all); !reflect.DeepEqual(got, before) {
		t.Errorf("HoldAll changed the tree")
	}
	if res.FramesDeleted != 0 || res.DaysDeleted != 0 || res.CamerasSkipped != 5 {
		t.Errorf("HoldAll result = %+v", res)
	}

	// HoldAccounts: nothing under accounts/ changes even though the account
	// is known and its rule would thin it; the public area is pruned.
	acct := seedArchiveIn(t, map[string]int{"3": 13})
	before = tree(t, acct)
	res = (&Store{Dir: acct}).Prune(pruneNow, Policies{HoldAccounts: true, Accounts: map[int32]AccountPolicy{13: {Rule: RuleStandard}}})
	for _, f := range before {
		if strings.HasPrefix(f, "accounts/") {
			if _, err := os.Stat(filepath.Join(acct, filepath.FromSlash(f))); err != nil {
				t.Errorf("HoldAccounts: %s is gone", f)
			}
		}
	}
	if res.FramesDeleted == 0 || res.CamerasSkipped != 1 {
		t.Errorf("HoldAccounts result = %+v (the public area should still be pruned)", res)
	}
}

// When the policies cannot be read, no account-owned camera loses a frame
// and none is moved; cameras with no account are pruned as always.
func TestPruneOnceFailedPolicyRead(t *testing.T) {
	dir, ref := seedArchive(t), seedArchive(t)
	before := tree(t, dir)
	legacyPrune(&Store{Dir: ref}, pruneNow)
	standard := tree(t, ref)

	fail := false
	j := &Job{Store: &Store{Dir: dir}, Policies: func(context.Context) (Policies, error) {
		if fail {
			return Policies{}, errors.New("database is down")
		}
		// Cameras 1 and 2 belong to accounts that keep everything.
		return Policies{
			Accounts: map[int32]AccountPolicy{11: {Rule: RulePermanent}, 12: {Rule: RuleProjectPlus1Y}},
			Cameras:  map[int32]Policy{1: {AccountID: 11, Rule: RulePermanent}, 2: {AccountID: 12, Rule: RuleProjectPlus1Y}},
		}, nil
	}}

	// The process has only just started and the read fails: it is not known
	// which cameras belong to an account, so nothing at all is deleted or
	// moved.
	fail = true
	if res := j.ReconcileOnce(context.Background()); res != (MoveResult{}) {
		t.Fatalf("reconcile with no owners read = %+v", res)
	}
	if res := j.PruneOnce(context.Background(), pruneNow); res.FramesDeleted != 0 || res.DaysDeleted != 0 || res.CamerasSkipped != 5 {
		t.Fatalf("first pass with no policies = %+v", res)
	}
	if got := tree(t, dir); !reflect.DeepEqual(got, before) {
		t.Fatal("a pass with no policies ever read deleted or moved something")
	}

	// A read that works: 1 and 2 go to their accounts' areas and keep
	// everything, 3 and 4 get the standard rule where they are.
	fail = false
	j.PruneOnce(context.Background(), pruneNow)
	area := map[string]string{"1": "accounts/11/1/", "2": "accounts/12/2/"}
	var want []string
	for _, f := range before {
		cam, rest, _ := strings.Cut(f, "/")
		if prefix, ok := area[cam]; ok {
			if strings.HasPrefix(rest, "junk/") {
				want = append(want, f) // not a day: Reconcile leaves it where it is
			} else {
				want = append(want, prefix+rest)
			}
		}
	}
	for _, f := range standard {
		if cam, _, _ := strings.Cut(f, "/"); area[cam] == "" {
			want = append(want, f)
		}
	}
	sort.Strings(want)
	if got := tree(t, dir); !reflect.DeepEqual(got, want) {
		t.Fatalf("after a good read: %d files, want %d\n got %v\nwant %v", len(got), len(want), got, want)
	}

	// New old frames arrive for an owned camera (in its account's area and,
	// as a rolled-back build would write them, in the public area) and for
	// an unowned one, then the read fails: everything of the owned camera is
	// held where it is, the unowned one is pruned.
	for _, cam := range []string{"accounts/11/1", "1", "3"} {
		touch(t, dir, cam, ago(600), "0900.jpg")
		touch(t, dir, cam, ago(50), "0900.jpg")
		touch(t, dir, cam, ago(50), "1200.jpg")
	}
	fail = true
	res := j.PruneOnce(context.Background(), pruneNow)
	if res.CamerasSkipped != 4 { // flat 1 and 2 (what is left of them), accounts/11/1, accounts/12/2
		t.Errorf("CamerasSkipped = %d, want 4", res.CamerasSkipped)
	}
	for _, f := range []string{
		"1/" + ago(600) + "/0900.jpg", "1/" + ago(50) + "/0900.jpg", "1/" + ago(50) + "/1200.jpg",
		"accounts/11/1/" + ago(600) + "/0900.jpg", "accounts/11/1/" + ago(50) + "/0900.jpg", "accounts/11/1/" + ago(50) + "/1200.jpg",
		"3/" + ago(50) + "/1200.jpg",
	} {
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

// Rollback safety (DAN-585): the build from before the account areas, run
// over a tree that has them, prunes the public area by its 14-day rule and
// leaves accounts/ exactly as it is. legacyPrune is that build's pass.
func TestLegacyPruneLeavesAccountAreasAlone(t *testing.T) {
	dir := seedArchiveIn(t, map[string]int{"1": 11, "2": 12})
	seedCamera(t, dir, "accounts/99/5") // a deleted account's area
	var before []string
	for _, f := range tree(t, dir) {
		if strings.HasPrefix(f, "accounts/") {
			before = append(before, f)
		}
	}
	beforeDirs := dirs(t, filepath.Join(dir, "accounts"))

	frames, days := legacyPrune(&Store{Dir: dir}, pruneNow)
	if frames == 0 || days == 0 {
		t.Fatal("the old pass removed nothing from the public area; the test proves nothing")
	}
	var after []string
	for _, f := range tree(t, dir) {
		if strings.HasPrefix(f, "accounts/") {
			after = append(after, f)
		}
	}
	if !reflect.DeepEqual(after, before) || len(before) == 0 {
		t.Errorf("the old pass changed accounts/: %d files, was %d", len(after), len(before))
	}
	if got := dirs(t, filepath.Join(dir, "accounts")); !reflect.DeepEqual(got, beforeDirs) {
		t.Errorf("the old pass changed the directories under accounts/")
	}
	// And its own cameras are pruned as they always were.
	ref := seedArchive(t)
	legacyPrune(&Store{Dir: ref}, pruneNow)
	for _, cam := range []string{"3/", "4/"} {
		var got, want []string
		for _, f := range tree(t, dir) {
			if strings.HasPrefix(f, cam) {
				got = append(got, f)
			}
		}
		for _, f := range tree(t, ref) {
			if strings.HasPrefix(f, cam) {
				want = append(want, f)
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("camera %s pruned differently beside accounts/", cam)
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

// Billing (DAN-627). A frozen account's area is kept whole, however old its
// frames; an ended account's is thinned by the standard rule. The public
// area beside them is pruned as always.
func TestPruneFrozenAndEnded(t *testing.T) {
	owners := map[string]int{"1": 11, "2": 12}
	dir, ref := seedArchiveIn(t, owners), seedArchive(t)
	before := tree(t, dir)
	legacyPrune(&Store{Dir: ref}, pruneNow)
	standard := tree(t, ref)

	policies := Policies{
		Accounts: map[int32]AccountPolicy{11: {Rule: RuleHold}, 12: {Rule: RuleStandard}},
		Cameras:  map[int32]Policy{1: {AccountID: 11, Rule: RuleHold}, 2: {AccountID: 12, Rule: RuleStandard}},
	}
	res := (&Store{Dir: dir}).Prune(pruneNow, policies)
	if res.UnknownRules != 0 {
		t.Errorf("hold was counted as a rule the archive does not know: %+v", res)
	}

	// Frozen: every frame of every age, thumbs and all.
	whole, noon, gone := frameDays(t, dir, "accounts/11/1")
	if !reflect.DeepEqual(whole, seedAges) || noon != nil || gone != nil {
		t.Errorf("frozen account: whole %v, thinned %v, gone %v", whole, noon, gone)
	}
	var frozenBefore, frozenAfter []string
	for _, f := range before {
		if strings.HasPrefix(f, "accounts/11/") {
			frozenBefore = append(frozenBefore, f)
		}
	}
	for _, f := range tree(t, dir) {
		if strings.HasPrefix(f, "accounts/11/") {
			frozenAfter = append(frozenAfter, f)
		}
	}
	if !reflect.DeepEqual(frozenAfter, frozenBefore) {
		t.Errorf("the frozen account's area changed: %d files, was %d", len(frozenAfter), len(frozenBefore))
	}

	// Ended: the standard rule, exactly as a camera with no account.
	whole, noon, gone = frameDays(t, dir, "accounts/12/2")
	if !reflect.DeepEqual(whole, []int{0, 1, 13, 14}) || !reflect.DeepEqual(noon, []int{15, 16, 100, 364, 365}) || len(gone) != 9 {
		t.Errorf("ended account: whole %v, thinned %v, gone %v", whole, noon, gone)
	}
	var endedGot, endedWant []string
	for _, f := range tree(t, dir) {
		if rest, ok := strings.CutPrefix(f, "accounts/12/2/"); ok {
			endedGot = append(endedGot, rest)
		}
	}
	for _, f := range standard {
		if rest, ok := strings.CutPrefix(f, "2/"); ok {
			endedWant = append(endedWant, rest)
		}
	}
	if !reflect.DeepEqual(endedGot, endedWant) {
		t.Errorf("an ended account is not pruned like the standard rule: %d files, want %d", len(endedGot), len(endedWant))
	}

	// hold decides KeepAll for any day, with or without a project end.
	old := pruneNow.AddDate(-30, 0, 0)
	if Decide(RuleHold, old, pruneNow, nil) != KeepAll || Decide(RuleHold, old, pruneNow, &old) != KeepAll {
		t.Error("hold deleted a day")
	}
}

// When the read that carries the billing state fails, nothing of any
// account's is deleted: not a frozen account's photos, not an ended one's.
// (The billing columns are read in the same queries as the rule, so there is
// no pass that knows the rule but not the state.)
func TestPruneFailedBillingReadDeletesNothing(t *testing.T) {
	owners := map[string]int{"1": 11, "2": 12}
	dir := seedArchiveIn(t, owners)
	fail := false
	j := &Job{Store: &Store{Dir: dir}, Policies: func(context.Context) (Policies, error) {
		if fail {
			return Policies{}, errors.New("database is down")
		}
		return Policies{
			Accounts: map[int32]AccountPolicy{11: {Rule: RuleHold}, 12: {Rule: RuleHold}},
			Cameras:  map[int32]Policy{1: {AccountID: 11, Rule: RuleHold}, 2: {AccountID: 12, Rule: RuleHold}},
		}, nil
	}}
	j.PruneOnce(context.Background(), pruneNow) // both frozen: held
	accountFiles := func() (out []string) {
		for _, f := range tree(t, dir) {
			if strings.HasPrefix(f, "accounts/") {
				out = append(out, f)
			}
		}
		return
	}
	held := accountFiles()
	if len(held) == 0 {
		t.Fatal("no account files seeded")
	}
	fail = true
	res := j.PruneOnce(context.Background(), pruneNow)
	if got := accountFiles(); !reflect.DeepEqual(got, held) {
		t.Fatalf("a pass with no billing state deleted %d of an account's files", len(held)-len(got))
	}
	if res.CamerasSkipped < 2 {
		t.Errorf("result = %+v, want the account cameras skipped", res)
	}
}
