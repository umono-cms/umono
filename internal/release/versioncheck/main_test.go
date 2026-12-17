package main

import (
	"strings"
	"testing"
)

// testCase is a test case of check: the tag of a release, the content of the
// umono.json of the release and whether check fails on them. The wantInError
// is the version of the umono.json as it appears in the error, next to the
// tag.
type testCase struct {
	name        string
	tag         string
	umonoJSON   string
	wantErr     bool
	wantInError string
}

// TestCheck checks that check passes when the version in the umono.json is the
// version of the tag, and fails when the version is another version, when it
// is not a string, when the umono.json has no version key and when the tag has
// a pre-release suffix.
func TestCheck(t *testing.T) {
	tests := []testCase{
		{
			name: "the version of the tag",
			tag:  "v0.11.0",
			umonoJSON: `{
  "theme_api_current": 2,
  "theme_api_min": 1,
  "version": "0.11.0"
}
`,
		},
		{
			name: "an older version",
			tag:  "v0.11.0",
			umonoJSON: `{
  "theme_api_current": 2,
  "theme_api_min": 1,
  "version": "0.10.0"
}
`,
			wantErr:     true,
			wantInError: `"0.10.0"`,
		},
		{
			name: "a version with a v prefix",
			tag:  "v0.11.0",
			umonoJSON: `{
  "theme_api_current": 2,
  "theme_api_min": 1,
  "version": "v0.11.0"
}
`,
			wantErr:     true,
			wantInError: `"v0.11.0"`,
		},
		{
			name: "no version key",
			tag:  "v0.11.0",
			umonoJSON: `{
  "theme_api_current": 2,
  "theme_api_min": 1
}
`,
			wantErr: true,
		},
		{
			name: "a null version",
			tag:  "v0.11.0",
			umonoJSON: `{
  "theme_api_current": 2,
  "theme_api_min": 1,
  "version": null
}
`,
			wantErr: true,
		},
		{
			name: "a number as version",
			tag:  "v0.11.0",
			umonoJSON: `{
  "theme_api_current": 2,
  "theme_api_min": 1,
  "version": 11
}
`,
			wantErr: true,
		},
		{
			name: "a tag with a pre-release suffix",
			tag:  "v0.12.0-rc.1",
			umonoJSON: `{
  "theme_api_current": 2,
  "theme_api_min": 1,
  "version": "0.12.0-rc.1"
}
`,
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			result, err := check(tc.tag, []byte(tc.umonoJSON))
			if tc.wantErr {
				if err == nil {
					t.Fatalf("check(%q) = %q, want error", tc.tag, result)
				}
				if !strings.Contains(err.Error(), tc.tag) {
					t.Fatalf("check(%q) error = %q, want error containing %q", tc.tag, err, tc.tag)
				}
				if tc.wantInError != "" && !strings.Contains(err.Error(), tc.wantInError) {
					t.Fatalf("check(%q) error = %q, want error containing %q", tc.tag, err, tc.wantInError)
				}
				return
			}
			if err != nil {
				t.Fatalf("check(%q) error = %v, want nil", tc.tag, err)
			}
			if !strings.Contains(result, tc.tag) {
				t.Fatalf("check(%q) = %q, want result containing %q", tc.tag, result, tc.tag)
			}
		})
	}
}
