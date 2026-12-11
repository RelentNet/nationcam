package apiv1

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
)

// In the fake, a member with an entry in picks is a restricted viewer.

func (f *fakeStore) GetAccountV1(_ context.Context, id int32) (db.GetAccountV1Row, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.apiAccess[id]; !ok {
		return db.GetAccountV1Row{}, pgx.ErrNoRows
	}
	row := db.GetAccountV1Row{AccountID: id, Name: fmt.Sprintf("Account %d", id), Personal: f.personal[id]}
	if n, ok := f.names[id]; ok {
		row.Name = n
	}
	for _, l := range f.locs {
		if l.AccountID != nil && *l.AccountID == id {
			row.SublocationCount++
		}
	}
	for _, c := range f.cameras {
		if c.AccountID != nil && *c.AccountID == id {
			row.VideoCount++
		}
	}
	return row, nil
}

func (f *fakeStore) ListMyAccounts(_ context.Context, user string) ([]db.ListMyAccountsRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	rows := []db.ListMyAccountsRow{}
	for id, ms := range f.members {
		if role, ok := ms[user]; ok {
			_, restricted := f.picks[user]
			rows = append(rows, db.ListMyAccountsRow{AccountID: id, Name: fmt.Sprintf("Account %d", id), Personal: f.personal[id], Role: role, AllCameras: !restricted})
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].AccountID < rows[j].AccountID })
	return rows, nil
}

func (f *fakeStore) ListAccountMembers(_ context.Context, id int32) ([]db.ListAccountMembersRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	rows := []db.ListAccountMembersRow{}
	for user, role := range f.members[id] {
		picks, restricted := f.picks[user]
		rows = append(rows, db.ListAccountMembersRow{AccountID: id, UserID: user, Role: role, AllCameras: !restricted, VideoIds: picks})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].UserID < rows[j].UserID })
	return rows, nil
}

func (f *fakeStore) LockAccount(_ context.Context, id int32) (int32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.apiAccess[id]; !ok {
		return 0, pgx.ErrNoRows
	}
	return id, nil
}

func (f *fakeStore) CountAccountAdmins(_ context.Context, id int32) (int32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var n int32
	for _, role := range f.members[id] {
		if role == "admin" {
			n++
		}
	}
	return n, nil
}

func (f *fakeStore) AddAccountMember(_ context.Context, arg db.AddAccountMemberParams) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.members[arg.AccountID][arg.UserID] = arg.Role
	if arg.AllCameras {
		delete(f.picks, arg.UserID)
	} else {
		f.picks[arg.UserID] = []int32{}
	}
	return nil
}

func (f *fakeStore) UpdateAccountMember(_ context.Context, arg db.UpdateAccountMemberParams) error {
	return f.AddAccountMember(context.Background(), db.AddAccountMemberParams(arg))
}

func (f *fakeStore) DeleteAccountMember(_ context.Context, arg db.DeleteAccountMemberParams) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.members[arg.AccountID], arg.UserID)
	delete(f.picks, arg.UserID)
	return nil
}

func (f *fakeStore) ClearMemberVideos(_ context.Context, arg db.ClearMemberVideosParams) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.picks[arg.UserID]; ok {
		f.picks[arg.UserID] = []int32{}
	}
	return nil
}

func (f *fakeStore) AddMemberVideos(_ context.Context, arg db.AddMemberVideosParams) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.picks[arg.UserID] = arg.VideoIds
	return nil
}

func (f *fakeStore) CountAccountVideosIn(_ context.Context, arg db.CountAccountVideosInParams) (int32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var n int32
	for _, c := range f.cameras {
		if c.AccountID != nil && *c.AccountID == arg.AccountID && slices.Contains(arg.VideoIds, c.VideoID) {
			n++
		}
	}
	return n, nil
}

func (f *fakeStore) CreateInvite(_ context.Context, arg db.CreateInviteParams) (int32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	inv := &db.AccountInvite{InviteID: int32(len(f.invites) + 1), AccountID: arg.AccountID, TokenHash: arg.TokenHash,
		Role: arg.Role, AllCameras: arg.AllCameras, VideoIds: arg.VideoIds, CreatedBy: arg.CreatedBy, ExpiresAt: arg.ExpiresAt}
	f.invites = append(f.invites, inv)
	return inv.InviteID, nil
}

func (f *fakeStore) GetInviteByHash(_ context.Context, hash string) (db.AccountInvite, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, inv := range f.invites {
		if inv.TokenHash == hash {
			return *inv, nil
		}
	}
	return db.AccountInvite{}, pgx.ErrNoRows
}

func (f *fakeStore) MarkInviteAccepted(_ context.Context, arg db.MarkInviteAcceptedParams) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, inv := range f.invites {
		if inv.InviteID == arg.InviteID && !inv.AcceptedAt.Valid {
			inv.AcceptedAt = pgtype.Timestamptz{Time: time.Now(), Valid: true}
			inv.AcceptedBy = pgtype.Text{String: arg.AcceptedBy, Valid: true}
			return 1, nil
		}
	}
	return 0, nil
}

type memberList struct {
	Data []Member `json:"data"`
}

type createdInvite struct {
	ID         int32   `json:"id"`
	Token      string  `json:"token"`
	Role       string  `json:"role"`
	AllCameras bool    `json:"all_cameras"`
	CameraIDs  []int32 `json:"camera_ids"`
}

func TestListAccounts(t *testing.T) {
	h, _, store := testRouterWithStore(t)
	seedCameras(store)
	store.members[2]["alice"] = "viewer"
	tok := mustCreate(t, h, "read:cameras").Token

	rec := call(t, h, http.MethodGet, "/v1/accounts", as("alice"), nil)
	var out struct{ Data []Account }
	if out = decode[struct{ Data []Account }](t, rec.Body.Bytes()); rec.Code != 200 || len(out.Data) != 2 ||
		out.Data[0].ID != 1 || out.Data[0].Role != "admin" || out.Data[1].Role != "viewer" || !out.Data[0].AllCameras {
		t.Errorf("alice: %d %+v", rec.Code, out)
	}
	rec = call(t, h, http.MethodGet, "/v1/accounts", bearer(tok), nil)
	if out = decode[struct{ Data []Account }](t, rec.Body.Bytes()); len(out.Data) != 1 || out.Data[0].ID != 1 || out.Data[0].Role != "" || out.Data[0].CameraCount != 4 {
		t.Errorf("token: %+v", out)
	}
	rec = call(t, h, http.MethodGet, "/v1/accounts", as("stranger"), nil)
	if rec.Code != 200 || rec.Body.String() != "{\"data\":[]}\n" {
		t.Errorf("stranger: %d %q", rec.Code, rec.Body.String())
	}
	if rec := call(t, h, http.MethodGet, "/v1/accounts", nil, nil); rec.Code != 401 {
		t.Errorf("nobody: %d", rec.Code)
	}
}

func TestMembers(t *testing.T) {
	h, _, store := testRouterWithStore(t)
	seedCameras(store)
	tok := mustCreate(t, h, "read:members", "write:members").Token
	readOnly := mustCreate(t, h, "read:members").Token
	put := func(headers map[string]string, account int, user string, body any) (int, Member) {
		rec := call(t, h, http.MethodPut, fmt.Sprintf("/v1/accounts/%d/members/%s", account, user), headers, body)
		if rec.Code != 200 {
			decodeError(t, rec)
			return rec.Code, Member{}
		}
		return rec.Code, decode[Member](t, rec.Body.Bytes())
	}

	rec := call(t, h, http.MethodGet, "/v1/accounts/1/members", as("alice"), nil)
	if l := decode[memberList](t, rec.Body.Bytes()); rec.Code != 200 || len(l.Data) != 2 || l.Data[0].UserID != "alice" ||
		l.Data[1].Role != "viewer" || !l.Data[1].AllCameras || l.Data[1].CameraIDs == nil {
		t.Errorf("list: %d %+v", rec.Code, l)
	}
	for name, tc := range map[string]struct {
		headers map[string]string
		account int
		status  int
	}{
		"token": {bearer(tok), 1, 200}, "staff": {staff(), 2, 200}, "viewer": {as("victor"), 1, 403},
		"another account": {as("bob"), 1, 404}, "token, another account": {bearer(tok), 2, 404},
		"staff, no such account": {staff(), 99, 404}, "nobody": {nil, 1, 401},
	} {
		if rec := call(t, h, http.MethodGet, fmt.Sprintf("/v1/accounts/%d/members", tc.account), tc.headers, nil); rec.Code != tc.status {
			t.Errorf("list, %s: %d, want %d", name, rec.Code, tc.status)
		}
	}

	// Restrict victor to two cameras (given unsorted, with a repeat).
	s, m := put(as("alice"), 1, "victor", map[string]any{"role": "viewer", "all_cameras": false, "camera_ids": []int{12, 10, 12}})
	if s != 200 || m.AllCameras || !slices.Equal(m.CameraIDs, []int32{10, 12}) {
		t.Errorf("restrict: %d %+v", s, m)
	}
	// It takes effect on what he sees.
	rec = call(t, h, http.MethodGet, "/v1/accounts/1/cameras", as("victor"), nil)
	if got := ids(decode[cameraList](t, rec.Body.Bytes()).Data); !slices.Equal(got, []int32{10, 12}) {
		t.Errorf("victor now sees %v", got)
	}
	// Back to everything; then promote, by token.
	if s, m := put(as("alice"), 1, "victor", map[string]any{"role": "viewer"}); s != 200 || !m.AllCameras || len(m.CameraIDs) != 0 {
		t.Errorf("unrestrict: %d %+v", s, m)
	}
	if s, m := put(bearer(tok), 1, "victor", map[string]any{"role": "admin"}); s != 200 || m.Role != "admin" {
		t.Errorf("promote: %d %+v", s, m)
	}
	if s, _ := put(as("alice"), 1, "victor", map[string]any{"role": "viewer"}); s != 200 {
		t.Errorf("demote one of two admins: %d", s)
	}

	for name, tc := range map[string]struct {
		headers map[string]string
		account int
		user    string
		body    map[string]any
		status  int
	}{
		"demote the last admin":     {as("alice"), 1, "alice", map[string]any{"role": "viewer"}, 409},
		"restricted admin":          {as("alice"), 1, "victor", map[string]any{"role": "admin", "all_cameras": false}, 422},
		"unknown role":              {as("alice"), 1, "victor", map[string]any{"role": "owner"}, 422},
		"another account's camera":  {as("alice"), 1, "victor", map[string]any{"role": "viewer", "all_cameras": false, "camera_ids": []int{20}}, 422},
		"not a member":              {as("alice"), 1, "nobody", map[string]any{"role": "viewer"}, 404},
		"viewer changes a member":   {as("victor"), 1, "alice", map[string]any{"role": "viewer"}, 403},
		"read-only token":           {bearer(readOnly), 1, "victor", map[string]any{"role": "viewer"}, 403},
		"token, another account":    {bearer(tok), 2, "bob", map[string]any{"role": "viewer"}, 404},
		"member of another account": {as("bob"), 1, "victor", map[string]any{"role": "admin"}, 404},
	} {
		if s, _ := put(tc.headers, tc.account, tc.user, tc.body); s != tc.status {
			t.Errorf("update, %s: %d, want %d", name, s, tc.status)
		}
	}

	// Remove.
	del := func(headers map[string]string, account int, user string) int {
		return call(t, h, http.MethodDelete, fmt.Sprintf("/v1/accounts/%d/members/%s", account, user), headers, nil).Code
	}
	if s := del(as("alice"), 1, "alice"); s != 409 {
		t.Errorf("last admin leaves: %d", s)
	}
	if s := del(as("victor"), 1, "alice"); s != 403 {
		t.Errorf("viewer removes an admin: %d", s)
	}
	if s := del(as("bob"), 1, "victor"); s != 404 {
		t.Errorf("outsider removes: %d", s)
	}
	if s := del(as("stranger"), 1, "stranger"); s != 404 {
		t.Errorf("non-member leaves: %d", s)
	}
	if s := del(as("victor"), 1, "victor"); s != 204 { // a viewer may leave
		t.Errorf("viewer leaves: %d", s)
	}
	if _, still := store.members[1]["victor"]; still {
		t.Error("victor is still a member")
	}
	if s := del(bearer(tok), 1, "nobody"); s != 404 {
		t.Errorf("remove a non-member: %d", s)
	}
}

func TestInvites(t *testing.T) {
	h, _, store := testRouterWithStore(t)
	seedCameras(store)
	tok := mustCreate(t, h, "write:members").Token
	invite := func(headers map[string]string, account int, body any) (int, createdInvite) {
		rec := call(t, h, http.MethodPost, fmt.Sprintf("/v1/accounts/%d/invites", account), headers, body)
		if rec.Code != 201 {
			decodeError(t, rec)
			return rec.Code, createdInvite{}
		}
		return rec.Code, decode[createdInvite](t, rec.Body.Bytes())
	}
	accept := func(headers map[string]string, token string) (int, Member) {
		rec := call(t, h, http.MethodPost, "/v1/invites/accept", headers, map[string]any{"token": token})
		if rec.Code != 200 {
			decodeError(t, rec)
			return rec.Code, Member{}
		}
		return rec.Code, decode[Member](t, rec.Body.Bytes())
	}

	s, inv := invite(as("alice"), 1, map[string]any{"role": "viewer", "all_cameras": false, "camera_ids": []int{11}})
	if s != 201 || len(inv.Token) < 40 || inv.AllCameras || !slices.Equal(inv.CameraIDs, []int32{11}) {
		t.Fatalf("invite: %d %+v", s, inv)
	}
	if store.invites[0].TokenHash == inv.Token || store.invites[0].CreatedBy != "alice" ||
		time.Until(store.invites[0].ExpiresAt) < 6*24*time.Hour {
		t.Errorf("stored invite: %+v", store.invites[0])
	}

	// A token cannot accept; a stranger can, once.
	if s, _ := accept(bearer(tok), inv.Token); s != 403 {
		t.Errorf("token accepts: %d", s)
	}
	if s, _ := accept(as("alice"), inv.Token); s != 409 { // already a member; the invite stays unused
		t.Errorf("member accepts: %d", s)
	}
	s, m := accept(as("nina"), inv.Token)
	if s != 200 || m.UserID != "nina" || m.Role != "viewer" || m.AllCameras || !slices.Equal(m.CameraIDs, []int32{11}) {
		t.Errorf("accept: %d %+v", s, m)
	}
	rec := call(t, h, http.MethodGet, "/v1/accounts/1/cameras", as("nina"), nil)
	if got := ids(decode[cameraList](t, rec.Body.Bytes()).Data); !slices.Equal(got, []int32{11}) {
		t.Errorf("nina sees %v", got)
	}
	if s, _ := accept(as("omar"), inv.Token); s != 409 {
		t.Errorf("second use: %d", s)
	}
	if s, _ := accept(as("omar"), "not-an-invite"); s != 404 {
		t.Errorf("unknown invite: %d", s)
	}
	if s, _ := accept(nil, inv.Token); s != 401 {
		t.Errorf("nobody accepts: %d", s)
	}

	// Expired.
	_, old := invite(bearer(tok), 1, map[string]any{"role": "admin"})
	if store.invites[1].CreatedBy == "" || store.invites[1].CreatedBy == "alice" {
		t.Errorf("token invite recorded against %q", store.invites[1].CreatedBy)
	}
	store.invites[1].ExpiresAt = time.Now().Add(-time.Minute)
	rec = call(t, h, http.MethodPost, "/v1/invites/accept", as("omar"), map[string]any{"token": old.Token})
	if e := decodeError(t, rec); rec.Code != http.StatusGone || e.Code != "gone" {
		t.Errorf("expired: %d %+v", rec.Code, e)
	}

	for name, tc := range map[string]struct {
		headers map[string]string
		account int
		body    map[string]any
		status  int
	}{
		"viewer invites":           {as("victor"), 1, map[string]any{"role": "viewer"}, 403},
		"another account":          {as("bob"), 1, map[string]any{"role": "viewer"}, 404},
		"token, another account":   {bearer(tok), 2, map[string]any{"role": "viewer"}, 404},
		"no role":                  {as("alice"), 1, map[string]any{}, 422},
		"another account's camera": {as("alice"), 1, map[string]any{"role": "viewer", "all_cameras": false, "camera_ids": []int{20}}, 422},
	} {
		if s, _ := invite(tc.headers, tc.account, tc.body); s != tc.status {
			t.Errorf("invite, %s: %d, want %d", name, s, tc.status)
		}
	}
}
