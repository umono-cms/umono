package repository

import (
	"time"

	"github.com/umono-cms/umono/internal/models"
	"gorm.io/gorm"
)

// AdminAPITokenRepository reads and writes the tokens of the Admin API.
type AdminAPITokenRepository struct {
	db *gorm.DB
}

// NewAdminAPITokenRepository returns an Admin API token repository that uses
// db.
func NewAdminAPITokenRepository(db *gorm.DB) *AdminAPITokenRepository {
	return &AdminAPITokenRepository{
		db: db,
	}
}

// Create stores the given token and sets its ID.
func (r *AdminAPITokenRepository) Create(token *models.AdminAPIToken) error {
	return r.db.Create(token).Error
}

// List returns every token of the Admin API, the newest first.
func (r *AdminAPITokenRepository) List() ([]models.AdminAPIToken, error) {
	rows := []models.AdminAPIToken{}
	err := r.db.Order("created_at DESC, id DESC").Find(&rows).Error
	if err != nil {
		return nil, err
	}
	return rows, nil
}

// TouchLastUsed sets the last use of the token of the given ID to at.
func (r *AdminAPITokenRepository) TouchLastUsed(id uint, at time.Time) error {
	return r.db.Model(&models.AdminAPIToken{}).Where("id = ?", id).Update("last_used_at", at).Error
}

// Delete deletes the token of the given ID. It reports whether a token was
// deleted.
func (r *AdminAPITokenRepository) Delete(id uint) (bool, error) {
	result := r.db.Where("id = ?", id).Delete(&models.AdminAPIToken{})
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected > 0, nil
}
