package migration

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// forbiddenImports are the packages of the standard library that a migration
// file may not import, by import path.
var forbiddenImports = []string{
	"net",           // Umono makes no request to the outside on its own.
	"os/exec",       // It starts processes.
	"unsafe",        // Umono builds without CGO.
	"C",             // Umono builds without CGO.
	"os",            // It reaches the file system, and a migration changes only the database.
	"io/fs",         // It reaches the file system, and a migration changes only the database.
	"io/ioutil",     // It reaches the file system, and a migration changes only the database.
	"path/filepath", // It reaches the file system, and a migration changes only the database.
	"syscall",       // It reaches the file system, and a migration changes only the database.
	"embed",         // A file embedded with //go:embed does not enter the hash of the migration.
}

// allowedImports are the packages outside the standard library that a
// migration file may import, by import path, with the reason as the value.
// Adding a package to it is a decision of the Migration document, and the
// package is written here with that reason. No package is removed from it: a
// published migration that imports it cannot change.
var allowedImports = map[string]string{}

// forbiddenImport reports whether the package with the given import path is
// one that a migration file may not import: it is in forbiddenImports, or it
// is under net/.
func forbiddenImport(path string) bool {
	if strings.HasPrefix(path, "net/") {
		return true
	}

	for _, forbidden := range forbiddenImports {
		if path == forbidden {
			return true
		}
	}

	return false
}

// isMigrationFile reports whether the file with the given base name is a
// migration file: a Go file whose name, without its extension and with its
// first underscore replaced by a slash, is the name of a migration, as in
// v0.12.0_0-favicon.go for the migration v0.12.0/0-favicon. The files of the
// tests are not migration files.
func isMigrationFile(base string) bool {
	if !strings.HasSuffix(base, ".go") || strings.HasSuffix(base, "_test.go") {
		return false
	}

	name := strings.Replace(strings.TrimSuffix(base, ".go"), "_", "/", 1)
	_, err := parsePosition(name)
	return err == nil
}

// A checkedPackage is a package that has been parsed and type checked. The
// standard field holds the packages of the standard library, by import path.
type checkedPackage struct {
	fset     *token.FileSet
	files    []*ast.File
	pkg      *types.Package
	info     *types.Info
	standard map[string]bool
}

// loadPackage parses and type checks the package of the given directory. It
// parses the files of the package, except the files of the tests, and type
// checks them with the export data that go list gives. It returns the error
// of the parsing, of go list or of the type check.
func loadPackage(dir string) (*checkedPackage, error) {
	fset := token.NewFileSet()

	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read the directory %s: %w", dir, err)
	}

	var files []*ast.File
	imports := make(map[string]bool)
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}

		file, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, 0)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", name, err)
		}
		files = append(files, file)

		for _, spec := range file.Imports {
			path, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return nil, fmt.Errorf("parse %s: %w", name, err)
			}
			if path == "C" || path == "unsafe" {
				continue
			}
			imports[path] = true
		}
	}

	paths := make([]string, 0, len(imports))
	for path := range imports {
		paths = append(paths, path)
	}
	sort.Strings(paths)

	// go list gives the export data of the packages and of their
	// dependencies, and tells which of them are of the standard library.
	args := append([]string{"list", "-e", "-export", "-deps", "-json=ImportPath,Export,Standard"}, paths...)
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("go list in %s: %w: %s", dir, err, stderr.String())
	}

	exports := make(map[string]string)
	standard := make(map[string]bool)
	decoder := json.NewDecoder(bytes.NewReader(stdout.Bytes()))
	for {
		var listed struct {
			ImportPath string
			Export     string
			Standard   bool
		}
		if err := decoder.Decode(&listed); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, fmt.Errorf("decode the output of go list: %w", err)
		}
		exports[listed.ImportPath] = listed.Export
		standard[listed.ImportPath] = listed.Standard
	}

	lookup := func(path string) (io.ReadCloser, error) {
		export, ok := exports[path]
		if !ok || export == "" {
			return nil, fmt.Errorf("package %s has no export file", path)
		}
		return os.Open(export)
	}

	info := &types.Info{Uses: make(map[*ast.Ident]types.Object)}
	conf := types.Config{
		FakeImportC: true,
		Importer:    importer.ForCompiler(fset, "gc", lookup),
	}
	pkg, err := conf.Check(dir, fset, files, info)
	if err != nil {
		return nil, fmt.Errorf("check the package in %s: %w", dir, err)
	}

	return &checkedPackage{
		fset:     fset,
		files:    files,
		pkg:      pkg,
		info:     info,
		standard: standard,
	}, nil
}

// checkMigrationFiles checks the migration files of the package of the given
// directory. A migration file refers to nothing that another file of the
// package declares, except register and registerReplacing: a migration must
// keep working when the code around it changes. It imports only the packages
// that a migration file may import: a migration changes only the database, so
// it makes no request to the outside, starts no process and reaches no file.
// It returns the errors that it finds and the error of the check itself.
func checkMigrationFiles(dir string) ([]error, error) {
	checked, err := loadPackage(dir)
	if err != nil {
		return nil, err
	}

	// The migration files of the package, by base name.
	migrationFiles := make(map[string]*ast.File)
	for _, file := range checked.files {
		base := filepath.Base(checked.fset.Position(file.Pos()).Filename)
		if isMigrationFile(base) {
			migrationFiles[base] = file
		}
	}

	// The objects that a migration file may refer to.
	allowed := make(map[types.Object]bool)
	for _, name := range []string{"register", "registerReplacing"} {
		if obj := checked.pkg.Scope().Lookup(name); obj != nil {
			allowed[obj] = true
		}
	}

	type finding struct {
		file   string
		line   int
		column int
		err    error
	}
	var findings []finding

	for ident, obj := range checked.info.Uses {
		position := checked.fset.Position(ident.Pos())
		base := filepath.Base(position.Filename)
		if _, ok := migrationFiles[base]; !ok {
			continue
		}

		if obj == nil || obj.Pkg() != checked.pkg {
			continue
		}
		declared := filepath.Base(checked.fset.Position(obj.Pos()).Filename)
		if declared == base {
			continue
		}
		if allowed[obj] {
			continue
		}

		findings = append(findings, finding{
			file:   base,
			line:   position.Line,
			column: position.Column,
			err: fmt.Errorf("%s:%d:%d: refers to %s, declared in %s; a migration file refers to nothing declared in another file but register and registerReplacing",
				base, position.Line, position.Column, obj.Name(), declared),
		})
	}

	for base, file := range migrationFiles {
		for _, spec := range file.Imports {
			importPath, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return nil, fmt.Errorf("parse the import in %s: %w", base, err)
			}

			position := checked.fset.Position(spec.Path.Pos())
			_, permitted := allowedImports[importPath]

			switch {
			case forbiddenImport(importPath):
				findings = append(findings, finding{
					file:   base,
					line:   position.Line,
					column: position.Column,
					err: fmt.Errorf("%s:%d:%d: imports %q, which a migration file may not import",
						base, position.Line, position.Column, importPath),
				})
			case !checked.standard[importPath] && !permitted:
				findings = append(findings, finding{
					file:   base,
					line:   position.Line,
					column: position.Column,
					err: fmt.Errorf("%s:%d:%d: imports %q, which is not in the standard library; a migration file imports only the standard library",
						base, position.Line, position.Column, importPath),
				})
			}
		}
	}

	sort.Slice(findings, func(i, j int) bool {
		if findings[i].file != findings[j].file {
			return findings[i].file < findings[j].file
		}
		if findings[i].line != findings[j].line {
			return findings[i].line < findings[j].line
		}
		return findings[i].column < findings[j].column
	})

	errs := make([]error, 0, len(findings))
	for _, f := range findings {
		errs = append(errs, f.err)
	}

	return errs, nil
}

// TestCheckMigrationFilesAcceptsClean checks that the check accepts the
// migration files that refer to nothing that another file of the package
// declares.
func TestCheckMigrationFilesAcceptsClean(t *testing.T) {
	errs, err := checkMigrationFiles("testdata/clean")
	if err != nil {
		t.Fatalf("checkMigrationFiles: got error %v, want no error", err)
	}

	if len(errs) != 0 {
		t.Fatalf("checkMigrationFiles: got %d errors, want none", len(errs))
	}

	for _, err := range errs {
		t.Errorf("checkMigrationFiles: got error %v, want no error", err)
	}
}

// TestCheckMigrationFilesRejectsReferences checks that the check reports the
// references that the migration files of the package make to the objects that
// another file of the package declares.
func TestCheckMigrationFilesRejectsReferences(t *testing.T) {
	errs, err := checkMigrationFiles("testdata/references")
	if err != nil {
		t.Fatalf("checkMigrationFiles: got error %v, want no error", err)
	}

	cases := []struct {
		file   string
		refers string
	}{
		{"v0.1.0_0-function.go", "refers to helper, declared in helper.go"},
		{"v0.1.0_1-constant.go", "refers to table"},
		{"v0.1.0_2-type.go", "refers to row"},
		{"v0.1.0_3-variable.go", "refers to defaults"},
		{"v0.1.0_4-other-migration.go", "refers to shared, declared in v0.1.0_0-function.go"},
	}

	if len(errs) != len(cases) {
		t.Fatalf("checkMigrationFiles: got %d errors, want %d", len(errs), len(cases))
	}

	for i, c := range cases {
		if !strings.Contains(errs[i].Error(), c.file+":") {
			t.Errorf("checkMigrationFiles: got error %v, want one in %s", errs[i], c.file)
		}

		if !strings.Contains(errs[i].Error(), c.refers) {
			t.Errorf("checkMigrationFiles: got error %v, want one that %q", errs[i], c.refers)
		}
	}
}

// TestCheckMigrationFilesRejectsImports checks that the check reports the
// imports that the migration files of the package make: the packages of the
// standard library that a migration file may not import, and the packages
// outside the standard library.
func TestCheckMigrationFilesRejectsImports(t *testing.T) {
	errs, err := checkMigrationFiles("testdata/imports")
	if err != nil {
		t.Fatalf("checkMigrationFiles: got error %v, want no error", err)
	}

	cases := []struct {
		file   string
		path   string
		reason string
	}{
		{"v0.1.0_0-os.go", "os", "which a migration file may not import"},
		{"v0.1.0_1-net.go", "net", "which a migration file may not import"},
		{"v0.1.0_2-net-http.go", "net/http", "which a migration file may not import"},
		{"v0.1.0_3-os-exec.go", "os/exec", "which a migration file may not import"},
		{"v0.1.0_4-unsafe.go", "unsafe", "which a migration file may not import"},
		{"v0.1.0_5-cgo.go", "C", "which a migration file may not import"},
		{"v0.1.0_6-io-fs.go", "io/fs", "which a migration file may not import"},
		{"v0.1.0_7-io-ioutil.go", "io/ioutil", "which a migration file may not import"},
		{"v0.1.0_8-path-filepath.go", "path/filepath", "which a migration file may not import"},
		{"v0.1.0_9-syscall.go", "syscall", "which a migration file may not import"},
		{"v0.1.0_12-embed.go", "embed", "which a migration file may not import"},
		{"v0.1.0_10-gorm.go", "gorm.io/gorm", "which is not in the standard library"},
		{"v0.1.0_11-umono.go", "github.com/umono-cms/umono/internal/models", "which is not in the standard library"},
	}

	if len(errs) != len(cases) {
		t.Fatalf("checkMigrationFiles: got %d errors, want %d", len(errs), len(cases))
	}

	// The errors are sorted by the name of the file, so they are matched by
	// the file and not by their position.
	for _, c := range cases {
		found := 0
		for _, err := range errs {
			if !strings.Contains(err.Error(), c.file+":") {
				continue
			}
			if !strings.Contains(err.Error(), strconv.Quote(c.path)) {
				continue
			}
			if !strings.Contains(err.Error(), c.reason) {
				continue
			}
			found++
		}

		if found != 1 {
			t.Errorf("checkMigrationFiles: got %d errors in %s about %q, want one", found, c.file, c.path)
		}
	}
}

// TestMigrationFiles checks that the migration files of the package refer to
// nothing that another file of the package declares, except register and
// registerReplacing, and import only the packages that a migration file may
// import.
func TestMigrationFiles(t *testing.T) {
	errs, err := checkMigrationFiles(".")
	if err != nil {
		t.Fatalf("checkMigrationFiles: got error %v, want no error", err)
	}

	for _, err := range errs {
		t.Errorf("checkMigrationFiles: got error %v, want no error", err)
	}
}
