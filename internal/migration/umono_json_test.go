package migration

import (
	"encoding/json"
	"os"
	"sort"
	"testing"
)

// TestUmonoJSONListsTheMigrations checks that the migrations key of umono.json
// maps the name of every migration file of the package to the SHA-256 of the
// file, and holds nothing else.
func TestUmonoJSONListsTheMigrations(t *testing.T) {
	data, err := os.ReadFile("../../umono.json")
	if err != nil {
		t.Fatalf("os.ReadFile(../../umono.json): %v", err)
	}

	var f struct {
		Migrations map[string]string `json:"migrations"`
	}
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatalf("json.Unmarshal(umono.json): %v", err)
	}
	if f.Migrations == nil {
		t.Fatalf("umono.json has no migrations; run go generate ./internal/migration")
	}

	want, err := Hashes(".")
	if err != nil {
		t.Fatalf("Hashes: %v", err)
	}

	for _, name := range sortedKeys(want) {
		got, ok := f.Migrations[name]
		switch {
		case !ok:
			t.Errorf("umono.json is stale: migration %s is missing; run go generate ./internal/migration", name)
		case got != want[name]:
			t.Errorf("umono.json is stale: migration %s has hash %s, want %s; run go generate ./internal/migration", name, got, want[name])
		}
	}

	for _, name := range sortedKeys(f.Migrations) {
		if _, ok := want[name]; !ok {
			t.Errorf("umono.json is stale: migration %s has no file; run go generate ./internal/migration", name)
		}
	}
}

// TestMigrationFilesAreRegistered checks that every migration file of the
// package registers a migration, so umono.json lists only the migrations that
// run. That every migration is registered in the file of its name is checked
// by TestRegisteredMigrations.
func TestMigrationFilesAreRegistered(t *testing.T) {
	files, err := Hashes(".")
	if err != nil {
		t.Fatalf("Hashes: %v", err)
	}

	names := make(map[string]bool, len(registered))
	for _, m := range registered {
		names[m.name] = true
	}

	for _, name := range sortedKeys(files) {
		if !names[name] {
			t.Errorf("migration file of %s registers no migration of that name", name)
		}
	}
}

// sortedKeys returns the keys of m in sorted order.
func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
