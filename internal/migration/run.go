package migration

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
)

// createTable creates the table that holds the record of the applied
// migrations, one row per name. The table is frozen: its name, its column and
// the meaning of the column never change and no migration touches it, so
// every later version of Umono can read the record.
const createTable = "CREATE TABLE IF NOT EXISTS migrations (name TEXT NOT NULL PRIMARY KEY)"

// Run applies the pending migrations of Umono. A database without a record of
// the applied migrations is handled first by adopt: an empty one gets every
// migration, one of v0.10 gets only the baseline in its record, and an older
// one is refused unchanged. Run refuses a database whose record has a name
// that the binary does not know, or that skips a migration, and then runs
// nothing.
func Run(ctx context.Context, db *sql.DB) error {
	return RunBackedUp(ctx, db, nil)
}

// RunBackedUp is Run, but it calls backup once, right before the first
// change that a pending migration makes to the database: before adopt
// records the baseline of a database of v0.10, or before the first pending
// migration is applied. backup is not called when no migration is pending or
// when the database is refused. When backup returns an error, no migration
// is applied and RunBackedUp returns the error, wrapped with "back up the
// database: %w".
func RunBackedUp(ctx context.Context, db *sql.DB, backup func(ctx context.Context) error) error {
	before := backupOnce(ctx, backup)

	if err := adopt(ctx, db, before); err != nil {
		return err
	}

	return run(ctx, db, registered, before)
}

// backupOnce returns a function that calls backup at most once, and returns
// the error of the first call again on the later calls. It returns a function
// that does nothing when backup is nil.
func backupOnce(ctx context.Context, backup func(ctx context.Context) error) func() error {
	if backup == nil {
		return func() error { return nil }
	}

	called := false
	var err error

	return func() error {
		if !called {
			called = true
			err = backup(ctx)
			if err != nil {
				err = fmt.Errorf("back up the database: %w", err)
			}
		}

		return err
	}
}

// run applies the pending migrations of list to db. It stops with an error
// before it changes anything when the record of the database does not fit the
// migrations of the binary. before is called right before the first pending
// migration is applied; it is never called when no migration is pending.
func run(ctx context.Context, db *sql.DB, list []migration, before func() error) error {
	slots, err := order(list)
	if err != nil {
		return err
	}

	if _, err := db.ExecContext(ctx, createTable); err != nil {
		return fmt.Errorf("create the migrations table: %w", err)
	}

	rows, err := db.QueryContext(ctx, "SELECT name FROM migrations")
	if err != nil {
		return fmt.Errorf("read the migrations table: %w", err)
	}
	defer rows.Close()

	applied := make(map[string]bool, len(list))
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return fmt.Errorf("read the migrations table: %w", err)
		}
		applied[name] = true
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read the migrations table: %w", err)
	}

	known := make(map[string]bool, len(list))
	for _, m := range list {
		known[m.name] = true
	}

	names := make([]string, 0, len(applied))
	for name := range applied {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		if !known[name] {
			return &RefusedError{Reason: ReasonUnknownName, Message: fmt.Sprintf("the database has migration %s, which this binary does not know: the database is newer than the binary", name)}
		}
	}

	// A slot is applied when any of its migrations is in the record.
	slotApplied := func(s slot) bool {
		for _, m := range s {
			if applied[m.name] {
				return true
			}
		}
		return false
	}

	// The name of a slot is the name of the last migration of the slot that is
	// in the record, or the name of the last migration of the slot when none
	// of them is in the record.
	slotName := func(s slot) string {
		name := ""
		for _, m := range s {
			if applied[m.name] {
				name = m.name
			}
		}
		if name == "" {
			name = s[len(s)-1].name
		}
		return name
	}

	// The migrations of a slot that is not applied must come before the
	// migrations of the slots that are applied.
	missing := -1
	for i, s := range slots {
		if !slotApplied(s) {
			if missing < 0 {
				missing = i
			}
			continue
		}
		if missing < 0 {
			continue
		}

		skipped := make([]string, 0, i-missing)
		for _, s := range slots[missing:i] {
			skipped = append(skipped, slotName(s))
		}
		if len(skipped) == 1 {
			return &RefusedError{Reason: ReasonSkippedName, Message: fmt.Sprintf("%s is not applied, but %s, which comes after it, is", skipped[0], slotName(s))}
		}
		return &RefusedError{Reason: ReasonSkippedName, Message: fmt.Sprintf("%s are not applied, but %s, which comes after them, is", strings.Join(skipped, ", "), slotName(s))}
	}

	for _, s := range slots {
		last := s[len(s)-1]
		if applied[last.name] {
			continue
		}

		// The migration that replaces an applied migration only gets its row,
		// because the change is in the database already.
		recordOnly := false
		for _, m := range s[:len(s)-1] {
			if applied[m.name] {
				recordOnly = true
				break
			}
		}

		if err := before(); err != nil {
			return err
		}

		if err := apply(ctx, db, last, recordOnly); err != nil {
			return err
		}
	}

	return nil
}

// apply applies the migration m in a transaction and writes its name to the
// record in the same transaction. The row is written in the same transaction
// as the changes, so a migration that fails halfway is not recorded. A
// migration whose replaced migration was applied only gets its row.
func apply(ctx context.Context, db *sql.DB, m migration, recordOnly bool) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if !recordOnly {
		if err := m.up(tx); err != nil {
			return &FailedError{Name: m.name, Err: err}
		}
	}

	if _, err := tx.ExecContext(ctx, "INSERT INTO migrations (name) VALUES (?)", m.name); err != nil {
		return fmt.Errorf("record migration %s: %w", m.name, err)
	}

	return tx.Commit()
}
