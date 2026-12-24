package service

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/umono-cms/umono/internal/models"
	"github.com/umono-cms/umono/internal/repository"
	"github.com/umono-cms/umono/internal/sqlite"
	"gorm.io/gorm"
)

// newDiagnosticFileDB returns a database in a file and its path. The
// connections of a :memory: database do not share it.
func newDiagnosticFileDB(t *testing.T) (*gorm.DB, string) {
	t.Helper()

	path := filepath.Join(t.TempDir(), "umono.db")
	db, err := gorm.Open(sqlite.Open(path), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			sqlDB.Close()
		}
	})
	if err := db.AutoMigrate(&models.SitePage{}, &models.Component{}, &models.PageDiagnostic{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	return db, path
}

// newDiagnosticServiceOn returns a new site page service on db, as a start
// of Umono creates it.
func newDiagnosticServiceOn(t *testing.T, db *gorm.DB, providers ...ContextProvider) *SitePageService {
	t.Helper()

	cc, err := NewContentCompiler(nil, providers...)
	if err != nil {
		t.Fatalf("new content compiler: %v", err)
	}
	svc := NewSitePageService(repository.NewSitePageRepository(db), cc)
	svc.SetPageDiagnosticRepository(repository.NewPageDiagnosticRepository(db))

	return svc
}

// createStalePage writes a page and a stale diagnostic of it, without the
// service.
func createStalePage(t *testing.T, db *gorm.DB, name, content string) models.SitePage {
	t.Helper()

	page := models.SitePage{Name: name, Slug: name, Enabled: true, Content: content}
	if err := db.Create(&page).Error; err != nil {
		t.Fatalf("create the page %s: %v", name, err)
	}
	if err := db.Create(&models.PageDiagnostic{PageID: page.ID, Code: "stale"}).Error; err != nil {
		t.Fatalf("create the diagnostic of the page %s: %v", name, err)
	}

	return page
}

// diagnosticRows returns the stored diagnostics with their ids.
func diagnosticRows(t *testing.T, db *gorm.DB) []models.PageDiagnostic {
	t.Helper()

	var rows []models.PageDiagnostic
	if err := db.Order("id ASC").Find(&rows).Error; err != nil {
		t.Fatalf("read the diagnostics: %v", err)
	}

	return rows
}

// diagnosticCodes returns the codes of the stored diagnostics of the page.
func diagnosticCodes(t *testing.T, db *gorm.DB, pageID uint) []string {
	t.Helper()

	codes := []string{}
	for _, row := range diagnosticRows(t, db) {
		if row.PageID == pageID {
			codes = append(codes, row.Code)
		}
	}

	return codes
}

// TestRecomputeAllDiagnosticsWritesOnlyChanges: a stale list is corrected,
// and a second start of the same binary does not write to the database.
func TestRecomputeAllDiagnosticsWritesOnlyChanges(t *testing.T) {
	db, path := newDiagnosticFileDB(t)

	fixed := createStalePage(t, db, "fixed", "Hello")
	broken := createStalePage(t, db, "broken", "{{ ONE }}\n\n{{ TWO }}\n\n{{ ONE }}")

	newDiagnosticServiceOn(t, db).RecomputeAllDiagnostics(context.Background())

	if got := diagnosticCodes(t, db, fixed.ID); len(got) != 0 {
		t.Errorf("the diagnostics of the fixed page are %v, want none", got)
	}
	want := []string{"unknown-component", "unknown-component", "unknown-component"}
	if got := diagnosticCodes(t, db, broken.ID); !reflect.DeepEqual(got, want) {
		t.Errorf("the diagnostics of the broken page are %v, want %v", got, want)
	}

	rows := diagnosticRows(t, db)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the database: %v", err)
	}

	newDiagnosticServiceOn(t, db).RecomputeAllDiagnostics(context.Background())

	if got := diagnosticRows(t, db); !reflect.DeepEqual(got, rows) {
		t.Errorf("the second start changed the rows to %+v, want %+v", got, rows)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the database: %v", err)
	}
	if !bytes.Equal(before, after) {
		t.Error("the second start wrote to the database")
	}
}

// TestSaveKeepsUnchangedDiagnostics: a save that does not change the
// diagnostics of the page keeps their rows.
func TestSaveKeepsUnchangedDiagnostics(t *testing.T) {
	db, _ := newDiagnosticFileDB(t)
	svc := newDiagnosticServiceOn(t, db)

	page, errs := svc.Create(models.SitePage{Name: "A", Slug: "a", Enabled: true, Content: "{{ ONE }}\n\n{{ TWO }}"})
	if len(errs) > 0 {
		t.Fatalf("Create errors: %v", errs)
	}
	rows := diagnosticRows(t, db)
	if len(rows) != 2 {
		t.Fatalf("the diagnostics are %+v, want two", rows)
	}

	page.Content = "{{ ONE }}\n\n{{ TWO }}\n\nMore"
	if _, errs := svc.Update(page); len(errs) > 0 {
		t.Fatalf("Update errors: %v", errs)
	}
	if got := diagnosticRows(t, db); !reflect.DeepEqual(got, rows) {
		t.Errorf("the save changed the rows to %+v, want %+v", got, rows)
	}

	page.Content = "{{ TWO }}\n\n{{ ONE }}"
	if _, errs := svc.Update(page); len(errs) > 0 {
		t.Fatalf("Update errors: %v", errs)
	}
	got := diagnosticRows(t, db)
	if len(got) != 2 || got[0].Message != rows[1].Message || got[1].Message != rows[0].Message {
		t.Errorf("the diagnostics are %+v, want them in the new order", got)
	}
}
