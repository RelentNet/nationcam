package plans

import (
	"strings"
	"testing"
	"time"
)

func i32(n int32) *int32 { return &n }

func TestCreating(t *testing.T) {
	now := time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)
	base := Limits{MaxCameras: 10, CamerasPerDay: 5}
	past, future := now.Add(-time.Hour), now.Add(time.Hour)

	for _, tc := range []struct {
		name     string
		a        Account
		personal bool
		seats    *int32
		refusal  string
		paid     bool
		limits   Limits
		bySeats  bool
	}{
		{name: "exempt, no plan: as before billing", a: Account{HasAccount: true, Status: StatusExempt}, limits: base},
		{name: "no status at all", a: Account{HasAccount: true}, limits: base},
		{name: "exempt with a plan is paid, fixed limits", a: Account{HasAccount: true, Status: StatusExempt, Plan: sp(Pro)}, seats: i32(40), paid: true, limits: base},
		{name: "exempt with a plan this build does not know", a: Account{HasAccount: true, Status: StatusExempt, Plan: sp("gold")}, limits: base},
		{name: "personal account with a plan stays the public path", a: Account{HasAccount: true, Status: StatusExempt, Plan: sp(Pro)}, personal: true, limits: base},
		{name: "personal account ignores seats", a: Account{HasAccount: true, Status: StatusActive, Plan: sp(Pro)}, personal: true, seats: i32(2), limits: base},
		{name: "unpaid is a shell", a: Account{HasAccount: true, Status: StatusUnpaid}, refusal: RefuseUnpaid, limits: base},
		{name: "unpaid with a plan chosen is still a shell", a: Account{HasAccount: true, Status: StatusUnpaid, Plan: sp(Pro)}, refusal: RefuseUnpaid, limits: base},
		{name: "active, seats are the limit", a: Account{HasAccount: true, Status: StatusActive, Plan: sp(Pro)}, seats: i32(3), paid: true, limits: Limits{3, 5}, bySeats: true},
		{name: "active, many seats raise the daily limit", a: Account{HasAccount: true, Status: StatusActive, Plan: sp(Premium)}, seats: i32(40), paid: true, limits: Limits{40, 40}, bySeats: true},
		{name: "active, no seats recorded: fixed limits", a: Account{HasAccount: true, Status: StatusActive, Plan: sp(Pro)}, paid: true, limits: base},
		{name: "active with no plan is not paid", a: Account{HasAccount: true, Status: StatusActive}, seats: i32(4), limits: Limits{4, 5}, bySeats: true},
		{name: "past due within grace", a: Account{HasAccount: true, Status: StatusPastDue, Plan: sp(Pro), GraceEndsAt: &future}, seats: i32(6), paid: true, limits: Limits{6, 6}, bySeats: true},
		{name: "past due, grace run out", a: Account{HasAccount: true, Status: StatusPastDue, Plan: sp(Pro), GraceEndsAt: &past}, seats: i32(6), refusal: RefuseFrozen, limits: Limits{6, 6}, bySeats: true},
		{name: "frozen", a: Account{HasAccount: true, Status: StatusFrozen, Plan: sp(Pro)}, refusal: RefuseFrozen, limits: base},
		{name: "ended", a: Account{HasAccount: true, Status: StatusEnded, Plan: sp(Pro)}, refusal: RefuseFrozen, limits: base},
		{name: "staff hold a frozen account active", a: Account{HasAccount: true, Status: StatusFrozen, Plan: sp(Pro), Override: OverrideActive}, paid: true, limits: base},
		{name: "staff freeze a paid account", a: Account{HasAccount: true, Status: StatusActive, Plan: sp(Pro), Override: OverrideFrozen}, refusal: RefuseFrozen, limits: base},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := Creating(tc.a, tc.personal, tc.seats, base, now)
			if c.Refusal != tc.refusal || c.Paid != tc.paid || c.Limits != tc.limits || c.BySeats != tc.bySeats {
				t.Errorf("got %+v, want refusal %q paid %v limits %+v bySeats %v", c, tc.refusal, tc.paid, tc.limits, tc.bySeats)
			}
		})
	}
}

// The review rule, exactly: private skips review only on a paying account;
// anything public is pending on every account.
func TestCreationRows(t *testing.T) {
	paid, free := Creation{Paid: true}, Creation{}
	live := Row{Status: "approved", Visibility: Private, AutoApproved: true}
	pending := Row{Status: "pending", Visibility: Public}

	for _, tc := range []struct {
		name      string
		c         Creation
		requested string
		want      Row
		refusal   string
	}{
		{"paid, nothing asked: private", paid, "", live, ""},
		{"paid, private asked", paid, Private, live, ""},
		{"paid, public asked: reviewed", paid, Public, pending, ""},
		{"free, nothing asked: public and reviewed", free, "", pending, ""},
		{"free, public asked", free, Public, pending, ""},
		{"free, private asked: refused", free, Private, Row{}, RefusePrivate},
	} {
		got, refusal := tc.c.Location(tc.requested)
		if got != tc.want || refusal != tc.refusal {
			t.Errorf("%s: got %+v %q, want %+v %q", tc.name, got, refusal, tc.want, tc.refusal)
		}
	}

	camLive := Row{Status: "active", Visibility: Private, AutoApproved: true}
	for _, tc := range []struct {
		name            string
		c               Creation
		visibility, loc string
		want            Row
	}{
		{"paid, private approved location: live", paid, Private, "approved", camLive},
		{"paid, public location: reviewed", paid, Public, "approved", pending},
		{"paid, public pending location: reviewed", paid, Public, "pending", pending},
		{"paid, private location still in review: reviewed", paid, Private, "pending", pending},
		{"free, private location (staff made it so): reviewed", free, Private, "approved", pending},
		{"free, public location: reviewed", free, Public, "approved", pending},
	} {
		if got := tc.c.Camera(tc.visibility, tc.loc); got != tc.want {
			t.Errorf("%s: got %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestOverLimit(t *testing.T) {
	fixed := Creation{Limits: Limits{MaxCameras: 10, CamerasPerDay: 5}}
	seats := Creation{Limits: Limits{MaxCameras: 3, CamerasPerDay: 5}, BySeats: true}
	none := Creation{}
	if got := fixed.OverLimit(9, 4); got != "" {
		t.Errorf("under both limits: %q", got)
	}
	if got := fixed.OverLimit(10, 0); !strings.Contains(got, "at most 10 cameras") {
		t.Errorf("at the fixed limit: %q", got)
	}
	if got := fixed.OverLimit(2, 5); !strings.Contains(got, "daily limit") {
		t.Errorf("at the daily limit: %q", got)
	}
	if got := seats.OverLimit(3, 0); !strings.Contains(got, "covers 3 cameras") || !strings.Contains(got, "add a camera to your plan") {
		t.Errorf("at the seats: %q", got)
	}
	if got := none.OverLimit(1000, 1000); got != "" {
		t.Errorf("no bound: %q", got)
	}
}
