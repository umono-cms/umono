package i18n

import "context"

type translatorKey struct{}

// NewContext returns a copy of ctx that carries translator.
func NewContext(ctx context.Context, translator *Translator) context.Context {
	return context.WithValue(ctx, translatorKey{}, translator)
}

// FromContext returns the translator ctx carries, nil when it carries none.
func FromContext(ctx context.Context) *Translator {
	translator, _ := ctx.Value(translatorKey{}).(*Translator)
	return translator
}
