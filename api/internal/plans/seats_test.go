package plans

import (
	"slices"
	"testing"
	"time"
)

func seats32(n int32) *int32 { return &n }

func TestSeatsOf(t *testing.T) {
	for name, tc := range map[string]struct {
		status   string
		personal bool
		seats    *int32
		used     int
		enforced bool
		over     bool
	}{
		"active, within":            {StatusActive, false, seats32(3), 3, true, false},
		"active, over":              {StatusActive, false, seats32(2), 3, true, true},
		"past due, over":            {StatusPastDue, false, seats32(1), 2, true, true},
		"no seats recorded":         {StatusActive, false, nil, 40, false, false},
		"zero seats":                {StatusActive, false, seats32(0), 4, false, false},
		"exempt is never counted":   {StatusExempt, false, seats32(1), 9, false, false},
		"unpaid":                    {StatusUnpaid, false, seats32(1), 9, false, false},
		"frozen (all are off)":      {StatusFrozen, false, seats32(1), 9, false, false},
		"ended":                     {StatusEnded, false, seats32(1), 9, false, false},
		"a person's own account":    {StatusActive, true, seats32(1), 9, false, false},
		"a status this build lacks": {"paused", false, seats32(1), 9, false, false},
	} {
		s := SeatsOf(tc.status, tc.personal, tc.seats, tc.used)
		if s.Enforced != tc.enforced || s.Over() != tc.over || (s.Message() != "") != tc.over {
			t.Errorf("%s: %+v over=%v message=%q", name, s, s.Over(), s.Message())
		}
	}
	if got, want := SeatsOf(StatusActive, false, seats32(2), 5).Message(), "You are paying for 2 cameras and have 5. Remove cameras or add seats."; got != want {
		t.Errorf("message = %q, want %q", got, want)
	}
	if got, want := SeatsOf(StatusActive, false, seats32(1), 2).Message(), "You are paying for 1 camera and have 2. Remove cameras or add seats."; got != want {
		t.Errorf("message = %q, want %q", got, want)
	}
}

func TestOverSeats(t *testing.T) {
	at := func(d int) time.Time { return time.Date(2027, 1, 1+d, 0, 0, 0, 0, time.UTC) }
	cams := []SeatCamera{{ID: 7, CreatedAt: at(3)}, {ID: 2, CreatedAt: at(0)}, {ID: 9, CreatedAt: at(5)}, {ID: 4, CreatedAt: at(1)}}
	for name, tc := range map[string]struct {
		paid int
		cams []SeatCamera
		want []int32
	}{
		"covered exactly":             {4, cams, nil},
		"more seats than cameras":     {10, cams, nil},
		"one over: the newest":        {3, cams, []int32{9}},
		"two over: the two newest":    {2, cams, []int32{7, 9}},
		"no seats: every camera":      {0, cams, []int32{2, 4, 7, 9}},
		"a negative count is zero":    {-3, cams, []int32{2, 4, 7, 9}},
		"no cameras":                  {1, nil, nil},
		"same age: the higher id":     {1, []SeatCamera{{ID: 5, CreatedAt: at(0)}, {ID: 3, CreatedAt: at(0)}}, []int32{5}},
		"age, not id, decides":        {1, []SeatCamera{{ID: 1, CreatedAt: at(9)}, {ID: 8, CreatedAt: at(0)}}, []int32{1}},
		"same instant in other zones": {1, []SeatCamera{{ID: 5, CreatedAt: at(0).In(time.FixedZone("x", 3600))}, {ID: 3, CreatedAt: at(0)}}, []int32{5}},
	} {
		in := slices.Clone(tc.cams)
		if got := OverSeats(tc.paid, tc.cams); !slices.Equal(got, tc.want) {
			t.Errorf("%s: OverSeats = %v, want %v", name, got, tc.want)
		}
		if !slices.Equal(in, tc.cams) {
			t.Errorf("%s: the input was reordered", name)
		}
	}
}

func TestSeatStopped(t *testing.T) {
	now := time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)
	old, recent := now.AddDate(0, 0, -SeatGraceDays), now.AddDate(0, 0, -SeatGraceDays).Add(time.Second)
	cams := []SeatCamera{{ID: 1, CreatedAt: now.AddDate(-1, 0, 0)}, {ID: 2, CreatedAt: now.AddDate(0, -1, 0)}, {ID: 3, CreatedAt: now.AddDate(0, 0, -1)}}
	over := SeatsOf(StatusActive, false, seats32(2), 3)
	for name, tc := range map[string]struct {
		s     Seats
		since *time.Time
		id    int32
		want  bool
	}{
		"the newest, grace run out":       {over, &old, 3, true},
		"an older one is covered":         {over, &old, 2, false},
		"within the grace":                {over, &recent, 3, false},
		"never seen over":                 {over, nil, 3, false},
		"seats added since":               {SeatsOf(StatusActive, false, seats32(3), 3), &old, 3, false},
		"not counted (frozen, exempt...)": {SeatsOf(StatusFrozen, false, seats32(1), 3), &old, 3, false},
		"a camera that does not count":    {over, &old, 99, false},
	} {
		if got := SeatStopped(tc.s, tc.since, cams, tc.id, now); got != tc.want {
			t.Errorf("%s: SeatStopped = %v, want %v", name, got, tc.want)
		}
	}
	if !SeatGraceEnd(old).Equal(now) {
		t.Errorf("SeatGraceEnd = %v", SeatGraceEnd(old))
	}
}

func TestHeldAndKeys(t *testing.T) {
	live := Row{Status: "active", Visibility: Private, AutoApproved: true}
	if got := live.Held("why"); got != (Row{Status: "pending", Visibility: Private, ReviewReason: "why"}) {
		t.Errorf("a live row held = %+v", got)
	}
	pending := Row{Status: "pending", Visibility: "public"}
	if got := pending.Held("why"); got != pending {
		t.Errorf("a row that is reviewed anyway was changed: %+v", got)
	}
	for in, want := range map[string]string{
		"rtsp://user:secret@Cam.Example.test:554/Streaming/101/": "cam.example.test/Streaming/101",
		"rtsp://other:pw@cam.example.test/Streaming/101":         "cam.example.test/Streaming/101",
		"rtsp://10.0.0.5:8554/live?channel=2":                    "10.0.0.5:8554/live?channel=2",
		"  rtsp://[2001:db8::1]:554/a  ":                         "[2001:db8::1]/a",
		"rtsp://cam.example.test":                                "cam.example.test",
		"not an address":                                         "",
		"":                                                       "",
	} {
		if got := SourceKey(in); got != want {
			t.Errorf("SourceKey(%q) = %q, want %q", in, got, want)
		}
	}
	if got := LocationKey("  North   Yard\tGate "); got != "north yard gate" {
		t.Errorf("LocationKey = %q", got)
	}
}

// The account's "review everything" switch: nothing goes live unreviewed.
func TestAlwaysReviewHoldsWhatWouldGoLive(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	pro := Pro
	paid := Creating(Account{HasAccount: true, Plan: &pro, Status: StatusActive}, false, seats32(5), Limits{MaxCameras: 10, CamerasPerDay: 5}, now)
	if row, _ := paid.Location(Private); !row.AutoApproved || row.Status != "approved" {
		t.Fatalf("a paying account's private location: %+v", row)
	}
	if row := paid.Camera(Private, "approved"); !row.AutoApproved || row.Status != "active" {
		t.Fatalf("a paying account's private camera: %+v", row)
	}
	paid.AlwaysReview = true
	row, refusal := paid.Location(Private)
	if refusal != "" || row != (Row{Status: "pending", Visibility: Private, ReviewReason: ReasonAlwaysReview}) {
		t.Errorf("with the switch, a private location: %+v %q", row, refusal)
	}
	if row := paid.Camera(Private, "approved"); row != (Row{Status: "pending", Visibility: Private, ReviewReason: ReasonAlwaysReview}) {
		t.Errorf("with the switch, a private camera: %+v", row)
	}
	// What is reviewed anyway is stored as ever, with no reason.
	if row := paid.Camera("public", "approved"); row.Status != "pending" || row.ReviewReason != "" {
		t.Errorf("a public camera: %+v", row)
	}
	// Over its seats: the message; within: none.
	if got := paid.WithSeats(StatusActive, false, seats32(5), 6).OverSeats(); got != "You are paying for 5 cameras and have 6. Remove cameras or add seats." {
		t.Errorf("OverSeats = %q", got)
	}
	if got := paid.WithSeats(StatusActive, false, seats32(5), 5).OverSeats(); got != "" {
		t.Errorf("within its seats: %q", got)
	}
}
