package apiv1

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/brandon-relentnet/nationcam/api/internal/billing"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
)

// A customer sold by NationCam is set up by one create-account call
// (DAN-627): the account, its plan, invoice billing and the invitation for
// its first person.

func createCustomer(t *testing.T, b *billingHarness, body string) (int, CreatedStaffAccount, ErrorBody) {
	t.Helper()
	rec := callRaw(t, b.h, http.MethodPost, "/v1/staff/accounts", staff(), body)
	if rec.Code != 201 {
		return rec.Code, CreatedStaffAccount{}, decodeError(t, rec)
	}
	return rec.Code, decode[CreatedStaffAccount](t, rec.Body.Bytes()), ErrorBody{}
}

func TestCreateAccountForACustomer(t *testing.T) {
	b := newBillingHarness(t)
	paid := testNow.AddDate(0, 1, 0)
	s, a, _ := createCustomer(t, b, `{"name":" Harbour Build ","plan":"pro",
		"billing":{"source":"invoice","camera_seats":4,"paid_through":"`+paid.Format(time.RFC3339)+`"},
		"invite":{"role":"admin"}}`)
	if s != 201 {
		t.Fatalf("create: %d", s)
	}

	// The account: named, on the plan, active by invoice, and with no member.
	if a.Name != "Harbour Build" || a.Plan != "pro" || a.BillingState != plans.StatusActive || a.BillingSource != "invoice" ||
		a.CameraSeats == nil || *a.CameraSeats != 4 || a.PaidThrough == nil || !a.PaidThrough.Equal(paid) || a.MemberCount != 0 {
		t.Fatalf("account = %+v", a)
	}
	if len(b.store.members[a.ID]) != 0 {
		t.Fatalf("members = %v, want none: staff are not in a customer's member list", b.store.members[a.ID])
	}

	// The invitation: its token is in the answer once and stored only hashed.
	if len(a.InviteToken) < 40 || a.InviteExpiresAt == nil || time.Until(*a.InviteExpiresAt) < 6*24*time.Hour {
		t.Fatalf("invite = %q until %v", a.InviteToken, a.InviteExpiresAt)
	}
	if len(b.store.invites) != 1 {
		t.Fatalf("invites = %d", len(b.store.invites))
	}
	inv := b.store.invites[0]
	if inv.AccountID != a.ID || inv.TokenHash != hashInvite(a.InviteToken) || inv.TokenHash == a.InviteToken ||
		inv.Role != "admin" || !inv.AllCameras || inv.CreatedBy != "staff" {
		t.Fatalf("stored invite = %+v", inv)
	}

	// The ledger: one row, by the member of staff, for this account.
	if len(b.store.ledger) != 1 {
		t.Fatalf("ledger = %d rows, want 1", len(b.store.ledger))
	}
	row := b.store.ledger[0]
	if row.AccountID == nil || *row.AccountID != a.ID || row.Provider != billing.ProviderStaff ||
		row.Kind != billing.KindStateChanged || row.FromStatus.String != plans.StatusExempt || row.ToStatus.String != plans.StatusActive || row.Actor != "staff" {
		t.Fatalf("ledger row = %+v", row)
	}
	var detail map[string]any
	if err := json.Unmarshal(row.Detail, &detail); err != nil || detail["source"] != "invoice" || detail["camera_seats"] != float64(4) || detail["paid_through"] != paid.Format(time.RFC3339) {
		t.Fatalf("ledger detail = %s (%v)", row.Detail, err)
	}

	// The list shows the same account, without the token.
	rec := call(t, b.h, http.MethodGet, "/v1/staff/accounts?billing_state=active", staff(), nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"Harbour Build"`) || strings.Contains(rec.Body.String(), "invite_token") {
		t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
	}

	// Whoever accepts the invitation is the account's first admin.
	rec = call(t, b.h, http.MethodPost, "/v1/invites/accept", as("dana"), map[string]any{"token": a.InviteToken})
	want(t, rec, 200, "accept")
	if m := decode[struct {
		AccountID int32 `json:"account_id"`
		Member
	}](t, rec.Body.Bytes()); m.AccountID != a.ID || m.UserID != "dana" || m.Role != "admin" || !m.AllCameras {
		t.Fatalf("joined = %+v", m)
	}
	if got := b.store.members[a.ID]; len(got) != 1 || got["dana"] != "admin" {
		t.Fatalf("members after accept = %v", got)
	}
	// She sees it as one of her accounts, in service.
	rec = call(t, b.h, http.MethodGet, "/v1/accounts", as("dana"), nil)
	mine := decode[struct{ Data []Account }](t, rec.Body.Bytes()).Data
	if len(mine) != 1 || mine[0].ID != a.ID || mine[0].Role != "admin" || mine[0].Billing.State != plans.StatusActive || mine[0].Plan == nil || mine[0].Plan.ID != "pro" {
		t.Fatalf("her accounts = %+v", mine)
	}
	// The invitation works once.
	if rec := call(t, b.h, http.MethodPost, "/v1/invites/accept", as("erin"), map[string]any{"token": a.InviteToken}); rec.Code != 409 {
		t.Fatalf("second accept: %d", rec.Code)
	}
}

// Each new field stands alone: a plan without billing, billing with no end
// date and no seats, an invitation for a viewer.
func TestCreateAccountOptionalParts(t *testing.T) {
	b := newBillingHarness(t)

	s, a, _ := createCustomer(t, b, `{"name":"Plan only","plan":"essential"}`)
	if s != 201 || a.Plan != "essential" || a.BillingState != plans.StatusExempt || a.BillingSource != "" || a.MemberCount != 1 ||
		b.store.members[a.ID]["staff"] != "admin" || a.InviteToken != "" || len(b.store.ledger) != 0 {
		t.Fatalf("plan only: %d %+v ledger %d", s, a, len(b.store.ledger))
	}

	s, a, _ = createCustomer(t, b, `{"name":"Open ended","billing":{"source":"invoice"}}`)
	if s != 201 || a.BillingState != plans.StatusActive || a.PaidThrough != nil || a.CameraSeats != nil || a.MemberCount != 1 || len(b.store.ledger) != 1 {
		t.Fatalf("open ended: %d %+v ledger %d", s, a, len(b.store.ledger))
	}

	s, a, _ = createCustomer(t, b, `{"name":"Viewer first","invite":{"role":"viewer","all_cameras":false}}`)
	if s != 201 || a.MemberCount != 0 || a.InviteToken == "" || a.BillingState != plans.StatusExempt {
		t.Fatalf("viewer first: %d %+v", s, a)
	}
	if inv := b.store.invites[len(b.store.invites)-1]; inv.Role != "viewer" || inv.AllCameras || len(inv.VideoIds) != 0 {
		t.Fatalf("viewer invite = %+v", inv)
	}
}

// Without the new fields the operation answers and writes exactly what it
// did before them.
func TestCreateAccountUnchangedWithoutTheNewFields(t *testing.T) {
	b := newBillingHarness(t)
	rec := call(t, b.h, http.MethodPost, "/v1/staff/accounts", staff(), map[string]any{"name": "Docks", "admin_user_id": "carol"})
	want(t, rec, 201, "create")
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"invite_token", "invite_expires_at", "plan", "billing_source", "camera_seats", "paid_through"} {
		if _, ok := raw[k]; ok {
			t.Errorf("answer has %q: %s", k, rec.Body.String())
		}
	}
	a := decode[StaffAccount](t, rec.Body.Bytes())
	if a.Name != "Docks" || a.BillingState != plans.StatusExempt || a.PhotoRetention != plans.RetentionStandard || a.MemberCount != 1 {
		t.Errorf("account = %+v", a)
	}
	if got := b.store.members[a.ID]; len(got) != 1 || got["carol"] != "admin" {
		t.Errorf("members = %v", got)
	}
	if len(b.store.invites) != 0 || len(b.store.ledger) != 0 || b.store.billing[a.ID] != nil || b.store.plans[a.ID].Plan.Valid {
		t.Errorf("wrote more than the account and its admin: invites %d, ledger %d, billing %v, plan %v",
			len(b.store.invites), len(b.store.ledger), b.store.billing[a.ID], b.store.plans[a.ID].Plan)
	}
}

// A refused call names its field and makes nothing.
func TestCreateAccountRefusals(t *testing.T) {
	b := newBillingHarness(t)
	before := len(b.store.apiAccess)
	past := testNow.Add(-time.Hour).Format(time.RFC3339)
	// A missing required property is named by its parent, with the property
	// in the message: that is how the request check reports it everywhere.
	for name, c := range map[string]struct{ body, field string }{
		"admin with invite":   {`{"name":"X","admin_user_id":"carol","invite":{"role":"admin"}}`, "body.admin_user_id"},
		"unknown plan":        {`{"name":"X","plan":"gold"}`, "body.plan"},
		"card billing":        {`{"name":"X","billing":{"source":"stripe"}}`, "body.billing.source"},
		"no source":           {`{"name":"X","billing":{"camera_seats":2}}`, "body.billing"},
		"paid in the past":    {`{"name":"X","billing":{"source":"invoice","paid_through":"` + past + `"}}`, "body.billing.paid_through"},
		"no seats":            {`{"name":"X","billing":{"source":"invoice","camera_seats":0}}`, "body.billing.camera_seats"},
		"too many seats":      {`{"name":"X","billing":{"source":"invoice","camera_seats":501}}`, "body.billing.camera_seats"},
		"invite without role": {`{"name":"X","invite":{}}`, "body.invite"},
		"invite bad role":     {`{"name":"X","invite":{"role":"owner"}}`, "body.invite.role"},
		"restricted admin":    {`{"name":"X","invite":{"role":"admin","all_cameras":false}}`, "body.invite.all_cameras"},
		"picked cameras":      {`{"name":"X","invite":{"role":"viewer","all_cameras":false,"camera_ids":[11]}}`, "body.invite.camera_ids"},
		"blank name":          {`{"name":"  ","plan":"pro"}`, "body.name"},
	} {
		s, _, e := createCustomer(t, b, c.body)
		if s != 422 {
			t.Errorf("%s: status = %d, want 422", name, s)
			continue
		}
		named := false
		for _, f := range e.Fields {
			named = named || f.Field == c.field
		}
		if !named {
			t.Errorf("%s: error %+v does not name %s", name, e, c.field)
		}
	}
	if len(b.store.apiAccess) != before || len(b.store.invites) != 0 || len(b.store.ledger) != 0 {
		t.Errorf("a refused call wrote something: accounts %d→%d, invites %d, ledger %d",
			before, len(b.store.apiAccess), len(b.store.invites), len(b.store.ledger))
	}
}
