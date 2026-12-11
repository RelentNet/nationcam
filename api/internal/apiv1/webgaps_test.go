package apiv1

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
)

// These cover what the web app needed from v1 beyond the groups built for
// integrations: an account's limits, a person's own account on first use, and
// the two camera fields the dashboard reads.

func TestAccountsCarryTheirLimits(t *testing.T) {
	h, _, store := testRouterWithStore(t)
	seedCameras(store)
	tok := mustCreate(t, h, "read:cameras").Token

	for who, headers := range map[string]map[string]string{"member": as("alice"), "token": bearer(tok)} {
		rec := call(t, h, http.MethodGet, "/v1/accounts", headers, nil)
		out := decode[struct{ Data []Account }](t, rec.Body.Bytes())
		if len(out.Data) == 0 || out.Data[0].Limits == nil || *out.Data[0].Limits != (AccountLimits{MaxCameras: 7, CamerasPerDay: 2}) {
			t.Errorf("%s: limits = %+v in %s", who, out.Data, rec.Body.String())
		}
	}

	// With no bound configured the field is left out, not sent as zeros.
	h = routerFor(t, Deps{Store: store})
	rec := call(t, h, http.MethodGet, "/v1/accounts", as("alice"), nil)
	if rec.Code != 200 || strings.Contains(rec.Body.String(), "limits") {
		t.Errorf("unbounded: %d %s", rec.Code, rec.Body.String())
	}
}

func TestEnsurePersonalAccount(t *testing.T) {
	store := newFakeStore()
	seedCameras(store)
	made := 0
	owners := map[int32]string{}
	var api huma.API
	personal := func(_ context.Context, user string) (int32, error) {
		store.mu.Lock()
		defer store.mu.Unlock()
		if user == "broken" {
			return 0, errors.New("database is down")
		}
		for id, own := range store.personal {
			if own && owners[id] == user {
				return id, nil
			}
		}
		made++
		id := int32(90 + made)
		if store.personal == nil {
			store.personal = map[int32]bool{}
		}
		store.personal[id], owners[id] = true, user
		store.apiAccess[id] = false
		store.members[id] = map[string]string{user: "admin"}
		return id, nil
	}
	h := routerFor(t, Deps{Store: store, Limits: Limits{MaxCameras: 7, CamerasPerDay: 2}, PersonalAccount: personal}, &api)
	tok := mustCreate(t, h, TokenScopes...).Token

	want(t, call(t, h, http.MethodPost, "/v1/accounts/personal", nil, nil), 401, "nobody")
	rec := call(t, h, http.MethodPost, "/v1/accounts/personal", bearer(tok), nil)
	want(t, rec, 403, "a token")
	if made != 0 {
		t.Errorf("a refused call made %d accounts", made)
	}

	rec = call(t, h, http.MethodPost, "/v1/accounts/personal", as("newcomer"), nil)
	want(t, rec, 200, "first call")
	first := decode[Account](t, rec.Body.Bytes())
	if !first.Personal || first.Role != "admin" || !first.AllCameras || first.Limits == nil || first.Limits.MaxCameras != 7 {
		t.Errorf("first call: %+v", first)
	}
	rec = call(t, h, http.MethodPost, "/v1/accounts/personal", as("newcomer"), nil)
	want(t, rec, 200, "second call")
	if again := decode[Account](t, rec.Body.Bytes()); again.ID != first.ID || made != 1 {
		t.Errorf("second call: account %d after %d, %d made", again.ID, first.ID, made)
	}
	// It is in the list of accounts from then on.
	rec = call(t, h, http.MethodGet, "/v1/accounts", as("newcomer"), nil)
	if out := decode[struct{ Data []Account }](t, rec.Body.Bytes()); len(out.Data) != 1 || out.Data[0].ID != first.ID {
		t.Errorf("list after: %+v", out)
	}

	// Someone who left their personal account does not get it back by asking.
	store.mu.Lock()
	delete(store.members[first.ID], "newcomer")
	store.mu.Unlock()
	rec = call(t, h, http.MethodPost, "/v1/accounts/personal", as("newcomer"), nil)
	want(t, rec, 409, "after leaving")

	rec = call(t, h, http.MethodPost, "/v1/accounts/personal", as("broken"), nil)
	want(t, rec, 500, "lookup failure")
	if msg := decodeError(t, rec).Message; strings.Contains(msg, "database") {
		t.Errorf("the failure leaked its cause: %q", msg)
	}

	op := api.OpenAPI().Paths["/accounts/personal"].Post
	if op == nil || op.OperationID != "ensure-personal-account" || op.Extensions["x-session-only"] != true {
		t.Errorf("spec: %+v", op)
	}

	// A server without the hook says so instead of failing oddly.
	h = routerFor(t, Deps{Store: store})
	want(t, call(t, h, http.MethodPost, "/v1/accounts/personal", as("newcomer"), nil), 503, "no hook")
}

func TestCameraCarriesLocationStatusAndProjection(t *testing.T) {
	h, _, store := testRouterWithStore(t)
	seedCameras(store)
	for i := range store.cameras {
		if store.cameras[i].VideoID == 11 {
			store.cameras[i].SublocationStatus = "pending"
			store.cameras[i].Projection = json.RawMessage(`{"profile":"axis-p3807-pve","tilt":-45}`)
		}
	}
	type row struct {
		ID             int32           `json:"id"`
		LocationStatus *string         `json:"location_status"`
		Projection     json.RawMessage `json:"projection"`
		StreamID       *string         `json:"stream_id"`
		Source         *string         `json:"source"`
	}
	check := func(who, path string, headers map[string]string, admin bool) {
		t.Helper()
		rec := call(t, h, http.MethodGet, path, headers, nil)
		want(t, rec, 200, who)
		out := decode[struct{ Data []row }](t, rec.Body.Bytes())
		seen := 0
		for _, c := range out.Data {
			switch c.ID {
			case 10:
				seen++
				if c.LocationStatus != nil || string(c.Projection) != "null" {
					t.Errorf("%s: camera 10 without a location or dewarp: status %v, projection %s", who, c.LocationStatus, c.Projection)
				}
			case 11:
				seen++
				var p struct {
					Profile string  `json:"profile"`
					Tilt    float64 `json:"tilt"`
				}
				if err := json.Unmarshal(c.Projection, &p); err != nil || p.Profile != "axis-p3807-pve" || p.Tilt != -45 {
					t.Errorf("%s: camera 11 projection = %s (%v)", who, c.Projection, err)
				}
				if c.LocationStatus == nil || *c.LocationStatus != "pending" {
					t.Errorf("%s: camera 11 location_status = %v", who, c.LocationStatus)
				}
			}
			if !admin && (c.StreamID != nil || c.Source != nil) {
				t.Errorf("%s: camera %d carries the streaming server's details", who, c.ID)
			}
		}
		if seen != 2 {
			t.Errorf("%s: saw %d of cameras 10 and 11 in %s", who, seen, rec.Body.String())
		}
	}
	check("member", "/v1/accounts/1/cameras", as("alice"), false)
	check("token", "/v1/accounts/1/cameras", bearer(mustCreate(t, h, "read:cameras").Token), false)
	check("staff", "/v1/staff/cameras", staff(), true)

	// The single-camera read says the same.
	rec := call(t, h, http.MethodGet, "/v1/cameras/11", as("alice"), nil)
	want(t, rec, 200, "one camera")
	if one := decode[row](t, rec.Body.Bytes()); one.LocationStatus == nil || *one.LocationStatus != "pending" || !strings.Contains(string(one.Projection), "axis-p3807-pve") {
		t.Errorf("one camera: %s", rec.Body.String())
	}
}
