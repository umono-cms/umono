package sqlite

import (
	"bytes"
	"io/fs"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// mattn/go-sqlite3 compiles SQLite with CGO, and Umono builds without CGO. No
// package and no test of Umono may depend on it, not even through another
// module.
func TestNothingImportsMattn(t *testing.T) {
	const (
		root  = "../.."
		mattn = "github.com/mattn/go-sqlite3"
	)

	// go test does not see which files go list reads, so it would repeat a
	// cached result after a new import. It does see the directories that the
	// test reads, and runs the test again when a file in them changes.
	filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() && d.Name() == ".git" {
			return fs.SkipDir
		}
		return nil
	})

	cmd := exec.Command("go", "list", "-deps", "-test", "-tags", "e2e,migrationresult",
		"-f", `{{.ImportPath}}:{{range .Imports}} {{.}}{{end}}`, "./...")
	cmd.Dir = root
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("go list: %v\n%s", err, stderr.String())
	}

	for line := range strings.Lines(stdout.String()) {
		pkg, imports, _ := strings.Cut(line, ":")
		for _, path := range strings.Fields(imports) {
			if path == mattn {
				t.Errorf("%s imports %s", pkg, mattn)
			}
		}
	}
}
