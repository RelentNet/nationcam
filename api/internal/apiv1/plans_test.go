package apiv1

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/brandon-relentnet/nationcam/api/internal/plans"
)

func TestListPlans(t *testing.T) {
	h, api, _ := testRouterWithStore(t)
	rec := call(t, h, http.MethodGet, "/v1/plans", as("alice"), nil)
	want(t, rec, 200, "plans")
	got := decode[struct {
		Data []Plan `json:"data"`
	}](t, rec.Body.Bytes()).Data
	all := plans.All()
	if len(got) != len(all) {
		t.Fatalf("plans = %+v", got)
	}
	for i, p := range all {
		if got[i] != (Plan{ID: p.ID, Name: p.Name, PhotoRetention: p.PhotoRetention, FastestCaptureMinutes: p.FastestCaptureMinutes, MonthlyCents: p.MonthlyCents, WeatherRecording: true}) || got[i].MonthlyCents <= 0 {
			t.Errorf("plan %d = %+v, want %+v", i, got[i], p)
		}
	}
	// Every plan records the weather (DAN-587), and the field is on the wire.
	if n := strings.Count(rec.Body.String(), `"weather_recording":true`); n != len(all) {
		t.Errorf("weather_recording is true on %d plans, want %d: %s", n, len(all), rec.Body.String())
	}
	// Any credential, no scope: a token with none of the plan-related scopes.
	tok := mustCreate(t, h, "read:cameras").Token
	if rec := call(t, h, http.MethodGet, "/v1/plans", bearer(tok), nil); rec.Code != 200 {
		t.Errorf("as a token: %d", rec.Code)
	}
	if rec := call(t, h, http.MethodGet, "/v1/plans", nil, nil); rec.Code != 401 {
		t.Errorf("no credential: %d", rec.Code)
	}
	op := api.OpenAPI().Paths["/plans"].Get
	if op == nil || op.OperationID != "list-plans" || op.Tags[0] != "Accounts" {
		t.Fatalf("list-plans in the spec = %+v", op)
	}
}

func TestStaffAccountPlan(t *testing.T) {
	h, store := staffRouter(t)
	patch := func(id int32, body string) *httptest.ResponseRecorder {
		t.Helper()
		return callRaw(t, h, http.MethodPatch, fmt.Sprintf("/v1/staff/accounts/%d", id), staff(), body)
	}
	ok := func(id int32, body string) StaffAccount {
		t.Helper()
		rec := patch(id, body)
		if rec.Code != 200 {
			t.Fatalf("PATCH %s: %d %s", body, rec.Code, rec.Body.String())
		}
		return decode[StaffAccount](t, rec.Body.Bytes())
	}
	refused := func(id int32, body string, status int, field string) {
		t.Helper()
		rec := patch(id, body)
		if rec.Code != status {
			t.Fatalf("PATCH %s: %d, want %d (%s)", body, rec.Code, status, rec.Body.String())
		}
		if field == "" {
			return
		}
		e := decodeError(t, rec)
		if len(e.Fields) == 0 || e.Fields[0].Field != field {
			t.Fatalf("PATCH %s: fields = %+v, want %s", body, e.Fields, field)
		}
	}

	// An account starts with no plan: the standard rule, 15 minutes.
	rec := call(t, h, http.MethodGet, "/v1/staff/accounts", staff(), nil)
	want(t, rec, 200, "list")
	for _, a := range decode[struct {
		Data []StaffAccount `json:"data"`
	}](t, rec.Body.Bytes()).Data {
		if a.Plan != "" || a.PhotoRetention != "standard" || a.PhotoRetentionOverride != "" || a.ProjectEndDate != "" || a.FastestCaptureMinutes != 15 {
			t.Fatalf("account %d with no plan = %+v", a.ID, a)
		}
	}
	if strings.Contains(rec.Body.String(), `"plan"`) || strings.Contains(rec.Body.String(), `"project_end_date"`) {
		t.Fatalf("unset fields should be absent: %s", rec.Body.String())
	}

	// Each plan gives its row of the table. Going up never needs a yes.
	for _, tc := range []struct {
		plan, retention string
		fastest         int
	}{{"essential", "project_plus_1y", 15}, {"pro", "3y", 1}, {"premium", "permanent", 1}} {
		a := ok(1, `{"plan":"`+tc.plan+`","confirm_shorter_retention":true}`)
		if a.Plan != tc.plan || a.PhotoRetention != tc.retention || a.FastestCaptureMinutes != tc.fastest || a.PhotoRetentionOverride != "" {
			t.Fatalf("%s = %+v", tc.plan, a)
		}
	}
	if a := ok(2, `{"plan":"essential"}`); a.PhotoRetention != "project_plus_1y" {
		t.Fatalf("no plan to essential, unconfirmed = %+v", a)
	}

	// A shorter rule is refused until it is confirmed, and nothing is stored.
	refused(1, `{"plan":"pro"}`, 422, "body.confirm_shorter_retention")           // premium → pro
	refused(1, `{"plan":null}`, 422, "body.confirm_shorter_retention")            // plan removed
	refused(1, `{"photo_retention":"3y"}`, 422, "body.confirm_shorter_retention") // override shortens
	refused(1, `{"plan":"pro","confirm_shorter_retention":false}`, 422, "body.confirm_shorter_retention")
	if p := store.plans[1]; p.Plan.String != "premium" || p.PhotoRetention.Valid {
		t.Fatalf("a refused change was stored: %+v", p)
	}
	if a := ok(1, `{"plan":"pro","confirm_shorter_retention":true}`); a.Plan != "pro" || a.PhotoRetention != "3y" {
		t.Fatalf("confirmed downgrade = %+v", a)
	}

	// An override wins over the plan; null goes back to the plan.
	a := ok(1, `{"photo_retention":"permanent"}`)
	if a.Plan != "pro" || a.PhotoRetention != "permanent" || a.PhotoRetentionOverride != "permanent" || a.FastestCaptureMinutes != 1 {
		t.Fatalf("override = %+v", a)
	}
	refused(1, `{"photo_retention":null}`, 422, "body.confirm_shorter_retention") // permanent → 3y
	if a = ok(1, `{"photo_retention":null,"confirm_shorter_retention":true}`); a.PhotoRetention != "3y" || a.PhotoRetentionOverride != "" {
		t.Fatalf("override cleared = %+v", a)
	}
	// Removing the plan under an override that keeps as much needs no yes.
	if a = ok(1, `{"photo_retention":"permanent"}`); a.PhotoRetention != "permanent" {
		t.Fatalf("override = %+v", a)
	}
	if a = ok(1, `{"plan":null}`); a.Plan != "" || a.PhotoRetention != "permanent" || a.FastestCaptureMinutes != 15 {
		t.Fatalf("plan cleared under an override = %+v", a)
	}
	if !strings.Contains(patch(1, `{"plan":null}`).Body.String(), `"photo_retention_override":"permanent"`) {
		t.Fatal("override missing from the body")
	}

	// The project end date: setting one, or an earlier one, on a rule that
	// counts from it needs a yes; a later one and clearing do not.
	if a = ok(2, `{"project_end_date":"2027-03-31","confirm_shorter_retention":true}`); a.ProjectEndDate != "2027-03-31" {
		t.Fatalf("end date = %+v", a)
	}
	refused(2, `{"project_end_date":"2027-03-30"}`, 422, "body.confirm_shorter_retention")
	if a = ok(2, `{"project_end_date":"2027-04-01"}`); a.ProjectEndDate != "2027-04-01" {
		t.Fatalf("later end date = %+v", a)
	}
	if a = ok(2, `{"project_end_date":null}`); a.ProjectEndDate != "" || a.Plan != "essential" {
		t.Fatalf("end date cleared = %+v", a)
	}
	refused(2, `{"project_end_date":"2027-04-01"}`, 422, "body.confirm_shorter_retention") // none → a date
	// On a rule that ignores the date it is free.
	ok(1, `{"plan":"premium","photo_retention":null}`)
	if a = ok(1, `{"project_end_date":"2020-01-01"}`); a.ProjectEndDate != "2020-01-01" || a.PhotoRetention != "permanent" {
		t.Fatalf("end date on premium = %+v", a)
	}

	// Bad values.
	refused(1, `{"plan":"gold"}`, 422, "")
	refused(1, `{"photo_retention":"10y"}`, 422, "")
	refused(1, `{"project_end_date":"31/03/2027"}`, 422, "")
	refused(1, `{"project_end_date":"2027-02-30"}`, 422, "")
	refused(1, `{}`, 422, "body")
	refused(1, `{"confirm_shorter_retention":true}`, 422, "body")
	refused(999, `{"plan":"pro"}`, 404, "")

	// A personal account: 409 only when its name is sent. Its plan can be set,
	// and a refused rename changes nothing else in the same request.
	store.personal = map[int32]bool{2: true}
	refused(2, `{"name":"Mine"}`, 409, "")
	refused(2, `{"name":"Mine","plan":"premium"}`, 409, "")
	if store.plans[2].Plan.String != "essential" {
		t.Fatalf("a refused rename changed the plan: %+v", store.plans[2])
	}
	if a = ok(2, `{"plan":"premium"}`); a.Plan != "premium" || !a.Personal {
		t.Fatalf("personal account plan = %+v", a)
	}

	// Name and plan in one request; a rename alone still works.
	store.personal = nil
	if a = ok(2, `{"name":"Harbour Ltd","photo_retention":"permanent"}`); a.Name != "Harbour Ltd" || a.PhotoRetentionOverride != "permanent" {
		t.Fatalf("name and override = %+v", a)
	}
	if a = ok(2, `{"name":"Harbour"}`); a.Name != "Harbour" || a.Plan != "premium" {
		t.Fatalf("rename alone = %+v", a)
	}
	if store.changes != 0 || len(store.events()) != 0 {
		t.Fatalf("a plan change flushed the catalogue or sent an event: %d, %v", store.changes, store.events())
	}
}

// The account as its members and tokens see it carries its plan.
func TestAccountShowsItsPlan(t *testing.T) {
	h, store := staffRouter(t)
	accounts := func(headers map[string]string) []Account {
		t.Helper()
		rec := call(t, h, http.MethodGet, "/v1/accounts", headers, nil)
		want(t, rec, 200, "accounts")
		return decode[struct {
			Data []Account `json:"data"`
		}](t, rec.Body.Bytes()).Data
	}
	tok := bearer(mustCreate(t, h, "read:cameras").Token)
	for who, headers := range map[string]map[string]string{"member": as("alice"), "token": tok} {
		if got := accounts(headers); len(got) != 1 || got[0].Plan != nil {
			t.Fatalf("%s, no plan: %+v", who, got)
		}
	}
	if rec := call(t, h, http.MethodGet, "/v1/accounts", as("alice"), nil); strings.Contains(rec.Body.String(), `"plan"`) {
		t.Fatalf("plan should be absent with none: %s", rec.Body.String())
	}

	rec := callRaw(t, h, http.MethodPatch, "/v1/staff/accounts/1", staff(), `{"plan":"essential","project_end_date":"2027-03-31","confirm_shorter_retention":true}`)
	want(t, rec, 200, "set plan")
	wantPlan := AccountPlan{ID: "essential", Name: "Essential", PhotoRetention: "project_plus_1y", ProjectEndDate: "2027-03-31", FastestCaptureMinutes: 15}
	for who, headers := range map[string]map[string]string{"member": as("alice"), "viewer": as("victor"), "token": tok} {
		got := accounts(headers)
		if len(got) != 1 || got[0].Plan == nil || *got[0].Plan != wantPlan {
			t.Fatalf("%s: plan = %+v", who, got[0].Plan)
		}
	}
	// An override shows as the account's retention.
	rec = callRaw(t, h, http.MethodPatch, "/v1/staff/accounts/1", staff(), `{"photo_retention":"permanent"}`)
	want(t, rec, 200, "override")
	if p := accounts(as("alice"))[0].Plan; p.PhotoRetention != "permanent" || p.ID != "essential" {
		t.Fatalf("plan with an override = %+v", p)
	}
	// The other account is untouched.
	if got := accounts(as("bob")); len(got) != 1 || got[0].Plan != nil {
		t.Fatalf("bob = %+v", got)
	}
	// An account cannot change its own plan: there is no such operation for it.
	if rec := callRaw(t, h, http.MethodPatch, "/v1/staff/accounts/1", as("alice"), `{"plan":"premium"}`); rec.Code != 403 {
		t.Fatalf("a member set a plan: %d", rec.Code)
	}
	_ = store
}

func TestLocationProjectEndDate(t *testing.T) {
	h, store := staffRouter(t)
	patch := func(id int32, body string) *httptest.ResponseRecorder {
		t.Helper()
		return callRaw(t, h, http.MethodPatch, fmt.Sprintf("/v1/staff/locations/%d", id), staff(), body)
	}
	end := func(rec *httptest.ResponseRecorder) string {
		t.Helper()
		want(t, rec, 200, "location")
		return decode[StaffLocation](t, rec.Body.Bytes()).ProjectEndDate
	}

	// Account 1 has no plan: the date decides nothing yet, so no yes is needed.
	if got := end(patch(7, `{"project_end_date":"2027-03-31"}`)); got != "2027-03-31" {
		t.Fatalf("end date = %q", got)
	}
	if l := store.loc(7); l.Name != "Pier" || l.HostName != "Pier Co" || !l.Lat.Valid {
		t.Fatalf("setting the date changed other fields: %+v", l)
	}
	// The account sees it, read-only.
	rec := call(t, h, http.MethodGet, "/v1/accounts/1/locations", as("alice"), nil)
	want(t, rec, 200, "account locations")
	seen := map[int32]string{}
	for _, l := range decode[struct {
		Data []Location `json:"data"`
	}](t, rec.Body.Bytes()).Data {
		seen[l.ID] = l.ProjectEndDate
	}
	if seen[7] != "2027-03-31" || seen[70] != "" {
		t.Fatalf("as the account: %v", seen)
	}
	rec = callRaw(t, h, http.MethodPatch, "/v1/accounts/1/locations/7", as("alice"), `{"project_end_date":"2030-01-01"}`)
	if rec.Code == 200 && store.loc(7).ProjectEndDate.Time.Year() == 2030 {
		t.Fatal("an account changed its own project end date")
	}

	// On Essential the date counts: earlier needs a yes, later and null do not
	// (null falls back to the account's date, which is not set: still running).
	want(t, callRaw(t, h, http.MethodPatch, "/v1/staff/accounts/1", staff(), `{"plan":"essential"}`), 200, "plan")
	if rec := patch(7, `{"project_end_date":"2027-03-30"}`); rec.Code != 422 || decodeError(t, rec).Fields[0].Field != "body.confirm_shorter_retention" {
		t.Fatalf("earlier date: %d %s", rec.Code, rec.Body.String())
	}
	if got := store.loc(7).ProjectEndDate.Time.Format("2006-01-02"); got != "2027-03-31" {
		t.Fatalf("a refused date was stored: %s", got)
	}
	if got := end(patch(7, `{"project_end_date":"2027-03-30","confirm_shorter_retention":true}`)); got != "2027-03-30" {
		t.Fatalf("confirmed earlier date = %q", got)
	}
	if got := end(patch(7, `{"project_end_date":"2027-06-01","name":"Pier 2"}`)); got != "2027-06-01" || store.loc(7).Name != "Pier 2" {
		t.Fatalf("later date with a rename = %q, %s", got, store.loc(7).Name)
	}
	if got := end(patch(7, `{"project_end_date":null}`)); got != "" || store.loc(7).ProjectEndDate.Valid {
		t.Fatalf("cleared = %q", got)
	}
	// A first date where neither the location nor the account had one.
	if rec := patch(70, `{"project_end_date":"2027-01-01"}`); rec.Code != 422 {
		t.Fatalf("first date on a running project: %d", rec.Code)
	}
	// With an account date, the location's falls back to it: clearing a later
	// location date is then a shortening.
	want(t, callRaw(t, h, http.MethodPatch, "/v1/staff/accounts/1", staff(), `{"project_end_date":"2027-01-01","confirm_shorter_retention":true}`), 200, "account date")
	if got := end(patch(70, `{"project_end_date":"2027-09-01"}`)); got != "2027-09-01" {
		t.Fatalf("later than the account's = %q", got)
	}
	if rec := patch(70, `{"project_end_date":null}`); rec.Code != 422 {
		t.Fatalf("back to the account's earlier date: %d", rec.Code)
	}

	// A location with no account: free, and other edits leave the date alone.
	if got := end(patch(90, `{"project_end_date":"2020-01-01"}`)); got != "2020-01-01" {
		t.Fatalf("staff location = %q", got)
	}
	if got := end(patch(90, `{"address":"1 Main St"}`)); got != "2020-01-01" {
		t.Fatalf("an unrelated edit changed the date: %q", got)
	}
	if rec := patch(90, `{"project_end_date":"soon"}`); rec.Code != 422 {
		t.Fatalf("bad date: %d", rec.Code)
	}
	if rec := patch(90, `{"confirm_shorter_retention":true}`); rec.Code != 422 {
		t.Fatalf("nothing to change: %d", rec.Code)
	}
}
