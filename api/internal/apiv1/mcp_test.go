package apiv1

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type rpcReply struct {
	ID     json.RawMessage `json:"id"`
	Error  *rpcError       `json:"error"`
	Result struct {
		ProtocolVersion string `json:"protocolVersion"`
		Tools           []struct {
			Name        string         `json:"name"`
			Description string         `json:"description"`
			InputSchema map[string]any `json:"inputSchema"`
			Annotations map[string]any `json:"annotations"`
		} `json:"tools"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	} `json:"result"`
}

func rpc(t *testing.T, h http.Handler, headers map[string]string, method string, params any) (*httptest.ResponseRecorder, rpcReply) {
	t.Helper()
	rec := call(t, h, http.MethodPost, "/v1/mcp", headers, map[string]any{"jsonrpc": "2.0", "id": 7, "method": method, "params": params})
	var r rpcReply
	if rec.Code == 200 {
		if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil {
			t.Fatalf("%s: not JSON-RPC: %v (%s)", method, err, rec.Body.String())
		}
		if string(r.ID) != "7" {
			t.Errorf("%s: id %s", method, r.ID)
		}
	}
	return rec, r
}

func TestMCPHandshakeAndTools(t *testing.T) {
	h, _, store := testRouterWithStore(t)
	seedCameras(store)
	reader := bearer(mustCreate(t, h, "read:cameras").Token)

	rec, r := rpc(t, h, reader, "initialize", map[string]any{"protocolVersion": "2025-03-26"})
	if rec.Code != 200 || r.Result.ProtocolVersion != "2025-03-26" {
		t.Errorf("initialize: %d %s", rec.Code, rec.Body.String())
	}
	if _, r := rpc(t, h, reader, "initialize", map[string]any{"protocolVersion": "1999-01-01"}); r.Result.ProtocolVersion != mcpVersions[0] {
		t.Errorf("unknown version answered %q", r.Result.ProtocolVersion)
	}
	if rec, _ := rpc(t, h, reader, "ping", nil); rec.Code != 200 {
		t.Errorf("ping: %d", rec.Code)
	}
	// A notification gets 202 and no body.
	rec = call(t, h, http.MethodPost, "/v1/mcp", reader, map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
	if rec.Code != 202 || rec.Body.Len() != 0 {
		t.Errorf("notification: %d %q", rec.Code, rec.Body.String())
	}

	// No credential: 401 for every method, before anything is revealed.
	for _, m := range []string{"initialize", "tools/list", "tools/call"} {
		rec, _ := rpc(t, h, nil, m, map[string]any{"name": "nope", "arguments": map[string]any{}})
		if rec.Code != 401 || rec.Header().Get("WWW-Authenticate") == "" {
			t.Errorf("%s without a credential: %d", m, rec.Code)
		}
	}
	if rec, _ := rpc(t, h, bearer("nc_live_nope"), "tools/list", nil); rec.Code != 401 {
		t.Errorf("bad token: %d", rec.Code)
	}

	// A token sees only the tools its scopes allow.
	_, r = rpc(t, h, reader, "tools/list", nil)
	names := map[string]bool{}
	for _, tool := range r.Result.Tools {
		names[tool.Name] = true
		if tool.Description == "" || tool.InputSchema["type"] != "object" {
			t.Errorf("tool %s is incomplete: %+v", tool.Name, tool)
		}
		if strings.Contains(mustJSON(tool.InputSchema), "$ref") {
			t.Errorf("tool %s still has a $ref in its schema", tool.Name)
		}
	}
	for _, want := range []string{"list_account_cameras", "get_camera", "get_camera_status", "get_credential", "list_webhook_events"} {
		if !names[want] {
			t.Errorf("a read:cameras token should see %s; has %v", want, names)
		}
	}
	for _, not := range []string{"pause_camera", "create_account_webhook", "accept_invite", "create_account_token", "get_camera_still"} {
		if names[not] {
			t.Errorf("a read:cameras token should not see %s", not)
		}
	}
	// A signed-in admin sees writes and session-only tools, but no files.
	_, r = rpc(t, h, as("alice"), "tools/list", nil)
	names = map[string]bool{}
	for _, tool := range r.Result.Tools {
		names[tool.Name] = true
		if tool.Name == "create_account_webhook" {
			body, _ := tool.InputSchema["properties"].(map[string]any)["body"].(map[string]any)
			if body == nil || body["properties"].(map[string]any)["url"] == nil {
				t.Errorf("create_account_webhook body schema: %s", mustJSON(tool.InputSchema))
			}
		}
		if tool.Name == "delete_camera" && tool.Annotations["destructiveHint"] != true {
			t.Errorf("delete_camera is not marked destructive")
		}
	}
	if !names["pause_camera"] || !names["accept_invite"] || !names["create_account_webhook"] {
		t.Errorf("session tools: %v", names)
	}
	for n := range names {
		if strings.Contains(n, "still") || n == "get_camera_frame" {
			t.Errorf("file operation offered as a tool: %s", n)
		}
	}

	if _, r := rpc(t, h, reader, "resources/list", nil); r.Error == nil || r.Error.Code != -32601 {
		t.Errorf("unknown method: %+v", r.Error)
	}
	if rec := callRaw(t, h, http.MethodPost, "/v1/mcp", reader, `[{"jsonrpc":"2.0","id":1,"method":"ping"}]`); !strings.Contains(rec.Body.String(), "-32600") {
		t.Errorf("batch: %s", rec.Body.String())
	}
	if rec := callRaw(t, h, http.MethodPost, "/v1/mcp", reader, `{nope`); !strings.Contains(rec.Body.String(), "-32700") {
		t.Errorf("bad JSON: %s", rec.Body.String())
	}
	if rec := call(t, h, http.MethodGet, "/v1/mcp", reader, nil); rec.Code != 405 {
		t.Errorf("GET: %d", rec.Code)
	}
}

func mustJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

func TestMCPToolCalls(t *testing.T) {
	h, _, store := testRouterWithStore(t)
	seedCameras(store)
	reader := bearer(mustCreate(t, h, "read:cameras").Token)
	tool := func(headers map[string]string, name string, args map[string]any) (int, bool, string) {
		rec, r := rpc(t, h, headers, "tools/call", map[string]any{"name": name, "arguments": args})
		if rec.Code != 200 || r.Error != nil || len(r.Result.Content) != 1 {
			return rec.Code, true, rec.Body.String()
		}
		return rec.Code, r.Result.IsError, r.Result.Content[0].Text
	}

	// Path and query arguments reach the operation; numbers may come as numbers.
	_, isErr, text := tool(reader, "list_account_cameras", map[string]any{"account_id": 1, "limit": 2})
	page := decode[struct {
		Data       []Camera `json:"data"`
		NextCursor string   `json:"next_cursor"`
	}](t, []byte(text))
	if isErr || len(page.Data) != 2 || page.NextCursor == "" {
		t.Fatalf("list_account_cameras: %v %s", isErr, text)
	}
	_, _, text = tool(reader, "list_account_cameras", map[string]any{"account_id": 1, "limit": 2, "cursor": page.NextCursor})
	if next := decode[struct{ Data []Camera }](t, []byte(text)); len(next.Data) == 0 || next.Data[0].ID == page.Data[0].ID {
		t.Errorf("second page: %s", text)
	}
	if _, isErr, text := tool(reader, "get_camera", map[string]any{"camera_id": 10}); isErr || decode[Camera](t, []byte(text)).ID != 10 {
		t.Errorf("get_camera: %v %s", isErr, text)
	}

	// The operation's own rules apply: another account's camera is not found,
	// a missing scope is forbidden; both come back as tool errors with the
	// API's envelope.
	if _, isErr, text := tool(reader, "get_camera", map[string]any{"camera_id": 20}); !isErr || !strings.Contains(text, `"not_found"`) {
		t.Errorf("another account's camera: %v %s", isErr, text)
	}
	if _, isErr, text := tool(reader, "pause_camera", map[string]any{"camera_id": 10}); !isErr || !strings.Contains(text, `"forbidden"`) {
		t.Errorf("without the scope: %v %s", isErr, text)
	}
	if store.cameras[0].Status != "active" {
		t.Errorf("a refused tool call changed the camera")
	}

	// Writes, with a body.
	if _, isErr, text := tool(as("alice"), "update_camera", map[string]any{"camera_id": 10, "body": map[string]any{"name": "Dock"}}); isErr || decode[Camera](t, []byte(text)).Name != "Dock" {
		t.Errorf("update_camera: %v %s", isErr, text)
	}
	if _, isErr, text := tool(as("alice"), "update_camera", map[string]any{"camera_id": 10, "body": map[string]any{"name": ""}}); !isErr || !strings.Contains(text, "validation_failed") {
		t.Errorf("invalid body: %v %s", isErr, text)
	}
	if _, isErr, text := tool(as("alice"), "delete_camera", map[string]any{"camera_id": 12}); isErr || !strings.Contains(text, "204") {
		t.Errorf("delete_camera: %v %s", isErr, text)
	}

	// Bad calls.
	if _, isErr, text := tool(reader, "get_camera", map[string]any{}); !isErr || !strings.Contains(text, "camera_id") {
		t.Errorf("missing argument: %v %s", isErr, text)
	}
	if _, isErr, text := tool(reader, "get_camera", map[string]any{"camera_id": 10, "extra": 1}); !isErr || !strings.Contains(text, "extra") {
		t.Errorf("unknown argument: %v %s", isErr, text)
	}
	if _, isErr, text := tool(reader, "get_camera", map[string]any{"camera_id": "10/../../accounts"}); !isErr {
		t.Errorf("path escape: %s", text)
	}
	if _, r := rpc(t, h, reader, "tools/call", map[string]any{"name": "nope"}); r.Error == nil || r.Error.Code != -32602 {
		t.Errorf("unknown tool: %+v", r.Error)
	}
}
