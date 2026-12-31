package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/umono-cms/umono/internal/migration"
	"github.com/umono-cms/umono/internal/service"
	"github.com/umono-cms/umono/internal/sqlite"
)

// takeUpdateBackup takes the update backup of umono.db right before the
// first change of the pending migrations: VACUUM INTO
// service.UpdateBackupTempName, renamed to service.UpdateBackupName, which
// replaces the backup of an earlier update. Then it records the backup in
// .update-pending. A backup half written by a process that died is never
// taken for one: only the rename makes it the backup.
//
// An empty database is not backed up. Its backup would replace the good
// backup of an earlier update when umono.db was removed or moved, and could
// be taken for a real one. While an update waits for the start, an empty
// database is backed up too, because the previous version does not open a
// database with the migrations of the new one.
func takeUpdateBackup(ctx context.Context, startup *service.UpdateStartup) error {
	if !startup.Attempting() {
		empty, err := emptyDB(ctx, "umono.db")
		if err != nil {
			return err
		}
		if empty {
			return nil
		}
	}

	if err := removeDB(service.UpdateBackupTempName); err != nil {
		return err
	}

	if err := copyDB(ctx, "umono.db", service.UpdateBackupTempName); err != nil {
		return err
	}

	if err := os.Rename(service.UpdateBackupTempName, service.UpdateBackupName); err != nil {
		return err
	}

	return startup.BackupTaken()
}

// emptyDB reports whether the database at path is empty: it has no table, or
// only the migrations table without a row. It opens the database read only, so
// it does not create it and does not write it.
func emptyDB(ctx context.Context, path string) (bool, error) {
	db, err := sql.Open(sqlite.DriverName, sqlite.WithMattnDefaults("file:"+path+"?mode=ro"))
	if err != nil {
		return false, err
	}
	defer db.Close()

	return migration.Empty(ctx, db)
}

// activeThemesError is the active themes that fail the checks of startup.
type activeThemesError struct {
	failures []service.ActiveThemeFailure
}

// Error returns one line per failure: the path of the theme and the reason
// it fails.
func (e *activeThemesError) Error() string {
	lines := make([]string, 0, len(e.failures))
	for _, f := range e.failures {
		lines = append(lines, fmt.Sprintf("%s: %s", f.Path, f.Err))
	}

	return strings.Join(lines, "\n")
}

// rollbackReason returns the reason and the detail of the rollback of an
// update whose start failed with err: migration with "<name>: <error>" for a
// *migration.FailedError, theme with the Error() of an *activeThemesError,
// and startup with err.Error() for any other error. It uses errors.As.
func rollbackReason(err error) (reason, detail string) {
	var failed *migration.FailedError
	if errors.As(err, &failed) {
		return service.UpdateReasonMigration, fmt.Sprintf("%s: %s", failed.Name, failed.Err)
	}

	var themes *activeThemesError
	if errors.As(err, &themes) {
		return service.UpdateReasonTheme, themes.Error()
	}

	return service.UpdateReasonStartup, err.Error()
}
