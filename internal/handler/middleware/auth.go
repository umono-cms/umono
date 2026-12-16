package middleware

import (
	"github.com/gofiber/fiber/v2"
	"github.com/umono-cms/umono/internal/session"
)

func Logged(store *session.Store) fiber.Handler {
	return func(c *fiber.Ctx) error {
		admin, err := isAdmin(c, store)
		if err != nil {
			return err
		}
		if !admin {
			return SmartRedirect(c, "/admin/login")
		}
		return c.Next()
	}
}

func Guest(store *session.Store) fiber.Handler {
	return func(c *fiber.Ctx) error {
		admin, err := isAdmin(c, store)
		if err != nil {
			return err
		}
		if admin {
			return SmartRedirect(c, "/admin")
		}
		return c.Next()
	}
}

// isAdmin reports whether the request comes with a session of the admin.
func isAdmin(c *fiber.Ctx, store *session.Store) (bool, error) {
	_, ok, err := store.Username(c.Cookies(session.CookieName))
	return ok, err
}
