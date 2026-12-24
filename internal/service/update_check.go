package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/umono-cms/trust"
	"github.com/umono-cms/umono/internal/release/releasetag"
	"github.com/umono-cms/umono/internal/repository"
)

// ReleaseVersion is a version of Umono, MAJOR.MINOR.PATCH.
type ReleaseVersion struct {
	Major int
	Minor int
	Patch int
}

// String returns the version as MAJOR.MINOR.PATCH, without a "v".
func (v ReleaseVersion) String() string {
	return fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch)
}

// ParseReleaseVersion parses MAJOR.MINOR.PATCH, which may start with "v". It
// reports false for anything else, such as "dev", "0.11", "0.11.3-rc.1",
// "0.11.3+dirty" or a number with a leading zero.
func ParseReleaseVersion(s string) (ReleaseVersion, bool) {
	version, err := releasetag.Parse("v" + strings.TrimPrefix(s, "v"))
	if err != nil {
		return ReleaseVersion{}, false
	}

	return ReleaseVersion{Major: version.Major, Minor: version.Minor, Patch: version.Patch}, true
}

// less reports whether v is older than o: it compares the major, then the
// minor, then the patch.
func (v ReleaseVersion) less(o ReleaseVersion) bool {
	if v.Major != o.Major {
		return v.Major < o.Major
	}

	if v.Minor != o.Minor {
		return v.Minor < o.Minor
	}

	return v.Patch < o.Patch
}

// covers reports whether version is v or an older release. It is false for a
// version that is not a release version.
func (v ReleaseVersion) covers(version string) bool {
	other, ok := ParseReleaseVersion(version)
	return ok && !v.less(other)
}

// IsDevelopmentBuild reports whether version is not a release version, that
// is whether ParseReleaseVersion does not accept it. A development build does
// not check for updates.
func IsDevelopmentBuild(version string) bool {
	_, ok := ParseReleaseVersion(version)
	return !ok
}

// LatestReleaseURL is the address the update checks ask for the latest
// release of Umono.
const LatestReleaseURL = "https://api.github.com/repos/umono-cms/umono/releases/latest"

// MaxLatestReleaseBytes is the most that is read of the response of
// releases/latest: 1 MiB.
const MaxLatestReleaseBytes = 1 << 20

// UpdateDownloadDir is the directory in the project directory where a release
// is downloaded and extracted.
const UpdateDownloadDir = ".update-download"

// The kinds of error of an update check round.
const (
	UpdateCheckUnreachable      = "unreachable"       // no HTTP response came
	UpdateCheckHTTPError        = "http_error"        // a status outside 2xx
	UpdateCheckTooLarge         = "too_large"         // the response is over its limit
	UpdateCheckInvalidResponse  = "invalid_response"  // unreadable JSON or a tag that is not a version
	UpdateCheckChecksumMismatch = "checksum_mismatch" // the archive does not match its line in checksums.txt
	UpdateCheckLocalError       = "local_error"       // writing to the project directory or opening the archive failed
)

// UpdateCheckError is the error of a failed update check round.
type UpdateCheckError struct {
	Kind    string // one of the kinds above
	Status  int    // the HTTP status of an http_error, 0 otherwise
	Message string
}

func (e *UpdateCheckError) Error() string { return e.Message }

// fetchLimited downloads url and returns its body. name names the file in
// the errors and limitText is limit as people read it, like "1 MiB". The
// Accept header is set to accept when it is not empty and left out
// otherwise. Every error is an *UpdateCheckError: unreachable when no
// response came or the body could not be read, http_error with the status
// outside 2xx, too_large when the body is longer than limit; the body is
// read up to limit+1 bytes.
func fetchLimited(ctx context.Context, client *http.Client, url, accept, name string, limit int64, limitText string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, &UpdateCheckError{
			Kind:    UpdateCheckUnreachable,
			Message: fmt.Sprintf("ask %s: %v", url, err),
		}
	}

	req.Header.Set("User-Agent", "Umono")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, &UpdateCheckError{
			Kind:    UpdateCheckUnreachable,
			Message: "ask " + url + ": " + err.Error(),
		}
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, &UpdateCheckError{
			Kind:    UpdateCheckHTTPError,
			Status:  resp.StatusCode,
			Message: fmt.Sprintf("%s answered %d", url, resp.StatusCode),
		}
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, &UpdateCheckError{
			Kind:    UpdateCheckUnreachable,
			Message: "ask " + url + ": " + err.Error(),
		}
	}

	if int64(len(body)) > limit {
		return nil, &UpdateCheckError{
			Kind:    UpdateCheckTooLarge,
			Message: name + " is larger than its limit of " + limitText,
		}
	}

	return body, nil
}

// latestRelease is the latest release as GitHub's JSON lists it. Nothing of
// it is verified.
type latestRelease struct {
	Tag     string // like v0.11.3
	Version ReleaseVersion
	Assets  map[string]string // file name -> browser_download_url
}

// fetchLatestRelease asks url, the releases/latest of GitHub, for the latest
// release and returns it. Every error is an *UpdateCheckError.
func fetchLatestRelease(ctx context.Context, client *http.Client, url string) (latestRelease, error) {
	body, err := fetchLimited(ctx, client, url, "application/vnd.github+json", "the response of releases/latest", MaxLatestReleaseBytes, "1 MiB")
	if err != nil {
		return latestRelease{}, err
	}

	var payload struct {
		TagName string `json:"tag_name"`
		Assets  []struct {
			Name               string `json:"name"`
			BrowserDownloadURL string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return latestRelease{}, &UpdateCheckError{
			Kind:    UpdateCheckInvalidResponse,
			Message: "read the response of releases/latest: " + err.Error(),
		}
	}

	version, err := releasetag.Parse(payload.TagName)
	if err != nil {
		return latestRelease{}, &UpdateCheckError{
			Kind:    UpdateCheckInvalidResponse,
			Message: err.Error(),
		}
	}

	assets := make(map[string]string, len(payload.Assets))
	for _, asset := range payload.Assets {
		assets[asset.Name] = asset.BrowserDownloadURL
	}

	return latestRelease{
		Tag:     payload.TagName,
		Version: ReleaseVersion{Major: version.Major, Minor: version.Minor, Patch: version.Patch},
		Assets:  assets,
	}, nil
}

// updateTarget reports whether found is a version to apply over installed:
// a newer patch of the same major and minor when settings.AutoApplyPatches is
// set, or a newer minor of the same major when settings.AutoApplyMinors is
// set. Another major is never applied, even with AutoApplyMinors.
func updateTarget(installed, found ReleaseVersion, settings UpdateSettings) bool {
	if found.Major != installed.Major {
		return false
	}

	if found.Minor != installed.Minor {
		return settings.AutoApplyMinors && found.Minor > installed.Minor
	}

	return settings.AutoApplyPatches && found.Patch > installed.Patch
}

// UpdateCheckStateOptionKey is the option that holds the UpdateCheckState as JSON.
const UpdateCheckStateOptionKey = "update_check_state"

// UpdateCheckRound is the record of one update check round.
type UpdateCheckRound struct {
	At      time.Time `json:"at"`
	Host    string    `json:"host"` // the host that was asked
	OK      bool      `json:"ok"`
	Error   string    `json:"error,omitempty"`   // the kind of a failed round
	Status  int       `json:"status,omitempty"`  // the HTTP status of an http_error
	Message string    `json:"message,omitempty"` // the error of a failed round
}

// UpdateCheckState is what the update checks found.
type UpdateCheckState struct {
	LastCheck         *UpdateCheckRound `json:"last_check,omitempty"`
	LastSuccessAt     *time.Time        `json:"last_success_at,omitempty"`
	FailingSince      *time.Time        `json:"failing_since,omitempty"`      // the first failed round of the failed rounds since the last ok round, nil while the last round is ok
	Available         string            `json:"available,omitempty"`          // the latest release found, as 0.11.3
	Target            string            `json:"target,omitempty"`             // the version to apply, "" for none
	UnverifiedRelease string            `json:"unverified_release,omitempty"` // a release to apply whose signature is missing or does not verify
	Blocked           *UpdateBlocked    `json:"blocked,omitempty"`            // the update that is not applied, nil for none
}

// The stages of an update that is not applied.
const (
	UpdateStageCheck    = "check"    // the rehearsal of the new binary did not pass
	UpdateStageRollback = "rollback" // the new version did not start and was rolled back
)

// The reasons of an update stuck in its rehearsal that are not kinds of a
// failure of the report.
const (
	UpdateReasonCheckError   = "check_error"   // no readable report, or the check failed without naming a failure
	UpdateReasonCheckTimeout = "check_timeout" // the check did not finish within its time limit
)

// UpdateRehearsalTimeout is how long the check of a new binary may run
// before it is stopped: 30 minutes.
const UpdateRehearsalTimeout = 30 * time.Minute

// UpdateBlocked is an update that is not applied: its rehearsal did not pass
// or it was rolled back.
type UpdateBlocked struct {
	Version string `json:"version"` // as 0.11.3
	Stage   string `json:"stage"`   // UpdateStageCheck or UpdateStageRollback
	Reason  string `json:"reason"`  // the kind of the first failure that is not a theme, theme, check_error or check_timeout; for rollback the reason of .update-rolled-back
	Detail  string `json:"detail"`
}

// UpdateCheckService asks GitHub for a new release of Umono.
type UpdateCheckService struct {
	repo             *repository.OptionRepository
	options          *OptionService
	version          string // the version of the binary, umono.Version
	devMode          bool   // the theme dev mode is on
	url              string // releases/latest
	client           *http.Client
	verifier         *trust.ReleaseVerifier // the verifier of the signature of a release
	downloadClient   *http.Client           // &http.Client{Timeout: 10 * time.Minute}, for the files of a release
	downloadDir      string                 // UpdateDownloadDir
	projectDir       string                 // the project directory, "." outside tests
	rehearsalTimeout time.Duration          // UpdateRehearsalTimeout outside tests; only the tests change it
	now              func() time.Time
	logf             func(format string, args ...any)
	tick             time.Duration             // how often Start looks whether a round is due
	restart          func(binary string) error // restarts the process with the new binary after an update is put in place, nil until SetRestart
}

// NewUpdateCheckService returns the service. version is the version of the
// binary, devMode reports the theme dev mode and url is releases/latest,
// LatestReleaseURL outside tests. verifier is the verifier of the signature
// of a release, trust.Release() outside tests.
func NewUpdateCheckService(repo *repository.OptionRepository, options *OptionService, version string, devMode bool, url string, verifier *trust.ReleaseVerifier) *UpdateCheckService {
	return &UpdateCheckService{
		repo:             repo,
		options:          options,
		version:          version,
		devMode:          devMode,
		url:              url,
		client:           &http.Client{Timeout: 30 * time.Second},
		verifier:         verifier,
		downloadClient:   &http.Client{Timeout: 10 * time.Minute},
		downloadDir:      UpdateDownloadDir,
		projectDir:       ".",
		rehearsalTimeout: UpdateRehearsalTimeout,
		now:              time.Now,
		logf:             log.Printf,
		tick:             time.Minute,
	}
}

// Log lines of Start for a binary that never checks for updates.
const (
	DevelopmentBuildUpdateLog = "development build: update checks are disabled"
	ThemeDevModeUpdateLog     = "theme dev mode: update checks are disabled"
)

// Start checks for updates in the background until ctx is done. A
// development build and the theme dev mode never check: Start logs
// DevelopmentBuildUpdateLog or ThemeDevModeUpdateLog, starts nothing and
// returns. Otherwise a goroutine runs a due round right away and then looks
// again every tick.
//
// Start removes the download directory first, also when the checks are off: a
// download left by an interrupted round is removed at startup.
func (s *UpdateCheckService) Start(ctx context.Context) {
	if err := os.RemoveAll(s.downloadDir); err != nil {
		s.logf("update check: %v", err)
	}

	if IsDevelopmentBuild(s.version) {
		s.logf("%s", DevelopmentBuildUpdateLog)
		return
	}

	if s.devMode {
		s.logf("%s", ThemeDevModeUpdateLog)
		return
	}

	go func() {
		s.runDue(ctx)

		ticker := time.NewTicker(s.tick)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.runDue(ctx)
			}
		}
	}()
}

// SetRestart sets how the process restarts after an update is put in
// place: restart gets the absolute path of the umono of the project
// directory, the new binary. main shuts down the server and the database and
// replaces the process with syscall.Exec, so restart returns only when it
// fails. Without it an update that is put in place waits for the next
// restart of the site. Call it before Start.
func (s *UpdateCheckService) SetRestart(restart func(binary string) error) {
	s.restart = restart
}

// runDue runs a round when one is due. An error of the round is logged.
func (s *UpdateCheckService) runDue(ctx context.Context) {
	settings := s.options.GetUpdateSettings()
	state := s.State()

	if !due(s.now(), settings, state) {
		return
	}

	if err := s.RunRound(ctx); err != nil {
		s.logf("update check: %v", err)
	}
}

// due reports whether a round is due at now: the checks are enabled and
// there was no round yet, the last round is later than now (the clock went
// back), or CheckIntervalHours have passed since the last round.
func due(now time.Time, settings UpdateSettings, state UpdateCheckState) bool {
	if !settings.ChecksEnabled {
		return false
	}

	if state.LastCheck == nil {
		return true
	}

	last := state.LastCheck.At
	if last.After(now) {
		return true
	}

	return now.Sub(last) >= time.Duration(settings.CheckIntervalHours)*time.Hour
}

// State returns the stored state, an empty state when nothing is stored or
// the stored value cannot be read.
func (s *UpdateCheckService) State() UpdateCheckState {
	state, err := repository.GetOption[UpdateCheckState](*s.repo, UpdateCheckStateOptionKey)
	if err != nil {
		return UpdateCheckState{}
	}

	return state
}

// RecordRolledBack records in the stored state that an update was rolled
// back: the state holds the update as blocked at the rollback stage, with
// the version, the reason and the detail of the record.
//
// It reads the record of the rollback from .update-rolled-back in the
// project directory. It does nothing when there is no record, so that a
// start without a rolled back update does not change the stored state.
//
// It is called by a start of Umono that rolled back the update that waited
// for it, so that the interface shows the rollback without waiting for the
// next round of the update checks.
//
// It keeps the stored state when it holds a blocked update of a newer
// release than the record: a newer release was tried after the rollback,
// and its blocked update is the one to show.
func (s *UpdateCheckService) RecordRolledBack() error {
	record, version, err := readRolledBack(s.projectDir)
	if err != nil {
		return err
	}
	if record == nil {
		return nil
	}

	state := s.State()

	if state.Blocked != nil {
		blocked, ok := ParseReleaseVersion(state.Blocked.Version)
		if ok && version.less(blocked) {
			return nil
		}
	}

	state.Blocked = &UpdateBlocked{
		Version: record.Version,
		Stage:   UpdateStageRollback,
		Reason:  record.Reason,
		Detail:  record.Detail,
	}

	data, err := json.Marshal(state)
	if err != nil {
		return fmt.Errorf("marshal the state of the update checks: %w", err)
	}

	if err := s.repo.SaveOption(UpdateCheckStateOptionKey, string(data)); err != nil {
		return fmt.Errorf("save the state of the update checks: %w", err)
	}

	return nil
}

// RunRound asks for the latest release once and stores the round. A failed
// round is stored and logged, it is not returned: RunRound returns an error
// only when the version of the binary is not a release version or the state
// cannot be stored. It does not look at whether the checks are enabled.
//
// A release to apply is verified, downloaded, rehearsed and put in place,
// and the process restarts with it through the function of SetRestart.
func (s *UpdateCheckService) RunRound(ctx context.Context) error {
	installed, ok := ParseReleaseVersion(s.version)
	if !ok {
		return fmt.Errorf("the version %q is not a release version", s.version)
	}

	at := s.now().UTC()

	parsed, err := url.Parse(s.url)
	if err != nil {
		return fmt.Errorf("parse the url of releases/latest: %w", err)
	}
	host := parsed.Host

	found, err := fetchLatestRelease(ctx, s.client, s.url)
	state := s.State()

	var outcome updateOutcome
	var target string

	if err != nil {
		var checkErr *UpdateCheckError
		if !errors.As(err, &checkErr) {
			return err
		}

		state.LastCheck = &UpdateCheckRound{
			At:      at,
			Host:    host,
			OK:      false,
			Error:   checkErr.Kind,
			Status:  checkErr.Status,
			Message: checkErr.Message,
		}

		s.logf("update check: %s", checkErr.Message)
	} else {
		state.Available = found.Version.String()
		if updateTarget(installed, found.Version, s.options.GetUpdateSettings()) {
			state.Target = found.Version.String()
		} else {
			state.Target = ""
		}

		if state.Target == "" {
			state.LastCheck = &UpdateCheckRound{
				At:   at,
				Host: host,
				OK:   true,
			}
			state.LastSuccessAt = &at
			state.UnverifiedRelease = ""
			state.Blocked = nil
		} else {
			target = state.Target

			outcome, err = s.updateTo(ctx, found)

			if removeErr := os.RemoveAll(s.downloadDir); removeErr != nil {
				s.logf("update check: %v", removeErr)
			}

			var checkErr *UpdateCheckError
			var unverified *unverifiedReleaseError

			switch {
			case err == nil && outcome.skipped != "":
				state.LastCheck = &UpdateCheckRound{
					At:   at,
					Host: host,
					OK:   true,
				}
				state.LastSuccessAt = &at

				s.logf("update check: release %s is not tried in this round: %s", target, outcome.skipped)
			case err == nil:
				state.LastCheck = &UpdateCheckRound{
					At:   at,
					Host: host,
					OK:   true,
				}
				state.LastSuccessAt = &at
				state.Blocked = outcome.blocked

				if outcome.blocked == nil || outcome.blocked.Stage != UpdateStageRollback {
					state.UnverifiedRelease = ""
				}

				if outcome.blocked != nil {
					s.logf("update check: release %s is not applied (%s, %s): %s", target, outcome.blocked.Stage, outcome.blocked.Reason, outcome.blocked.Detail)
				}
			case errors.As(err, &unverified):
				state.LastCheck = &UpdateCheckRound{
					At:   at,
					Host: host,
					OK:   true,
				}
				state.LastSuccessAt = &at
				state.UnverifiedRelease = target

				s.logf("update check: release %s is not applied: %s", target, err)
			case errors.As(err, &checkErr):
				state.LastCheck = &UpdateCheckRound{
					At:      at,
					Host:    host,
					OK:      false,
					Error:   checkErr.Kind,
					Status:  checkErr.Status,
					Message: checkErr.Message,
				}

				s.logf("update check: %s", checkErr.Message)
			default:
				return err
			}
		}
	}

	// A run of failed rounds keeps the time of its first round, so that a
	// site whose checks never succeeded still shows when they started to fail.
	if state.LastCheck != nil && !state.LastCheck.OK {
		if state.FailingSince == nil {
			state.FailingSince = &at
		}
	} else {
		state.FailingSince = nil
	}

	data, err := json.Marshal(state)
	if err != nil {
		return fmt.Errorf("marshal the state of the update checks: %w", err)
	}

	if err := s.repo.SaveOption(UpdateCheckStateOptionKey, string(data)); err != nil {
		return fmt.Errorf("save the state of the update checks: %w", err)
	}

	if outcome.applied {
		binary, err := filepath.Abs(filepath.Join(s.projectDir, "umono"))
		if err != nil {
			return fmt.Errorf("the path of the new binary: %w", err)
		}

		if s.restart == nil {
			s.logf("update check: release %s is in place and waits for a restart", target)
			return nil
		}

		s.logf("update check: release %s is in place, restarting", target)

		if err := s.restart(binary); err != nil {
			return fmt.Errorf("restart with release %s: %w", target, err)
		}
	}

	return nil
}
