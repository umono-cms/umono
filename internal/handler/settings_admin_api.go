package handler

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/umono-cms/umono/internal/models"
	"github.com/umono-cms/umono/internal/service"
)

// adminAPIPageData is the data of the page of the tokens of the Admin API.
type adminAPIPageData struct {
	// Tokens are the tokens of the Admin API that exist.
	Tokens []adminAPITokenItem
	// Form is the form that creates a token of the Admin API.
	Form adminAPITokenForm
	// NewToken is the token that was just created. It is shown only once, as
	// it is never stored.
	NewToken string
	// NewTokenName is the name of the token that was just created.
	NewTokenName string
}

// adminAPITokenItem is a token of the Admin API as the page shows it.
type adminAPITokenItem struct {
	// ID is the identifier of the token.
	ID uint
	// Name is the name that the admin gives to the token.
	Name string
	// Scopes are the scopes that the token carries.
	Scopes []string
	// CreatedAt is the moment when the token was created.
	CreatedAt string
	// LastUsedAt is the moment when the token was last used. It is empty while
	// the token was never used.
	LastUsedAt string
	// ExpiresAt is the moment when the token expires. It is empty when the
	// token never expires.
	ExpiresAt string
	// Status is the status of the token at the current moment.
	Status string
}

// adminAPITokenForm is the form that creates a token of the Admin API.
type adminAPITokenForm struct {
	// Name is the name that the admin gives to the token.
	Name string
	// Scopes are the scopes that the admin can choose for the token.
	Scopes []adminAPIScopeOption
	// Expiries are the expiries that the admin can choose for the token.
	Expiries []adminAPIExpiryOption
	// Error is the message of the error of the last submission, empty when
	// there was none.
	Error string
}

// adminAPIScopeOption is a scope that the admin can choose for a token of the
// Admin API.
type adminAPIScopeOption struct {
	// Value is the scope itself.
	Value string
	// Checked is whether the scope is chosen.
	Checked bool
}

// adminAPIExpiryOption is an expiry that the admin can choose for a token of
// the Admin API.
type adminAPIExpiryOption struct {
	// Value is the expiry itself.
	Value string
	// Selected is whether the expiry is chosen.
	Selected bool
}

// newAdminAPITokenForm returns the form that creates a token of the Admin API
// with the given name, scopes and expiry. The scopes that are not in scopes
// are not chosen and the expiry that is not expiry is not chosen.
func newAdminAPITokenForm(name string, scopes []string, expiry string) adminAPITokenForm {
	scopeOptions := make([]adminAPIScopeOption, 0, len(service.AdminAPIScopes))
	for _, scope := range service.AdminAPIScopes {
		scopeOptions = append(scopeOptions, adminAPIScopeOption{
			Value:   scope,
			Checked: slices.Contains(scopes, scope),
		})
	}

	expiryOptions := make([]adminAPIExpiryOption, 0, len(service.AdminAPITokenExpiries))
	for _, option := range service.AdminAPITokenExpiries {
		expiryOptions = append(expiryOptions, adminAPIExpiryOption{
			Value:    option,
			Selected: option == expiry,
		})
	}

	return adminAPITokenForm{
		Name:     name,
		Scopes:   scopeOptions,
		Expiries: expiryOptions,
	}
}

// RenderAdminAPI renders the page of the tokens of the Admin API.
func (h *settingsHandler) RenderAdminAPI(w http.ResponseWriter, r *http.Request) error {
	partial := "partials/settings-admin-api"
	layouts := []string{"layouts/settings", "layouts/admin"}

	if isSettingsContentSwap(r) {
		partial = "partials/htmx/settings-admin-api"
		layouts = []string{}
	}

	return h.renderAdminAPI(w, r, adminAPIPageData{
		Form: newAdminAPITokenForm("", service.AdminAPIScopes, service.AdminAPITokenDefaultExpiry),
	}, partial, layouts...)
}

// CreateAdminAPIToken creates a token of the Admin API with what the admin
// sent and renders the page again. When the token is created, its value is
// shown, as it is never stored and cannot be shown again.
func (h *settingsHandler) CreateAdminAPIToken(w http.ResponseWriter, r *http.Request) error {
	if err := r.ParseForm(); err != nil {
		return errInternalServerError
	}

	name := r.FormValue("name")
	scopes := r.Form["scopes"]
	expiry := r.FormValue("expiry")

	token, row, err := h.adminAPITokenService.Create(service.AdminAPITokenInput{
		Name:   name,
		Scopes: scopes,
		Expiry: expiry,
	})
	if err != nil {
		if key, ok := adminAPITokenErrorKey(err); ok {
			form := newAdminAPITokenForm(name, scopes, expiry)
			form.Error = translate(r, key)
			return h.renderAdminAPI(w, r, adminAPIPageData{Form: form}, "partials/settings-admin-api")
		}
		return errInternalServerError
	}

	return h.renderAdminAPI(w, r, adminAPIPageData{
		Form:         newAdminAPITokenForm("", service.AdminAPIScopes, service.AdminAPITokenDefaultExpiry),
		NewToken:     token,
		NewTokenName: row.Name,
	}, "partials/settings-admin-api")
}

// RevokeAdminAPIToken revokes the token of the Admin API of the given ID and
// renders the page again.
func (h *settingsHandler) RevokeAdminAPIToken(w http.ResponseWriter, r *http.Request) error {
	id, err := strconv.ParseUint(r.PathValue("id"), 10, 0)
	if err != nil {
		return errBadRequest
	}

	if err := h.adminAPITokenService.Revoke(uint(id)); err != nil {
		if errors.Is(err, service.ErrAdminAPITokenNotFound) {
			SendStatus(w, http.StatusNotFound)
			return nil
		}
		return errInternalServerError
	}

	return h.renderAdminAPI(w, r, adminAPIPageData{
		Form: newAdminAPITokenForm("", service.AdminAPIScopes, service.AdminAPITokenDefaultExpiry),
	}, "partials/settings-admin-api")
}

// renderAdminAPI renders the page of the tokens of the Admin API with the
// tokens that exist and the given page data.
func (h *settingsHandler) renderAdminAPI(w http.ResponseWriter, r *http.Request, page adminAPIPageData, partial string, layouts ...string) error {
	tokens, err := h.adminAPITokenService.List()
	if err != nil {
		return errInternalServerError
	}

	page.Tokens = make([]adminAPITokenItem, 0, len(tokens))
	for _, token := range tokens {
		page.Tokens = append(page.Tokens, adminAPITokenItemFrom(h.adminAPITokenService, token))
	}

	return render(w, r, partial, map[string]any{
		"SettingsUl": h.settingsUl(r, "admin-api"),
		"AdminAPI":   page,
	}, layouts...)
}

// adminAPITokenItemFrom returns the token of the Admin API as the page shows
// it.
func adminAPITokenItemFrom(s *service.AdminAPITokenService, token models.AdminAPIToken) adminAPITokenItem {
	item := adminAPITokenItem{
		ID:        token.ID,
		Name:      token.Name,
		Scopes:    strings.Fields(token.Scopes),
		CreatedAt: token.CreatedAt.Local().Format(time.DateTime),
		Status:    s.Status(token),
	}

	if token.LastUsedAt != nil {
		item.LastUsedAt = token.LastUsedAt.Local().Format(time.DateTime)
	}
	if token.ExpiresAt != nil {
		item.ExpiresAt = token.ExpiresAt.Local().Format(time.DateTime)
	}

	return item
}

// adminAPITokenErrorKey returns the translation key of the given error of the
// service of the tokens of the Admin API, and whether the error is one of
// them.
func adminAPITokenErrorKey(err error) (string, bool) {
	switch {
	case errors.Is(err, service.ErrAdminAPITokenNameRequired):
		return "settings.admin_api.errors.name_required", true
	case errors.Is(err, service.ErrAdminAPITokenNameTooLong):
		return "settings.admin_api.errors.name_too_long", true
	case errors.Is(err, service.ErrAdminAPITokenScopeRequired):
		return "settings.admin_api.errors.scope_required", true
	case errors.Is(err, service.ErrAdminAPITokenUnknownScope):
		return "settings.admin_api.errors.unknown_scope", true
	case errors.Is(err, service.ErrAdminAPITokenInvalidExpiry):
		return "settings.admin_api.errors.invalid_expiry", true
	default:
		return "", false
	}
}
