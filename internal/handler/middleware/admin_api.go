package middleware

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"

	"github.com/umono-cms/umono/internal/handler"
	"github.com/umono-cms/umono/internal/models"
	"github.com/umono-cms/umono/internal/service"
)

// adminAPITokenKey is the key of the context value that holds the token of
// the Admin API that a request was authenticated with.
type adminAPITokenKey struct{}

// AdminAPIToken lets through the requests of the Admin API that carry a valid
// token in the Authorization header as a bearer token, and puts the row of the
// token into the context of the request. A session cookie is not accepted.
//
// A request without a bearer token gets 401 with "WWW-Authenticate: Bearer".
// A token that is not recognized, was revoked or has expired gets 401 with
// `WWW-Authenticate: Bearer error="invalid_token"` (RFC 6750, §3.1). Failed
// attempts are neither limited nor logged.
func AdminAPIToken(tokens *service.AdminAPITokenService) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			token, ok := bearerToken(r)
			if !ok {
				w.Header().Set("WWW-Authenticate", "Bearer")
				handler.SendStatus(w, http.StatusUnauthorized)
				return
			}
			row, err := tokens.Authenticate(token)
			if errors.Is(err, service.ErrAdminAPITokenInvalid) {
				w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
				handler.SendStatus(w, http.StatusUnauthorized)
				return
			}
			if err != nil {
				log.Printf("error: authenticate the token of the Admin API: %v", err)
				handler.SendStatus(w, http.StatusInternalServerError)
				return
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), adminAPITokenKey{}, row)))
		})
	}
}

// AdminAPIScope lets through the requests whose token of the Admin API
// carries scope. AdminAPIToken has to run before it. A token without the scope
// gets 403 with `WWW-Authenticate: Bearer error="insufficient_scope",
// scope="<scope>"` (RFC 6750, §3.1).
func AdminAPIScope(scope string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			row, ok := r.Context().Value(adminAPITokenKey{}).(models.AdminAPIToken)
			if !ok || !service.AdminAPITokenHasScope(row, scope) {
				w.Header().Set("WWW-Authenticate", fmt.Sprintf("Bearer error=%q, scope=%q", "insufficient_scope", scope))
				handler.SendStatus(w, http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// bearerToken returns the token of the Authorization header of r when its
// scheme is Bearer, in any case of letters. ok is false when there is no such
// token.
func bearerToken(r *http.Request) (token string, ok bool) {
	scheme, token, found := strings.Cut(r.Header.Get("Authorization"), " ")
	if !found || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	token = strings.TrimSpace(token)
	return token, token != ""
}
