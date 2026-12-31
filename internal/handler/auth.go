package handler

import (
	"bytes"
	"io"
	"math"
	"net/http"
	"strconv"

	"github.com/umono-cms/umono/internal/credentials"
	"github.com/umono-cms/umono/internal/login"
	"github.com/umono-cms/umono/internal/session"
)

type authHandler struct {
	store    *session.Store
	browsers *login.Browsers
	limiter  *login.Limiter

	// matches checks a credential against its hash. Only tests replace it.
	matches func(hashed []byte, value string) bool
}

// NewAuthHandler returns the handler of the login of the admin interface.
func NewAuthHandler(store *session.Store, browsers *login.Browsers) *authHandler {
	return &authHandler{
		store:    store,
		browsers: browsers,
		limiter:  login.NewLimiter(),
		matches:  credentials.Matches,
	}
}

func (h *authHandler) RenderLogin(w http.ResponseWriter, r *http.Request) error {
	return render(w, r, "pages/login", nil, "layouts/admin")
}

func (h *authHandler) Login(w http.ResponseWriter, r *http.Request) error {
	// The body is read whole first. FormValue hides the error of a body
	// that ends early or comes too slowly, so such a login would spend an
	// attempt and be checked.
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return errBadRequest
	}
	r.Body = io.NopCloser(bytes.NewReader(body))

	username := r.FormValue("username")
	password := r.FormValue("password")

	hashedUsername, hashedPassword, err := credentials.LoadHashes()
	if err != nil {
		return renderLoginError(w, r, http.StatusOK, "auth.invalid_credentials")
	}

	browser := h.browserID(r, hashedPassword)

	// The attempt is counted before the check. Counted after it, requests
	// that come at the same time would all be checked before the counter
	// is empty.
	wait, ok := h.limiter.Take(browser)
	if !ok {
		seconds := int(math.Ceil(wait.Seconds()))
		w.Header().Set("Retry-After", strconv.Itoa(seconds))
		return renderLoginError(w, r, http.StatusTooManyRequests, "auth.too_many_attempts")
	}

	usernameMatches := h.matches(hashedUsername, username)
	passwordMatches := h.matches(hashedPassword, password)

	if !usernameMatches || !passwordMatches {
		return renderLoginError(w, r, http.StatusOK, "auth.invalid_credentials")
	}

	cookie, err := h.store.Login(username)
	if err != nil {
		return err
	}
	http.SetCookie(w, cookie)

	// The browser keeps its ID and is recognized for another year.
	http.SetCookie(w, h.browsers.Cookie(browser, hashedPassword))

	w.Header().Set("HX-Redirect", "/admin")
	return nil
}

func (h *authHandler) Logout(w http.ResponseWriter, r *http.Request) error {
	cookie, err := h.store.Logout(SessionID(r))
	if err != nil {
		return err
	}
	http.SetCookie(w, cookie)

	// SmartRedirect answers htmx with 401, which is for a request whose
	// session has expired. A logout succeeded.
	if isHTMX(r) {
		w.Header().Set("HX-Redirect", "/admin/login")
		return nil
	}
	Redirect(w, "/admin/login", http.StatusSeeOther)
	return nil
}

// browserID returns the ID of the browser r comes from, "" when it has not
// signed in before.
func (h *authHandler) browserID(r *http.Request, passwordHash []byte) string {
	cookie, err := r.Cookie(login.CookieName)
	if err != nil {
		return ""
	}
	id, ok := h.browsers.ID(cookie.Value, passwordHash)
	if !ok {
		return ""
	}
	return id
}

// renderLoginError answers with code and the text of key, which the login
// page shows above its form.
func renderLoginError(w http.ResponseWriter, r *http.Request, code int, key string) error {
	return renderStatus(w, r, code, "partials/login-error", map[string]any{
		"Error": translate(r, key),
	})
}
