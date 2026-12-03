package dewarp

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

const validProfileJSON = `{"slug":"acme-quad","label":"Acme Quad","sensors":4,"panel_aspect":1.5,"spacing":40,"focal":1,"k1":0,"k2":0,"sensor_pitch":0,"center_y":0.5,"blend":0,"hfov":160,"vfov":80,"vshift":0}`

func TestParseProfile(t *testing.T) {
	p, err := ParseProfile([]byte(validProfileJSON))
	if err != nil {
		t.Fatal(err)
	}
	want := Profile{Slug: "acme-quad", Label: "Acme Quad", Sensors: 4, PanelAspect: 1.5, Spacing: 40, Focal: 1, CenterY: 0.5, HFov: 160, VFov: 80}
	if p != want {
		t.Errorf("ParseProfile = %+v, want %+v", p, want)
	}
	// What a profile marshals to (the export file) parses back to itself.
	for _, b := range Builtins() {
		raw, _ := json.Marshal(b)
		got, err := ParseProfile(raw)
		if err != nil || got != b {
			t.Errorf("round trip of %s = %+v, %v", b.Slug, got, err)
		}
	}
}

func TestParseProfileRejects(t *testing.T) {
	// edit returns the valid profile with one key replaced or removed.
	edit := func(key string, value any) string {
		var m map[string]any
		_ = json.Unmarshal([]byte(validProfileJSON), &m)
		if value == nil {
			delete(m, key)
		} else {
			m[key] = value
		}
		b, _ := json.Marshal(m)
		return string(b)
	}
	for name, tc := range map[string]struct{ raw, want string }{
		"unknown field":     {edit("tilt", 3), "unknown field"},
		"builtin flag":      {edit("builtin", true), "unknown field"},
		"missing number":    {edit("k2", nil), "missing k2"},
		"missing slug":      {edit("slug", nil), "missing slug"},
		"missing label":     {edit("label", nil), "missing label"},
		"empty label":       {edit("label", "  "), "label is required"},
		"padded label":      {edit("label", " Acme"), "label is required"},
		"long label":        {edit("label", strings.Repeat("x", MaxLabelLen+1)), "label is required"},
		"slug upper":        {edit("slug", "Acme"), "slug must be"},
		"slug space":        {edit("slug", "acme quad"), "slug must be"},
		"slug slash":        {edit("slug", "a/b"), "slug must be"},
		"slug empty":        {edit("slug", ""), "slug must be"},
		"slug double dash":  {edit("slug", "a--b"), "slug must be"},
		"slug long":         {edit("slug", strings.Repeat("a", MaxSlugLen+1)), "slug must be"},
		"sensors zero":      {edit("sensors", 0), "sensors must be between 1 and 8"},
		"sensors many":      {edit("sensors", 9), "sensors must be between 1 and 8"},
		"sensors fraction":  {edit("sensors", 2.5), "whole number"},
		"panel_aspect":      {edit("panel_aspect", 5), "panel_aspect must be between 0.25 and 4"},
		"spacing":           {edit("spacing", 10), "spacing must be between 20 and 90"},
		"focal":             {edit("focal", 0), "focal must be between 0.3 and 3"},
		"k1":                {edit("k1", 2), "k1 must be between -1 and 1"},
		"k2":                {edit("k2", -2), "k2 must be between -1 and 1"},
		"sensor_pitch":      {edit("sensor_pitch", 61), "sensor_pitch must be between -60 and 60"},
		"center_y":          {edit("center_y", 0.9), "center_y must be between 0.2 and 0.8"},
		"blend":             {edit("blend", 16), "blend must be between 0 and 15"},
		"hfov":              {edit("hfov", 10), "hfov must be between 30 and 200"},
		"vfov":              {edit("vfov", 121), "vfov must be between 20 and 120"},
		"vshift":            {edit("vshift", 46), "vshift must be between -45 and 45"},
		"number as string":  {edit("focal", "1.0"), "profile:"},
		"null number":       {edit("focal", json.RawMessage("null")), "missing focal"},
		"array":             {`[]`, "profile:"},
		"empty":             {``, "profile:"},
		"trailing data":     {validProfileJSON + ` {}`, "trailing data"},
		"wrapped in object": {`{"profile":` + validProfileJSON + `}`, "unknown field"},
	} {
		if _, err := ParseProfile([]byte(tc.raw)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: ParseProfile error = %v, want one mentioning %q", name, err, tc.want)
		}
	}
}

// A projection's overrides and the profile's own numbers share one range
// table: every profile number at either end of its range is also a valid
// override, so a camera can always be tuned to any value a profile may hold.
func TestProfileAndOverrideRangesAgree(t *testing.T) {
	for _, key := range []string{"spacing", "focal", "k1", "k2", "sensor_pitch", "center_y", "blend", "hfov", "vfov", "vshift"} {
		for _, v := range []float64{Limits[key].Min, Limits[key].Max} {
			raw, _ := json.Marshal(map[string]any{"profile": ProfileAxisP3807, key: v})
			if _, err := Parse(raw); err != nil {
				t.Errorf("override %s=%v: %v", key, v, err)
			}
		}
	}
}

func TestSetProfiles(t *testing.T) {
	t.Cleanup(func() { SetProfiles(nil) })

	acme, err := ParseProfile([]byte(validProfileJSON))
	if err != nil {
		t.Fatal(err)
	}
	// Before it is stored, a camera cannot name it.
	if _, err := Parse([]byte(`{"profile":"acme-quad"}`)); !errors.Is(err, ErrUnknownProfile) {
		t.Fatalf("unknown profile error = %v", err)
	}

	edited := Builtins()[0]
	edited.Focal = 1.2
	edited.HFov = 170
	bad := acme
	bad.Slug, bad.Focal = "bad-one", 99
	skipped := SetProfiles([]Profile{acme, edited, bad})
	if len(skipped) != 1 || !strings.Contains(skipped[0].Error(), "bad-one") {
		t.Errorf("skipped = %v, want the one invalid profile", skipped)
	}

	// The stored profile resolves, with its own numbers.
	q, err := mustParse(t, `{"profile":"acme-quad","tilt":10}`).Resolve()
	if err != nil {
		t.Fatal(err)
	}
	if q.Sensors != 4 || q.PanelAspect != 1.5 || q.Spacing != 40 || q.HFov != 160 || q.Tilt != 10 {
		t.Errorf("acme resolved = %+v", q)
	}
	// A stored row replaces the built-in of the same slug; an override still wins.
	r, _ := mustParse(t, `{"profile":"axis-p3807-pve","hfov":120}`).Resolve()
	if r.Focal != 1.2 || r.HFov != 120 {
		t.Errorf("edited built-in resolved = %+v, want focal 1.2 (stored) and hfov 120 (override)", r)
	}
	if _, ok := LookupProfile("bad-one"); ok {
		t.Error("an invalid stored profile was loaded")
	}
	var slugs []string
	for _, p := range Profiles() {
		slugs = append(slugs, p.Slug)
	}
	if strings.Join(slugs, ",") != "acme-quad,axis-p3807-pve" {
		t.Errorf("Profiles() = %v", slugs)
	}

	// An empty table (or one that lost the row) falls back to the built-in:
	// the camera keeps its dewarp, with the compiled-in numbers.
	SetProfiles(nil)
	r, err = mustParse(t, `{"profile":"axis-p3807-pve"}`).Resolve()
	if err != nil || r.Focal != 1.08 || r.HFov != 180 {
		t.Errorf("fallback resolved = %+v, %v", r, err)
	}
	if _, err := Parse([]byte(`{"profile":"acme-quad"}`)); !errors.Is(err, ErrUnknownProfile) {
		t.Errorf("after the table is emptied, acme error = %v", err)
	}
}
