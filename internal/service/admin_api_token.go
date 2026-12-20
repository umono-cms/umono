package service

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/umono-cms/umono/internal/models"
	"github.com/umono-cms/umono/internal/repository"
)

// The scopes that a token of the Admin API can carry. They are the actions
// that the Admin API lets a token make.
const (
	// AdminAPIScopeUpdatesRead lets the token read the updates of the site.
	AdminAPIScopeUpdatesRead = "updates:read"
)

// AdminAPIScopes are the scopes that a token of the Admin API can carry. They
// are in the order in which they are stored.
var AdminAPIScopes = []string{AdminAPIScopeUpdatesRead}

// AdminAPITokenPrefix is the prefix that every token of the Admin API starts
// with, so that a token is recognized among the other secrets.
const AdminAPITokenPrefix = "umono_"

// The expiries that a token of the Admin API can have.
const (
	// AdminAPITokenExpiry30Days makes the token expire in 30 days.
	AdminAPITokenExpiry30Days = "30d"
	// AdminAPITokenExpiry90Days makes the token expire in 90 days.
	AdminAPITokenExpiry90Days = "90d"
	// AdminAPITokenExpiry1Year makes the token expire in one year.
	AdminAPITokenExpiry1Year = "1y"
	// AdminAPITokenExpiryNever makes the token never expire.
	AdminAPITokenExpiryNever = "never"
)

// AdminAPITokenExpiries are the expiries that a token of the Admin API can
// have.
var AdminAPITokenExpiries = []string{
	AdminAPITokenExpiry30Days,
	AdminAPITokenExpiry90Days,
	AdminAPITokenExpiry1Year,
	AdminAPITokenExpiryNever,
}

// AdminAPITokenDefaultExpiry is the expiry that a token of the Admin API gets
// when the admin does not choose one.
const AdminAPITokenDefaultExpiry = AdminAPITokenExpiry1Year

// AdminAPITokenExpiringWithin is how long before it expires a token of the
// Admin API is reported as expiring soon: 14 days.
const AdminAPITokenExpiringWithin = 14 * 24 * time.Hour

// The statuses of a token of the Admin API.
const (
	// AdminAPITokenActive is a token that can still be used.
	AdminAPITokenActive = "active"
	// AdminAPITokenExpiringSoon is a token that expires soon.
	AdminAPITokenExpiringSoon = "expiring_soon"
	// AdminAPITokenExpired is a token that can no longer be used.
	AdminAPITokenExpired = "expired"
)

// The errors that the service of the tokens of the Admin API reports.
var (
	// ErrAdminAPITokenNameRequired is a token without a name.
	ErrAdminAPITokenNameRequired = errors.New("admin api token name required")
	// ErrAdminAPITokenScopeRequired is a token without any scope.
	ErrAdminAPITokenScopeRequired = errors.New("admin api token scope required")
	// ErrAdminAPITokenUnknownScope is a token with a scope that the Admin API
	// does not know.
	ErrAdminAPITokenUnknownScope = errors.New("admin api token unknown scope")
	// ErrAdminAPITokenInvalidExpiry is a token with an expiry that the Admin
	// API does not know.
	ErrAdminAPITokenInvalidExpiry = errors.New("admin api token invalid expiry")
	// ErrAdminAPITokenNotFound is a token that does not exist.
	ErrAdminAPITokenNotFound = errors.New("admin api token not found")
	// ErrAdminAPITokenInvalid is a token that is not recognized, was revoked
	// or has expired.
	ErrAdminAPITokenInvalid = errors.New("admin api token invalid")
)

// adminAPITokenBytes is how many bytes of entropy the token of the Admin API
// carries: 256 bits.
const adminAPITokenBytes = 32

// AdminAPITokenInput is what the admin gives to create a token of the Admin
// API.
type AdminAPITokenInput struct {
	// Name is the name that the admin gives to the token.
	Name string
	// Scopes are the scopes that the token carries.
	Scopes []string
	// Expiry is how long the token lives.
	Expiry string
}

// AdminAPITokenService creates and manages the tokens of the Admin API.
type AdminAPITokenService struct {
	repo *repository.AdminAPITokenRepository
	now  func() time.Time
}

// NewAdminAPITokenService returns the service of the tokens of the Admin API.
func NewAdminAPITokenService(repo *repository.AdminAPITokenRepository) *AdminAPITokenService {
	return &AdminAPITokenService{
		repo: repo,
		now:  time.Now,
	}
}

// Create creates a token of the Admin API. It returns the token, which is
// shown only once, and the row that stores it.
//
// The token itself is never stored: only its hash is. The admin has to keep
// the token somewhere safe, as it cannot be shown again.
func (s *AdminAPITokenService) Create(input AdminAPITokenInput) (string, models.AdminAPIToken, error) {
	name := strings.TrimSpace(input.Name)
	if name == "" {
		return "", models.AdminAPIToken{}, ErrAdminAPITokenNameRequired
	}

	scopes, err := adminAPITokenScopes(input.Scopes)
	if err != nil {
		return "", models.AdminAPIToken{}, err
	}

	expiry := input.Expiry
	if expiry == "" {
		expiry = AdminAPITokenDefaultExpiry
	}
	if !slices.Contains(AdminAPITokenExpiries, expiry) {
		return "", models.AdminAPIToken{}, ErrAdminAPITokenInvalidExpiry
	}

	buffer := make([]byte, adminAPITokenBytes)
	if _, err := rand.Read(buffer); err != nil {
		return "", models.AdminAPIToken{}, fmt.Errorf("generate the token: %w", err)
	}
	token := AdminAPITokenPrefix + hex.EncodeToString(buffer)

	now := s.now().UTC()

	row := models.AdminAPIToken{
		Name:      name,
		Scopes:    scopes,
		TokenHash: HashAdminAPIToken(token),
		CreatedAt: now,
	}
	if expiresAt := adminAPITokenExpiresAt(now, expiry); expiresAt != nil {
		row.ExpiresAt = expiresAt
	}

	if err := s.repo.Create(&row); err != nil {
		return "", models.AdminAPIToken{}, err
	}

	return token, row, nil
}

// List returns every token of the Admin API, the newest first.
func (s *AdminAPITokenService) List() ([]models.AdminAPIToken, error) {
	return s.repo.List()
}

// Status returns the status of the given token of the Admin API at the
// current moment of the service.
func (s *AdminAPITokenService) Status(token models.AdminAPIToken) string {
	if token.ExpiresAt == nil {
		return AdminAPITokenActive
	}

	left := token.ExpiresAt.Sub(s.now())
	if left <= 0 {
		return AdminAPITokenExpired
	}
	if left < AdminAPITokenExpiringWithin {
		return AdminAPITokenExpiringSoon
	}

	return AdminAPITokenActive
}

// Revoke revokes the token of the Admin API of the given ID. It deletes the
// row of the token, which cannot be used again.
//
// It returns ErrAdminAPITokenNotFound when there is no token of that ID.
func (s *AdminAPITokenService) Revoke(id uint) error {
	deleted, err := s.repo.Delete(id)
	if err != nil {
		return err
	}
	if !deleted {
		return ErrAdminAPITokenNotFound
	}

	return nil
}

// Authenticate returns the row of the given token of the Admin API and
// records its use as its last use.
//
// The hash of the token is compared with the hash of every row in constant
// time, so the time of the answer does not tell how much of a hash matched.
// It returns ErrAdminAPITokenInvalid when no row has the hash, which is also
// the case of a revoked token, and when the token has expired.
func (s *AdminAPITokenService) Authenticate(token string) (models.AdminAPIToken, error) {
	hash := HashAdminAPIToken(token)

	rows, err := s.repo.List()
	if err != nil {
		return models.AdminAPIToken{}, err
	}

	var row models.AdminAPIToken
	found := false
	for i := range rows {
		if subtle.ConstantTimeCompare([]byte(rows[i].TokenHash), []byte(hash)) == 1 {
			row = rows[i]
			found = true
		}
	}
	if !found {
		return models.AdminAPIToken{}, ErrAdminAPITokenInvalid
	}

	if s.Status(row) == AdminAPITokenExpired {
		return models.AdminAPIToken{}, ErrAdminAPITokenInvalid
	}

	now := s.now().UTC()
	if err := s.repo.TouchLastUsed(row.ID, now); err != nil {
		return models.AdminAPIToken{}, err
	}
	row.LastUsedAt = &now

	return row, nil
}

// HashAdminAPIToken returns the hash of the given token of the Admin API: the
// lowercase hex of its SHA-256 sum.
func HashAdminAPIToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// AdminAPITokenHasScope reports whether the token carries the given scope.
func AdminAPITokenHasScope(token models.AdminAPIToken, scope string) bool {
	return slices.Contains(strings.Fields(token.Scopes), scope)
}

// adminAPITokenScopes checks the scopes of a token of the Admin API and
// returns them as they are stored: the scopes that the Admin API knows, in the
// order of AdminAPIScopes, separated by a space.
//
// It returns ErrAdminAPITokenScopeRequired when there is no scope and
// ErrAdminAPITokenUnknownScope when a scope is not one that the Admin API
// knows.
func adminAPITokenScopes(requested []string) (string, error) {
	if len(requested) == 0 {
		return "", ErrAdminAPITokenScopeRequired
	}

	for _, scope := range requested {
		if !slices.Contains(AdminAPIScopes, scope) {
			return "", ErrAdminAPITokenUnknownScope
		}
	}

	scopes := make([]string, 0, len(AdminAPIScopes))
	for _, scope := range AdminAPIScopes {
		if slices.Contains(requested, scope) {
			scopes = append(scopes, scope)
		}
	}

	return strings.Join(scopes, " "), nil
}

// adminAPITokenExpiresAt returns the moment when a token of the Admin API
// with the given expiry expires. It is nil when the token never expires.
func adminAPITokenExpiresAt(now time.Time, expiry string) *time.Time {
	switch expiry {
	case AdminAPITokenExpiry30Days:
		expiresAt := now.AddDate(0, 0, 30)
		return &expiresAt
	case AdminAPITokenExpiry90Days:
		expiresAt := now.AddDate(0, 0, 90)
		return &expiresAt
	case AdminAPITokenExpiry1Year:
		expiresAt := now.AddDate(1, 0, 0)
		return &expiresAt
	default:
		return nil
	}
}
