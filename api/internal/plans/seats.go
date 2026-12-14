package plans

import (
	"fmt"
	"sort"
	"time"
)

// Seats (DAN-627): an account billed for a number of cameras has that many
// seats. Like Resolve and Creating this is pure, and it is the one rule.
//
// What counts against the seats is the account's private cameras in service:
// private by the camera's own setting or its location's, and active or
// paused. A public camera never counts (a plan is paid for private cameras;
// public ones are the free, reviewed path), and neither does one that is
// pending, rejected or switched off.
//
// The limit on ADDING a camera is older and wider and is not changed here:
// Creation.OverLimit refuses one more camera when the account holds as many
// cameras, of any kind and status, as it has seats (the "at once, in any
// status" bound of Limits.MaxCameras). Seats being exceeded is a different
// thing: it happens when the number paid for is lowered under what is
// already running.

// SeatGraceDays is how long an account that is over its seats keeps every
// camera running, counted from the first time it was seen over.
const SeatGraceDays = 14

// SeatGraceEnd is when the cameras beyond the seats stop, for an account
// first seen over at `since`.
func SeatGraceEnd(since time.Time) time.Time { return since.AddDate(0, 0, SeatGraceDays) }

// Seats is where an account stands against the cameras it pays for.
type Seats struct {
	// Enforced is false for an account whose cameras are not counted against
	// a number paid for: a person's own account, one with no seats recorded,
	// and one that is not being served on a bill (exempt, unpaid, frozen,
	// ended). The rest is zero then.
	Enforced bool
	Paid     int // cameras paid for
	Used     int // private cameras in service
}

// SeatsOf is the rule for whether seats apply: a company account, in service
// on a bill (active or past due), with a number of cameras paid for.
func SeatsOf(status string, personal bool, seats *int32, used int) Seats {
	if personal || seats == nil || *seats <= 0 || (status != StatusActive && status != StatusPastDue) {
		return Seats{}
	}
	return Seats{Enforced: true, Paid: int(*seats), Used: used}
}

// Over says whether the account has more private cameras in service than it
// pays for.
func (s Seats) Over() bool { return s.Enforced && s.Used > s.Paid }

// Message is what an account that is over its seats is told; "" otherwise.
func (s Seats) Message() string {
	if !s.Over() {
		return ""
	}
	return fmt.Sprintf("You are paying for %s and have %d. Remove cameras or add seats.", cameras(s.Paid), s.Used)
}

func cameras(n int) string {
	if n == 1 {
		return "1 camera"
	}
	return fmt.Sprintf("%d cameras", n)
}

// SeatCamera is one camera that counts against an account's seats.
type SeatCamera struct {
	ID        int32
	CreatedAt time.Time
}

// OverSeats says which cameras are beyond the seats: of the cameras that
// count (cams, in any order), the oldest `paid` are covered and the rest,
// the newest, are over. A tie in age goes by id. It returns them oldest
// first, and nil when the seats cover every camera.
func OverSeats(paid int, cams []SeatCamera) []int32 {
	if paid < 0 {
		paid = 0
	}
	if len(cams) <= paid {
		return nil
	}
	sorted := append([]SeatCamera(nil), cams...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if !sorted[i].CreatedAt.Equal(sorted[j].CreatedAt) {
			return sorted[i].CreatedAt.Before(sorted[j].CreatedAt)
		}
		return sorted[i].ID < sorted[j].ID
	})
	over := make([]int32, 0, len(sorted)-paid)
	for _, c := range sorted[paid:] {
		over = append(over, c.ID)
	}
	return over
}

// SeatStopped says whether a camera is one the job holds stopped for being
// beyond its account's seats: the account is over, its grace (from since) has
// run out, and the camera is among OverSeats. cams is the account's cameras
// that count, as they are now, so a camera is covered again the moment seats
// are added or an older camera is removed, whatever since still says.
func SeatStopped(s Seats, since *time.Time, cams []SeatCamera, id int32, now time.Time) bool {
	if !s.Enforced || since == nil || now.Before(SeatGraceEnd(*since)) {
		return false
	}
	for _, over := range OverSeats(s.Paid, cams) {
		if over == id {
			return true
		}
	}
	return false
}
