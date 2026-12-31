package handler

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"
	"testing/synctest"
)

// TestLoginDoesNotCountACutBody checks that a login whose body does not
// arrive whole is not checked and spends no attempt.
func TestLoginDoesNotCountACutBody(t *testing.T) {
	setLimitEnv(t)

	cases := []struct {
		name        string
		target      string
		contentType string
		body        string
	}{
		{
			name:        "form",
			target:      "/login",
			contentType: "application/x-www-form-urlencoded",
			body:        "username=admin&password=secret",
		},
		{
			name:        "credentials in the address",
			target:      "/login?username=admin&password=secret",
			contentType: "text/plain",
			body:        "x",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := newLimitedLogin()

				for i := range 11 {
					req := httptest.NewRequest(http.MethodPost, c.target,
						io.MultiReader(strings.NewReader(c.body), iotest.ErrReader(io.ErrUnexpectedEOF)))
					req.Header.Set("Content-Type", c.contentType)

					res := serveHandler(Func(l.auth.Login), req)
					if res.StatusCode != http.StatusBadRequest {
						t.Fatalf("request %d: status = %d, want 400", i+1, res.StatusCode)
					}
					if cookies := res.Cookies(); len(cookies) != 0 {
						t.Errorf("request %d: cookies = %v, want none", i+1, cookies)
					}
					bodyOf(t, res)
				}

				if got := l.checks.Load(); got != 0 {
					t.Errorf("checks = %d, want 0", got)
				}

				for i := range 10 {
					res := l.post("wrong")
					if res.StatusCode != http.StatusOK {
						t.Fatalf("attempt %d: status = %d, want 200", i+1, res.StatusCode)
					}
					bodyOf(t, res)
				}
			})
		})
	}
}
