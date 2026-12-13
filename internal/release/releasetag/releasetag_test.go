package releasetag

import (
	"fmt"
	"strings"
	"testing"
)

// TestParse checks that Parse reads the tags of the form vMAJOR.MINOR.PATCH
// and rejects the tags of any other form.
func TestParse(t *testing.T) {
	tests := []struct {
		name    string
		tag     string
		want    Version
		wantErr bool
	}{
		{name: "patch release", tag: "v0.9.3", want: Version{Major: 0, Minor: 9, Patch: 3}},
		{name: "two digit minor", tag: "v0.10.0", want: Version{Major: 0, Minor: 10, Patch: 0}},
		{name: "first major release", tag: "v1.0.0", want: Version{Major: 1, Minor: 0, Patch: 0}},
		{name: "all zeroes", tag: "v0.0.0", want: Version{Major: 0, Minor: 0, Patch: 0}},
		{name: "two digit numbers", tag: "v10.20.30", want: Version{Major: 10, Minor: 20, Patch: 30}},
		{name: "pre-release suffix", tag: "v0.12.0-rc.1", wantErr: true},
		{name: "build suffix", tag: "v0.12.0+build.1", wantErr: true},
		{name: "missing patch", tag: "v0.12", wantErr: true},
		{name: "no v prefix", tag: "0.12.0", wantErr: true},
		{name: "leading zero in minor", tag: "v0.012.0", wantErr: true},
		{name: "leading zero in major", tag: "v01.0.0", wantErr: true},
		{name: "leading zero in patch", tag: "v0.1.00", wantErr: true},
		{name: "capital v prefix", tag: "V0.1.0", wantErr: true},
		{name: "too many numbers", tag: "v0.1.0.0", wantErr: true},
		{name: "empty tag", tag: "", wantErr: true},
		{name: "leading space", tag: " v0.1.0", wantErr: true},
		{name: "number too large for an int", tag: "v99999999999999999999.0.0", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Parse(tt.tag)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("Parse(%q) = %+v, want an error", tt.tag, got)
				}
				if want := fmt.Sprintf("%q", tt.tag); !strings.Contains(err.Error(), want) {
					t.Errorf("Parse(%q) error = %q, want it to contain %s", tt.tag, err, want)
				}
				if want := "vMAJOR.MINOR.PATCH"; !strings.Contains(err.Error(), want) {
					t.Errorf("Parse(%q) error = %q, want it to contain %s", tt.tag, err, want)
				}
				return
			}

			if err != nil {
				t.Fatalf("Parse(%q) error = %q, want none", tt.tag, err)
			}
			if got != tt.want {
				t.Errorf("Parse(%q) = %+v, want %+v", tt.tag, got, tt.want)
			}
		})
	}
}
