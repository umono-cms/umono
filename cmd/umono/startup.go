package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/umono-cms/umono/internal/migration"
	"github.com/umono-cms/umono/internal/service"
)

// takeUpdateBackup takes the update backup of umono.db right before the
// first change of the pending migrations: VACUUM INTO
// service.UpdateBackupTempName, renamed to service.UpdateBackupName, which
// replaces the backup of an earlier update. Then it records the backup in
// .update-pending. A backup half written by a process that died is never
// taken for one: only the rename makes it the backup.
func takeUpdateBackup(ctx context.Context, startup *service.UpdateStartup) error {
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
