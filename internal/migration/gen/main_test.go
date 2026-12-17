package main

import (
	"encoding/json"
	"reflect"
	"testing"
)

// TestUpdateKeepsOtherKeys checks that update writes the migrations and keeps
// every other key, and that its output ends with a newline.
func TestUpdateKeepsOtherKeys(t *testing.T) {
	in, err := json.Marshal(map[string]any{
		"min_cli_version": "0.4.0",
		"theme_api_min":   1,
		"migrations":      map[string]string{"v0.1.0/0-old": "aa"},
	})
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}

	out, err := update(in, map[string]string{
		"v0.11.0/1-second": "bb",
		"v0.11.0/0-first":  "cc",
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if len(out) == 0 || out[len(out)-1] != '\n' {
		t.Fatalf("update output does not end with newline: got %q", out)
	}

	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("json.Unmarshal(out): %v", err)
	}
	want := map[string]any{
		"min_cli_version": "0.4.0",
		"theme_api_min":   float64(1),
		"migrations": map[string]any{
			"v0.11.0/0-first":  "cc",
			"v0.11.0/1-second": "bb",
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("update result mismatch: got %v, want %v", got, want)
	}
}

// TestUpdateIsDeterministic checks that update writes the keys in sorted
// order, so the same values give the same bytes.
func TestUpdateIsDeterministic(t *testing.T) {
	in := []byte(`{"version": "0.11.0", "min_cli_version": "0.6.0"}`)

	out, err := update(in, map[string]string{
		"v0.11.0/1-second": "bb",
		"v0.11.0/0-first":  "cc",
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}

	want := "{\n" +
		"  \"migrations\": {\n" +
		"    \"v0.11.0/0-first\": \"cc\",\n" +
		"    \"v0.11.0/1-second\": \"bb\"\n" +
		"  },\n" +
		"  \"min_cli_version\": \"0.6.0\",\n" +
		"  \"version\": \"0.11.0\"\n" +
		"}\n"
	if string(out) != want {
		t.Fatalf("update: got %q, want %q", out, want)
	}
}

// TestUpdateWritesNilAsEmptyObject checks that update writes an empty object,
// not null, when there is no migration.
func TestUpdateWritesNilAsEmptyObject(t *testing.T) {
	out, err := update([]byte(`{}`), nil)
	if err != nil {
		t.Fatalf("update: %v", err)
	}

	want := "{\n  \"migrations\": {}\n}\n"
	if string(out) != want {
		t.Fatalf("update: got %q, want %q", out, want)
	}
}

// TestUpdateRejectsNonObject checks that update returns an error when the
// data is not a JSON object.
func TestUpdateRejectsNonObject(t *testing.T) {
	if _, err := update([]byte("[]"), map[string]string{}); err == nil {
		t.Fatalf("update([]byte(\"[]\"), {}) returned no error; want an error")
	}
}
