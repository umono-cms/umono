package main

import (
	"strings"
	"testing"
)

// TestCheck checks that check accepts a release tag and rejects a tag with a
// pre-release suffix.
func TestCheck(t *testing.T) {
	result, err := check("v0.11.0")
	if err != nil {
		t.Fatalf("check(\"v0.11.0\") error = %v, want nil", err)
	}
	if !strings.Contains(result, "v0.11.0") {
		t.Fatalf("check(\"v0.11.0\") = %q, want result containing %q", result, "v0.11.0")
	}

	_, err = check("v0.12.0-rc.1")
	if err == nil {
		t.Fatal("check(\"v0.12.0-rc.1\") error = nil, want error")
	}
	if !strings.Contains(err.Error(), "v0.12.0-rc.1") {
		t.Fatalf("check(\"v0.12.0-rc.1\") error = %q, want error containing %q", err, "v0.12.0-rc.1")
	}
}
