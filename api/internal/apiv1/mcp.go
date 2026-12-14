package apiv1

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"sort"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/go-chi/chi/v5"
)

// The AI connector (DAN-600): the same operations as the rest of v1, offered
// as Model Context Protocol tools at POST /api/v1/mcp.
//
// Nothing is implemented twice. The tool list is built from the OpenAPI
// document, and a tool call is turned back into the HTTP request it stands
// for and served by the v1 router in this process, with the caller's own
// credential. So a tool can do exactly what the operation can: same scope
// check, same account rules, same rate limit, same errors.

// mcpVersions are the protocol revisions this server speaks, newest first.
var mcpVersions = []string{"2025-06-18", "2025-03-26", "2024-11-05"}

const mcpPath = "/mcp"

// mcpBodyLimit bounds one JSON-RPC message.
const mcpBodyLimit = 1 << 20

type mcpTool struct {
	Name        string         `json:"name"`
	Title       string         `json:"title,omitempty"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Annotations map[string]any `json:"annotations,omitempty"`

	method      string
	path        string // with {placeholders}
	pathParams  []string
	queryParams []string
	hasBody     bool
	scopes      []string
	tags        []string
	sessionOnly bool
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// mcpTools turns every JSON operation in the spec into a tool. Operations
// that answer with a file (stills, frames) are left out: a tool result is
// text.
func mcpTools(api huma.API) ([]*mcpTool, error) {
	raw, err := json.Marshal(api.OpenAPI())
	if err != nil {
		return nil, err
	}
	var spec struct {
		Paths map[string]map[string]struct {
			OperationID string                `json:"operationId"`
			Summary     string                `json:"summary"`
			Description string                `json:"description"`
			Tags        []string              `json:"tags"`
			Security    []map[string][]string `json:"security"`
			Parameters  []struct {
				Name        string         `json:"name"`
				In          string         `json:"in"`
				Description string         `json:"description"`
				Required    bool           `json:"required"`
				Schema      map[string]any `json:"schema"`
			} `json:"parameters"`
			RequestBody *struct {
				Content map[string]struct {
					Schema map[string]any `json:"schema"`
				} `json:"content"`
			} `json:"requestBody"`
			Responses map[string]struct {
				Content map[string]any `json:"content"`
			} `json:"responses"`
		} `json:"paths"`
		Components struct {
			Schemas map[string]map[string]any `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(raw, &spec); err != nil {
		return nil, err
	}
	sessionOnly := map[string]bool{}
	for _, item := range api.OpenAPI().Paths {
		for _, op := range []*huma.Operation{item.Get, item.Post, item.Put, item.Patch, item.Delete} {
			if op != nil && op.Metadata["session_only"] == true {
				sessionOnly[op.OperationID] = true
			}
		}
	}

	var tools []*mcpTool
	for path, item := range spec.Paths {
		for method, op := range item {
			file := false
			for status, resp := range op.Responses {
				if !strings.HasPrefix(status, "2") {
					continue
				}
				for ct := range resp.Content {
					if !strings.Contains(ct, "json") {
						file = true
					}
				}
			}
			// An operation that takes no credential is not for a person or a
			// script (the payment provider's webhook): never a tool.
			if file || op.OperationID == "" || len(op.Security) == 0 {
				continue
			}
			t := &mcpTool{
				Name:        strings.ReplaceAll(op.OperationID, "-", "_"),
				Title:       op.Summary,
				Description: strings.TrimSpace(op.Summary + ". " + op.Description),
				method:      strings.ToUpper(method),
				path:        path,
				tags:        op.Tags,
				sessionOnly: sessionOnly[op.OperationID],
			}
			for _, alt := range op.Security {
				t.scopes = alt[securityScheme]
			}
			props := map[string]any{}
			required := []string{}
			for _, p := range op.Parameters {
				if p.In != "path" && p.In != "query" {
					continue
				}
				s := inlineRefs(p.Schema, spec.Components.Schemas, 0).(map[string]any)
				if p.Description != "" {
					s["description"] = p.Description
				}
				props[p.Name] = s
				if p.In == "path" {
					t.pathParams = append(t.pathParams, p.Name)
					required = append(required, p.Name)
				} else {
					t.queryParams = append(t.queryParams, p.Name)
					if p.Required {
						required = append(required, p.Name)
					}
				}
			}
			if op.RequestBody != nil {
				if c, ok := op.RequestBody.Content["application/json"]; ok {
					t.hasBody = true
					body := inlineRefs(c.Schema, spec.Components.Schemas, 0).(map[string]any)
					delete(body, "$schema")
					props["body"] = body
					required = append(required, "body")
				}
			}
			sort.Strings(required)
			t.InputSchema = map[string]any{"type": "object", "properties": props, "additionalProperties": false}
			if len(required) > 0 {
				t.InputSchema["required"] = required
			}
			switch t.method {
			case http.MethodGet:
				t.Annotations = map[string]any{"readOnlyHint": true}
			case http.MethodDelete:
				t.Annotations = map[string]any{"readOnlyHint": false, "destructiveHint": true}
			default:
				t.Annotations = map[string]any{"readOnlyHint": false, "destructiveHint": false}
			}
			tools = append(tools, t)
		}
	}
	sort.Slice(tools, func(i, j int) bool { return tools[i].Name < tools[j].Name })
	return tools, nil
}

// inlineRefs replaces every {"$ref": "#/components/schemas/X"} with X itself,
// so a tool's schema stands alone.
func inlineRefs(v any, schemas map[string]map[string]any, depth int) any {
	switch x := v.(type) {
	case map[string]any:
		if ref, ok := x["$ref"].(string); ok && depth < 12 {
			if target, ok := schemas[strings.TrimPrefix(ref, "#/components/schemas/")]; ok {
				return inlineRefs(target, schemas, depth+1)
			}
		}
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = inlineRefs(val, schemas, depth)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = inlineRefs(val, schemas, depth)
		}
		return out
	case nil:
		return map[string]any{}
	}
	return v
}

// registerMCP serves the connector on r, the router v1 is mounted on.
func registerMCP(r chi.Router, api huma.API) {
	var tools []*mcpTool // built on first use: every operation is registered by then
	var byName map[string]*mcpTool
	load := func() error {
		if tools != nil {
			return nil
		}
		ts, err := mcpTools(api)
		if err != nil {
			return err
		}
		m := make(map[string]*mcpTool, len(ts))
		for _, t := range ts {
			m[t.Name] = t
		}
		tools, byName = ts, m
		return nil
	}
	if err := load(); err != nil {
		panic("apiv1: cannot build the connector's tools: " + err.Error())
	}

	// inner serves one v1 request in this process as the caller.
	inner := func(req *http.Request, method, target string, body []byte) *httptest.ResponseRecorder {
		// Start routing afresh: without this chi would continue from /mcp.
		ctx := context.WithValue(req.Context(), chi.RouteCtxKey, (*chi.Context)(nil))
		sub, _ := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
		// The visitor header travels with the credential: it is only read
		// for the website's own.
		for _, h := range []string{"Authorization", siteVisitorHeader} {
			if a := req.Header.Get(h); a != "" {
				sub.Header.Set(h, a)
			}
		}
		if body != nil {
			sub.Header.Set("Content-Type", "application/json")
		}
		sub.RemoteAddr = req.RemoteAddr
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, sub)
		return rec
	}

	r.Post(mcpPath, func(w http.ResponseWriter, req *http.Request) {
		raw, err := io.ReadAll(http.MaxBytesReader(w, req.Body, mcpBodyLimit))
		if err != nil {
			writeRPC(w, nil, nil, &rpcError{-32700, "the message is too large or could not be read"})
			return
		}
		var msg rpcRequest
		if err := json.Unmarshal(raw, &msg); err != nil || msg.JSONRPC != "2.0" || msg.Method == "" {
			code, text := -32700, "the body is not JSON"
			if err == nil || bytes.HasPrefix(bytes.TrimSpace(raw), []byte("[")) {
				code, text = -32600, "send one JSON-RPC 2.0 request per call; batches are not supported"
			}
			writeRPC(w, nil, nil, &rpcError{code, text})
			return
		}

		// Every message needs a credential. A tool call is checked by the
		// operation it runs; anything else is checked here.
		var cred CredentialOutput
		checked := func() bool {
			rec := inner(req, http.MethodGet, "/credential", nil)
			if rec.Code != http.StatusOK {
				for k, v := range rec.Header() {
					w.Header()[k] = v
				}
				w.WriteHeader(rec.Code)
				_, _ = w.Write(rec.Body.Bytes())
				return false
			}
			_ = json.Unmarshal(rec.Body.Bytes(), &cred.Body)
			return true
		}
		if msg.Method != "tools/call" && !checked() {
			return
		}
		if len(msg.ID) == 0 { // a notification: nothing to answer
			w.WriteHeader(http.StatusAccepted)
			return
		}

		switch msg.Method {
		case "initialize":
			var p struct {
				ProtocolVersion string `json:"protocolVersion"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			version := mcpVersions[0]
			if slices.Contains(mcpVersions, p.ProtocolVersion) {
				version = p.ProtocolVersion
			}
			writeRPC(w, msg.ID, map[string]any{
				"protocolVersion": version,
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "nationcam", "title": "NationCam", "version": Version},
				"instructions": "NationCam cameras, locations, archive, members and webhooks for one account, and the public catalogue (the tools with catalogue in their name: what nationcam.com shows everyone). " +
					"Each tool is one operation of the NationCam API (" + PublicPath + "); path and query values are top-level arguments and a JSON body goes in `body`. " +
					"Lists are paged: pass `next_cursor` back as `cursor`. Errors come back as the API's error envelope.",
			}, nil)
		case "ping":
			writeRPC(w, msg.ID, map[string]any{}, nil)
		case "tools/list":
			p := &Principal{Kind: cred.Body.Kind, Admin: cred.Body.Admin, Scopes: cred.Body.Scopes}
			list := make([]*mcpTool, 0, len(tools))
			for _, t := range tools {
				// Only what this credential could call.
				if p.mayCall(t.tags, t.scopes) && !(t.sessionOnly && p.Kind != "session") {
					list = append(list, t)
				}
			}
			writeRPC(w, msg.ID, map[string]any{"tools": list}, nil)
		case "tools/call":
			var p struct {
				Name      string                     `json:"name"`
				Arguments map[string]json.RawMessage `json:"arguments"`
			}
			// A call that never reaches an operation is still only answered
			// to someone with a credential.
			if err := json.Unmarshal(msg.Params, &p); err != nil {
				if checked() {
					writeRPC(w, msg.ID, nil, &rpcError{-32602, "params must be {name, arguments}"})
				}
				return
			}
			t, ok := byName[p.Name]
			if !ok {
				if checked() {
					writeRPC(w, msg.ID, nil, &rpcError{-32602, fmt.Sprintf("unknown tool %q", p.Name)})
				}
				return
			}
			target, body, err := t.request(p.Arguments)
			if err != nil {
				if checked() {
					writeRPC(w, msg.ID, toolResult(err.Error(), true), nil)
				}
				return
			}
			rec := inner(req, t.method, target, body)
			if rec.Code == http.StatusUnauthorized {
				// No credential is a transport matter, not a tool failure.
				w.Header().Set("WWW-Authenticate", "Bearer")
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write(rec.Body.Bytes())
				return
			}
			for _, h := range []string{"RateLimit-Limit", "RateLimit-Remaining", "RateLimit-Reset", "Retry-After"} {
				if v := rec.Header().Get(h); v != "" {
					w.Header().Set(h, v)
				}
			}
			text := strings.TrimSpace(rec.Body.String())
			if text == "" {
				text = fmt.Sprintf("Done (HTTP %d).", rec.Code)
			}
			writeRPC(w, msg.ID, toolResult(text, rec.Code >= 400), nil)
		default:
			writeRPC(w, msg.ID, nil, &rpcError{-32601, fmt.Sprintf("method %q is not supported", msg.Method)})
		}
	})

	// The connector answers each POST with one JSON message; it has no
	// stream to open.
	r.Get(mcpPath, func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Allow", http.MethodPost)
		writeRawError(w, req, http.StatusMethodNotAllowed, "the connector takes POST only")
	})
}

// request builds the path, query and body of the operation from a tool
// call's arguments.
func (t *mcpTool) request(args map[string]json.RawMessage) (string, []byte, error) {
	text := func(raw json.RawMessage) string {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			return s
		}
		return strings.TrimSpace(string(raw)) // numbers and booleans as written
	}
	known := map[string]bool{"body": t.hasBody}
	path := t.path
	for _, name := range t.pathParams {
		known[name] = true
		raw, ok := args[name]
		if !ok || string(raw) == "null" || text(raw) == "" {
			return "", nil, fmt.Errorf("argument %q is required", name)
		}
		path = strings.ReplaceAll(path, "{"+name+"}", url.PathEscape(text(raw)))
	}
	q := url.Values{}
	for _, name := range t.queryParams {
		known[name] = true
		raw, ok := args[name]
		if !ok || string(raw) == "null" {
			continue
		}
		var many []json.RawMessage
		if json.Unmarshal(raw, &many) == nil {
			parts := make([]string, len(many))
			for i, m := range many {
				parts[i] = text(m)
			}
			q.Set(name, strings.Join(parts, ","))
			continue
		}
		q.Set(name, text(raw))
	}
	for name := range args {
		if !known[name] {
			return "", nil, fmt.Errorf("unknown argument %q", name)
		}
	}
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var body []byte
	if t.hasBody {
		body = args["body"]
		if len(body) == 0 {
			return "", nil, fmt.Errorf("argument %q is required", "body")
		}
	}
	return path, body, nil
}

func toolResult(text string, isError bool) map[string]any {
	return map[string]any{"content": []map[string]any{{"type": "text", "text": text}}, "isError": isError}
}

func writeRPC(w http.ResponseWriter, id json.RawMessage, result any, e *rpcError) {
	if id == nil {
		id = json.RawMessage("null")
	}
	resp := rpcResponse{JSONRPC: "2.0", ID: id, Error: e}
	if e == nil {
		resp.Result = result
	}
	writeJSON(w, http.StatusOK, resp)
}
