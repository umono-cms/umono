package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"

	"github.com/umono-cms/umono"
	"github.com/umono-cms/umono/internal/migration"
	"github.com/umono-cms/umono/internal/repository"
	"github.com/umono-cms/umono/internal/service"
	"github.com/umono-cms/umono/internal/sqlite"
)

// checkDBPath is the copy of the database that the check mode migrates, in
// the project directory.
const checkDBPath = "umono.db.check"

// migrate applies the pending migrations of the check. Only tests replace it.
var migrate = migration.Run

// checkReport is the report of the check mode. It is a contract between
// versions: an older binary or the CLI reads the report of a newer binary, and
// readers ignore the fields they do not know.
type checkReport struct {
	// Version is the version of the binary that wrote the report.
	Version string `json:"version"`
	// Passed tells whether the check found no failure.
	Passed bool `json:"passed"`
	// Failures are the failures of the check, in the order they were found.
	Failures []checkFailure `json:"failures"`
}

// checkFailure is a failure of the check mode. Kind is "migration", "theme"
// or "database".
type checkFailure struct {
	// Kind is the kind of the failure: "migration", "theme" or "database".
	Kind string `json:"kind"`
	// Migration is the name of the migration that failed.
	Migration string `json:"migration,omitempty"`
	// Theme is the install path of the theme that failed.
	Theme string `json:"theme,omitempty"`
	// Rule is the rule of the check of the theme that failed.
	Rule string `json:"rule,omitempty"`
	// Reason is the reason of the refusal of the database.
	Reason string `json:"reason,omitempty"`
	// Error is the message of the failure.
	Error string `json:"error,omitempty"`
}

// runCheck runs the check mode and writes its report to stdout. It returns
// the exit code of the binary: 0 when the check passed, 1 when it failed or
// when it could not run.
func runCheck(ctx context.Context, stdout, stderr io.Writer) int {
	report, err := check(ctx, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "check: %v\n", err)
		return 1
	}

	if err := json.NewEncoder(stdout).Encode(report); err != nil {
		return 1
	}

	if !report.Passed {
		return 1
	}
	return 0
}

// check runs the checks of the check mode and returns their report. The
// check mode runs the new binary before it replaces the running one, in the
// project directory, with the check argument: it starts no server, makes no
// request and does not write the live database. It copies the database,
// applies the pending migrations to the copy, checks the state of the
// database, applies the checks of startup that need no network to the active
// themes, removes the copy and writes only the report to stdout, every log
// to stderr.
func check(ctx context.Context, logs io.Writer) (report checkReport, err error) {
	report = checkReport{Version: umono.Version, Failures: []checkFailure{}}

	if err := removeDB(checkDBPath); err != nil {
		return report, err
	}
	defer func() {
		removeErr := removeDB(checkDBPath)
		if err == nil {
			err = removeErr
		}
	}()

	if err := copyDB(ctx, "umono.db", checkDBPath); err != nil {
		return report, err
	}

	db, err := openDB(checkDBPath, logs)
	if err != nil {
		return report, err
	}
	sqlDB, err := db.DB()
	if err != nil {
		return report, err
	}
	defer sqlDB.Close()

	if err := migrate(ctx, sqlDB); err != nil {
		var refused *migration.RefusedError
		var failed *migration.FailedError
		switch {
		case errors.As(err, &refused):
			report.Failures = append(report.Failures, checkFailure{
				Kind:   "database",
				Reason: refused.Reason,
				Error:  refused.Message,
			})
		case errors.As(err, &failed):
			report.Failures = append(report.Failures, checkFailure{
				Kind:      "migration",
				Migration: failed.Name,
				Error:     failed.Err.Error(),
			})
		default:
			return report, err
		}
		// The themes are not checked, because the models of the binary need
		// the migrated schema.
		return report, nil
	}

	themes := service.NewThemeService(
		"themes",
		"themes-pending",
		service.NewContractService(repository.NewContractRepository(db)),
		repository.NewThemeRepository(db),
		nil,
	)
	failures, err := themes.CheckActive(ctx)
	if err != nil {
		return report, err
	}
	for _, f := range failures {
		report.Failures = append(report.Failures, checkFailure{
			Kind:  "theme",
			Theme: f.Path,
			Rule:  f.Err.Error(),
		})
	}

	report.Passed = len(report.Failures) == 0

	return report, nil
}

// copyDB copies the database src to dst. The read only connection cannot
// write the live database, and does not create it when it does not exist;
// VACUUM INTO writes a consistent copy while the site runs and does not
// write over an existing file.
func copyDB(ctx context.Context, src, dst string) error {
	db, err := sql.Open(sqlite.DriverName, sqlite.WithMattnDefaults("file:"+src+"?mode=ro"))
	if err != nil {
		return err
	}
	defer db.Close()

	if _, err := db.ExecContext(ctx, "VACUUM INTO ?", dst); err != nil {
		return err
	}

	return nil
}

// removeDB removes the database at path and its side files. The ones that do
// not exist are ignored. A database file and its side files are one whole: a
// hot journal left next to an old copy would be applied to the next copy of
// the same name.
func removeDB(path string) error {
	for _, name := range []string{path, path + "-journal", path + "-wal", path + "-shm"} {
		if err := os.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}
