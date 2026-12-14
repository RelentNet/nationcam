package apiv1

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
)

// Every response of a member site-conditions, history or frame-conditions
// operation, success or error, tells caches not to keep it.
func TestMemberDataNeverCached(t *testing.T) {
	s := newSiteHarness(t)
	param := regexp.MustCompile(`\{[a-z_]+\}`)
	fill := func(p string) string {
		return param.ReplaceAllStringFunc(p, func(name string) string {
			switch name {
			case "{day}":
				return "2026-07-01"
			case "{file}":
				return "0900.jpg"
			}
			return "424242"
		})
	}
	want := func(id string) string {
		if id == "get-location-lightning" || id == "list-location-lightning-strikes" {
			return "no-store"
		}
		return "private, no-store"
	}
	checked := 0
	for p, item := range s.api.OpenAPI().Paths {
		for method, op := range map[string]*huma.Operation{http.MethodGet: item.Get, http.MethodPut: item.Put, http.MethodPost: item.Post, http.MethodPatch: item.Patch, http.MethodDelete: item.Delete} {
			if op == nil {
				continue
			}
			site := op.OperationID == "get-camera-frame-conditions"
			for _, tag := range op.Tags {
				site = site || tag == tagSite
			}
			if !site {
				continue
			}
			checked++
			var body any
			if method != http.MethodGet {
				body = map[string]any{}
			}
			for who, hdr := range map[string]map[string]string{"no credential": nil, "an outsider": as("bob"), "a member, unknown id": as("alice")} {
				rec := call(t, s.h, method, "/v1"+fill(p), hdr, body)
				if rec.Code < 400 {
					t.Errorf("%s %s: %s answered %d", op.OperationID, p, who, rec.Code)
				}
				if cc := rec.Header().Get("Cache-Control"); cc != want(op.OperationID) {
					t.Errorf("%s: %s: %d with Cache-Control %q, want %q", op.OperationID, who, rec.Code, cc, want(op.OperationID))
				}
			}
		}
	}
	if checked < 12 {
		t.Errorf("only %d operations checked", checked)
	}

	// The lightning feed going stale is a 503, and not a cacheable one.
	s.status[FeedLightning], s.status[FeedStrikes] = http.StatusServiceUnavailable, http.StatusServiceUnavailable
	for _, op := range []string{"/lightning", "/lightning/strikes"} {
		rec := s.get(t, as("alice"), "/locations/7"+op)
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("stale %s: %d, Cache-Control %q", op, rec.Code, rec.Header().Get("Cache-Control"))
		}
	}
	// A frozen private location's 403.
	s.store.setBilling(1, offStates()["frozen"])
	for _, op := range []string{"/weather", "/lightning", "/observations"} {
		rec := s.get(t, as("alice"), "/locations/7"+op)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Header().Get("Cache-Control"), "no-store") {
			t.Errorf("frozen %s: %d, Cache-Control %q", op, rec.Code, rec.Header().Get("Cache-Control"))
		}
	}
}

// The frame list carries stored conditions only with include=conditions,
// and then is as private as the single frame's; without it nothing changes
// (the bytes are pinned by TestFramesWithoutIncludeGolden).
func TestFrameListWithConditionsNeverCached(t *testing.T) {
	r := newCondRig(t)
	with := fmt.Sprintf("/v1/cameras/11/frames?day=%s&include=conditions", condDay)
	without := fmt.Sprintf("/v1/cameras/11/frames?day=%s", condDay)
	if rec := call(t, r.h, http.MethodGet, with, as("alice"), nil); rec.Code != 200 || rec.Header().Get("Cache-Control") != "private, no-store" {
		t.Errorf("with conditions: %d, Cache-Control %q", rec.Code, rec.Header().Get("Cache-Control"))
	}
	if rec := call(t, r.h, http.MethodGet, without, as("alice"), nil); rec.Code != 200 || rec.Header().Get("Cache-Control") != "" {
		t.Errorf("without: %d, Cache-Control %q", rec.Code, rec.Header().Get("Cache-Control"))
	}
	if rec := call(t, r.h, http.MethodGet, "/v1/cameras/11/frames?day=nope&include=conditions", as("alice"), nil); rec.Code != 422 || rec.Header().Get("Cache-Control") != "private, no-store" {
		t.Errorf("with conditions, a bad day: %d, Cache-Control %q", rec.Code, rec.Header().Get("Cache-Control"))
	}
	r.store.setBilling(1, offStates()["frozen"])
	for _, p := range condPaths(11) {
		if rec := call(t, r.h, http.MethodGet, p, as("alice"), nil); rec.Code != 403 || rec.Header().Get("Cache-Control") != "private, no-store" {
			t.Errorf("frozen %s: %d, Cache-Control %q", p, rec.Code, rec.Header().Get("Cache-Control"))
		}
	}
}
