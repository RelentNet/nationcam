package apiv1

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
)

// ── The staff half of the fake store ─────────────────────────────────

func (f *fakeStore) loc(id int32) *db.ListLocationsV1Row {
	for i := range f.locs {
		if f.locs[i].SublocationID == id {
			return &f.locs[i]
		}
	}
	return nil
}

func (f *fakeStore) SetSublocationStatus(_ context.Context, arg db.SetSublocationStatusParams) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	l := f.loc(arg.SublocationID)
	l.Status, l.ReviewNote = arg.Status, arg.ReviewNote
	for i := range f.cameras {
		if c := &f.cameras[i]; c.SublocationID != nil && *c.SublocationID == arg.SublocationID {
			c.SublocationStatus = arg.Status
		}
	}
	return nil
}

func (f *fakeStore) RejectPendingVideosInSublocation(_ context.Context, arg db.RejectPendingVideosInSublocationParams) ([]db.RejectPendingVideosInSublocationRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []db.RejectPendingVideosInSublocationRow{}
	for i := range f.cameras {
		if c := &f.cameras[i]; c.SublocationID != nil && *c.SublocationID == *arg.SublocationID && c.Status == "pending" {
			c.Status, c.ReviewNote = "rejected", arg.ReviewNote
			out = append(out, db.RejectPendingVideosInSublocationRow{VideoID: c.VideoID, StreamID: c.StreamID})
		}
	}
	return out, nil
}

func (f *fakeStore) SetVideoVisibility(_ context.Context, arg db.SetVideoVisibilityParams) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c := f.camera(arg.VideoID); c != nil {
		if arg.Visibility == "public" && c.AutoApproved && !arg.ConfirmUnreviewed {
			return 0, nil
		}
		c.Visibility = arg.Visibility
		c.AutoApproved = c.AutoApproved && arg.Visibility != "public"
		return 1, nil
	}
	return 0, nil
}

func (f *fakeStore) IsVideoUnreviewed(_ context.Context, id int32) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c := f.camera(id); c != nil {
		return c.AutoApproved, nil
	}
	return false, pgx.ErrNoRows
}

func (f *fakeStore) IsSublocationUnreviewed(_ context.Context, id int32) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if l := f.loc(id); l != nil {
		return l.AutoApproved, nil
	}
	return false, pgx.ErrNoRows
}

func (f *fakeStore) SetSublocationVisibility(_ context.Context, arg db.SetSublocationVisibilityParams) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	l := f.loc(arg.SublocationID)
	if l == nil || (arg.Visibility == "public" && l.AutoApproved && !arg.ConfirmUnreviewed) {
		return 0, nil
	}
	l.Visibility = arg.Visibility
	l.AutoApproved = l.AutoApproved && arg.Visibility != "public"
	for i := range f.cameras {
		if c := &f.cameras[i]; c.SublocationID != nil && *c.SublocationID == arg.SublocationID {
			c.SublocationVisibility = arg.Visibility
		}
	}
	return 1, nil
}

func (f *fakeStore) SetVideoProjection(_ context.Context, arg db.SetVideoProjectionParams) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c := f.camera(arg.VideoID); c != nil {
		c.Projection = arg.Projection
		return 1, nil
	}
	return 0, nil
}

func (f *fakeStore) SetVideoStillSrc(_ context.Context, arg db.SetVideoStillSrcParams) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c := f.camera(arg.VideoID); c != nil {
		c.StillSrc = arg.StillSrc
		return 1, nil
	}
	return 0, nil
}

func (f *fakeStore) SetVideoCaptureInterval(_ context.Context, arg db.SetVideoCaptureIntervalParams) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c := f.camera(arg.VideoID); c != nil {
		c.CaptureIntervalMinutes = arg.CaptureIntervalMinutes
		return 1, nil
	}
	return 0, nil
}

func (f *fakeStore) AssignVideoAccount(_ context.Context, arg db.AssignVideoAccountParams) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.camera(arg.VideoID).AccountID = arg.AccountID
	return nil
}

func (f *fakeStore) AssignSublocationAccount(_ context.Context, arg db.AssignSublocationAccountParams) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.loc(arg.SublocationID).AccountID = arg.AccountID
	return nil
}

func (f *fakeStore) AssignSublocationVideosAccount(_ context.Context, arg db.AssignSublocationVideosAccountParams) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.cameras {
		if c := &f.cameras[i]; c.SublocationID != nil && *c.SublocationID == *arg.SublocationID {
			c.AccountID = arg.AccountID
		}
	}
	return nil
}

func (f *fakeStore) ListSublocationVideoOwners(_ context.Context, sublocationID *int32) ([]db.ListSublocationVideoOwnersRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []db.ListSublocationVideoOwnersRow
	for _, c := range f.cameras {
		if c.SublocationID != nil && *c.SublocationID == *sublocationID {
			out = append(out, db.ListSublocationVideoOwnersRow{VideoID: c.VideoID, AccountID: c.AccountID})
		}
	}
	return out, nil
}

// DropStaleVideoPicks: a pick survives only while its camera is in an account
// the viewer belongs to.
func (f *fakeStore) DropStaleVideoPicks(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for user, ids := range f.picks {
		f.picks[user] = slices.DeleteFunc(slices.Clone(ids), func(id int32) bool {
			c := f.camera(id)
			if c == nil || c.AccountID == nil {
				return true
			}
			_, member := f.members[*c.AccountID][user]
			return !member
		})
	}
	return nil
}

func (f *fakeStore) ListAccountsStaffV1(_ context.Context, arg db.ListAccountsStaffV1Params) ([]db.ListAccountsStaffV1Row, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	rows := []db.ListAccountsStaffV1Row{}
	for id, access := range f.apiAccess {
		if id <= arg.AfterID || (arg.AccountID != nil && *arg.AccountID != id) {
			continue
		}
		r := db.ListAccountsStaffV1Row{AccountID: id, Name: fmt.Sprintf("Account %d", id), ApiAccess: access, MemberCount: int32(len(f.members[id]))}
		if n, ok := f.names[id]; ok {
			r.Name = n
		}
		if f.personal[id] {
			r.PersonalOwnerID = pgtype.Text{String: "someone", Valid: true}
		}
		p := f.plans[id]
		r.Plan, r.PhotoRetention, r.ProjectEndDate = p.Plan, p.PhotoRetention, p.ProjectEndDate
		b := f.billingLocked(id)
		r.BillingStatus, r.BillingSource, r.CameraSeats, r.PaidThrough = b.BillingStatus, b.BillingSource, b.CameraSeats, b.PaidThrough
		r.GraceEndsAt, r.HoldEndsAt, r.ServiceOverride, r.ServiceOverrideUntil = b.GraceEndsAt, b.HoldEndsAt, b.ServiceOverride, b.ServiceOverrideUntil
		r.SeatCameras, r.OverSeatsSince, r.AlwaysReview = int32(len(f.seatCamsLocked(id))), b.OverSeatsSince, b.AlwaysReview
		for _, c := range f.cameras {
			if c.AccountID != nil && *c.AccountID == id {
				r.VideoCount++
			}
		}
		for _, l := range f.locs {
			if l.AccountID != nil && *l.AccountID == id {
				r.SublocationCount++
			}
		}
		rows = append(rows, r)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].AccountID < rows[j].AccountID })
	if len(rows) > int(arg.RowLimit) {
		rows = rows[:arg.RowLimit]
	}
	return rows, nil
}

func (f *fakeStore) CreateAccount(_ context.Context, arg db.CreateAccountParams) (int32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := int32(50 + len(f.apiAccess))
	f.apiAccess[id] = false
	f.members[id] = map[string]string{}
	if f.names == nil {
		f.names = map[int32]string{}
	}
	f.names[id] = arg.Name
	return id, nil
}

// A company account a customer made: who made it and when, for the limits.
type madeAccount struct {
	by string
	at time.Time
}

func (f *fakeStore) CreateCompanyAccount(_ context.Context, arg db.CreateCompanyAccountParams) (int32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := int32(50 + len(f.apiAccess))
	f.apiAccess[id] = false
	f.members[id] = map[string]string{}
	if f.names == nil {
		f.names = map[int32]string{}
	}
	f.names[id] = arg.Name
	if f.billing == nil {
		f.billing = map[int32]*db.GetAccountBillingRow{}
	}
	f.billing[id] = &db.GetAccountBillingRow{AccountID: id, BillingStatus: arg.BillingStatus}
	if f.made == nil {
		f.made = map[int32]madeAccount{}
	}
	at := time.Now()
	if f.clock != nil {
		at = f.clock()
	}
	f.made[id] = madeAccount{by: arg.CreatedBy, at: at}
	return id, nil
}

func (f *fakeStore) CountAccountsCreatedBy(_ context.Context, arg db.CountAccountsCreatedByParams) (db.CountAccountsCreatedByRow, error) {
	f.mu.Lock()
	var out db.CountAccountsCreatedByRow
	for id, m := range f.made {
		if m.by != arg.CreatedBy {
			continue
		}
		b := f.billingLocked(id)
		if b.BillingStatus == plans.StatusUnpaid || (b.BillingStatus == plans.StatusExempt && !f.plans[id].Plan.Valid) {
			out.Idle++
		}
		if m.at.After(arg.Since) {
			out.Recent++
		}
	}
	f.mu.Unlock()
	// Between the count and whatever the caller does with it.
	if f.onCount != nil {
		f.onCount()
	}
	return out, nil
}

func (f *fakeStore) CountPendingInvites(_ context.Context, id int32) (int32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var n int32
	for _, inv := range f.invites {
		if inv.AccountID == id && !inv.AcceptedAt.Valid && inv.ExpiresAt.After(time.Now()) {
			n++
		}
	}
	return n, nil
}

func (f *fakeStore) RenameAccount(_ context.Context, arg db.RenameAccountParams) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.apiAccess[arg.AccountID]; !ok {
		return 0, nil
	}
	if f.names == nil {
		f.names = map[int32]string{}
	}
	f.names[arg.AccountID] = arg.Name
	return 1, nil
}

func (f *fakeStore) GetAccountPlan(_ context.Context, id int32) (db.GetAccountPlanRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.planLookups++
	if _, ok := f.apiAccess[id]; !ok {
		return db.GetAccountPlanRow{}, pgx.ErrNoRows
	}
	// The query reads the billing columns with the plan.
	p, b := f.plans[id], f.billingLocked(id)
	p.BillingStatus, p.GraceEndsAt, p.HoldEndsAt = b.BillingStatus, b.GraceEndsAt, b.HoldEndsAt
	p.ServiceOverride, p.ServiceOverrideUntil = b.ServiceOverride, b.ServiceOverrideUntil
	p.CameraSeats, p.Personal = b.CameraSeats, f.personal[id]
	p.SeatCameras, p.AlwaysReview = int32(len(f.seatCamsLocked(id))), b.AlwaysReview
	return p, nil
}

func (f *fakeStore) SetAccountPlan(_ context.Context, arg db.SetAccountPlanParams) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.apiAccess[arg.AccountID]; !ok {
		return 0, nil
	}
	if f.plans == nil {
		f.plans = map[int32]db.GetAccountPlanRow{}
	}
	f.plans[arg.AccountID] = db.GetAccountPlanRow{Plan: arg.Plan, PhotoRetention: arg.PhotoRetention, ProjectEndDate: arg.ProjectEndDate}
	return 1, nil
}

func (f *fakeStore) SetSublocationProjectEnd(_ context.Context, arg db.SetSublocationProjectEndParams) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	l := f.loc(arg.SublocationID)
	if l == nil {
		return 0, nil
	}
	l.ProjectEndDate = arg.ProjectEndDate
	return 1, nil
}

func (f *fakeStore) DeleteAccount(_ context.Context, id int32) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.apiAccess[id]; !ok {
		return 0, nil
	}
	delete(f.apiAccess, id)
	delete(f.members, id)
	return 1, nil
}

func (f *fakeStore) CreateVideo(_ context.Context, arg db.CreateVideoParams) (db.CreateVideoRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	st, ok := fakeStates[arg.StateID]
	if !ok {
		return db.CreateVideoRow{}, &pgconn.PgError{Code: "23503"}
	}
	id := int32(300 + len(f.cameras))
	row := db.ListCamerasV1Row{
		VideoID: id, Title: arg.Title, Slug: strings.ToLower(strings.ReplaceAll(arg.Title, " ", "-")),
		Src: arg.Src, StillSrc: arg.StillSrc, Type: arg.Type, Status: arg.Status, About: arg.About, Visibility: "public",
		StateID: st.StateID, StateName: st.Name, StateSlug: st.Slug, SublocationID: arg.SublocationID,
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	f.cameras = append(f.cameras, row)
	f.createdBy = append(f.createdBy, "|"+arg.CreatedBy)
	return db.CreateVideoRow{VideoID: id}, nil
}

func (f *fakeStore) UpdateVideo(_ context.Context, arg db.UpdateVideoParams) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	st, ok := fakeStates[arg.StateID]
	if !ok {
		return &pgconn.PgError{Code: "23503"}
	}
	c := f.camera(arg.VideoID)
	c.Title, c.Src, c.Type, c.Status, c.About = arg.Title, arg.Src, arg.Type, arg.Status, arg.About
	c.StateID, c.StateName, c.StateSlug, c.SublocationID = st.StateID, st.Name, st.Slug, arg.SublocationID
	return nil
}

func (f *fakeStore) CreateSublocation(_ context.Context, arg db.CreateSublocationParams) (db.CreateSublocationRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	st, ok := fakeStates[arg.StateID]
	if !ok {
		return db.CreateSublocationRow{}, &pgconn.PgError{Code: "23503"}
	}
	id := int32(400 + len(f.locs))
	f.locs = append(f.locs, db.ListLocationsV1Row{
		SublocationID: id, Name: arg.Name, Slug: strings.ToLower(arg.Name), Description: arg.Description, Status: "approved",
		Visibility: "public", Address: arg.Address, Lat: arg.Lat, Lng: arg.Lng,
		HostName: arg.HostName, HostUrl: arg.HostUrl, HostSince: arg.HostSince, About: arg.About,
		HeroUrl: arg.HeroUrl, HeroKind: arg.HeroKind, LogoUrl: arg.LogoUrl, SponsorUrl: arg.SponsorUrl, SponsorLink: arg.SponsorLink,
		TitleUrl: arg.TitleUrl, TourismName: arg.TourismName, TourismUrl: arg.TourismUrl,
		NoaaStationID: arg.NoaaStationID.String, UsgsSiteID: arg.UsgsSiteID.String,
		StateID: st.StateID, StateName: st.Name, StateSlug: st.Slug, CreatedAt: time.Now(), UpdatedAt: time.Now(),
	})
	return db.CreateSublocationRow{SublocationID: id}, nil
}

func (f *fakeStore) UpdateSublocation(_ context.Context, arg db.UpdateSublocationParams) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	st, ok := fakeStates[arg.StateID]
	if !ok {
		return &pgconn.PgError{Code: "23503"}
	}
	l := f.loc(arg.SublocationID)
	l.Name, l.Description, l.Address, l.About = arg.Name, arg.Description, arg.Address, arg.About
	l.Lat, l.Lng, l.HostName, l.HostUrl, l.HostSince = arg.Lat, arg.Lng, arg.HostName, arg.HostUrl, arg.HostSince
	l.HeroUrl, l.HeroKind, l.LogoUrl, l.SponsorUrl, l.SponsorLink = arg.HeroUrl, arg.HeroKind, arg.LogoUrl, arg.SponsorUrl, arg.SponsorLink
	l.TitleUrl, l.TourismName, l.TourismUrl = arg.TitleUrl, arg.TourismName, arg.TourismUrl
	l.NoaaStationID, l.UsgsSiteID = arg.NoaaStationID.String, arg.UsgsSiteID.String
	l.StateID, l.StateName, l.StateSlug = st.StateID, st.Name, st.Slug
	return nil
}

func (f *fakeStore) seedStaffStates() {
	if f.staffStates == nil {
		f.staffStates = []db.ListStatesStaffV1Row{
			{StateID: 6, Name: "Alabama", Slug: "alabama", HeroKind: "video"},
			{StateID: 5, Name: "Louisiana", Slug: "louisiana", HeroKind: "video", About: "Bayous"},
		}
	}
}

func (f *fakeStore) ListStatesStaffV1(_ context.Context, id *int32) ([]db.ListStatesStaffV1Row, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seedStaffStates()
	rows := []db.ListStatesStaffV1Row{}
	for _, s := range f.staffStates {
		if id == nil || *id == s.StateID {
			rows = append(rows, s)
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Name < rows[j].Name })
	return rows, nil
}

func (f *fakeStore) stateNameTaken(name string, except int32) bool {
	return slices.ContainsFunc(f.staffStates, func(s db.ListStatesStaffV1Row) bool { return s.Name == name && s.StateID != except })
}

func (f *fakeStore) CreateState(_ context.Context, arg db.CreateStateParams) (db.CreateStateRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seedStaffStates()
	if f.stateNameTaken(arg.Name, 0) {
		return db.CreateStateRow{}, &pgconn.PgError{Code: "23505"}
	}
	id := int32(40 + len(f.staffStates))
	f.staffStates = append(f.staffStates, db.ListStatesStaffV1Row{
		StateID: id, Name: arg.Name, Slug: strings.ToLower(arg.Name), Description: arg.Description, About: arg.About, Upcoming: arg.Upcoming,
		HeroUrl: arg.HeroUrl, HeroKind: arg.HeroKind, LogoUrl: arg.LogoUrl, SponsorUrl: arg.SponsorUrl, SponsorLink: arg.SponsorLink,
		TitleUrl: arg.TitleUrl, TourismName: arg.TourismName, TourismUrl: arg.TourismUrl,
	})
	return db.CreateStateRow{StateID: id}, nil
}

func (f *fakeStore) UpdateState(_ context.Context, arg db.UpdateStateParams) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seedStaffStates()
	if f.stateNameTaken(arg.Name, arg.StateID) {
		return &pgconn.PgError{Code: "23505"}
	}
	for i := range f.staffStates {
		if s := &f.staffStates[i]; s.StateID == arg.StateID {
			s.Name, s.Description, s.About, s.Upcoming = arg.Name, arg.Description, arg.About, arg.Upcoming
			s.HeroUrl, s.HeroKind, s.LogoUrl, s.SponsorUrl, s.SponsorLink = arg.HeroUrl, arg.HeroKind, arg.LogoUrl, arg.SponsorUrl, arg.SponsorLink
			s.TitleUrl, s.TourismName, s.TourismUrl = arg.TitleUrl, arg.TourismName, arg.TourismUrl
		}
	}
	return nil
}

func (f *fakeStore) DeleteStateByID(_ context.Context, id int32) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seedStaffStates()
	n := len(f.staffStates)
	f.staffStates = slices.DeleteFunc(f.staffStates, func(s db.ListStatesStaffV1Row) bool { return s.StateID == id })
	return int64(n - len(f.staffStates)), nil
}

// ── Helpers ──────────────────────────────────────────────────────────

// seedStaff builds on seedLocs: camera 14 is pending at the pending location
// 71, camera 15 is pending at the approved location 70, and account 1 has a
// webhook for every camera and location event.
func seedStaff(f *fakeStore) {
	seedLocs(f)
	at := func(id int32, status string) func(*db.ListCamerasV1Row) {
		return func(r *db.ListCamerasV1Row) {
			r.SublocationID, r.SublocationStatus, r.SublocationVisibility = &id, status, "public"
		}
	}
	f.cameras = append(f.cameras, cam(14, 1, "pending", at(71, "pending")), cam(15, 1, "pending", at(70, "approved")))
	f.cameras[1].SublocationStatus = "approved" // camera 11 at location 7
	f.hooks = append(f.hooks, &fakeHook{ListWebhooksRow: db.ListWebhooksRow{WebhookID: 1, AccountID: 1, Events: []string{
		"camera.updated", "camera.deleted", "location.updated", "location.deleted",
	}}})
}

// events returns the event types queued so far and forgets them.
func (f *fakeStore) events() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []string{}
	for _, d := range f.deliveries {
		out = append(out, d.event)
	}
	f.deliveries = nil
	return out
}

type staffCameraList struct {
	Data       []StaffCamera `json:"data"`
	NextCursor string        `json:"next_cursor"`
}

type staffLocationList struct {
	Data       []StaffLocation `json:"data"`
	NextCursor string          `json:"next_cursor"`
}

func staffRouter(t *testing.T) (http.Handler, *fakeStore) {
	t.Helper()
	h, _, store := testRouterWithStore(t)
	seedStaff(store)
	return h, store
}

// want fails the test unless the response has the status.
func want(t *testing.T, rec interface {
	Result() *http.Response
}, status int, what string) {
	t.Helper()
	if got := rec.Result().StatusCode; got != status {
		t.Fatalf("%s: status = %d, want %d", what, got, status)
	}
}

// ── Tests ────────────────────────────────────────────────────────────

var pathParam = regexp.MustCompile(`\{[a-z_]+\}`)

// Every staff operation needs the admin scope, is marked sign-in only in the
// spec, and refuses no credential (401), a signed-in person who is not staff
// (403) and a token, whatever its scopes (403).
func TestStaffOperationsAreGuarded(t *testing.T) {
	h, api, store := testRouterWithStore(t)
	seedStaff(store)
	tok := mustCreate(t, h, TokenScopes...).Token

	seen := map[string]bool{}
	for path, item := range api.OpenAPI().Paths {
		for method, op := range map[string]*huma.Operation{
			http.MethodGet: item.Get, http.MethodPost: item.Post, http.MethodPut: item.Put,
			http.MethodPatch: item.Patch, http.MethodDelete: item.Delete,
		} {
			if op == nil || !slices.Contains(op.Tags, "Staff") {
				continue
			}
			seen[op.OperationID] = true
			if op.Extensions["x-session-only"] != true {
				t.Errorf("%s is not marked sign-in only in the spec", op.OperationID)
			}
			if len(op.Security) != 1 || !slices.Equal(op.Security[0][securityScheme], []string{ScopeAdmin}) {
				t.Errorf("%s security = %v, want the admin scope", op.OperationID, op.Security)
			}
			target := "/v1" + pathParam.ReplaceAllString(path, "1")
			for who, tc := range map[string]struct {
				headers map[string]string
				status  int
			}{
				"no credential": {nil, http.StatusUnauthorized},
				"not staff":     {as("alice"), http.StatusForbidden},
				"a token":       {bearer(tok), http.StatusForbidden},
			} {
				if rec := call(t, h, method, target, tc.headers, map[string]any{}); rec.Code != tc.status {
					t.Errorf("%s as %s: status = %d, want %d", op.OperationID, who, rec.Code, tc.status)
				}
			}
		}
	}
	for _, id := range []string{
		"get-review-queue", "approve-camera", "reject-camera", "approve-location", "reject-location",
		"set-camera-visibility", "set-location-visibility", "set-camera-projection", "move-camera", "move-location",
		"set-camera-capture-interval", "get-archive-stats", "get-weather-recorder", "backfill-location-weather",
		"list-all-accounts", "create-account", "rename-account", "delete-account", "set-account-api-access",
		"list-all-cameras", "create-camera", "update-camera-as-staff", "delete-camera-as-staff",
		"list-all-locations", "create-location", "update-location-as-staff", "delete-location-as-staff",
		"list-all-states", "create-state", "update-state", "delete-state",
		"list-users", "get-user-stats", "list-roles",
	} {
		if !seen[id] {
			t.Errorf("%s is not a Staff operation in the spec", id)
		}
	}
	if store.changes != 0 || len(store.events()) != 0 {
		t.Fatal("a refused call changed something")
	}
}

func TestReviewQueue(t *testing.T) {
	h, _ := staffRouter(t)
	rec := call(t, h, http.MethodGet, "/v1/review-queue", staff(), nil)
	want(t, rec, 200, "queue")
	q := decode[struct {
		Locations []StaffLocation `json:"locations"`
		Cameras   []StaffCamera   `json:"cameras"`
	}](t, rec.Body.Bytes())
	if len(q.Locations) != 1 || q.Locations[0].ID != 71 {
		t.Fatalf("locations = %+v", q.Locations)
	}
	got := []int32{}
	for _, c := range q.Cameras {
		got = append(got, c.ID)
		if c.Source != internalSrc {
			t.Fatalf("camera %d source = %q, want the stored one", c.ID, c.Source)
		}
	}
	if !slices.Equal(got, []int32{13, 14, 15}) {
		t.Fatalf("cameras = %v", got)
	}
}

func TestApproveAndRejectCamera(t *testing.T) {
	h, store := staffRouter(t)
	post := func(id int, action string, body any) (int, StaffCamera, string) {
		rec := call(t, h, http.MethodPost, fmt.Sprintf("/v1/cameras/%d/%s", id, action), staff(), body)
		if rec.Code != 200 {
			return rec.Code, StaffCamera{}, decodeError(t, rec).Message
		}
		return 200, decode[StaffCamera](t, rec.Body.Bytes()), ""
	}

	// Approving a camera at a pending location approves the location too.
	s, c, _ := post(14, "approve", nil)
	if s != 200 || c.Status != "active" || c.LocationStatus != "approved" || store.loc(71).Status != "approved" {
		t.Fatalf("approve 14: %d %+v, location %s", s, c, store.loc(71).Status)
	}
	if ev := store.events(); !slices.Equal(ev, []string{"location.updated", "camera.updated"}) {
		t.Fatalf("events = %v", ev)
	}
	if store.changes != 1 {
		t.Fatalf("catalog flushes = %d", store.changes)
	}
	for _, d := range store.deliveries {
		if strings.Contains(string(d.payload), "restreamer.internal") {
			t.Fatal("a webhook carried the source")
		}
	}

	if s, _, msg := post(14, "approve", nil); s != 409 || !strings.Contains(msg, "active camera cannot be approved") {
		t.Fatalf("approve twice: %d %q", s, msg)
	}
	if s, _, _ := post(999, "approve", nil); s != 404 {
		t.Fatalf("approve unknown: %d", s)
	}

	// A camera at a rejected location cannot be approved, and nothing changes.
	store.loc(70).Status = "rejected"
	store.camera(15).SublocationStatus = "rejected"
	if s, _, msg := post(15, "approve", nil); s != 409 || !strings.Contains(msg, "turned down") || store.camera(15).Status != "pending" {
		t.Fatalf("approve in rejected location: %d %q", s, msg)
	}

	// Reject: with a note, the stream is stopped.
	store.fs.calls = nil
	s, c, _ = post(10, "reject", map[string]any{"note": " too dark "})
	if s != 200 || c.Status != "rejected" || c.ReviewNote != "too dark" || !slices.Equal(store.fs.calls, []string{"stop stream-10"}) {
		t.Fatalf("reject 10: %d %+v %v", s, c, store.fs.calls)
	}
	// With no body, and with the streaming server down: the decision stands.
	store.fs.fail = errors.New("down")
	if s, c, _ := post(12, "reject", nil); s != 200 || c.Status != "rejected" || c.ReviewNote != "" {
		t.Fatalf("reject 12 with the streaming server down: %d %+v", s, c)
	}
	store.fs.fail = nil
	if s, _, _ := post(12, "reject", nil); s != 409 {
		t.Fatalf("reject twice: %d", s)
	}
	if s, _, _ := post(30, "reject", nil); s != 409 { // inactive
		t.Fatalf("reject inactive: %d", s)
	}
	if rec := call(t, h, http.MethodPost, "/v1/cameras/13/reject", staff(), map[string]any{"note": strings.Repeat("x", 2001)}); rec.Code != 422 {
		t.Fatalf("long note: %d", rec.Code)
	}
}

func TestApproveAndRejectLocation(t *testing.T) {
	h, store := staffRouter(t)
	post := func(id int, action string, body any) (int, StaffLocation) {
		rec := call(t, h, http.MethodPost, fmt.Sprintf("/v1/locations/%d/%s", id, action), staff(), body)
		if rec.Code != 200 {
			decodeError(t, rec)
			return rec.Code, StaffLocation{}
		}
		return 200, decode[StaffLocation](t, rec.Body.Bytes())
	}

	// Rejecting a location rejects its pending cameras with the same note and
	// stops their streams; an active camera there is left alone.
	loc := int32(71)
	store.cameras = append(store.cameras, cam(16, 1, "active", func(r *db.ListCamerasV1Row) { r.SublocationID = &loc }))
	s, l := post(71, "reject", map[string]any{"note": "wrong address"})
	if s != 200 || l.Status != "rejected" || l.ReviewNote != "wrong address" {
		t.Fatalf("reject 71: %d %+v", s, l)
	}
	if c := store.camera(14); c.Status != "rejected" || c.ReviewNote != "wrong address" {
		t.Fatalf("camera 14 = %s %q", c.Status, c.ReviewNote)
	}
	if store.camera(16).Status != "active" || !slices.Equal(store.fs.calls, []string{"stop stream-14"}) {
		t.Fatalf("camera 16 = %s, stream calls %v", store.camera(16).Status, store.fs.calls)
	}
	if ev := store.events(); !slices.Equal(ev, []string{"camera.updated", "location.updated"}) {
		t.Fatalf("events = %v", ev)
	}
	if s, _ := post(71, "reject", nil); s != 409 {
		t.Fatalf("reject twice: %d", s)
	}
	if s, _ := post(71, "approve", nil); s != 409 {
		t.Fatalf("approve a rejected location: %d", s)
	}
	if s, _ := post(999, "approve", nil); s != 404 {
		t.Fatalf("approve unknown: %d", s)
	}

	// Approving a location leaves its cameras pending.
	store.loc(70).Status = "pending"
	if s, l := post(70, "approve", nil); s != 200 || l.Status != "approved" || store.camera(15).Status != "pending" {
		t.Fatalf("approve 70: %d %+v", s, l)
	}
}

func TestVisibilityAndProjection(t *testing.T) {
	h, store := staffRouter(t)

	rec := call(t, h, http.MethodPut, "/v1/cameras/10/visibility", staff(), map[string]any{"visibility": "private"})
	want(t, rec, 200, "camera private")
	if c := decode[StaffCamera](t, rec.Body.Bytes()); c.Visibility != "private" || c.CameraVisibility != "private" {
		t.Fatalf("camera = %+v", c)
	}
	rec = call(t, h, http.MethodPut, "/v1/locations/7/visibility", staff(), map[string]any{"visibility": "public"})
	want(t, rec, 200, "location public")
	if decode[StaffLocation](t, rec.Body.Bytes()).Visibility != "public" || store.camera(11).SublocationVisibility != "public" {
		t.Fatal("location 7 did not turn public")
	}
	if ev := store.events(); !slices.Equal(ev, []string{"camera.updated", "location.updated"}) || store.changes != 2 {
		t.Fatalf("events = %v, flushes = %d", ev, store.changes)
	}
	for name, tc := range map[string]struct {
		path   string
		body   any
		status int
	}{
		"bad value":        {"/v1/cameras/10/visibility", map[string]any{"visibility": "hidden"}, 422},
		"unknown camera":   {"/v1/cameras/999/visibility", map[string]any{"visibility": "public"}, 404},
		"unknown location": {"/v1/locations/999/visibility", map[string]any{"visibility": "public"}, 404},
	} {
		if rec := call(t, h, http.MethodPut, tc.path, staff(), tc.body); rec.Code != tc.status {
			t.Errorf("%s: status = %d, want %d", name, rec.Code, tc.status)
		}
	}

	put := func(id int, body string) (int, StaffCamera) {
		rec := callRaw(t, h, http.MethodPut, fmt.Sprintf("/v1/cameras/%d/projection", id), staff(), body)
		if rec.Code != 200 {
			decodeError(t, rec)
			return rec.Code, StaffCamera{}
		}
		return 200, decode[StaffCamera](t, rec.Body.Bytes())
	}
	// Stored in the fixed form, whatever order the keys came in.
	s, c := put(10, `{"projection":{"tilt":-45,"profile":"axis-p3807-pve"}}`)
	if s != 200 || string(c.Projection) != `{"profile":"axis-p3807-pve","tilt":-45}` {
		t.Fatalf("set: %d %s", s, c.Projection)
	}
	if string(store.camera(10).Projection) != `{"profile":"axis-p3807-pve","tilt":-45}` {
		t.Fatalf("stored = %s", store.camera(10).Projection)
	}
	if s, c := put(10, `{"projection":null}`); s != 200 || string(c.Projection) != "null" || store.camera(10).Projection != nil {
		t.Fatalf("clear: %d %s", s, c.Projection)
	}
	for name, tc := range map[string]struct {
		id     int
		body   string
		status int
	}{
		"unknown profile": {10, `{"projection":{"profile":"fisheye"}}`, 422},
		"unknown key":     {10, `{"projection":{"profile":"axis-p3807-pve","tlit":1}}`, 422},
		"out of range":    {10, `{"projection":{"profile":"axis-p3807-pve","tilt":900}}`, 422},
		"no key":          {10, `{}`, 422},
		"not an object":   {10, `{"projection":"axis"}`, 422},
		"unknown camera":  {999, `{"projection":null}`, 404},
	} {
		if s, _ := put(tc.id, tc.body); s != tc.status {
			t.Errorf("%s: status = %d, want %d", name, s, tc.status)
		}
	}
}

func TestMoves(t *testing.T) {
	h, store := staffRouter(t)
	store.picks["victor"] = []int32{10, 11}

	rec := call(t, h, http.MethodPut, "/v1/cameras/10/account", staff(), map[string]any{"account_id": 2})
	want(t, rec, 200, "move camera")
	if c := decode[StaffCamera](t, rec.Body.Bytes()); c.AccountID == nil || *c.AccountID != 2 {
		t.Fatalf("camera = %+v", c)
	}
	if !slices.Equal(store.picks["victor"], []int32{11}) {
		t.Fatalf("victor's picks = %v, want the moved camera dropped", store.picks["victor"])
	}

	// A location moves with every camera in it.
	rec = call(t, h, http.MethodPut, "/v1/locations/7/account", staff(), map[string]any{"account_id": 2})
	want(t, rec, 200, "move location")
	if l := decode[StaffLocation](t, rec.Body.Bytes()); *l.AccountID != 2 || *store.camera(11).AccountID != 2 || len(store.picks["victor"]) != 0 {
		t.Fatalf("location = %+v, camera 11 in %d, picks %v", l, *store.camera(11).AccountID, store.picks["victor"])
	}
	if store.changes != 2 {
		t.Fatalf("catalog flushes = %d", store.changes)
	}

	for name, tc := range map[string]struct {
		path   string
		body   any
		status int
	}{
		"unknown account":  {"/v1/cameras/12/account", map[string]any{"account_id": 99}, 422},
		"no account":       {"/v1/cameras/12/account", map[string]any{}, 422},
		"unknown camera":   {"/v1/cameras/999/account", map[string]any{"account_id": 2}, 404},
		"unknown location": {"/v1/locations/999/account", map[string]any{"account_id": 2}, 404},
		"location, bad":    {"/v1/locations/70/account", map[string]any{"account_id": 99}, 422},
	} {
		if rec := call(t, h, http.MethodPut, tc.path, staff(), tc.body); rec.Code != tc.status {
			t.Errorf("%s: status = %d, want %d", name, rec.Code, tc.status)
		}
	}
	if *store.camera(12).AccountID != 1 {
		t.Fatal("a refused move moved the camera")
	}
}

func TestStaffAccounts(t *testing.T) {
	h, store := staffRouter(t)
	type list struct {
		Data       []StaffAccount `json:"data"`
		NextCursor string         `json:"next_cursor"`
	}

	rec := call(t, h, http.MethodGet, "/v1/staff/accounts?limit=1", staff(), nil)
	want(t, rec, 200, "list")
	page := decode[list](t, rec.Body.Bytes())
	if len(page.Data) != 1 || page.Data[0].ID != 1 || page.Data[0].MemberCount != 2 || page.Data[0].CameraCount != 6 ||
		page.Data[0].LocationCount != 3 || !page.Data[0].APIAccess || page.NextCursor == "" {
		t.Fatalf("page 1 = %+v", page)
	}
	rec = call(t, h, http.MethodGet, "/v1/staff/accounts?cursor="+page.NextCursor, staff(), nil)
	if page = decode[list](t, rec.Body.Bytes()); len(page.Data) != 1 || page.Data[0].ID != 2 || page.NextCursor != "" {
		t.Fatalf("page 2 = %+v", page)
	}

	// Create: the caller is the first admin unless one is named.
	rec = call(t, h, http.MethodPost, "/v1/staff/accounts", staff(), map[string]any{"name": " Harbour Co "})
	want(t, rec, 201, "create")
	a := decode[StaffAccount](t, rec.Body.Bytes())
	if a.Name != "Harbour Co" || a.MemberCount != 1 || store.members[a.ID]["staff"] != "admin" {
		t.Fatalf("created = %+v, members %v", a, store.members[a.ID])
	}
	rec = call(t, h, http.MethodPost, "/v1/staff/accounts", staff(), map[string]any{"name": "Docks", "admin_user_id": "carol"})
	want(t, rec, 201, "create for carol")
	b := decode[StaffAccount](t, rec.Body.Bytes())
	if store.members[b.ID]["carol"] != "admin" || len(store.members[b.ID]) != 1 {
		t.Fatalf("members = %v", store.members[b.ID])
	}
	for _, body := range []map[string]any{{}, {"name": "  "}, {"name": strings.Repeat("x", 121)}} {
		if rec := call(t, h, http.MethodPost, "/v1/staff/accounts", staff(), body); rec.Code != 422 {
			t.Errorf("create %v: status = %d, want 422", body, rec.Code)
		}
	}

	// Rename.
	patch := func(id int32, body any) int {
		return call(t, h, http.MethodPatch, fmt.Sprintf("/v1/staff/accounts/%d", id), staff(), body).Code
	}
	rec = call(t, h, http.MethodPatch, fmt.Sprintf("/v1/staff/accounts/%d", a.ID), staff(), map[string]any{"name": "Harbour Ltd"})
	if want(t, rec, 200, "rename"); decode[StaffAccount](t, rec.Body.Bytes()).Name != "Harbour Ltd" {
		t.Fatalf("rename body = %s", rec.Body.String())
	}
	store.personal = map[int32]bool{2: true}
	if s := patch(2, map[string]any{"name": "Mine"}); s != 409 {
		t.Fatalf("rename personal: %d", s)
	}
	if s := patch(999, map[string]any{"name": "X"}); s != 404 {
		t.Fatalf("rename unknown: %d", s)
	}
	if s := patch(a.ID, map[string]any{"name": " "}); s != 422 {
		t.Fatalf("rename blank: %d", s)
	}

	// Delete: refused while the account owns anything, and for a personal one.
	del := func(id int32) (int, string) {
		rec := call(t, h, http.MethodDelete, fmt.Sprintf("/v1/staff/accounts/%d", id), staff(), nil)
		if rec.Code != 204 {
			return rec.Code, decodeError(t, rec).Message
		}
		return 204, ""
	}
	if s, msg := del(1); s != 409 || !strings.Contains(msg, "3 locations and 6 cameras") {
		t.Fatalf("delete in use: %d %q", s, msg)
	}
	store.cameras = slices.DeleteFunc(store.cameras, func(c db.ListCamerasV1Row) bool { return c.VideoID == 20 })
	store.locs = slices.DeleteFunc(store.locs, func(l db.ListLocationsV1Row) bool { return l.SublocationID == 9 })
	if s, msg := del(2); s != 409 || !strings.Contains(msg, "personal") {
		t.Fatalf("delete personal: %d %q", s, msg)
	}
	if s, _ := del(999); s != 404 {
		t.Fatalf("delete unknown: %d", s)
	}
	if s, _ := del(a.ID); s != 204 {
		t.Fatalf("delete empty: %d", s)
	}
	if _, ok := store.apiAccess[a.ID]; ok {
		t.Fatal("the account is still there")
	}
	if store.changes != 0 {
		t.Fatal("an account change flushed the public caches")
	}
}

func TestStaffCameras(t *testing.T) {
	h, store := staffRouter(t)

	rec := call(t, h, http.MethodGet, "/v1/staff/cameras?limit=5", staff(), nil)
	want(t, rec, 200, "list")
	page := decode[staffCameraList](t, rec.Body.Bytes())
	if len(page.Data) != 5 || page.NextCursor == "" || page.Data[0].Source != internalSrc || page.Data[0].StreamID != "stream-10" ||
		page.Data[1].Visibility != "private" || page.Data[1].CameraVisibility != "public" || page.Data[1].LocationVisibility != "private" ||
		string(page.Data[0].Projection) != "null" {
		t.Fatalf("page 1 = %+v", page.Data)
	}
	rec = call(t, h, http.MethodGet, "/v1/staff/cameras?cursor="+page.NextCursor, staff(), nil)
	if page = decode[staffCameraList](t, rec.Body.Bytes()); len(page.Data) != 3 || page.Data[2].ID != 30 || page.NextCursor != "" {
		t.Fatalf("page 2 = %+v", page.Data)
	}
	rec = call(t, h, http.MethodGet, "/v1/staff/cameras?status=inactive", staff(), nil)
	if page = decode[staffCameraList](t, rec.Body.Bytes()); len(page.Data) != 1 || page.Data[0].ID != 30 {
		t.Fatalf("inactive = %+v", page.Data)
	}
	if rec = call(t, h, http.MethodGet, "/v1/staff/cameras?status=live", staff(), nil); rec.Code != 422 {
		t.Fatalf("bad status: %d", rec.Code)
	}

	// Create.
	rec = call(t, h, http.MethodPost, "/v1/staff/cameras", staff(), map[string]any{
		"name": " Bridge ", "source": "https://cdn.example.com/bridge.m3u8", "state_id": 5, "location_id": 70, "about": "North",
	})
	want(t, rec, 201, "create")
	c := decode[StaffCamera](t, rec.Body.Bytes())
	if c.Name != "Bridge" || c.Status != "active" || c.Playback.Type != defaultCameraType || c.Source != "https://cdn.example.com/bridge.m3u8" ||
		c.AccountID != nil || c.Location == nil || c.Location.ID != 70 {
		t.Fatalf("created = %+v", c)
	}
	if loc := rec.Header().Get("Location"); loc != fmt.Sprintf("/api/v1/cameras/%d", c.ID) {
		t.Fatalf("Location = %q", loc)
	}
	if store.createdBy[len(store.createdBy)-1] != "|staff" || len(store.fs.calls) != 0 {
		t.Fatalf("created by %v, stream calls %v", store.createdBy, store.fs.calls)
	}
	// A still source is stored as given, and must be a public https address.
	rec = call(t, h, http.MethodPost, "/v1/staff/cameras", staff(), map[string]any{
		"name": "Pass", "source": "https://cdn.example.com/pass.m3u8", "state_id": 5, "still_source": " https://cdn.example.com/pass.jpg ",
	})
	want(t, rec, 201, "create with a still source")
	withStill := decode[StaffCamera](t, rec.Body.Bytes())
	if withStill.StillSource != "https://cdn.example.com/pass.jpg" || c.StillSource != "" {
		t.Fatalf("still_source = %q (and %q on a camera without one)", withStill.StillSource, c.StillSource)
	}
	with := func(k string, v any) map[string]any {
		b := map[string]any{"name": "X", "source": "https://x.example.com/a.mp4", "state_id": 5}
		b[k] = v
		return b
	}
	for name, body := range map[string]map[string]any{
		"unknown state":    with("state_id", 77),
		"unknown location": with("location_id", 999),
		"blank source":     with("source", "  "),
		"still not https":  with("still_source", "http://x.example.com/a.jpg"),
		"still not public": with("still_source", "https://127.0.0.1/a.jpg"),
		"bad status":       with("status", "live"),
		"no name":          {"source": "https://x.example.com/a.mp4", "state_id": 5},
	} {
		if rec := call(t, h, http.MethodPost, "/v1/staff/cameras", staff(), body); rec.Code != 422 {
			t.Errorf("create, %s: status = %d, want 422", name, rec.Code)
		}
	}

	// Edit: only what is given changes; null takes it out of its location.
	store.events()
	patch := func(id int, body string) (int, StaffCamera) {
		rec := callRaw(t, h, http.MethodPatch, fmt.Sprintf("/v1/staff/cameras/%d", id), staff(), body)
		if rec.Code != 200 {
			decodeError(t, rec)
			return rec.Code, StaffCamera{}
		}
		return 200, decode[StaffCamera](t, rec.Body.Bytes())
	}
	s, c := patch(11, `{"status":"inactive","source":"https://new.example.com/s.m3u8","state_id":6}`)
	if s != 200 || c.Status != "inactive" || c.Source != "https://new.example.com/s.m3u8" || c.State.ID != 6 || c.Name != "Camera 11" || c.Location == nil {
		t.Fatalf("patch 11: %d %+v", s, c)
	}
	// The still source is set and cleared on its own; other edits leave it.
	if s, c := patch(11, `{"still_source":"https://new.example.com/s.jpg"}`); s != 200 || c.StillSource != "https://new.example.com/s.jpg" || c.Source != "https://new.example.com/s.m3u8" {
		t.Fatalf("set still source: %d %+v", s, c)
	}
	if s, c := patch(11, `{"about":"x"}`); s != 200 || c.StillSource != "https://new.example.com/s.jpg" {
		t.Fatalf("an unrelated edit changed the still source: %d %+v", s, c)
	}
	if s, _ := patch(11, `{"still_source":"ftp://new.example.com/s.jpg"}`); s != 422 {
		t.Fatalf("bad still source: %d", s)
	}
	if s, c := patch(11, `{"still_source":""}`); s != 200 || c.StillSource != "" {
		t.Fatalf("clear still source: %d %+v", s, c)
	}
	if ev := store.events(); !slices.Equal(ev, []string{"camera.updated", "camera.updated", "camera.updated", "camera.updated"}) {
		t.Fatalf("events after the still source edits = %v", ev)
	}
	if s, c := patch(11, `{"location_id":null}`); s != 200 || c.Location != nil || c.Status != "inactive" {
		t.Fatalf("clear location: %d %+v", s, c)
	}
	if s, c := patch(11, `{"location_id":70,"name":"Quay"}`); s != 200 || c.Location == nil || c.Location.ID != 70 || c.Name != "Quay" {
		t.Fatalf("set location: %d %+v", s, c)
	}
	if ev := store.events(); !slices.Equal(ev, []string{"camera.updated", "camera.updated"}) {
		t.Fatalf("events = %v", ev)
	}
	for name, tc := range map[string]struct {
		id     int
		body   string
		status int
	}{
		"nothing":          {11, `{}`, 422},
		"blank name":       {11, `{"name":" "}`, 422},
		"unknown state":    {11, `{"state_id":77}`, 422},
		"unknown location": {11, `{"location_id":999}`, 422},
		"bad status":       {11, `{"status":"live"}`, 422},
		"unknown camera":   {999, `{"name":"X"}`, 404},
	} {
		if s, _ := patch(tc.id, tc.body); s != tc.status {
			t.Errorf("patch, %s: status = %d, want %d", name, s, tc.status)
		}
	}

	// Delete goes through even when the streaming server cannot be reached.
	store.fs.fail = errors.New("down")
	if rec := call(t, h, http.MethodDelete, "/v1/staff/cameras/12", staff(), nil); rec.Code != 204 || store.camera(12) != nil {
		t.Fatalf("delete with the streaming server down: %d", rec.Code)
	}
	store.fs.fail = nil
	if rec := call(t, h, http.MethodDelete, "/v1/staff/cameras/10", staff(), nil); rec.Code != 204 || !slices.Contains(store.fs.calls, "delete stream-10") {
		t.Fatalf("delete: %d %v", rec.Code, store.fs.calls)
	}
	if ev := store.events(); !slices.Equal(ev, []string{"camera.deleted", "camera.deleted"}) {
		t.Fatalf("events = %v", ev)
	}
	if rec := call(t, h, http.MethodDelete, "/v1/staff/cameras/10", staff(), nil); rec.Code != 404 {
		t.Fatalf("delete twice: %d", rec.Code)
	}
}

func TestStaffLocations(t *testing.T) {
	h, store := staffRouter(t)

	rec := call(t, h, http.MethodGet, "/v1/staff/locations?limit=3", staff(), nil)
	want(t, rec, 200, "list")
	page := decode[staffLocationList](t, rec.Body.Bytes())
	if len(page.Data) != 3 || page.Data[0].ID != 7 || page.Data[0].Visibility != "private" || page.NextCursor == "" {
		t.Fatalf("page 1 = %+v", page.Data)
	}
	rec = call(t, h, http.MethodGet, "/v1/staff/locations?cursor="+page.NextCursor, staff(), nil)
	if page = decode[staffLocationList](t, rec.Body.Bytes()); len(page.Data) != 2 || page.Data[1].ID != 90 || page.NextCursor != "" {
		t.Fatalf("page 2 = %+v", page.Data)
	}
	rec = call(t, h, http.MethodGet, "/v1/staff/locations?status=pending", staff(), nil)
	if page = decode[staffLocationList](t, rec.Body.Bytes()); len(page.Data) != 1 || page.Data[0].ID != 71 {
		t.Fatalf("pending = %+v", page.Data)
	}

	rec = call(t, h, http.MethodPost, "/v1/staff/locations", staff(), map[string]any{
		"name": "Levee", "state_id": 5, "about": " On the river ", "noaa_station_id": "none", "usgs_site_id": " 07374000 ",
		"coordinates": map[string]any{"lat": 29.9, "lng": -90.1},
		"host":        map[string]any{"name": "Levee Board", "url": "https://levee.example.com"},
		"branding":    map[string]any{"hero_url": "/api/uploads/levee.jpg", "hero_kind": "image", "tourism_url": "https://visit.example.com"},
	})
	want(t, rec, 201, "create")
	l := decode[StaffLocation](t, rec.Body.Bytes())
	if l.Status != "approved" || l.AccountID != nil || l.About != "On the river" || l.NOAAStationID != "none" || l.USGSSiteID != "07374000" ||
		l.Branding.HeroKind != "image" || l.Branding.HeroURL != "/api/uploads/levee.jpg" || l.Host == nil || l.Coordinates == nil {
		t.Fatalf("created = %+v", l)
	}
	if loc := rec.Header().Get("Location"); loc != fmt.Sprintf("/api/v1/locations/%d", l.ID) {
		t.Fatalf("Location = %q", loc)
	}
	rec = call(t, h, http.MethodPost, "/v1/staff/locations", staff(), map[string]any{"name": "Bare", "state_id": 5})
	if want(t, rec, 201, "create bare"); decode[StaffLocation](t, rec.Body.Bytes()).Branding.HeroKind != "video" {
		t.Fatal("hero_kind did not default to video")
	}
	with := func(k string, v any) map[string]any { return map[string]any{"name": "X", "state_id": 5, k: v} }
	for name, body := range map[string]map[string]any{
		"unknown state":   with("state_id", 77),
		"traversal":       with("branding", map[string]any{"logo_url": "/api/uploads/../../etc/passwd"}),
		"script url":      with("branding", map[string]any{"sponsor_link": "javascript:alert(1)"}),
		"local tourism":   with("branding", map[string]any{"tourism_url": "/logos/x.png"}),
		"bad hero kind":   with("branding", map[string]any{"hero_kind": "gif"}),
		"bad host url":    with("host", map[string]any{"url": "ftp://x"}),
		"bad coordinates": with("coordinates", map[string]any{"lat": 91, "lng": 0}),
		"blank name":      with("name", " "),
	} {
		if rec := call(t, h, http.MethodPost, "/v1/staff/locations", staff(), body); rec.Code != 422 {
			t.Errorf("create, %s: status = %d, want 422", name, rec.Code)
		}
	}

	store.events()
	patch := func(id int32, body string) (int, StaffLocation) {
		rec := callRaw(t, h, http.MethodPatch, fmt.Sprintf("/v1/staff/locations/%d", id), staff(), body)
		if rec.Code != 200 {
			decodeError(t, rec)
			return rec.Code, StaffLocation{}
		}
		return 200, decode[StaffLocation](t, rec.Body.Bytes())
	}
	s, got := patch(7, `{"about":"Old pier","branding":{"logo_url":"https://cdn.example.com/l.png"},"usgs_site_id":"none"}`)
	if s != 200 || got.About != "Old pier" || got.Branding.LogoURL != "https://cdn.example.com/l.png" || got.USGSSiteID != "none" ||
		got.Name != "Pier" || got.Host == nil || got.Coordinates == nil || got.Address != "1 Pier Rd" {
		t.Fatalf("patch 7: %d %+v", s, got)
	}
	if s, got := patch(7, `{"branding":null,"host":null,"usgs_site_id":""}`); s != 200 || got.Branding.LogoURL != "" || got.Branding.HeroKind != "video" ||
		got.Host != nil || got.USGSSiteID != "" || got.About != "Old pier" {
		t.Fatalf("clear: %d %+v", s, got)
	}
	if ev := store.events(); !slices.Equal(ev, []string{"location.updated", "location.updated"}) {
		t.Fatalf("events = %v", ev)
	}
	for name, tc := range map[string]struct {
		id     int32
		body   string
		status int
	}{
		"nothing":          {7, `{}`, 422},
		"bad branding":     {7, `{"branding":{"hero_url":"data:text/html,x"}}`, 422},
		"unknown state":    {7, `{"state_id":77}`, 422},
		"unknown location": {999, `{"name":"X"}`, 404},
	} {
		if s, _ := patch(tc.id, tc.body); s != tc.status {
			t.Errorf("patch, %s: status = %d, want %d", name, s, tc.status)
		}
	}

	// A staff delete is stopped by cameras like the account's own: location 7
	// holds camera 11, and a camera left with no location would be public on
	// its own even when only the location hid it.
	rec = call(t, h, http.MethodDelete, "/v1/staff/locations/7", staff(), nil)
	if e := decodeError(t, rec); rec.Code != 409 || e.Code != "conflict" || !strings.Contains(e.Message, "still has 1 camera(s)") {
		t.Fatalf("delete with a camera: %d %+v", rec.Code, e)
	}
	if store.loc(7) == nil || len(store.events()) != 0 {
		t.Fatal("a refused delete removed the location or sent an event")
	}
	store.mu.Lock()
	for i := range store.cameras {
		if store.cameras[i].VideoID == 11 {
			if got := store.cameras[i].SublocationID; got == nil || *got != 7 {
				t.Errorf("camera 11's location after the refused delete = %v, want 7", got)
			}
			store.cameras[i].SublocationID = nil // moved out by staff
		}
	}
	store.mu.Unlock()
	if rec := call(t, h, http.MethodDelete, "/v1/staff/locations/7", staff(), nil); rec.Code != 204 || store.loc(7) != nil {
		t.Fatalf("delete once empty: %d", rec.Code)
	}
	if ev := store.events(); !slices.Equal(ev, []string{"location.deleted"}) {
		t.Fatalf("events = %v", ev)
	}
	if rec := call(t, h, http.MethodDelete, "/v1/staff/locations/7", staff(), nil); rec.Code != 404 {
		t.Fatalf("delete twice: %d", rec.Code)
	}
}

func TestStaffStates(t *testing.T) {
	h, store := staffRouter(t)
	type list struct {
		Data []StaffState `json:"data"`
	}
	rec := call(t, h, http.MethodGet, "/v1/staff/states", staff(), nil)
	want(t, rec, 200, "list")
	if l := decode[list](t, rec.Body.Bytes()); len(l.Data) != 2 || l.Data[0].Name != "Alabama" || l.Data[1].About != "Bayous" {
		t.Fatalf("states = %+v", l.Data)
	}

	rec = call(t, h, http.MethodPost, "/v1/staff/states", staff(), map[string]any{
		"name": "Texas", "upcoming": true, "branding": map[string]any{"logo_url": "/logos/tx.png"},
	})
	want(t, rec, 201, "create")
	tx := decode[StaffState](t, rec.Body.Bytes())
	if tx.Name != "Texas" || !tx.Upcoming || tx.Branding.LogoURL != "/logos/tx.png" || tx.Branding.HeroKind != "video" {
		t.Fatalf("created = %+v", tx)
	}
	if rec := call(t, h, http.MethodPost, "/v1/staff/states", staff(), map[string]any{"name": "Texas"}); rec.Code != 409 {
		t.Fatalf("duplicate: %d", rec.Code)
	}
	if rec := call(t, h, http.MethodPost, "/v1/staff/states", staff(), map[string]any{"name": "Ohio", "branding": map[string]any{"hero_url": "x"}}); rec.Code != 422 {
		t.Fatalf("bad branding: %d", rec.Code)
	}

	patch := func(id int32, body string) (int, StaffState) {
		rec := callRaw(t, h, http.MethodPatch, fmt.Sprintf("/v1/staff/states/%d", id), staff(), body)
		if rec.Code != 200 {
			decodeError(t, rec)
			return rec.Code, StaffState{}
		}
		return 200, decode[StaffState](t, rec.Body.Bytes())
	}
	if s, got := patch(tx.ID, `{"upcoming":false,"about":"Big"}`); s != 200 || got.Upcoming || got.About != "Big" || got.Branding.LogoURL != "/logos/tx.png" {
		t.Fatalf("patch: %d %+v", s, got)
	}
	if s, got := patch(tx.ID, `{"branding":null}`); s != 200 || got.Branding.LogoURL != "" || got.About != "Big" {
		t.Fatalf("clear branding: %d %+v", s, got)
	}
	for name, tc := range map[string]struct {
		id     int32
		body   string
		status int
	}{
		"nothing":   {tx.ID, `{}`, 422},
		"duplicate": {tx.ID, `{"name":"Alabama"}`, 409},
		"unknown":   {999, `{"name":"X"}`, 404},
	} {
		if s, _ := patch(tc.id, tc.body); s != tc.status {
			t.Errorf("patch, %s: status = %d, want %d", name, s, tc.status)
		}
	}

	before := store.changes
	if rec := call(t, h, http.MethodDelete, fmt.Sprintf("/v1/staff/states/%d", tx.ID), staff(), nil); rec.Code != 204 || store.changes != before+1 {
		t.Fatalf("delete: %d", rec.Code)
	}
	if rec := call(t, h, http.MethodDelete, fmt.Sprintf("/v1/staff/states/%d", tx.ID), staff(), nil); rec.Code != 404 {
		t.Fatalf("delete twice: %d", rec.Code)
	}
}

// fakeDirectory is the sign-in provider: 5 people, or an error.
type fakeDirectory struct{ fail error }

func (d fakeDirectory) Users(_ context.Context, page, size int) ([]StaffUser, int, error) {
	if d.fail != nil {
		return nil, 0, d.fail
	}
	all := []StaffUser{}
	for i := 1; i <= 5; i++ {
		all = append(all, StaffUser{ID: fmt.Sprintf("u%d", i), Roles: []string{}})
	}
	from := min((page-1)*size, len(all))
	return all[from:min(from+size, len(all))], len(all), nil
}

func (d fakeDirectory) Stats(context.Context) (StaffUserStats, error) {
	return StaffUserStats{Total: 5, New7d: 1, New30d: 2, Admins: 1}, d.fail
}

func (d fakeDirectory) Roles(context.Context) ([]StaffRole, error) {
	return []StaffRole{{ID: "r1", Name: "admin", UserCount: 1, Scopes: []string{"admin"}}}, d.fail
}

func TestStaffUsers(t *testing.T) {
	paths := []string{"/v1/staff/users", "/v1/staff/users/stats", "/v1/staff/roles"}

	// Not configured: 503, in the envelope.
	h, _ := staffRouter(t)
	for _, p := range paths {
		rec := call(t, h, http.MethodGet, p, staff(), nil)
		if rec.Code != 503 || decodeError(t, rec).Code != "unavailable" {
			t.Fatalf("%s without the connection: %d %s", p, rec.Code, rec.Body.String())
		}
	}

	// The provider down: 502, and its error text stays inside.
	h = routerFor(t, Deps{Store: newFakeStore(), Directory: fakeDirectory{fail: errors.New("logto: secret-detail")}})
	for _, p := range paths {
		rec := call(t, h, http.MethodGet, p, staff(), nil)
		if rec.Code != 502 || decodeError(t, rec).Code != "upstream_failed" || strings.Contains(rec.Body.String(), "secret-detail") {
			t.Fatalf("%s with the provider down: %d %s", p, rec.Code, rec.Body.String())
		}
	}

	h = routerFor(t, Deps{Store: newFakeStore(), Directory: fakeDirectory{}})
	type list struct {
		Data       []StaffUser `json:"data"`
		NextCursor string      `json:"next_cursor"`
		Total      int         `json:"total"`
	}
	got, cursor := []string{}, ""
	for pages := 0; ; pages++ {
		rec := call(t, h, http.MethodGet, "/v1/staff/users?limit=2&cursor="+cursor, staff(), nil)
		want(t, rec, 200, "users")
		page := decode[list](t, rec.Body.Bytes())
		if page.Total != 5 {
			t.Fatalf("total = %d", page.Total)
		}
		for _, u := range page.Data {
			got = append(got, u.ID)
		}
		if cursor = page.NextCursor; cursor == "" || pages > 5 {
			break
		}
	}
	if !slices.Equal(got, []string{"u1", "u2", "u3", "u4", "u5"}) {
		t.Fatalf("users = %v", got)
	}
	rec := call(t, h, http.MethodGet, "/v1/staff/users/stats", staff(), nil)
	if s := decode[StaffUserStats](t, rec.Body.Bytes()); rec.Code != 200 || s.Total != 5 || s.Admins != 1 {
		t.Fatalf("stats: %d %+v", rec.Code, s)
	}
	rec = call(t, h, http.MethodGet, "/v1/staff/roles", staff(), nil)
	var roles struct {
		Data []StaffRole `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &roles); err != nil || rec.Code != 200 || len(roles.Data) != 1 || roles.Data[0].Name != "admin" {
		t.Fatalf("roles: %d %s", rec.Code, rec.Body.String())
	}
}
