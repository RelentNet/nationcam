package main

import "testing"

func TestSentryOptionsRelease(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		release, commit           string
		buildRelease, buildCommit string
		want                      string
	}{
		{"runtime release", " api@v2\t", "abc", "api@v1", "def", "api@v2"},
		{"runtime commit", " \t", " abc ", "api@v1", "def", "abc"},
		{"blank compose values", "", "", " api's v1 ", "def", "api's v1"},
		{"build commit", "", " ", "\t", " def ", "def"},
		{"no release metadata", "", "", "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("SENTRY_RELEASE", tc.release)
			t.Setenv("SOURCE_COMMIT", tc.commit)
			t.Setenv("BUILD_SENTRY_RELEASE", tc.buildRelease)
			t.Setenv("BUILD_SOURCE_COMMIT", tc.buildCommit)
			opts := sentryOptions("test-dsn")
			if opts.Release != tc.want {
				t.Errorf("Release = %q, want %q", opts.Release, tc.want)
			}
			if opts.Dsn != "test-dsn" || opts.SendDefaultPII || opts.EnableTracing {
				t.Error("unexpected Sentry DSN, PII or tracing settings")
			}
		})
	}
}
