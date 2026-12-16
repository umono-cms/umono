package handler

import (
	"net/http"

	"github.com/umono-cms/umono/internal/credentials"
	"github.com/umono-cms/umono/internal/session"
)

type authHandler struct {
	store *session.Store
}

func NewAuthHandler(store *session.Store) *authHandler {
	return &authHandler{
		store: store,
	}
}

func (h *authHandler) RenderLogin(w http.ResponseWriter, r *http.Request) error {
	return render(w, r, "pages/login", nil, "layouts/admin")
}

func (h *authHandler) Login(w http.ResponseWriter, r *http.Request) error {
	username := r.FormValue("username")
	password := r.FormValue("password")

	hashedUsername, hashedPassword, err := credentials.LoadHashes()
	if err != nil {
		return render(w, r, "partials/invalid-credentials", nil)
	}

	usernameMatches := credentials.Matches(hashedUsername, username)
	passwordMatches := credentials.Matches(hashedPassword, password)

	if !usernameMatches || !passwordMatches {
		return render(w, r, "partials/invalid-credentials", nil)
	}

	cookie, err := h.store.Login(SessionID(r), username)
	if err != nil {
		return err
	}
	http.SetCookie(w, cookie)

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
