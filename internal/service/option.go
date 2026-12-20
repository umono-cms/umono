package service

import (
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/umono-cms/umono/internal/i18n"
	"github.com/umono-cms/umono/internal/repository"
)

const (
	DefaultLanguage                         = "en"
	DefaultStorageIDOptionKey               = "default_storage_id"
	LocalStorageImageUploadLimitMBOptionKey = "local_storage_image_upload_limit_mb"
	DefaultLocalStorageImageUploadLimitMB   = 4
	MinLocalStorageImageUploadLimitMB       = 1
	MaxLocalStorageImageUploadLimitMB       = 100
	LocalStorageImageUploadBodyLimitMB      = MaxLocalStorageImageUploadLimitMB
	bytesInMegabyte                         = 1024 * 1024
	RobotsTxtOptionKey                      = "robots_txt"
	MaxRobotsTxtBytes                       = 512000
	SiteURLOptionKey                        = "site_url"
	UpdateChecksEnabledOptionKey            = "update_checks_enabled"
	UpdateCheckIntervalHoursOptionKey       = "update_check_interval_hours"
	AutoApplyPatchesOptionKey               = "auto_apply_patches"
	AutoApplyMinorsOptionKey                = "auto_apply_minors"
	UpdateNoticeDismissedOptionKey          = "update_notice_dismissed"
	DefaultUpdateCheckIntervalHours         = 12
)

var (
	ErrInvalidLanguage                     = errors.New("invalid language")
	ErrInvalidLocalStorageImageUploadLimit = errors.New("invalid local storage image upload limit")
	ErrRobotsTxtTooLarge                   = errors.New("robots.txt content too large")
	ErrInvalidSiteURL                      = errors.New("invalid site url")
	ErrInvalidUpdateCheckInterval          = errors.New("invalid update check interval")

	// UpdateCheckIntervalsHours lists the accepted update check intervals.
	UpdateCheckIntervalsHours = []int{6, 12, 24}
)

type OptionService struct {
	repo   *repository.OptionRepository
	bundle *i18n.Bundle
}

func NewOptionService(r *repository.OptionRepository, bundle *i18n.Bundle) *OptionService {
	return &OptionService{
		repo:   r,
		bundle: bundle,
	}
}

func (s *OptionService) GetLanguage() string {
	option := s.repo.GetOptionByKey("language")
	if option.Value == "" {
		return DefaultLanguage
	}

	if !s.bundle.HasLocale(option.Value) {
		return DefaultLanguage
	}

	return option.Value
}

func (s *OptionService) SaveLanguage(language string) error {
	if !s.bundle.HasLocale(language) {
		return ErrInvalidLanguage
	}

	return s.repo.SaveOption("language", language)
}

func (s *OptionService) GetDefaultStorageID() string {
	option := s.repo.GetOptionByKey(DefaultStorageIDOptionKey)
	if option.Value == "" {
		return DefaultLocalStorageID
	}

	return option.Value
}

func (s *OptionService) SaveDefaultStorageID(storageID string) error {
	if storageID == "" {
		storageID = DefaultLocalStorageID
	}

	return s.repo.SaveOption(DefaultStorageIDOptionKey, storageID)
}

func (s *OptionService) GetLocalStorageImageUploadLimitMB() int {
	if s == nil || s.repo == nil {
		return DefaultLocalStorageImageUploadLimitMB
	}

	option := s.repo.GetOptionByKey(LocalStorageImageUploadLimitMBOptionKey)
	limitMB, err := parseLocalStorageImageUploadLimitMB(option.Value)
	if err != nil {
		return DefaultLocalStorageImageUploadLimitMB
	}

	return limitMB
}

func (s *OptionService) GetLocalStorageImageUploadLimitBytes() int64 {
	return int64(s.GetLocalStorageImageUploadLimitMB()) * bytesInMegabyte
}

func (s *OptionService) SaveLocalStorageImageUploadLimitMB(limitMB int) error {
	if !validLocalStorageImageUploadLimitMB(limitMB) {
		return ErrInvalidLocalStorageImageUploadLimit
	}

	return s.repo.SaveOption(LocalStorageImageUploadLimitMBOptionKey, strconv.Itoa(limitMB))
}

func (s *OptionService) GetRobotsTxt() string {
	return s.repo.GetOptionByKey(RobotsTxtOptionKey).Value
}

func (s *OptionService) SaveRobotsTxt(content string) error {
	content = strings.TrimPrefix(content, "\uFEFF")
	if len(content) > MaxRobotsTxtBytes {
		return ErrRobotsTxtTooLarge
	}

	return s.repo.SaveOption(RobotsTxtOptionKey, content)
}

// GetSiteURL returns the root address of the site, or "" when it is not set.
func (s *OptionService) GetSiteURL() string {
	return s.repo.GetOptionByKey(SiteURLOptionKey).Value
}

// SaveSiteURL saves the root address of the site. An empty value clears it.
func (s *OptionService) SaveSiteURL(value string) error {
	value = strings.TrimSpace(value)
	if value == "" {
		return s.repo.SaveOption(SiteURLOptionKey, "")
	}

	normalized, err := NormalizeSiteURL(value)
	if err != nil {
		return err
	}

	return s.repo.SaveOption(SiteURLOptionKey, normalized)
}

// NormalizeSiteURL returns the root address of the site: the scheme and the
// host of value, without a trailing slash. Only http and https are accepted.
// A path, a query, a fragment or user info is rejected with ErrInvalidSiteURL.
func NormalizeSiteURL(value string) (string, error) {
	value = strings.TrimSpace(value)
	if strings.ContainsAny(value, "?#") {
		return "", ErrInvalidSiteURL
	}

	u, err := url.Parse(value)
	if err != nil {
		return "", ErrInvalidSiteURL
	}

	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.Opaque != "" || (u.Path != "" && u.Path != "/") {
		return "", ErrInvalidSiteURL
	}

	return u.Scheme + "://" + u.Host, nil
}

// UpdateSettings holds the settings that control the automatic update checks.
type UpdateSettings struct {
	ChecksEnabled      bool // ask GitHub for a new release
	CheckIntervalHours int  // one of UpdateCheckIntervalsHours
	AutoApplyPatches   bool
	AutoApplyMinors    bool
}

// DefaultUpdateSettings returns the update settings used when nothing is
// stored yet.
func DefaultUpdateSettings() UpdateSettings {
	return UpdateSettings{
		ChecksEnabled:      true,
		CheckIntervalHours: DefaultUpdateCheckIntervalHours,
		AutoApplyPatches:   true,
		AutoApplyMinors:    false,
	}
}

// GetUpdateSettings returns the stored update settings. Settings that are
// missing or that hold an unusable value keep their default.
func (s *OptionService) GetUpdateSettings() UpdateSettings {
	settings := DefaultUpdateSettings()

	if enabled, err := strconv.ParseBool(s.repo.GetOptionByKey(UpdateChecksEnabledOptionKey).Value); err == nil {
		settings.ChecksEnabled = enabled
	}

	if hours, err := strconv.Atoi(strings.TrimSpace(s.repo.GetOptionByKey(UpdateCheckIntervalHoursOptionKey).Value)); err == nil && validUpdateCheckIntervalHours(hours) {
		settings.CheckIntervalHours = hours
	}

	if patches, err := strconv.ParseBool(s.repo.GetOptionByKey(AutoApplyPatchesOptionKey).Value); err == nil {
		settings.AutoApplyPatches = patches
	}

	if minors, err := strconv.ParseBool(s.repo.GetOptionByKey(AutoApplyMinorsOptionKey).Value); err == nil {
		settings.AutoApplyMinors = minors
	}

	return settings
}

// SaveUpdateSettings stores the update settings. It returns
// ErrInvalidUpdateCheckInterval and stores nothing when the interval is not
// one of UpdateCheckIntervalsHours.
func (s *OptionService) SaveUpdateSettings(settings UpdateSettings) error {
	if !validUpdateCheckIntervalHours(settings.CheckIntervalHours) {
		return ErrInvalidUpdateCheckInterval
	}

	if err := s.repo.SaveOption(UpdateChecksEnabledOptionKey, strconv.FormatBool(settings.ChecksEnabled)); err != nil {
		return err
	}
	if err := s.repo.SaveOption(UpdateCheckIntervalHoursOptionKey, strconv.Itoa(settings.CheckIntervalHours)); err != nil {
		return err
	}
	if err := s.repo.SaveOption(AutoApplyPatchesOptionKey, strconv.FormatBool(settings.AutoApplyPatches)); err != nil {
		return err
	}
	if err := s.repo.SaveOption(AutoApplyMinorsOptionKey, strconv.FormatBool(settings.AutoApplyMinors)); err != nil {
		return err
	}

	return nil
}

// GetDismissedUpdateNotice returns the version of the applied update whose
// notice the admin dismissed, as 0.11.3, or "" when none was dismissed.
func (s *OptionService) GetDismissedUpdateNotice() string {
	return s.repo.GetOptionByKey(UpdateNoticeDismissedOptionKey).Value
}

// SaveDismissedUpdateNotice records that the admin dismissed the notice of
// the applied update of the given version.
func (s *OptionService) SaveDismissedUpdateNotice(version string) error {
	return s.repo.SaveOption(UpdateNoticeDismissedOptionKey, version)
}

func validUpdateCheckIntervalHours(hours int) bool {
	for _, valid := range UpdateCheckIntervalsHours {
		if hours == valid {
			return true
		}
	}
	return false
}

func (s *OptionService) SupportedLanguages() []i18n.LocaleOption {
	return s.bundle.SupportedLocales()
}

func parseLocalStorageImageUploadLimitMB(value string) (int, error) {
	limitMB, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return 0, err
	}
	if !validLocalStorageImageUploadLimitMB(limitMB) {
		return 0, ErrInvalidLocalStorageImageUploadLimit
	}
	return limitMB, nil
}

func validLocalStorageImageUploadLimitMB(limitMB int) bool {
	return limitMB >= MinLocalStorageImageUploadLimitMB && limitMB <= MaxLocalStorageImageUploadLimitMB
}
