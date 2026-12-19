package repository

import (
	"time"

	"github.com/umono-cms/umono/internal/models"
	"gorm.io/gorm"
)

// AppliedUpdateRepository reads and writes the history of the updates that were
// applied to the site and confirmed.
type AppliedUpdateRepository struct {
	db *gorm.DB
}

// NewAppliedUpdateRepository returns an applied update repository that uses db.
func NewAppliedUpdateRepository(db *gorm.DB) *AppliedUpdateRepository {
	return &AppliedUpdateRepository{
		db: db,
	}
}

// Add records an applied update of the given version, confirmed at the given
// moment.
func (r *AppliedUpdateRepository) Add(version string, at time.Time) error {
	return r.db.Create(&models.AppliedUpdate{
		Version:   version,
		AppliedAt: at,
	}).Error
}

// List returns every applied update, the newest first.
func (r *AppliedUpdateRepository) List() ([]models.AppliedUpdate, error) {
	rows := []models.AppliedUpdate{}
	err := r.db.Order("applied_at DESC, id DESC").Find(&rows).Error
	if err != nil {
		return nil, err
	}
	return rows, nil
}
