package plans

import (
	"testing"
	"time"
)

func ptr(s string) *string { return &s }

func TestFor(t *testing.T) {
	for name, tc := range map[string]struct {
		hasAccount bool
		plan       *string
		override   *string
		want       Spec
	}{
		"no account":                      {false, nil, nil, Spec{"", RetentionStandard, 15, false, false}},
		"no account ignores a plan":       {false, ptr(Premium), ptr(RetentionPermanent), Spec{"", RetentionStandard, 15, false, false}},
		"account, no plan":                {true, nil, nil, Spec{"", RetentionStandard, 15, false, false}},
		"account, empty plan":             {true, ptr(""), ptr(""), Spec{"", RetentionStandard, 15, false, false}},
		"essential":                       {true, ptr(Essential), nil, Spec{Essential, RetentionProjectPlus1Y, 15, true, true}},
		"pro":                             {true, ptr(Pro), nil, Spec{Pro, Retention3Y, 1, true, true}},
		"premium":                         {true, ptr(Premium), nil, Spec{Premium, RetentionPermanent, 1, true, true}},
		"override wins over the plan":     {true, ptr(Essential), ptr(RetentionPermanent), Spec{Essential, RetentionPermanent, 15, true, true}},
		"override can shorten":            {true, ptr(Premium), ptr(RetentionStandard), Spec{Premium, RetentionStandard, 1, true, true}},
		"override with no plan":           {true, nil, ptr(Retention3Y), Spec{"", Retention3Y, 15, false, false}},
		"a plan this build does not know": {true, ptr("enterprise"), nil, Spec{"enterprise", RetentionUnknown, 15, false, false}},
		"an unknown override":             {true, ptr(Pro), ptr("10y"), Spec{Pro, RetentionUnknown, 1, true, true}},
	} {
		if got := For(tc.hasAccount, tc.plan, tc.override); got != tc.want {
			t.Errorf("%s: For = %+v, want %+v", name, got, tc.want)
		}
	}
}

// The table is the price list: one row per plan, in order.
func TestTable(t *testing.T) {
	want := []Plan{
		{Essential, "Essential", RetentionProjectPlus1Y, 15, 7900, true},
		{Pro, "Pro", Retention3Y, 1, 22900, true},
		{Premium, "Premium", RetentionPermanent, 1, 34900, true},
	}
	got := All()
	if len(got) != len(want) {
		t.Fatalf("All = %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("plan %d = %+v, want %+v", i, got[i], want[i])
		}
		if p, ok := Lookup(want[i].ID); !ok || p != want[i] {
			t.Errorf("Lookup(%q) = %+v, %v", want[i].ID, p, ok)
		}
		if !ValidRetention(want[i].PhotoRetention) {
			t.Errorf("%s has a retention rule that is not valid", want[i].ID)
		}
	}
	if _, ok := Lookup("free"); ok {
		t.Error("Lookup found a plan that does not exist")
	}
	got[0].Name = "changed"
	if All()[0].Name != "Essential" {
		t.Error("All hands out the table itself")
	}
}

// Weather recording (DAN-587) is part of every plan and of nothing else: no
// account, no plan, a plan this build does not know, and any account whose
// service is off record nothing.
func TestWeatherRecording(t *testing.T) {
	for _, p := range All() {
		if !p.WeatherRecording {
			t.Errorf("%s does not record the weather", p.ID)
		}
	}
	now := time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)
	past, future := now.Add(-time.Hour), now.Add(time.Hour)
	for name, tc := range map[string]struct {
		a    Account
		want bool
	}{
		"no account":                 {Account{}, false},
		"no account ignores a plan":  {Account{Plan: ptr(Pro)}, false},
		"account, no plan":           {Account{HasAccount: true}, false},
		"unknown plan":               {Account{HasAccount: true, Plan: ptr("enterprise")}, false},
		"essential, exempt":          {Account{HasAccount: true, Plan: ptr(Essential)}, true},
		"pro, active":                {Account{HasAccount: true, Plan: ptr(Pro), Status: StatusActive}, true},
		"premium, past due in grace": {Account{HasAccount: true, Plan: ptr(Premium), Status: StatusPastDue, GraceEndsAt: &future}, true},
		"past due, grace run out":    {Account{HasAccount: true, Plan: ptr(Pro), Status: StatusPastDue, GraceEndsAt: &past}, false},
		"unpaid with a plan chosen":  {Account{HasAccount: true, Plan: ptr(Pro), Status: StatusUnpaid}, false},
		"frozen":                     {Account{HasAccount: true, Plan: ptr(Pro), Status: StatusFrozen}, false},
		"ended":                      {Account{HasAccount: true, Plan: ptr(Pro), Status: StatusEnded}, false},
		"staff freeze":               {Account{HasAccount: true, Plan: ptr(Pro), Status: StatusActive, Override: OverrideFrozen}, false},
		"staff hold a frozen one on": {Account{HasAccount: true, Plan: ptr(Pro), Status: StatusFrozen, Override: OverrideActive}, true},
	} {
		if got := Resolve(tc.a, now).Spec.WeatherRecording; got != tc.want {
			t.Errorf("%s: WeatherRecording = %v, want %v", name, got, tc.want)
		}
	}
}

func TestShorter(t *testing.T) {
	d := func(s string) *time.Time {
		v, err := time.Parse("2006-01-02", s)
		if err != nil {
			t.Fatal(err)
		}
		return &v
	}
	for name, tc := range map[string]struct {
		oldRule string
		oldEnd  *time.Time
		newRule string
		newEnd  *time.Time
		want    bool
	}{
		"nothing changes":                    {Retention3Y, nil, Retention3Y, nil, false},
		"standard to essential":              {RetentionStandard, nil, RetentionProjectPlus1Y, d("2020-01-01"), false},
		"standard to 3y":                     {RetentionStandard, nil, Retention3Y, nil, false},
		"anything to permanent":              {Retention3Y, nil, RetentionPermanent, nil, false},
		"permanent to 3y":                    {RetentionPermanent, nil, Retention3Y, nil, true},
		"plan removed":                       {RetentionPermanent, nil, RetentionStandard, nil, true},
		"3y to standard":                     {Retention3Y, nil, RetentionStandard, nil, true},
		"pro to essential":                   {Retention3Y, nil, RetentionProjectPlus1Y, nil, true},
		"essential to pro":                   {RetentionProjectPlus1Y, nil, Retention3Y, nil, true},
		"end date set where there was none":  {RetentionProjectPlus1Y, nil, RetentionProjectPlus1Y, d("2026-06-01"), true},
		"end date moved earlier":             {RetentionProjectPlus1Y, d("2026-06-01"), RetentionProjectPlus1Y, d("2026-05-31"), true},
		"end date moved later":               {RetentionProjectPlus1Y, d("2026-06-01"), RetentionProjectPlus1Y, d("2026-06-02"), false},
		"end date unchanged":                 {RetentionProjectPlus1Y, d("2026-06-01"), RetentionProjectPlus1Y, d("2026-06-01"), false},
		"end date cleared":                   {RetentionProjectPlus1Y, d("2026-06-01"), RetentionProjectPlus1Y, nil, false},
		"end date on a rule that ignores it": {Retention3Y, d("2026-06-01"), Retention3Y, d("2020-01-01"), false},
		"standard never gets shorter":        {RetentionStandard, d("2026-06-01"), RetentionStandard, nil, false},
	} {
		if got := Shorter(tc.oldRule, tc.oldEnd, tc.newRule, tc.newEnd); got != tc.want {
			t.Errorf("%s: Shorter = %v, want %v", name, got, tc.want)
		}
	}
}

// The capture half of the table: what each plan allows, and what a camera is
// really captured at whatever is stored for it.
func TestCaptureInterval(t *testing.T) {
	str := func(s string) *string { return &s }
	specs := map[string]Spec{
		"no account":           For(false, str(Pro), nil),
		"account with no plan": For(true, nil, nil),
		"essential":            For(true, str(Essential), nil),
		"pro":                  For(true, str(Pro), nil),
		"premium":              For(true, str(Premium), nil),
		"unknown plan":         For(true, str("enterprise"), nil),
	}
	fast := map[string]bool{"pro": true, "premium": true}
	for name, spec := range specs {
		for _, m := range []int{1, 5, 15} {
			ok, why := spec.Covers(Need{CaptureMinutes: m})
			// Only a paid plan covers anything; of those only Pro and
			// Premium cover faster than 15.
			wantOK := spec.Paid && (m == 15 || fast[name])
			if ok != wantOK || (ok == (why != "")) {
				t.Errorf("%s covers %d min = %v (%q), want %v", name, m, ok, why, wantOK)
			}
			wantEff := 15
			if fast[name] {
				wantEff = m
			}
			if got := EffectiveCaptureMinutes(m, spec); got != wantEff {
				t.Errorf("%s stored %d: effective = %d, want %d", name, m, got, wantEff)
			}
		}
		// A stored value this build does not know is the standard interval.
		for _, m := range []int{0, 2, -1, 60} {
			if got := EffectiveCaptureMinutes(m, spec); got != 15 {
				t.Errorf("%s stored %d: effective = %d, want 15", name, m, got)
			}
		}
	}
	if _, why := specs["essential"].Covers(Need{CaptureMinutes: 1}); why != "the Essential plan captures every 15 minutes at most" {
		t.Errorf("essential reason = %q", why)
	}
	if ok, _ := specs["essential"].Covers(Need{}); !ok {
		t.Error("a paid plan should cover the empty need")
	}
	for _, m := range []int{1, 5, 15} {
		if !ValidCaptureMinutes(m) {
			t.Errorf("%d should be valid", m)
		}
	}
	if ValidCaptureMinutes(0) || ValidCaptureMinutes(10) {
		t.Error("0 and 10 are not capture intervals")
	}
}
