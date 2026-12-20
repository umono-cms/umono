package middleware

import (
	"log"
	"net/http"

	"github.com/umono-cms/umono/internal/handler"
	"github.com/umono-cms/umono/internal/service"
)

// UpdateStatus puts the status of the updates into the context of the
// request, so the pages of the admin interface show its alerts. A status that
// cannot be read is logged and the page is shown without the alerts.
func UpdateStatus(statuses *service.UpdateStatusService) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			status, err := statuses.Status()
			if err != nil {
				log.Printf("error: read the status of the updates: %v", err)
				next.ServeHTTP(w, r)
				return
			}
			next.ServeHTTP(w, handler.WithUpdateStatus(r, status))
		})
	}
}
