package handler

import (
	"github.com/gofiber/fiber/v2"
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

func (h *authHandler) RenderLogin(c *fiber.Ctx) error {
	return Render(c, "pages/login", fiber.Map{}, "layouts/admin")
}

func (h *authHandler) Login(c *fiber.Ctx) error {
	username := c.FormValue("username")
	password := c.FormValue("password")

	hashedUsername, hashedPassword, err := credentials.LoadHashes()
	if err != nil {
		return Render(c, "partials/invalid-credentials", fiber.Map{})
	}

	usernameMatches := credentials.Matches(hashedUsername, username)
	passwordMatches := credentials.Matches(hashedPassword, password)

	if !usernameMatches || !passwordMatches {
		return Render(c, "partials/invalid-credentials", fiber.Map{})
	}

	cookie, err := h.store.Login(c.Cookies(session.CookieName), username)
	if err != nil {
		return err
	}
	c.Set(fiber.HeaderSetCookie, cookie.String())

	c.Set("HX-Redirect", "/admin")
	return nil
}

func (h *authHandler) Logout(c *fiber.Ctx) error {
	cookie, err := h.store.Logout(c.Cookies(session.CookieName))
	if err != nil {
		return err
	}
	c.Set(fiber.HeaderSetCookie, cookie.String())

	// SmartRedirect answers htmx with 401, which is for a request whose
	// session has expired. A logout succeeded.
	if c.Get("HX-Request") == "true" {
		c.Set("HX-Redirect", "/admin/login")
		return nil
	}
	return c.Redirect("/admin/login", fiber.StatusSeeOther)
}
