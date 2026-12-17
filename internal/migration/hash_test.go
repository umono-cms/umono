package migration

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// writeFiles writes the files to the directory dir, by base name.
func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()

	for base, content := range files {
		if err := os.WriteFile(filepath.Join(dir, base), []byte(content), 0o644); err != nil {
			t.Fatalf("os.WriteFile(%s): %v", base, err)
		}
	}
}

// TestHashes checks that Hashes maps the name of every migration file of the
// directory to the SHA-256 of its bytes, and skips the files that are not
// migration files.
func TestHashes(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"v0.1.0_0-first.go":      "package migration\n\n// first\n",
		"v0.1.0_1-second.go":     "package migration\n\n// second\n",
		"helper.go":              "package migration\n",
		"v0.1.0_2-third_test.go": "package migration\n",
		"v0.1.0_3-fourth.sql":    "SELECT 1;\n",
		"v0.1.0_04-leading.go":   "package migration\n",
	})
	if err := os.Mkdir(filepath.Join(dir, "v0.1.0_5-directory.go"), 0o755); err != nil {
		t.Fatalf("os.Mkdir: %v", err)
	}

	got, err := Hashes(dir)
	if err != nil {
		t.Fatalf("Hashes: got error %v, want no error", err)
	}

	want := map[string]string{
		"v0.1.0/0-first":  "5c8ce4101d6309782aded58ec57872db9e7beadce772865844efda543421ae1c",
		"v0.1.0/1-second": "e5806576a421f034ffb8b000d1ba9b06ffe19e5e87a752083fd909dc9f88981f",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Hashes: got %v, want %v", got, want)
	}
}

// TestHashesEmpty checks that Hashes returns an empty map, not nil, for a
// directory without a migration file.
func TestHashesEmpty(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"helper.go": "package migration\n"})

	got, err := Hashes(dir)
	if err != nil {
		t.Fatalf("Hashes: got error %v, want no error", err)
	}

	if got == nil || len(got) != 0 {
		t.Fatalf("Hashes: got %#v, want an empty map", got)
	}
}

// TestHashesMissingDirectory checks that Hashes returns an error for a
// directory that does not exist.
func TestHashesMissingDirectory(t *testing.T) {
	if _, err := Hashes(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatalf("Hashes: got no error, want one")
	}
}
