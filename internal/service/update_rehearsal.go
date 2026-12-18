package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// UpdateRolledBackFile is the record of an update that was rolled back, in
// the project directory. Its name and JSON are a contract between versions.
const UpdateRolledBackFile = ".update-rolled-back"

// rolledBackRecord is the JSON of .update-rolled-back. Readers ignore the
// fields they do not know.
type rolledBackRecord struct {
	Version string `json:"version"` // as 0.11.3
	Reason  string `json:"reason"`
	Detail  string `json:"detail"`
}

// readRolledBack reads .update-rolled-back in dir and the version it holds.
// It returns nil when the file does not exist. A file that cannot be read,
// is not JSON or whose version is not a release version is an
// *UpdateCheckError of kind local_error, whose message names the file.
func readRolledBack(dir string) (*rolledBackRecord, ReleaseVersion, error) {
	path := filepath.Join(dir, UpdateRolledBackFile)

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ReleaseVersion{}, nil
		}

		return nil, ReleaseVersion{}, &UpdateCheckError{
			Kind:    UpdateCheckLocalError,
			Message: fmt.Sprintf("read %s: %v", path, err),
		}
	}

	var record rolledBackRecord
	if err := json.Unmarshal(data, &record); err != nil {
		return nil, ReleaseVersion{}, &UpdateCheckError{
			Kind:    UpdateCheckLocalError,
			Message: fmt.Sprintf("read %s: %v", path, err),
		}
	}

	version, ok := ParseReleaseVersion(record.Version)
	if !ok {
		return nil, ReleaseVersion{}, &UpdateCheckError{
			Kind:    UpdateCheckLocalError,
			Message: fmt.Sprintf("read %s: the version %q is not a release version", path, record.Version),
		}
	}

	return &record, version, nil
}

// The limits of the output of the check that the rehearsal keeps.
const (
	maxRehearsalReportBytes = 1 << 20  // the largest report read from stdout
	maxRehearsalStderrBytes = 64 << 10 // how much of stderr is kept, from its end
	rehearsalStderrLines    = 20       // the last lines of stderr a detail shows
)

// rehearsalFailure is why the check of a new binary did not pass.
type rehearsalFailure struct {
	Reason string
	Detail string
}

// rehearse runs binary, the verified new binary, with the argument check and
// dir as its working directory, and reads the report it writes to stdout. It
// returns nil when the check passed: the exit code is 0, the report is
// readable, says passed and lists no failure. Otherwise it returns the
// failure. It returns an error only when ctx is done.
func rehearse(ctx context.Context, binary, dir string, timeout time.Duration) (*rehearsalFailure, error) {
	abs, err := filepath.Abs(binary)
	if err != nil {
		return &rehearsalFailure{
			Reason: UpdateReasonCheckError,
			Detail: "run " + binary + " check: " + err.Error(),
		}, nil
	}

	rctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	stdout := &limitedBuffer{limit: maxRehearsalReportBytes}
	stderr := &tailBuffer{limit: maxRehearsalStderrBytes}

	cmd := exec.CommandContext(rctx, abs, "check")
	cmd.Dir = dir
	cmd.WaitDelay = 10 * time.Second
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	runErr := cmd.Run()

	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	if errors.Is(rctx.Err(), context.DeadlineExceeded) {
		detail := "the check did not finish in " + timeout.String()
		if lines := stderr.lastLines(rehearsalStderrLines); len(lines) > 0 {
			detail += "; the last lines of its standard error:\n" + strings.Join(lines, "\n")
		}

		return &rehearsalFailure{
			Reason: UpdateReasonCheckTimeout,
			Detail: detail,
		}, nil
	}

	if runErr != nil {
		var exitErr *exec.ExitError
		if !errors.As(runErr, &exitErr) {
			return &rehearsalFailure{
				Reason: UpdateReasonCheckError,
				Detail: "run " + abs + " check: " + runErr.Error(),
			}, nil
		}
	}

	ended := "exit status 0"
	if runErr != nil {
		ended = runErr.Error()
	}

	report, ok := readRehearsalReport(stdout)

	if !ok {
		detail := strings.Join(stderr.lastLines(rehearsalStderrLines), "\n")
		if detail == "" {
			detail = "the check wrote no readable report (" + ended + ")"
		}

		return &rehearsalFailure{
			Reason: UpdateReasonCheckError,
			Detail: detail,
		}, nil
	}

	if len(report.Failures) > 0 {
		return rehearsalFailureOf(report.Failures), nil
	}

	if runErr == nil && report.Passed {
		return nil, nil
	}

	detail := strings.Join(stderr.lastLines(rehearsalStderrLines), "\n")
	if detail == "" {
		detail = "the check reported no failure, but did not pass (" + ended + ")"
	}

	return &rehearsalFailure{
		Reason: UpdateReasonCheckError,
		Detail: detail,
	}, nil
}

// rehearsalReport is the report that the check mode writes to stdout.
type rehearsalReport struct {
	Version  string            `json:"version"`
	Passed   bool              `json:"passed"`
	Failures []json.RawMessage `json:"failures"`
}

// rehearsalReportFailure is a failure of the report of the check mode.
type rehearsalReportFailure struct {
	Kind      string `json:"kind"`
	Migration string `json:"migration"`
	Theme     string `json:"theme"`
	Rule      string `json:"rule"`
	Reason    string `json:"reason"`
	Error     string `json:"error"`
}

// readRehearsalReport reads the report from the stdout of the check. It
// reports false when the stdout overflowed or holds no readable report.
func readRehearsalReport(stdout *limitedBuffer) (rehearsalReport, bool) {
	var report rehearsalReport

	if stdout.overflow {
		return report, false
	}

	data := bytes.TrimSpace(stdout.buf.Bytes())
	if !bytes.HasPrefix(data, []byte("{")) {
		return report, false
	}

	if err := json.Unmarshal(data, &report); err != nil {
		return report, false
	}

	return report, true
}

// rehearsalFailureOf is the failure of the failures of the report. The
// reason is the kind of the first failure that is not a theme, or a theme
// when every failure is a theme.
func rehearsalFailureOf(failures []json.RawMessage) *rehearsalFailure {
	lines := make([]string, 0, len(failures))
	reason := ""

	for _, raw := range failures {
		var failure rehearsalReportFailure
		if err := json.Unmarshal(raw, &failure); err != nil {
			lines = append(lines, compactJSON(raw))
			if reason == "" {
				reason = UpdateReasonCheckError
			}
			continue
		}

		lines = append(lines, rehearsalFailureLine(failure, raw))

		if reason == "" {
			if failure.Kind == "" {
				reason = UpdateReasonCheckError
			} else if failure.Kind != "theme" {
				reason = failure.Kind
			}
		}
	}

	if reason == "" {
		reason = "theme"
	}

	return &rehearsalFailure{
		Reason: reason,
		Detail: strings.Join(lines, "\n"),
	}
}

// rehearsalFailureLine is the line that describes a failure of the report.
// raw is the failure as the report wrote it, for the kinds that have no line
// of their own.
func rehearsalFailureLine(failure rehearsalReportFailure, raw json.RawMessage) string {
	switch failure.Kind {
	case "migration":
		return failure.Migration + ": " + failure.Error
	case "theme":
		return failure.Theme + ": " + failure.Rule
	case "database":
		return failure.Reason + ": " + failure.Error
	default:
		return compactJSON(raw)
	}
}

// compactJSON is the JSON of raw in one line, or raw as it is when it is not
// valid JSON.
func compactJSON(raw json.RawMessage) string {
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return string(raw)
	}

	return buf.String()
}

// limitedBuffer keeps what is written to it up to limit bytes. Past the
// limit it keeps nothing more and sets overflow, but it does not fail the
// writer.
type limitedBuffer struct {
	buf      bytes.Buffer
	limit    int
	overflow bool
}

// Write keeps what fits in the limit and drops the rest.
func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.overflow {
		return len(p), nil
	}

	if b.buf.Len()+len(p) > b.limit {
		b.overflow = true
		return len(p), nil
	}

	return b.buf.Write(p)
}

// tailBuffer keeps the last limit bytes that are written to it.
type tailBuffer struct {
	buf   []byte
	limit int
}

// Write keeps the last bytes that fit in the limit and drops the rest.
func (b *tailBuffer) Write(p []byte) (int, error) {
	b.buf = append(b.buf, p...)
	if len(b.buf) > b.limit {
		b.buf = b.buf[len(b.buf)-b.limit:]
	}

	return len(p), nil
}

// lastLines returns the last n lines that were written, without their line
// endings, nil when nothing but line endings was written.
func (b *tailBuffer) lastLines(n int) []string {
	text := strings.TrimRight(string(b.buf), "\n")
	if text == "" {
		return nil
	}

	lines := strings.Split(text, "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}

	return lines
}

// updateTo prepares the update to found, whose version is the target. When
// .update-rolled-back holds the target or a newer version, the target is
// not tried again: it returns the update blocked at the rollback stage with
// the reason and detail of the record, and nothing is downloaded. Otherwise
// it verifies the signed checksums, downloads the release into the download
// directory and rehearses its binary in the project directory. A rehearsal
// that does not pass returns the update blocked at the check stage. It
// returns nil, nil when the rehearsal passed. The errors are those of
// readRolledBack, verifyChecksums and downloadRelease, and ctx.Err().
func (s *UpdateCheckService) updateTo(ctx context.Context, found latestRelease) (*UpdateBlocked, error) {
	record, rolledBack, err := readRolledBack(s.projectDir)
	if err != nil {
		return nil, err
	}

	if record != nil && !rolledBack.less(found.Version) {
		return &UpdateBlocked{
			Version: found.Version.String(),
			Stage:   UpdateStageRollback,
			Reason:  record.Reason,
			Detail:  record.Detail,
		}, nil
	}

	checksums, err := verifyChecksums(ctx, s.downloadClient, s.verifier, found)
	if err != nil {
		return nil, err
	}

	if err := downloadRelease(ctx, s.downloadClient, found, checksums, s.downloadDir); err != nil {
		return nil, err
	}

	failure, err := rehearse(ctx, filepath.Join(s.downloadDir, "umono"), s.projectDir, s.rehearsalTimeout)
	if err != nil {
		return nil, err
	}

	if failure != nil {
		return &UpdateBlocked{
			Version: found.Version.String(),
			Stage:   UpdateStageCheck,
			Reason:  failure.Reason,
			Detail:  failure.Detail,
		}, nil
	}

	return nil, nil
}
