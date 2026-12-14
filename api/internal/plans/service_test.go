package plans

import (
	"fmt"
	"testing"
	"time"
)

var resolveNow = time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)

func sp(s string) *string { return &s }

func tp(t time.Time) *time.Time { return &t }

// what a row of the state table promises.
type want struct {
	state     string
	privateOn bool
	// spec: "plan" = exactly For(true, plan, override); "none" = For(true,
	// nil, nil); "hold" = nothing paid, every photo kept.
	spec string
	warn bool
}

// expected is the state table of the design, written out by hand rather than
// derived, so the test does not repeat the code it checks.
//
// heldUntilLately: an "active" override that has run out less than the grace
// ago. Time under such an override does not count against the grace, which
// runs in full from the override's end (DAN-627 review, finding 1).
func expected(status, override string, overrideLive, heldUntilLately bool, grace string) want {
	if overrideLive {
		switch override {
		case OverrideActive:
			return want{StatusActive, true, "plan", false}
		case OverrideFrozen:
			return want{StatusFrozen, false, "hold", false}
		}
	}
	switch status {
	case "", StatusExempt:
		return want{StatusExempt, true, "plan", false}
	case StatusActive:
		return want{StatusActive, true, "plan", false}
	case StatusPastDue:
		if (grace == "at" || grace == "after") && !heldUntilLately {
			return want{StatusFrozen, false, "hold", false}
		}
		return want{StatusPastDue, true, "plan", true}
	case StatusUnpaid:
		return want{StatusUnpaid, false, "none", false}
	case StatusFrozen:
		return want{StatusFrozen, false, "hold", false}
	case StatusEnded:
		return want{StatusEnded, false, "none", false}
	}
	panic("no row for " + status)
}

// Every status x override (none, live with no end, live with an end, expired)
// x grace (none, before, at, after) x plan (none, each plan, an override rule,
// an unknown plan).
func TestResolveTable(t *testing.T) {
	statuses := []string{"", StatusExempt, StatusUnpaid, StatusActive, StatusPastDue, StatusFrozen, StatusEnded}
	type ov struct {
		name, mode string
		until      *time.Time
		live       bool
	}
	overrides := []ov{{name: "none"}}
	for _, mode := range []string{OverrideActive, OverrideFrozen} {
		overrides = append(overrides,
			ov{mode + " for good", mode, nil, true},
			ov{mode + " until later", mode, tp(resolveNow.Add(time.Second)), true},
			ov{mode + " ending now", mode, tp(resolveNow), false},
			ov{mode + " expired", mode, tp(resolveNow.Add(-time.Hour)), false},
		)
	}
	graces := map[string]*time.Time{
		"none": nil, "before": tp(resolveNow.Add(time.Second)), "at": tp(resolveNow), "after": tp(resolveNow.Add(-time.Second)),
	}
	type pl struct {
		name           string
		plan, override *string
	}
	plansToTry := []pl{
		{"no plan", nil, nil}, {"essential", sp(Essential), nil}, {"pro", sp(Pro), nil}, {"premium", sp(Premium), nil},
		{"pro kept 3y->permanent", sp(Pro), sp(RetentionPermanent)}, {"no plan, 3y", nil, sp(Retention3Y)},
		{"a plan a newer build stored", sp("enterprise"), nil},
	}
	n := 0
	for _, status := range statuses {
		for _, o := range overrides {
			for graceName, grace := range graces {
				for _, p := range plansToTry {
					n++
					name := fmt.Sprintf("%q/%s/grace %s/%s", status, o.name, graceName, p.name)
					got := Resolve(Account{HasAccount: true, Plan: p.plan, RetentionOverride: p.override,
						Status: status, GraceEndsAt: grace, Override: o.mode, OverrideUntil: o.until}, resolveNow)
					w := expected(status, o.mode, o.live, o.mode == OverrideActive && !o.live, graceName)
					if got.State != w.state || got.PrivateOn != w.privateOn || (got.Warn != "") != w.warn {
						t.Errorf("%s: state %q private %v warn %q, want %q %v warn=%v", name, got.State, got.PrivateOn, got.Warn, w.state, w.privateOn, w.warn)
					}
					switch w.spec {
					case "plan":
						if full := For(true, p.plan, p.override); got.Spec != full {
							t.Errorf("%s: spec %+v, want the plan's %+v", name, got.Spec, full)
						}
					case "none":
						if none := For(true, nil, nil); got.Spec != none || got.Spec.Retention != RetentionStandard {
							t.Errorf("%s: spec %+v, want no plan %+v", name, got.Spec, none)
						}
					case "hold":
						if got.Spec.Paid || got.Spec.Retention != RetentionHold || got.Spec.FastestCaptureMinutes != StandardCaptureMinutes {
							t.Errorf("%s: spec %+v, want nothing paid and every photo held", name, got.Spec)
						}
					}
					// Private viewing is on exactly when the account gets its plan.
					if got.PrivateOn != (w.spec == "plan") {
						t.Errorf("%s: PrivateOn %v with spec %s", name, got.PrivateOn, w.spec)
					}
				}
			}
		}
	}
	if n != 7*9*4*7 {
		t.Fatalf("ran %d cases", n)
	}
}

// A camera with no account, and an account billing has never touched, get
// exactly what For gave before billing existed, whatever else is passed.
func TestResolveLeavesExistingAccountsAlone(t *testing.T) {
	past := tp(resolveNow.Add(-time.Hour))
	for _, a := range []Account{
		{},
		{Status: StatusFrozen, Override: OverrideFrozen, Plan: sp(Pro)},
		{Status: StatusEnded, GraceEndsAt: past},
	} {
		got := Resolve(a, resolveNow)
		if got.Spec != For(false, nil, nil) || !got.PrivateOn || got.State != StatusExempt || got.Warn != "" {
			t.Errorf("no account, %+v: %+v", a, got)
		}
	}
	for _, p := range []struct{ plan, override *string }{
		{nil, nil}, {sp(Essential), nil}, {sp(Pro), nil}, {sp(Premium), nil}, {sp(Pro), sp(RetentionStandard)},
		{sp("enterprise"), nil}, {sp(Pro), sp("forever")},
	} {
		for _, status := range []string{"", StatusExempt} {
			// Dates left behind by an earlier state change nothing.
			got := Resolve(Account{HasAccount: true, Plan: p.plan, RetentionOverride: p.override, Status: status, GraceEndsAt: past}, resolveNow)
			if got.Spec != For(true, p.plan, p.override) || !got.PrivateOn || got.Warn != "" {
				t.Errorf("exempt %v/%v: %+v", p.plan, p.override, got)
			}
		}
	}
}

func TestResolveEdges(t *testing.T) {
	// A status a newer build stored: served, and nothing is deleted.
	got := Resolve(Account{HasAccount: true, Plan: sp(Pro), Status: "suspended"}, resolveNow)
	if got.State != StateUnknown || !got.PrivateOn || got.Spec.Retention != RetentionUnknown || !got.Spec.Paid {
		t.Errorf("unknown status: %+v", got)
	}
	// An override a newer build stored is not applied.
	got = Resolve(Account{HasAccount: true, Plan: sp(Pro), Status: StatusFrozen, Override: "paused"}, resolveNow)
	if got.State != StatusFrozen || got.PrivateOn {
		t.Errorf("unknown override: %+v", got)
	}
	// The warning names the day.
	got = Resolve(Account{HasAccount: true, Status: StatusPastDue, GraceEndsAt: tp(resolveNow.AddDate(0, 0, 2))}, resolveNow)
	if got.Warn != "payment is overdue; private cameras stop on 2027-03-03" {
		t.Errorf("warn = %q", got.Warn)
	}
	// Time held active by staff does not count against the grace: it runs in
	// full from the end of an override that has run out, and not a day more.
	held := Account{HasAccount: true, Plan: sp(Pro), Status: StatusPastDue, GraceEndsAt: tp(resolveNow.AddDate(0, 0, -30)),
		Override: OverrideActive, OverrideUntil: tp(resolveNow.AddDate(0, 0, -GraceDays).Add(time.Second))}
	if got = Resolve(held, resolveNow); got.State != StatusPastDue || !got.PrivateOn || got.Warn != "payment is overdue; private cameras stop on 2027-03-01" {
		t.Errorf("a grace restarted by an override that ended 14 days less a second ago: %+v", got)
	}
	held.OverrideUntil = tp(resolveNow.AddDate(0, 0, -GraceDays))
	if got = Resolve(held, resolveNow); got.State != StatusFrozen || got.PrivateOn {
		t.Errorf("14 days after the override ended: %+v", got)
	}
	// A later stored grace date still wins, and a frozen override restarts nothing.
	held.GraceEndsAt = tp(resolveNow.Add(time.Hour))
	if got = Resolve(held, resolveNow); got.State != StatusPastDue {
		t.Errorf("stored grace later than the restarted one: %+v", got)
	}
	held.GraceEndsAt, held.Override, held.OverrideUntil = tp(resolveNow.Add(-time.Hour)), OverrideFrozen, tp(resolveNow.Add(-time.Minute))
	if got = Resolve(held, resolveNow); got.State != StatusFrozen {
		t.Errorf("an expired frozen override restarted the grace: %+v", got)
	}
	// The frozen spec still names the plan bought, so it can be shown.
	got = Resolve(Account{HasAccount: true, Plan: sp(Premium), Status: StatusFrozen}, resolveNow)
	if got.Spec.Plan != Premium || got.Spec.Paid {
		t.Errorf("frozen spec: %+v", got.Spec)
	}
	if ok, _ := got.Spec.Covers(Need{}); ok {
		t.Error("a frozen account covers a paid setting")
	}
	// hold cannot be given to an account, and never counts as shorter.
	if ValidRetention(RetentionHold) {
		t.Error("hold is assignable")
	}
	if GraceEnd(resolveNow) != resolveNow.AddDate(0, 0, 14) || HoldEnd(resolveNow) != resolveNow.AddDate(0, 0, 90) {
		t.Error("grace is 14 days and hold is 90")
	}
	for _, s := range []string{StatusExempt, StatusUnpaid, StatusActive, StatusPastDue, StatusFrozen, StatusEnded} {
		if !ValidStatus(s) {
			t.Errorf("%s is not valid", s)
		}
	}
	if ValidStatus("") || ValidStatus(StateUnknown) {
		t.Error("an unknown status is valid")
	}
}
