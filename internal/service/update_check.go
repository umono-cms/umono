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
	"strings"
	"time"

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

// The kinds of error of an update check round.
const (
	UpdateCheckUnreachable     = "unreachable"      // no HTTP response came
	UpdateCheckHTTPError       = "http_error"       // a status outside 2xx
	UpdateCheckTooLarge        = "too_large"        // the response is over its limit
	UpdateCheckInvalidResponse = "invalid_response" // unreadable JSON or a tag that is not a version
)

// UpdateCheckError is the error of a failed update check round.
type UpdateCheckError struct {
	Kind    string // one of the kinds above
	Status  int    // the HTTP status of an http_error, 0 otherwise
	Message string
}

func (e *UpdateCheckError) Error() string { return e.Message }

// fetchLatestRelease asks url, the releases/latest of GitHub, for the latest
// release and returns its version. Every error is an *UpdateCheckError.
func fetchLatestRelease(ctx context.Context, client *http.Client, url string) (ReleaseVersion, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return ReleaseVersion{}, &UpdateCheckError{
			Kind:    UpdateCheckUnreachable,
			Message: fmt.Sprintf("ask %s: %v", url, err),
		}
	}

	req.Header.Set("User-Agent", "Umono")
	req.Header.Set("Accept", "application/vnd.github+json")

	resp, err := client.Do(req)
	if err != nil {
		return ReleaseVersion{}, &UpdateCheckError{
			Kind:    UpdateCheckUnreachable,
			Message: "ask " + url + ": " + err.Error(),
		}
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return ReleaseVersion{}, &UpdateCheckError{
			Kind:    UpdateCheckHTTPError,
			Status:  resp.StatusCode,
			Message: fmt.Sprintf("%s answered %d", url, resp.StatusCode),
		}
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxLatestReleaseBytes+1))
	if err != nil {
		return ReleaseVersion{}, &UpdateCheckError{
			Kind:    UpdateCheckUnreachable,
			Message: "ask " + url + ": " + err.Error(),
		}
	}

	if len(body) > MaxLatestReleaseBytes {
		return ReleaseVersion{}, &UpdateCheckError{
			Kind:    UpdateCheckTooLarge,
			Message: "the response of releases/latest is larger than its limit of 1 MiB",
		}
	}

	var release struct {
		TagName string `json:"tag_name"`
	}
	if err := json.Unmarshal(body, &release); err != nil {
		return ReleaseVersion{}, &UpdateCheckError{
			Kind:    UpdateCheckInvalidResponse,
			Message: "read the response of releases/latest: " + err.Error(),
		}
	}

	version, err := releasetag.Parse(release.TagName)
	if err != nil {
		return ReleaseVersion{}, &UpdateCheckError{
			Kind:    UpdateCheckInvalidResponse,
			Message: err.Error(),
		}
	}

	return ReleaseVersion{Major: version.Major, Minor: version.Minor, Patch: version.Patch}, nil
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
	LastCheck     *UpdateCheckRound `json:"last_check,omitempty"`
	LastSuccessAt *time.Time        `json:"last_success_at,omitempty"`
	Available     string            `json:"available,omitempty"` // the latest release found, as 0.11.3
	Target        string            `json:"target,omitempty"`    // the version to apply, "" for none
}

// UpdateCheckService asks GitHub for a new release of Umono.
type UpdateCheckService struct {
	repo    *repository.OptionRepository
	options *OptionService
	version string // the version of the binary, umono.Version
	devMode bool   // the theme dev mode is on
	url     string // releases/latest
	client  *http.Client
	now     func() time.Time
	logf    func(format string, args ...any)
	tick    time.Duration // how often Start looks whether a round is due
}

// NewUpdateCheckService returns the service. version is the version of the
// binary, devMode reports the theme dev mode and url is releases/latest,
// LatestReleaseURL outside tests.
func NewUpdateCheckService(repo *repository.OptionRepository, options *OptionService, version string, devMode bool, url string) *UpdateCheckService {
	return &UpdateCheckService{
		repo:    repo,
		options: options,
		version: version,
		devMode: devMode,
		url:     url,
		client:  &http.Client{Timeout: 30 * time.Second},
		now:     time.Now,
		logf:    log.Printf,
		tick:    time.Minute,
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
func (s *UpdateCheckService) Start(ctx context.Context) {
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

// RunRound asks for the latest release once and stores the round. A failed
// round is stored and logged, it is not returned: RunRound returns an error
// only when the version of the binary is not a release version or the state
// cannot be stored. It does not look at whether the checks are enabled.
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
		state.LastCheck = &UpdateCheckRound{
			At:   at,
			Host: host,
			OK:   true,
		}
		state.LastSuccessAt = &at
		state.Available = found.String()
		if updateTarget(installed, found, s.options.GetUpdateSettings()) {
			state.Target = found.String()
		} else {
			state.Target = ""
		}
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
