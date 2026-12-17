package migration

import (
	"database/sql"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// checkList checks that the given list of migrations is well formed: every
// migration is registered in the file of its name, the names are of the form
// vX.Y.Z/<number>-<name>, every name is unique, the number of every migration
// is unique within its version and a migration is replaced by at most one
// migration.
func checkList(list []migration) error {
	for _, m := range list {
		want := strings.ReplaceAll(m.name, "/", "_") + ".go"
		if m.file != want {
			return fmt.Errorf("migration %s is registered in %s, not in %s", m.name, m.file, want)
		}
	}

	_, err := order(list)
	return err
}

// m returns a migration with the given name that replaces the given
// migration, registered in the file of its name, that changes nothing.
func m(name, replaces string) migration {
	return migration{
		name:     name,
		replaces: replaces,
		up:       func(tx *sql.Tx) error { return nil },
		file:     strings.ReplaceAll(name, "/", "_") + ".go",
	}
}

// TestRegisteredMigrations checks that every migration of Umono is named
// vX.Y.Z/<number>-<name>, that the number is unique within its version, that
// the migration is registered in the file of its name and that at most one
// migration replaces a migration.
func TestRegisteredMigrations(t *testing.T) {
	if err := checkList(registered); err != nil {
		t.Fatalf("checkList: got error %v, want no error", err)
	}
}

// TestParsePosition checks that parsePosition accepts the names of the
// migrations and refuses the others.
func TestParsePosition(t *testing.T) {
	cases := []struct {
		name  string
		valid bool
		want  position
	}{
		{name: "v0.12.0/0-favicon", valid: true, want: position{major: 0, minor: 12, patch: 0, number: 0}},
		{name: "v0.12.0/10-site-context", valid: true, want: position{major: 0, minor: 12, patch: 0, number: 10}},
		{name: "v1.0.0/123-a1-b2", valid: true, want: position{major: 1, minor: 0, patch: 0, number: 123}},
		{name: "v0.12.0/01-favicon"},
		{name: "v0.12.0/0"},
		{name: "v0.12.0/0-"},
		{name: "v0.12.0/0-Favicon"},
		{name: "v0.12.0/0-site_context"},
		{name: "v0.12.0/0--a"},
		{name: "0.12.0/0-a"},
		{name: "v0.12/0-a"},
		{name: "v01.12.0/0-a"},
		{name: "v0.12.0-rc.1/0-a"},
		{name: "v0.12.0/a-0"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parsePosition(tc.name)
			if !tc.valid {
				if err == nil {
					t.Fatalf("parsePosition(%q): got no error, want an error", tc.name)
				}
				return
			}
			if err != nil {
				t.Fatalf("parsePosition(%q): got error %v, want no error", tc.name, err)
			}
			if got != tc.want {
				t.Fatalf("parsePosition(%q): got %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}

// TestCheckListRejects checks that checkList refuses the lists of migrations
// that are not well formed.
func TestCheckListRejects(t *testing.T) {
	wrongFile := m("v0.12.0/0-a", "")
	wrongFile.file = "v0.12.0_0-b.go"

	cases := []struct {
		name    string
		list    []migration
		wantErr string
	}{
		{
			name:    "wrong file",
			list:    []migration{wrongFile},
			wantErr: "registered in v0.12.0_0-b.go",
		},
		{
			name:    "bad name",
			list:    []migration{m("v0.12.0/01-a", "")},
			wantErr: "is not of the form",
		},
		{
			name:    "same number",
			list:    []migration{m("v0.12.0/0-a", ""), m("v0.12.0/0-b", "")},
			wantErr: "have the same version and number",
		},
		{
			name: "replaced twice",
			list: []migration{
				m("v0.12.0/0-a", ""),
				m("v0.12.1/0-b", "v0.12.0/0-a"),
				m("v0.12.2/0-c", "v0.12.0/0-a"),
			},
			wantErr: "is replaced by both",
		},
		{
			name:    "missing replaced",
			list:    []migration{m("v0.12.1/0-b", "v0.12.0/0-a")},
			wantErr: "which is not a migration",
		},
		{
			name: "cycle",
			list: []migration{
				m("v0.12.0/0-a", "v0.12.1/0-b"),
				m("v0.12.1/0-b", "v0.12.0/0-a"),
			},
			wantErr: "form a cycle",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := checkList(tc.list)
			if err == nil {
				t.Fatalf("checkList: got no error, want an error")
			}
			if message := err.Error(); !strings.Contains(message, tc.wantErr) {
				t.Fatalf("error: got %q, want it to contain %q", message, tc.wantErr)
			}
		})
	}
}

// TestCheckListAccepts checks that checkList accepts a list of migrations
// that replaces another one.
func TestCheckListAccepts(t *testing.T) {
	list := []migration{
		m("v0.12.0/0-a", ""),
		m("v0.12.0/1-b", ""),
		m("v0.12.1/0-c", "v0.12.0/0-a"),
		m("v0.12.2/0-d", "v0.12.1/0-c"),
	}

	if err := checkList(list); err != nil {
		t.Fatalf("checkList: got error %v, want no error", err)
	}
}

// TestReplacementsOf checks that replacementsOf returns the migrations that
// replace another, mapped to the name of the migration they replace, and that
// it returns an empty map when no migration replaces another.
func TestReplacementsOf(t *testing.T) {
	list := []migration{
		m("v0.11.0/0-a", ""),
		m("v0.11.0/1-b", ""),
		m("v0.12.0/0-c", "v0.11.0/1-b"),
	}

	want := map[string]string{"v0.12.0/0-c": "v0.11.0/1-b"}

	if got := replacementsOf(list); !reflect.DeepEqual(got, want) {
		t.Fatalf("replacementsOf: got %v, want %v", got, want)
	}

	empty := replacementsOf(nil)
	if empty == nil {
		t.Fatalf("replacementsOf(nil): got nil, want an empty map")
	}
	if len(empty) != 0 {
		t.Fatalf("replacementsOf(nil): got %v, want an empty map", empty)
	}
}

// TestRegisterRecordsTheFileOfTheCaller checks that register and
// registerReplacing record the file of the caller. The file of a migration is
// the file that calls register or registerReplacing, which the test of the
// file names relies on.
func TestRegisterRecordsTheFileOfTheCaller(t *testing.T) {
	saved := registered
	t.Cleanup(func() { registered = saved })

	register("v0.12.0/0-a", func(tx *sql.Tx) error { return nil })
	registerReplacing("v0.12.1/0-b", "v0.12.0/0-a", func(tx *sql.Tx) error { return nil })

	if len(registered) < 2 {
		t.Fatalf("registered: got %d migrations, want at least 2", len(registered))
	}

	want := []migration{
		{name: "v0.12.0/0-a", replaces: ""},
		{name: "v0.12.1/0-b", replaces: "v0.12.0/0-a"},
	}

	last := registered[len(registered)-2:]
	for i, got := range last {
		if got.name != want[i].name {
			t.Fatalf("migration %d: got name %q, want %q", i, got.name, want[i].name)
		}
		if got.replaces != want[i].replaces {
			t.Fatalf("migration %d: got replaces %q, want %q", i, got.replaces, want[i].replaces)
		}
		if got.file != "registry_test.go" {
			t.Fatalf("migration %d: got file %q, want %q", i, got.file, "registry_test.go")
		}
	}
}
