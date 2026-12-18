package migration

// ReasonOlderThanV010 is the reason of a RefusedError for a database that is
// from a version of Umono before v0.10. The report of the check mode writes
// it.
const ReasonOlderThanV010 = "older_than_v0_10"

// ReasonUnknownName is the reason of a RefusedError for a record that has a
// migration name that the binary does not know. The report of the check mode
// writes it.
const ReasonUnknownName = "unknown_migration"

// ReasonSkippedName is the reason of a RefusedError for a record that skips a
// migration. The report of the check mode writes it.
const ReasonSkippedName = "skipped_migration"

// RefusedError is a database that the binary refuses before it runs any
// migration. Reason is one of the Reason constants.
type RefusedError struct {
	Reason  string
	Message string
}

// Error returns the message of the refusal.
func (e *RefusedError) Error() string {
	return e.Message
}

// FailedError is a migration that failed; its transaction was rolled back.
type FailedError struct {
	Name string
	Err  error
}

// Error returns the message of the failure.
func (e *FailedError) Error() string {
	return "migration " + e.Name + ": " + e.Err.Error()
}

// Unwrap returns the error that made the migration fail.
func (e *FailedError) Unwrap() error {
	return e.Err
}
