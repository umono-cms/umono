package service

import (
	"fmt"
	"strings"
	"time"

	"github.com/umono-cms/umono/internal/repository"
)

// The reasons that make the status of the updates ask for the attention of
// the admin. They are in the order in which the status lists them.
const (
	UpdateAttentionBlocked           = "blocked"            // an update is not applied
	UpdateAttentionMinorUnsupported  = "minor_unsupported"  // the minor of the site gets no more patches: a newer minor of the same major was found
	UpdateAttentionCheckFailing      = "check_failing"      // the update checks keep failing
	UpdateAttentionUnverifiedRelease = "unverified_release" // a release whose signature does not verify is not applied
	UpdateAttentionPatchAvailable    = "patch_available"    // a newer patch is available and is not applied
	UpdateAttentionRestartPending    = "restart_pending"    // an update is in place and waits for a restart
)

// UpdateCheckFailingAfter is how long after the last successful check the
// failing checks make the status ask for the attention of the admin: 48
// hours.
const UpdateCheckFailingAfter = 48 * time.Hour

// DevelopmentBuildVersion is the installed version of a development build.
const DevelopmentBuildVersion = "dev"

// UpdateRestartPending is an update that umono upgrade put in place and that
// waits for a restart.
type UpdateRestartPending struct {
	// Version is the version of .update-pending, as 0.11.3. It is "" when
	// the marker cannot be read.
	Version string
}

// UpdateHistoryEntry is an update that was applied and when it was
// confirmed.
type UpdateHistoryEntry struct {
	// Version is the version of the applied update, as 0.11.3, without the
	// leading "v".
	Version string
	// At is the moment when the update was confirmed.
	At time.Time
}

// UpdateStatus is the status of the updates of the site: what the update
// checks found, what is waiting for a restart and what the site asks for the
// attention of the admin about.
type UpdateStatus struct {
	// Attention reports whether the admin has to look at the updates. It is
	// true when Reasons is not empty.
	Attention bool
	// Reasons are the reasons that make Attention true, in the order of
	// the constants above. It is never nil.
	Reasons []string
	// ChecksEnabled reports whether the update checks run. A development
	// build and the theme dev mode never check.
	ChecksEnabled bool
	// DevelopmentBuild reports whether the installed version is not a
	// release version.
	DevelopmentBuild bool
	// DevMode reports whether the theme dev mode is on.
	DevMode bool
	// Installed is the installed version, as 0.11.3, or
	// DevelopmentBuildVersion for a development build.
	Installed string
	// Available is the latest release that the update checks found, as
	// 0.11.3, "" when they found none.
	Available string
	// Blocked is the update that is not applied, nil when none is blocked
	// or when the installed version is that version or a newer one.
	Blocked *UpdateBlocked
	// UnverifiedRelease is the release that is not applied because its
	// signature is missing or does not verify, "" for none or when the
	// installed version is that release or a newer one.
	UnverifiedRelease string
	// MinorSupported reports whether the installed minor is the one that
	// gets the updates. It is false when a newer minor of the same major is
	// available.
	MinorSupported bool
	// PatchAvailable is the newer patch that was found while the patch
	// setting is off, as 0.11.4, "" when there is none.
	PatchAvailable string
	// RestartPending is the update that is in place and waits for a
	// restart, nil when none waits.
	RestartPending *UpdateRestartPending
	// LastCheck is the last round of the update checks, nil when there was
	// none.
	LastCheck *UpdateCheckRound
	// LastSuccessAt is the moment of the last successful round, nil when
	// there was none.
	LastSuccessAt *time.Time
	// History are the updates that were applied and confirmed, the newest
	// first. It is never nil.
	History []UpdateHistoryEntry
	// AppliedNotice is the latest applied update while the admin has not
	// dismissed its notice, nil otherwise. The admin interface shows it
	// until it is dismissed.
	AppliedNotice *UpdateHistoryEntry
}

// UpdateStatusService reads the status of the updates of the site from one
// place, for the admin interface and the Admin API.
type UpdateStatusService struct {
	checks     *UpdateCheckService
	options    *OptionService
	history    *repository.AppliedUpdateRepository
	version    string // the version of the binary, umono.Version
	devMode    bool   // the theme dev mode is on
	projectDir string // the project directory, "." outside tests
	now        func() time.Time
}

// NewUpdateStatusService returns the service. version is the version of the
// binary and devMode reports the theme dev mode.
func NewUpdateStatusService(checks *UpdateCheckService, options *OptionService, history *repository.AppliedUpdateRepository, version string, devMode bool) *UpdateStatusService {
	return &UpdateStatusService{
		checks:     checks,
		options:    options,
		history:    history,
		version:    version,
		devMode:    devMode,
		projectDir: ".",
		now:        time.Now,
	}
}

// Status returns the status of the updates of the site.
//
// It returns an error only when the history of the applied updates cannot
// be read. The marker of an update that waits for a restart that cannot be
// read is shown as a restart that waits without a version.
func (s *UpdateStatusService) Status() (UpdateStatus, error) {
	settings := s.options.GetUpdateSettings()
	state := s.checks.State()
	devBuild := IsDevelopmentBuild(s.version)

	status := UpdateStatus{
		Reasons:           []string{},
		ChecksEnabled:     settings.ChecksEnabled && !devBuild && !s.devMode,
		DevelopmentBuild:  devBuild,
		DevMode:           s.devMode,
		Available:         state.Available,
		Blocked:           state.Blocked,
		UnverifiedRelease: state.UnverifiedRelease,
		MinorSupported:    true,
		LastCheck:         state.LastCheck,
		LastSuccessAt:     state.LastSuccessAt,
	}

	installed, ok := ParseReleaseVersion(s.version)
	if ok {
		status.Installed = installed.String()
	} else {
		status.Installed = DevelopmentBuildVersion
	}

	// The stored state may be older than the installed version: a release
	// installed by hand does not wait for the next round of the checks,
	// which may be off.
	if ok {
		if state.Blocked != nil && installed.covers(state.Blocked.Version) {
			status.Blocked = nil
		}
		if installed.covers(state.UnverifiedRelease) {
			status.UnverifiedRelease = ""
		}
	}

	if ok {
		if available, availableOK := ParseReleaseVersion(state.Available); availableOK && available.Major == installed.Major {
			switch {
			case available.Minor > installed.Minor:
				status.MinorSupported = false
			case available.Minor == installed.Minor && available.Patch > installed.Patch && status.ChecksEnabled && !settings.AutoApplyPatches:
				status.PatchAvailable = available.String()
			}
		}
	}

	marker, _, err := readMarker(s.projectDir)
	if err != nil {
		status.RestartPending = &UpdateRestartPending{}
	} else if marker != nil {
		status.RestartPending = &UpdateRestartPending{Version: strings.TrimPrefix(marker.Version, "v")}
	}

	rows, err := s.history.List()
	if err != nil {
		return UpdateStatus{}, fmt.Errorf("read the history of the updates: %w", err)
	}

	status.History = make([]UpdateHistoryEntry, 0, len(rows))
	for _, row := range rows {
		status.History = append(status.History, UpdateHistoryEntry{
			Version: row.Version,
			At:      row.AppliedAt,
		})
	}

	if len(status.History) > 0 && status.History[0].Version != s.options.GetDismissedUpdateNotice() {
		latest := status.History[0]
		status.AppliedNotice = &latest
	}

	since := state.LastSuccessAt
	if since == nil {
		since = state.FailingSince
	}

	checkFailing := status.ChecksEnabled && state.LastCheck != nil && !state.LastCheck.OK &&
		since != nil && s.now().Sub(*since) > UpdateCheckFailingAfter

	if !devBuild && !s.devMode {
		if status.Blocked != nil {
			status.Reasons = append(status.Reasons, UpdateAttentionBlocked)
		}
		if !status.MinorSupported {
			status.Reasons = append(status.Reasons, UpdateAttentionMinorUnsupported)
		}
		if checkFailing {
			status.Reasons = append(status.Reasons, UpdateAttentionCheckFailing)
		}
		if status.UnverifiedRelease != "" {
			status.Reasons = append(status.Reasons, UpdateAttentionUnverifiedRelease)
		}
		if status.PatchAvailable != "" {
			status.Reasons = append(status.Reasons, UpdateAttentionPatchAvailable)
		}
		if status.RestartPending != nil {
			status.Reasons = append(status.Reasons, UpdateAttentionRestartPending)
		}
	}

	status.Attention = len(status.Reasons) > 0

	return status, nil
}

// RecordApplied records in the history of the updates that the update of the
// given version was applied and confirmed.
func (s *UpdateStatusService) RecordApplied(version string) error {
	if err := s.history.Add(strings.TrimPrefix(version, "v"), s.now().UTC()); err != nil {
		return fmt.Errorf("record the applied update %s: %w", version, err)
	}

	return nil
}

// DismissAppliedNotice records that the admin dismissed the notice of the
// applied update of the given version. The update stays in the history.
func (s *UpdateStatusService) DismissAppliedNotice(version string) error {
	if err := s.options.SaveDismissedUpdateNotice(strings.TrimPrefix(version, "v")); err != nil {
		return fmt.Errorf("dismiss the notice of the update %s: %w", version, err)
	}

	return nil
}
