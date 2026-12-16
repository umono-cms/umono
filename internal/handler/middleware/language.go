package middleware

import (
	"net/http"

	"github.com/umono-cms/umono/internal/i18n"
	"github.com/umono-cms/umono/internal/service"
)

// Language is the net/http counterpart of I18nContext: it sets
// Content-Language to the language of the site and puts its translator into
// the context of the request.
func Language(optionService *service.OptionService, bundle *i18n.Bundle) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			translator := bundle.Translator(optionService.GetLanguage())
			w.Header().Set("Content-Language", translator.Lang())
			next.ServeHTTP(w, r.WithContext(i18n.NewContext(r.Context(), translator)))
		})
	}
}
