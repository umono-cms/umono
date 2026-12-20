package service

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/umono-cms/umono/internal/models"
	"github.com/umono-cms/umono/internal/repository"
	"github.com/umono-cms/umono/internal/sqlite"
	"gorm.io/gorm"
)

// adminAPITokenTestNow is the moment that the Admin API token service sees as
// the current time.
var adminAPITokenTestNow = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

// adminAPITokenTestPattern matches a token of the Admin API: the prefix and 64
// lowercase hexadecimal characters, which are 256 bits.
var adminAPITokenTestPattern = regexp.MustCompile(`^umono_[0-9a-f]{64}$`)

func newAdminAPITokenTestService(t *testing.T) (*AdminAPITokenService, *gorm.DB) {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "umono.db")), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&models.AdminAPIToken{}); err != nil {
		t.Fatalf("migrate admin api tokens: %v", err)
	}

	svc := NewAdminAPITokenService(repository.NewAdminAPITokenRepository(db))
	svc.now = func() time.Time {
		return adminAPITokenTestNow
	}

	return svc, db
}

// TestAdminAPITokenCreateKeepsOnlyTheHash expects that a created token is
// shown once and that only its hash is stored in the database.
func TestAdminAPITokenCreateKeepsOnlyTheHash(t *testing.T) {
	svc, db := newAdminAPITokenTestService(t)

	token, row, err := svc.Create(AdminAPITokenInput{
		Name:   " Uptime Kuma ",
		Scopes: []string{AdminAPIScopeUpdatesRead},
		Expiry: AdminAPITokenExpiry1Year,
	})
	if err != nil {
		t.Fatalf("create token: %v", err)
	}

	if !strings.HasPrefix(token, AdminAPITokenPrefix) {
		t.Fatalf("expected the token to start with %q, got %q", AdminAPITokenPrefix, token)
	}
	if !adminAPITokenTestPattern.MatchString(token) {
		t.Fatalf("expected the token to be the prefix followed by 64 lowercase hex characters, got %q", token)
	}

	var stored models.AdminAPIToken
	if err := db.First(&stored, row.ID).Error; err != nil {
		t.Fatalf("read the token back: %v", err)
	}
	if stored.Name != "Uptime Kuma" {
		t.Fatalf("expected the name to be trimmed, got %q", stored.Name)
	}
	if stored.Scopes != AdminAPIScopeUpdatesRead {
		t.Fatalf("expected the scopes to be %q, got %q", AdminAPIScopeUpdatesRead, stored.Scopes)
	}

	sum := sum256(token)
	wantHash := hex.EncodeToString(sum[:])
	if stored.TokenHash != wantHash {
		t.Fatalf("expected the token hash to be %q, got %q", wantHash, stored.TokenHash)
	}
	if stored.TokenHash != HashAdminAPIToken(token) {
		t.Fatalf("expected the token hash to be %q, got %q", HashAdminAPIToken(token), stored.TokenHash)
	}
	if !stored.CreatedAt.Equal(adminAPITokenTestNow) {
		t.Fatalf("expected the creation time to be %v, got %v", adminAPITokenTestNow, stored.CreatedAt)
	}
	if stored.LastUsedAt != nil {
		t.Fatalf("expected the last used time to be nil, got %v", stored.LastUsedAt)
	}

	for _, column := range []string{stored.Name, stored.Scopes, stored.TokenHash} {
		if strings.Contains(column, token) {
			t.Fatalf("expected no stored column to contain the token %q", token)
		}
	}

	secondToken, _, err := svc.Create(AdminAPITokenInput{
		Name:   "Uptime Kuma",
		Scopes: []string{AdminAPIScopeUpdatesRead},
		Expiry: AdminAPITokenExpiry1Year,
	})
	if err != nil {
		t.Fatalf("create the second token: %v", err)
	}
	if secondToken == token {
		t.Fatal("expected every token to be different")
	}
}

// TestAdminAPITokenExpiries expects that every expiry sets the moment when the
// token expires.
func TestAdminAPITokenExpiries(t *testing.T) {
	cases := []struct {
		expiry string
		want   *time.Time
	}{
		{expiry: AdminAPITokenExpiry30Days, want: timePtr(adminAPITokenTestNow.AddDate(0, 0, 30))},
		{expiry: AdminAPITokenExpiry90Days, want: timePtr(adminAPITokenTestNow.AddDate(0, 0, 90))},
		{expiry: AdminAPITokenExpiry1Year, want: timePtr(adminAPITokenTestNow.AddDate(1, 0, 0))},
		{expiry: AdminAPITokenExpiryNever, want: nil},
	}

	for _, tc := range cases {
		t.Run(tc.expiry, func(t *testing.T) {
			svc, db := newAdminAPITokenTestService(t)

			_, row, err := svc.Create(AdminAPITokenInput{
				Name:   "Monitor",
				Scopes: []string{AdminAPIScopeUpdatesRead},
				Expiry: tc.expiry,
			})
			if err != nil {
				t.Fatalf("create token: %v", err)
			}

			var stored models.AdminAPIToken
			if err := db.First(&stored, row.ID).Error; err != nil {
				t.Fatalf("read the token back: %v", err)
			}

			if tc.want == nil {
				if stored.ExpiresAt != nil {
					t.Fatalf("expected the token to never expire, got %v", stored.ExpiresAt)
				}
				return
			}
			if stored.ExpiresAt == nil {
				t.Fatalf("expected the token to expire at %v, got nil", tc.want)
			}
			if !stored.ExpiresAt.Equal(*tc.want) {
				t.Fatalf("expected the token to expire at %v, got %v", tc.want, stored.ExpiresAt)
			}
		})
	}

	if AdminAPITokenDefaultExpiry != AdminAPITokenExpiry1Year {
		t.Fatalf("expected the default expiry to be %q, got %q", AdminAPITokenExpiry1Year, AdminAPITokenDefaultExpiry)
	}
}

// TestAdminAPITokenCreateRefuses expects that an invalid token is refused and
// that nothing is stored.
func TestAdminAPITokenCreateRefuses(t *testing.T) {
	cases := []struct {
		name  string
		input AdminAPITokenInput
		want  error
	}{
		{
			name:  "empty name",
			input: AdminAPITokenInput{Name: "   ", Scopes: []string{AdminAPIScopeUpdatesRead}, Expiry: AdminAPITokenExpiry1Year},
			want:  ErrAdminAPITokenNameRequired,
		},
		{
			name:  "no scopes",
			input: AdminAPITokenInput{Name: "Monitor", Scopes: nil, Expiry: AdminAPITokenExpiry1Year},
			want:  ErrAdminAPITokenScopeRequired,
		},
		{
			name:  "unknown scope",
			input: AdminAPITokenInput{Name: "Monitor", Scopes: []string{"pages:write"}, Expiry: AdminAPITokenExpiry1Year},
			want:  ErrAdminAPITokenUnknownScope,
		},
		{
			name:  "unknown expiry",
			input: AdminAPITokenInput{Name: "Monitor", Scopes: []string{AdminAPIScopeUpdatesRead}, Expiry: "7d"},
			want:  ErrAdminAPITokenInvalidExpiry,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, db := newAdminAPITokenTestService(t)

			if _, _, err := svc.Create(tc.input); !errors.Is(err, tc.want) {
				t.Fatalf("expected the error %v, got %v", tc.want, err)
			}

			var count int64
			if err := db.Model(&models.AdminAPIToken{}).Count(&count).Error; err != nil {
				t.Fatalf("count the tokens: %v", err)
			}
			if count != 0 {
				t.Fatalf("expected no token to be stored, got %d", count)
			}
		})
	}
}

// TestAdminAPITokenRevokeDeletesTheRow expects that revoking a token deletes
// its row and that revoking it again fails.
func TestAdminAPITokenRevokeDeletesTheRow(t *testing.T) {
	svc, db := newAdminAPITokenTestService(t)

	_, first, err := svc.Create(AdminAPITokenInput{
		Name:   "First",
		Scopes: []string{AdminAPIScopeUpdatesRead},
		Expiry: AdminAPITokenExpiry1Year,
	})
	if err != nil {
		t.Fatalf("create the first token: %v", err)
	}

	_, second, err := svc.Create(AdminAPITokenInput{
		Name:   "Second",
		Scopes: []string{AdminAPIScopeUpdatesRead},
		Expiry: AdminAPITokenExpiry1Year,
	})
	if err != nil {
		t.Fatalf("create the second token: %v", err)
	}

	if err := svc.Revoke(first.ID); err != nil {
		t.Fatalf("revoke the first token: %v", err)
	}

	var count int64
	if err := db.Model(&models.AdminAPIToken{}).Where("id = ?", first.ID).Count(&count).Error; err != nil {
		t.Fatalf("count the revoked token: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected the revoked token to be deleted, got %d rows", count)
	}

	tokens, err := svc.List()
	if err != nil {
		t.Fatalf("list the tokens: %v", err)
	}
	if len(tokens) != 1 {
		t.Fatalf("expected one token to remain, got %d", len(tokens))
	}
	if tokens[0].ID != second.ID {
		t.Fatalf("expected the token %d to remain, got %d", second.ID, tokens[0].ID)
	}

	if err := svc.Revoke(first.ID); !errors.Is(err, ErrAdminAPITokenNotFound) {
		t.Fatalf("expected the error %v, got %v", ErrAdminAPITokenNotFound, err)
	}
}

// TestAdminAPITokenExpiredTokenStays expects that an expired token is still
// listed and can still be revoked.
func TestAdminAPITokenExpiredTokenStays(t *testing.T) {
	svc, db := newAdminAPITokenTestService(t)

	_, row, err := svc.Create(AdminAPITokenInput{
		Name:   "Short lived",
		Scopes: []string{AdminAPIScopeUpdatesRead},
		Expiry: AdminAPITokenExpiry30Days,
	})
	if err != nil {
		t.Fatalf("create token: %v", err)
	}

	svc.now = func() time.Time {
		return adminAPITokenTestNow.AddDate(0, 0, 31)
	}

	tokens, err := svc.List()
	if err != nil {
		t.Fatalf("list the tokens: %v", err)
	}
	if len(tokens) != 1 {
		t.Fatalf("expected the expired token to be listed, got %d tokens", len(tokens))
	}
	if tokens[0].ID != row.ID {
		t.Fatalf("expected the token %d to be listed, got %d", row.ID, tokens[0].ID)
	}

	if got := svc.Status(tokens[0]); got != AdminAPITokenExpired {
		t.Fatalf("expected the status %q, got %q", AdminAPITokenExpired, got)
	}

	var count int64
	if err := db.Model(&models.AdminAPIToken{}).Count(&count).Error; err != nil {
		t.Fatalf("count the tokens: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected the expired token to be kept, got %d rows", count)
	}

	if err := svc.Revoke(row.ID); err != nil {
		t.Fatalf("revoke the expired token: %v", err)
	}

	if err := db.Model(&models.AdminAPIToken{}).Where("id = ?", row.ID).Count(&count).Error; err != nil {
		t.Fatalf("count the revoked token: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected the expired token to be deleted, got %d rows", count)
	}
}

// TestAdminAPITokenStatus expects the status of a token to follow the moment
// when it expires.
func TestAdminAPITokenStatus(t *testing.T) {
	svc, _ := newAdminAPITokenTestService(t)

	cases := []struct {
		name      string
		expiresAt *time.Time
		want      string
	}{
		{
			name:      "never expires",
			expiresAt: nil,
			want:      AdminAPITokenActive,
		},
		{
			name:      "far away in the future",
			expiresAt: timePtr(adminAPITokenTestNow.AddDate(0, 0, 15)),
			want:      AdminAPITokenActive,
		},
		{
			name:      "exactly fourteen days left",
			expiresAt: timePtr(adminAPITokenTestNow.AddDate(0, 0, 14)),
			want:      AdminAPITokenActive,
		},
		{
			name:      "less than a second less than fourteen days left",
			expiresAt: timePtr(adminAPITokenTestNow.AddDate(0, 0, 14).Add(-time.Second)),
			want:      AdminAPITokenExpiringSoon,
		},
		{
			name:      "one second left",
			expiresAt: timePtr(adminAPITokenTestNow.Add(time.Second)),
			want:      AdminAPITokenExpiringSoon,
		},
		{
			name:      "expires now",
			expiresAt: timePtr(adminAPITokenTestNow),
			want:      AdminAPITokenExpired,
		},
		{
			name:      "expired an hour ago",
			expiresAt: timePtr(adminAPITokenTestNow.Add(-time.Hour)),
			want:      AdminAPITokenExpired,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			token := models.AdminAPIToken{
				Name:      "Monitor",
				Scopes:    AdminAPIScopeUpdatesRead,
				TokenHash: "hash",
				ExpiresAt: tc.expiresAt,
			}

			if got := svc.Status(token); got != tc.want {
				t.Fatalf("expected the status %q, got %q", tc.want, got)
			}
		})
	}
}

// TestAdminAPITokenAuthenticate expects that a token is recognized and that
// its use is recorded as its last use.
func TestAdminAPITokenAuthenticate(t *testing.T) {
	svc, db := newAdminAPITokenTestService(t)

	token, row, err := svc.Create(AdminAPITokenInput{
		Name:   "Monitor",
		Scopes: []string{AdminAPIScopeUpdatesRead},
		Expiry: AdminAPITokenExpiry1Year,
	})
	if err != nil {
		t.Fatalf("create token: %v", err)
	}

	authenticated, err := svc.Authenticate(token)
	if err != nil {
		t.Fatalf("authenticate the token: %v", err)
	}
	if authenticated.ID != row.ID {
		t.Fatalf("expected the token %d, got %d", row.ID, authenticated.ID)
	}
	if authenticated.LastUsedAt == nil {
		t.Fatal("expected the last used time to be set, got nil")
	}
	if !authenticated.LastUsedAt.Equal(adminAPITokenTestNow) {
		t.Fatalf("expected the last used time to be %v, got %v", adminAPITokenTestNow, authenticated.LastUsedAt)
	}

	var stored models.AdminAPIToken
	if err := db.First(&stored, row.ID).Error; err != nil {
		t.Fatalf("read the token back: %v", err)
	}
	if stored.LastUsedAt == nil {
		t.Fatal("expected the stored last used time to be set, got nil")
	}
	if !stored.LastUsedAt.Equal(adminAPITokenTestNow) {
		t.Fatalf("expected the stored last used time to be %v, got %v", adminAPITokenTestNow, stored.LastUsedAt)
	}
}

// TestAdminAPITokenAuthenticateRefuses expects that a token that is unknown,
// revoked or expired is refused and that its last use is not recorded.
func TestAdminAPITokenAuthenticateRefuses(t *testing.T) {
	cases := []struct {
		name  string
		prep  func(t *testing.T, svc *AdminAPITokenService, db *gorm.DB, row models.AdminAPIToken)
		other bool
	}{
		{
			name:  "unknown",
			other: true,
		},
		{
			name: "revoked",
			prep: func(t *testing.T, svc *AdminAPITokenService, db *gorm.DB, row models.AdminAPIToken) {
				_ = db
				if err := svc.Revoke(row.ID); err != nil {
					t.Fatalf("revoke the token: %v", err)
				}
			},
		},
		{
			name: "expired",
			prep: func(t *testing.T, svc *AdminAPITokenService, db *gorm.DB, row models.AdminAPIToken) {
				_ = svc
				expiresAt := adminAPITokenTestNow.Add(-time.Second)
				if err := db.Model(&models.AdminAPIToken{}).Where("id = ?", row.ID).Update("expires_at", expiresAt).Error; err != nil {
					t.Fatalf("expire the token: %v", err)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, db := newAdminAPITokenTestService(t)

			token, row, err := svc.Create(AdminAPITokenInput{
				Name:   "Monitor",
				Scopes: []string{AdminAPIScopeUpdatesRead},
				Expiry: AdminAPITokenExpiry1Year,
			})
			if err != nil {
				t.Fatalf("create token: %v", err)
			}

			if tc.prep != nil {
				tc.prep(t, svc, db, row)
			}

			given := token
			if tc.other {
				given = AdminAPITokenPrefix + strings.Repeat("0", 64)
			}

			if _, err := svc.Authenticate(given); !errors.Is(err, ErrAdminAPITokenInvalid) {
				t.Fatalf("expected the error %v, got %v", ErrAdminAPITokenInvalid, err)
			}

			var stored models.AdminAPIToken
			if err := db.First(&stored, row.ID).Error; err != nil {
				if !errors.Is(err, gorm.ErrRecordNotFound) {
					t.Fatalf("read the token back: %v", err)
				}
				return
			}
			if stored.LastUsedAt != nil {
				t.Fatalf("expected the last used time to stay nil, got %v", stored.LastUsedAt)
			}
		})
	}
}

// TestAdminAPITokenHasScope expects the scopes of a token to be reported one
// by one.
func TestAdminAPITokenHasScope(t *testing.T) {
	cases := []struct {
		name   string
		scopes string
		has    []string
		notHas []string
	}{
		{
			name:   "one scope",
			scopes: "updates:read",
			has:    []string{"updates:read"},
			notHas: []string{"pages:read"},
		},
		{
			name:   "two scopes",
			scopes: "pages:read updates:read",
			has:    []string{"pages:read", "updates:read"},
			notHas: nil,
		},
		{
			name:   "no scope",
			scopes: "",
			has:    nil,
			notHas: []string{"updates:read", "pages:read"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			token := models.AdminAPIToken{Scopes: tc.scopes}

			for _, scope := range tc.has {
				if !AdminAPITokenHasScope(token, scope) {
					t.Fatalf("expected the token %q to have the scope %q", tc.scopes, scope)
				}
			}
			for _, scope := range tc.notHas {
				if AdminAPITokenHasScope(token, scope) {
					t.Fatalf("expected the token %q not to have the scope %q", tc.scopes, scope)
				}
			}
		})
	}
}

// timePtr returns a pointer to the given time.
func timePtr(t time.Time) *time.Time {
	return &t
}

// sum256 returns the SHA-256 sum of the given bytes.
func sum256(data string) [32]byte {
	return sha256.Sum256([]byte(data))
}
