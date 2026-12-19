package models

import "time"

// AppliedUpdate is an update of Umono that was applied to the site and
// confirmed. The table keeps the history of the applied updates.
type AppliedUpdate struct {
	// ID is the identifier of the applied update.
	ID uint `gorm:"primaryKey;autoIncrement"`
	// Version is the version of the applied update, as 0.11.3, without the
	// leading "v".
	Version string `gorm:"not null"`
	// AppliedAt is the moment when the update was confirmed.
	AppliedAt time.Time `gorm:"not null"`
}
