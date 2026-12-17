package middleware

import (
	"io"

	"github.com/gofiber/fiber/v2"
)

// CloseUnreadBody closes the connection after the response when the handler
// left the body of the request unread. The server reads a body only when a
// handler asks for it, and the unread rest would be read as the next request.
func CloseUnreadBody() fiber.Handler {
	return func(c *fiber.Ctx) error {
		err := c.Next()
		if c.Request().IsBodyStream() {
			c.Context().SetConnectionClose()
		}
		return err
	}
}

// DeclaredBodyLimit answers 413 without reading the body when the request
// declares a body larger than limit or does not declare its size.
func DeclaredBodyLimit(limit int) fiber.Handler {
	return func(c *fiber.Ctx) error {
		size := c.Request().Header.ContentLength()
		if size < 0 || size > limit {
			return fiber.ErrRequestEntityTooLarge
		}
		return c.Next()
	}
}

// BodyLimit answers 413 when the body of the request is larger than limit. A
// declared size is checked without reading the body. A body that does not
// declare its size is read up to limit.
func BodyLimit(limit int) fiber.Handler {
	return func(c *fiber.Ctx) error {
		size := c.Request().Header.ContentLength()
		if size > limit {
			return fiber.ErrRequestEntityTooLarge
		}
		if size < 0 && c.Request().IsBodyStream() {
			body, err := io.ReadAll(io.LimitReader(c.Request().BodyStream(), int64(limit)+1))
			if err != nil {
				return fiber.ErrBadRequest
			}
			if len(body) > limit {
				return fiber.ErrRequestEntityTooLarge
			}
			c.Request().SetBody(body)
		}
		return c.Next()
	}
}
