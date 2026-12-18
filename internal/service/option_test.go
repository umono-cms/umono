package service

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/umono-cms/umono/internal/models"
	"github.com/umono-cms/umono/internal/repository"
	"github.com/umono-cms/umono/internal/sqlite"
	"gorm.io/gorm"
)

func TestOptionServiceLocalStorageImageUploadLimitDefaultsToFourMB(t *testing.T) {
	svc := NewOptionService(repository.NewOptionRepository(newOptionTestDB(t)), nil)

	if got := svc.GetLocalStorageImageUploadLimitMB(); got != DefaultLocalStorageImageUploadLimitMB {
		t.Fatalf("GetLocalStorageImageUploadLimitMB() = %d, want %d", got, DefaultLocalStorageImageUploadLimitMB)
	}
	if got := svc.GetLocalStorageImageUploadLimitBytes(); got != 4*1024*1024 {
		t.Fatalf("GetLocalStorageImageUploadLimitBytes() = %d, want 4194304", got)
	}
}

func TestOptionServiceSaveLocalStorageImageUploadLimit(t *testing.T) {
	svc := NewOptionService(repository.NewOptionRepository(newOptionTestDB(t)), nil)

	if err := svc.SaveLocalStorageImageUploadLimitMB(12); err != nil {
		t.Fatalf("SaveLocalStorageImageUploadLimitMB() error = %v", err)
	}
	if got := svc.GetLocalStorageImageUploadLimitMB(); got != 12 {
		t.Fatalf("GetLocalStorageImageUploadLimitMB() = %d, want 12", got)
	}
}

func TestOptionServiceRejectsInvalidLocalStorageImageUploadLimit(t *testing.T) {
	svc := NewOptionService(repository.NewOptionRepository(newOptionTestDB(t)), nil)

	for _, value := range []int{MinLocalStorageImageUploadLimitMB - 1, -1, MaxLocalStorageImageUploadLimitMB + 1} {
		if err := svc.SaveLocalStorageImageUploadLimitMB(value); err == nil {
			t.Fatalf("SaveLocalStorageImageUploadLimitMB(%d) expected error", value)
		}
	}
}

func TestOptionServiceRobotsTxtDefaultsToEmpty(t *testing.T) {
	svc := NewOptionService(repository.NewOptionRepository(newOptionTestDB(t)), nil)

	if got := svc.GetRobotsTxt(); got != "" {
		t.Fatalf("GetRobotsTxt() = %q, want empty", got)
	}
}

func TestOptionServiceSaveRobotsTxtAllowsEmpty(t *testing.T) {
	svc := NewOptionService(repository.NewOptionRepository(newOptionTestDB(t)), nil)

	if err := svc.SaveRobotsTxt(""); err != nil {
		t.Fatalf("SaveRobotsTxt(\"\") error = %v", err)
	}
	if got := svc.GetRobotsTxt(); got != "" {
		t.Fatalf("GetRobotsTxt() = %q, want empty", got)
	}
}

func TestOptionServiceRejectsRobotsTxtOverLimit(t *testing.T) {
	svc := NewOptionService(repository.NewOptionRepository(newOptionTestDB(t)), nil)

	atLimit := strings.Repeat("a", MaxRobotsTxtBytes)
	if err := svc.SaveRobotsTxt(atLimit); err != nil {
		t.Fatalf("SaveRobotsTxt() at limit error = %v", err)
	}

	overLimit := strings.Repeat("a", MaxRobotsTxtBytes+1)
	if err := svc.SaveRobotsTxt(overLimit); err != ErrRobotsTxtTooLarge {
		t.Fatalf("SaveRobotsTxt() over limit error = %v, want ErrRobotsTxtTooLarge", err)
	}
}

func TestOptionServiceUpdateSettingsDefaults(t *testing.T) {
	svc := NewOptionService(repository.NewOptionRepository(newOptionTestDB(t)), nil)

	got := svc.GetUpdateSettings()
	want := DefaultUpdateSettings()
	if got != want {
		t.Fatalf("GetUpdateSettings() = %+v, want %+v", got, want)
	}
	if !got.ChecksEnabled {
		t.Fatalf("GetUpdateSettings().ChecksEnabled = false, want true")
	}
	if got.CheckIntervalHours != 12 {
		t.Fatalf("GetUpdateSettings().CheckIntervalHours = %d, want 12", got.CheckIntervalHours)
	}
	if !got.AutoApplyPatches {
		t.Fatalf("GetUpdateSettings().AutoApplyPatches = false, want true")
	}
	if got.AutoApplyMinors {
		t.Fatalf("GetUpdateSettings().AutoApplyMinors = true, want false")
	}
}

func TestOptionServiceSaveUpdateSettings(t *testing.T) {
	for _, interval := range []int{6, 12, 24} {
		t.Run(strconv.Itoa(interval), func(t *testing.T) {
			svc := NewOptionService(repository.NewOptionRepository(newOptionTestDB(t)), nil)

			want := UpdateSettings{
				ChecksEnabled:      false,
				CheckIntervalHours: interval,
				AutoApplyPatches:   false,
				AutoApplyMinors:    true,
			}
			if err := svc.SaveUpdateSettings(want); err != nil {
				t.Fatalf("SaveUpdateSettings() error = %v", err)
			}

			if got := svc.GetUpdateSettings(); got != want {
				t.Fatalf("GetUpdateSettings() = %+v, want %+v", got, want)
			}
		})
	}
}

func TestOptionServiceRejectsInvalidUpdateCheckInterval(t *testing.T) {
	svc := NewOptionService(repository.NewOptionRepository(newOptionTestDB(t)), nil)

	for _, interval := range []int{0, 1, 48} {
		settings := UpdateSettings{
			ChecksEnabled:      true,
			CheckIntervalHours: interval,
			AutoApplyPatches:   true,
			AutoApplyMinors:    false,
		}
		err := svc.SaveUpdateSettings(settings)
		if !errors.Is(err, ErrInvalidUpdateCheckInterval) {
			t.Fatalf("SaveUpdateSettings(%d) error = %v, want ErrInvalidUpdateCheckInterval", interval, err)
		}
	}

	if got := svc.GetUpdateSettings(); got != DefaultUpdateSettings() {
		t.Fatalf("GetUpdateSettings() = %+v, want %+v", got, DefaultUpdateSettings())
	}
}

func TestOptionServiceUpdateSettingsIgnoresInvalidValues(t *testing.T) {
	db := newOptionTestDB(t)
	repo := repository.NewOptionRepository(db)
	svc := NewOptionService(repo, nil)

	values := map[string]string{
		UpdateChecksEnabledOptionKey:      "yes",
		UpdateCheckIntervalHoursOptionKey: "7",
		AutoApplyPatchesOptionKey:         "maybe",
		AutoApplyMinorsOptionKey:          "",
	}
	for key, value := range values {
		if err := repo.SaveOption(key, value); err != nil {
			t.Fatalf("SaveOption(%q, %q) error = %v", key, value, err)
		}
	}

	if got := svc.GetUpdateSettings(); got != DefaultUpdateSettings() {
		t.Fatalf("GetUpdateSettings() = %+v, want %+v", got, DefaultUpdateSettings())
	}
}

func newOptionTestDB(t *testing.T) *gorm.DB {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&models.Option{}); err != nil {
		t.Fatalf("migrate options: %v", err)
	}
	return db
}
