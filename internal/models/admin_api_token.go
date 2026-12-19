package models

import "time"

// AdminAPIToken is a token of the Admin API. The token is used to authenticate
// the calls of the Admin API.
type AdminAPIToken struct {
	// ID is the identifier of the token.
	ID uint `gorm:"primaryKey;autoIncrement"`
	// Name is the name that the admin gives to the token.
	Name string `gorm:"not null"`
	// Scopes are the scopes of the token, separated by a space, such as
	// "updates:read".
	Scopes string `gorm:"not null"`
	// TokenHash is the SHA-256 hash of the token in lowercase hex. The token
	// itself is never stored.
	TokenHash string `gorm:"not null;uniqueIndex"`
	// CreatedAt is the moment when the token was created.
	CreatedAt time.Time `gorm:"not null"`
	// LastUsedAt is the moment when the token was last used. It is nil while
	// the token was never used.
	LastUsedAt *time.Time
	// ExpiresAt is the moment when the token expires. It is nil when the token
	// never expires.
	ExpiresAt *time.Time
}

// TableName is the name of the table of the tokens of the Admin API.
func (AdminAPIToken) TableName() string {
	return "admin_api_tokens"
}
