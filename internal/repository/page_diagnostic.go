package repository

import (
	"slices"

	"github.com/umono-cms/umono/internal/models"
	"gorm.io/gorm"
)

type PageDiagnosticRepository struct {
	db *gorm.DB
}

func NewPageDiagnosticRepository(db *gorm.DB) *PageDiagnosticRepository {
	return &PageDiagnosticRepository{
		db: db,
	}
}

// Replace stores items as the diagnostics of the page. It writes nothing when
// the page already has these diagnostics, so the rows keep their ids.
func (r *PageDiagnosticRepository) Replace(pageID uint, items []models.PageDiagnostic) error {
	var stored []models.PageDiagnostic
	if err := r.db.Where("page_id = ?", pageID).Order("id ASC").Find(&stored).Error; err != nil {
		return err
	}
	if slices.EqualFunc(stored, items, func(a, b models.PageDiagnostic) bool {
		return a.Code == b.Code && a.Message == b.Message && a.Source == b.Source
	}) {
		return nil
	}

	return r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("page_id = ?", pageID).Delete(&models.PageDiagnostic{}).Error; err != nil {
			return err
		}
		if len(items) == 0 {
			return nil
		}
		for i := range items {
			items[i].PageID = pageID
			items[i].ID = 0
		}
		return tx.Create(&items).Error
	})
}

func (r *PageDiagnosticRepository) DeleteByPage(pageID uint) error {
	return r.db.Where("page_id = ?", pageID).Delete(&models.PageDiagnostic{}).Error
}

func (r *PageDiagnosticRepository) GetPublished() []models.PublishedDiagnostic {
	var items []models.PublishedDiagnostic
	r.db.Table("page_diagnostics").
		Select("page_diagnostics.page_id, pages.name AS page_name, pages.system_key, page_diagnostics.code, page_diagnostics.message, page_diagnostics.source").
		Joins("JOIN pages ON pages.id = page_diagnostics.page_id").
		Where("pages.enabled = ?", true).
		Order("pages.name ASC, pages.id ASC, page_diagnostics.id ASC").
		Scan(&items)
	if items == nil {
		items = []models.PublishedDiagnostic{}
	}
	return items
}

// CountPublishedPagesBySource returns the number of enabled pages with a
// stored diagnostic whose source is name or below it.
func (r *PageDiagnosticRepository) CountPublishedPagesBySource(name string) int64 {
	var count int64
	prefix := name + " > "
	r.db.Table("page_diagnostics").
		Joins("JOIN pages ON pages.id = page_diagnostics.page_id").
		Where("pages.enabled = ?", true).
		Where("page_diagnostics.source = ? OR substr(page_diagnostics.source, 1, ?) = ?", name, len(prefix), prefix).
		Distinct("page_diagnostics.page_id").
		Count(&count)
	return count
}
