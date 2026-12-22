package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"

	umonocrypto "github.com/umono-cms/crypto"
	"github.com/umono-cms/umono"
	"github.com/umono-cms/umono/internal/config"
	"github.com/umono-cms/umono/internal/handler"
	"github.com/umono-cms/umono/internal/handler/middleware"
	"github.com/umono-cms/umono/internal/i18n"
	"github.com/umono-cms/umono/internal/migration"
	"github.com/umono-cms/umono/internal/repository"
	"github.com/umono-cms/umono/internal/service"
	"github.com/umono-cms/umono/internal/theme"
	"gorm.io/gorm"
)

// umonoApp is the HTTP handler of Umono. adminRoutes are the patterns of
// the routes of the admin interface.
type umonoApp struct {
	http.Handler
	adminRoutes []string

	updateChecks *service.UpdateCheckService  // started by main, not by newApp
	updateStatus *service.UpdateStatusService // the status of the updates, for the admin interface and the Admin API
}

// bodyLimit is the longest request body: the largest image upload.
const bodyLimit = service.LocalStorageImageUploadBodyLimitMB * 1024 * 1024

// loginBodyLimit is the longest body of POST /login, the only route that
// reads a body without a session. The login form is two short fields.
const loginBodyLimit = 64 << 10

// startupOptions are what a start of Umono adds to the steps of newApp.
type startupOptions struct {
	// backup takes the update backup right before the first change of the
	// pending migrations. nil takes none.
	backup func(ctx context.Context) error
	// strictThemes makes an active theme that fails the checks of startup
	// an error of newApp, an *activeThemesError, instead of a broken theme
	// whose group renders with the fallback.
	strictThemes bool
}

// runMigrations applies the pending migrations. Only tests replace it.
var runMigrations = migration.RunBackedUp

// newApp migrates db, wires the services and handlers and registers the
// routes. It does not listen.
func newApp(db *gorm.DB, umonoSecret *umonocrypto.Secret, devRoot string, registryURL string) (*umonoApp, error) {
	return newAppWith(db, umonoSecret, devRoot, registryURL, startupOptions{})
}

// newAppWith is newApp with the steps that a start of Umono adds: the
// update backup of the database and the strict check of the active themes.
func newAppWith(db *gorm.DB, umonoSecret *umonocrypto.Secret, devRoot string, registryURL string, opts startupOptions) (*umonoApp, error) {
	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("migrate err: %w", err)
	}
	// The migrations alone set up and change the schema. The record of
	// the migrations is read first, so a database newer than the binary
	// is not touched.
	if err := runMigrations(context.Background(), sqlDB, opts.backup); err != nil {
		return nil, fmt.Errorf("migrate err: %w", err)
	}

	// TODO: Refactor: move DI another file
	optionRepo := repository.NewOptionRepository(db)
	storageRepo := repository.NewStorageRepository(db)
	mediaRepo := repository.NewMediaRepository(db)
	secretRepo := repository.NewSecretRepository(db)
	jobRepo := repository.NewJobRepository(db)

	sitePageRepo := repository.NewSitePageRepository(db)
	componentRepo := repository.NewComponentRepository(db)
	componentService := service.NewComponentService(componentRepo)
	siteContextService, err := service.NewSiteContextService(repository.NewSiteContextRepository(db))
	if err != nil {
		return nil, fmt.Errorf("site context err: %w", err)
	}

	settingsService := service.NewSettingsService()
	systemService := service.NewSystemService()
	secretService := service.NewSecretService(secretRepo, umonoSecret)
	storageService := service.NewStorageService(storageRepo, secretService)
	bundle, err := i18n.LoadBundle(umono.Locales(), service.DefaultLanguage)
	if err != nil {
		return nil, fmt.Errorf("i18n err: %w", err)
	}
	optionService := service.NewOptionService(optionRepo, bundle)
	updateChecks := service.NewUpdateCheckService(optionRepo, optionService, umono.Version, devRoot != "", latestReleaseURL, releaseVerifier)
	updateStatus := service.NewUpdateStatusService(updateChecks, optionService, repository.NewAppliedUpdateRepository(db), umono.Version, devRoot != "")
	adminAPITokenService := service.NewAdminAPITokenService(repository.NewAdminAPITokenRepository(db))
	// The favicon is loaded into memory at startup, so serving it does not read the database.
	faviconService, err := service.NewFaviconService(repository.NewFaviconRepository(db))
	if err != nil {
		return nil, fmt.Errorf("favicon err: %w", err)
	}
	mediaService := service.NewMediaService(mediaRepo, storageRepo, optionRepo, secretService, "uploads/.pending")
	if err := mediaService.EnsureDefaultLocalStorage("uploads"); err != nil {
		return nil, fmt.Errorf("media storage err: %w", err)
	}
	contentCompiler, err := service.NewContentCompiler(
		componentService.GetAll(),
		service.NewMediaContextProvider(mediaService),
		siteContextService,
	)
	if err != nil {
		return nil, fmt.Errorf("content compiler err: %w", err)
	}
	componentService.SetContentCompiler(contentCompiler)
	sitePageService := service.NewSitePageService(sitePageRepo, optionRepo, contentCompiler)
	sitePageService.SetPageDiagnosticRepository(repository.NewPageDiagnosticRepository(db))
	recomputeDiagnostics := func(ctx context.Context) {
		if err := sitePageService.RecomputeAllDiagnostics(context.WithoutCancel(ctx)); err != nil {
			log.Printf("recompute page diagnostics: %v", err)
		}
	}
	componentService.OnRenderInputChange(recomputeDiagnostics)
	mediaService.OnRenderInputChange(recomputeDiagnostics)
	siteContextService.OnRenderInputChange(recomputeDiagnostics)
	// themes/ and themes-pending/ are in the project root, on the same file
	// system, next to umono.db.
	themeService := service.NewThemeService("themes", "themes-pending", service.NewContractService(repository.NewContractRepository(db)), repository.NewThemeRepository(db), theme.NewRegistry(registryURL))
	sitePageService.SetPageThemes(themeService)
	themeService.OnRenderInputChange(recomputeDiagnostics)
	if opts.strictThemes {
		failures, err := themeService.CheckActive(context.Background())
		if err != nil {
			return nil, fmt.Errorf("active themes err: %w", err)
		}
		if len(failures) > 0 {
			return nil, &activeThemesError{failures: failures}
		}
	}
	if err := themeService.LoadActive(context.Background()); err != nil {
		log.Printf("error: load active themes: %v", err)
	}
	if devRoot != "" {
		themeService.EnableDev(devRoot)
		if err := themeService.LoadDev(context.Background()); err != nil {
			log.Printf("error: theme in development: %v", err)
		}
	}
	if err := sitePageService.FillDiagnosticsOnce(context.Background()); err != nil {
		log.Printf("fill page diagnostics: %v", err)
	}

	jobService := service.NewJobService(jobRepo)
	if err := mediaService.RegisterVariantJobHandlers(jobService); err != nil {
		return nil, fmt.Errorf("media variant job handler err: %w", err)
	}
	if err := jobService.Start(context.Background()); err != nil {
		return nil, fmt.Errorf("job service err: %w", err)
	}

	adminHandler := handler.NewAdminHandler(
		sitePageService,
		componentService,
		themeService,
	)

	previewHandler := handler.NewPreviewHandler(sitePageService, componentService)
	fallbackTheme := theme.NewFallback()
	siteHandler := handler.NewSiteHandler(sitePageService, optionService, faviconService, fallbackTheme.Release)
	staticHandler := handler.NewStaticHandler(umono.Public(), umono.Version)
	themeHandler := handler.NewThemeHandler(fallbackTheme, themeService)
	sitePageHandler := handler.NewSitePageHandler(sitePageService, componentService, themeService)
	componentHandler := handler.NewComponentHandler(componentService, sitePageService)
	mediaHandler := handler.NewMediaHandler(mediaService, storageService, optionService)
	settingsHandler := handler.NewSettingsHandler(settingsService, optionService, sitePageService, storageService, themeService, adminAPITokenService, updateStatus)
	systemHandler := handler.NewSystemHandler(systemService, jobService, sitePageService)
	contextHandler := handler.NewContextHandler(siteContextService, sitePageService)
	optionHandler := handler.NewOptionHandler(optionService)
	faviconHandler := handler.NewFaviconHandler(faviconService)
	faviconSettingsHandler := handler.NewFaviconSettingsHandler(faviconService)
	adminAPIHandler := handler.NewAdminAPIHandler(updateStatus)

	shellHandler, err := handler.NewShellHandler(umono.Shell())
	if err != nil {
		return nil, fmt.Errorf("shell err: %w", err)
	}

	if err := handler.LoadViews(); err != nil {
		return nil, fmt.Errorf("views err: %w", err)
	}

	store, err := config.NewSessionStore()
	if err != nil {
		return nil, fmt.Errorf("session store err: %w", err)
	}

	authHandler := handler.NewAuthHandler(store)

	logged := middleware.Logged(store)
	updateAlerts := middleware.UpdateStatus(updateStatus)
	// page is a route of a signed-in admin, whose pages show the alerts
	// about the updates, htmxOnly one that only htmx requests reach.
	page := func(h http.Handler) http.Handler { return logged(updateAlerts(h)) }
	htmxOnly := func(h http.Handler) http.Handler { return logged(middleware.OnlyHTMX(h)) }

	adminRoutes := []struct {
		pattern string
		handler http.Handler
	}{
		{"GET /admin/login", middleware.Guest(store)(handler.Func(authHandler.RenderLogin))},
		{"POST /admin/logout", htmxOnly(handler.Func(authHandler.Logout))},

		{"GET /admin", page(handler.Func(adminHandler.Index))},
		{"GET /admin/site-pages/new", page(handler.Func(sitePageHandler.RenderNewPageSiteEditor))},
		{"GET /admin/components/new", page(handler.Func(componentHandler.RenderComponentEditor))},
		{"GET /admin/site-pages/list", htmxOnly(handler.Func(adminHandler.RenderSitePageList))},
		{"GET /admin/site-pages/layout-info", htmxOnly(handler.Func(sitePageHandler.LayoutInfo))},
		{"GET /admin/site-pages/{id}", page(handler.Func(adminHandler.RenderAdminSitePage))},
		{"GET /admin/site-pages/{id}/editor", htmxOnly(handler.Func(adminHandler.RenderAdminSitePageEditor))},
		{"POST /admin/site-pages", htmxOnly(handler.Func(sitePageHandler.Create))},
		{"PUT /admin/site-pages/{id}", htmxOnly(handler.Func(sitePageHandler.Update))},
		{"DELETE /admin/site-pages/{id}", htmxOnly(handler.Func(sitePageHandler.Delete))},
		{"GET /admin/components/list", htmxOnly(handler.Func(adminHandler.RenderComponentList))},
		{"GET /admin/components/{id}", page(handler.Func(adminHandler.RenderAdminComponent))},
		{"GET /admin/components/{id}/editor", htmxOnly(handler.Func(adminHandler.RenderAdminComponentEditor))},
		{"POST /admin/components", htmxOnly(handler.Func(componentHandler.Create))},
		{"PUT /admin/components/{id}", htmxOnly(handler.Func(componentHandler.Update))},
		{"DELETE /admin/components/{id}", htmxOnly(handler.Func(componentHandler.Delete))},
		{"POST /admin/site-pages/preview", htmxOnly(handler.Func(previewHandler.RenderSitePagePreview))},
		{"POST /admin/components/preview", htmxOnly(handler.Func(previewHandler.RenderComponentPreview))},
		{"POST /admin/not-found-page/preview", htmxOnly(handler.Func(previewHandler.NotFoundPagePreview))},
		{"GET /admin/settings", page(handler.Func(settingsHandler.Index))},
		{"GET /admin/settings/general", page(handler.Func(settingsHandler.RenderGeneral))},
		{"GET /admin/settings/404-page", page(handler.Func(settingsHandler.Render404Page))},
		{"GET /admin/settings/themes", page(handler.Func(settingsHandler.RenderThemes))},
		{"GET /admin/settings/themes/pages", page(handler.Func(settingsHandler.RenderThemePages))},
		{"GET /admin/settings/robots-txt", page(handler.Func(settingsHandler.RenderRobotsTxt))},
		{"GET /admin/settings/storage", page(handler.Func(settingsHandler.RenderStorageIndex))},
		{"GET /admin/settings/storage/new", page(handler.Func(settingsHandler.RenderStorageNew))},
		{"GET /admin/settings/storage/{id}", page(handler.Func(settingsHandler.RenderStorageShow))},
		{"POST /admin/settings/storage", htmxOnly(handler.Func(settingsHandler.CreateStorage))},
		{"PUT /admin/settings/storage/{id}", htmxOnly(handler.Func(settingsHandler.UpdateStorage))},
		{"POST /admin/settings/storage/{id}/test", htmxOnly(handler.Func(settingsHandler.TestStorage))},
		{"DELETE /admin/settings/storage/{id}", htmxOnly(handler.Func(settingsHandler.DeleteStorage))},
		{"POST /admin/settings/themes/activate", htmxOnly(handler.Func(settingsHandler.ActivateTheme))},
		{"POST /admin/settings/themes/deactivate", htmxOnly(handler.Func(settingsHandler.DeactivateTheme))},
		{"POST /admin/settings/themes/retry", htmxOnly(handler.Func(settingsHandler.RetryTheme))},
		{"POST /admin/settings/themes/pending/apply", htmxOnly(handler.Func(settingsHandler.ApplyPending))},
		{"POST /admin/settings/themes/pending/reject", htmxOnly(handler.Func(settingsHandler.RejectPending))},
		{"POST /admin/settings/themes/records/delete", htmxOnly(handler.Func(settingsHandler.DeleteContractRecord))},
		{"GET /admin/settings/updates", page(handler.Func(settingsHandler.RenderUpdates))},
		{"GET /admin/settings/admin-api", page(handler.Func(settingsHandler.RenderAdminAPI))},
		{"POST /admin/settings/admin-api/tokens", htmxOnly(handler.Func(settingsHandler.CreateAdminAPIToken))},
		{"DELETE /admin/settings/admin-api/tokens/{id}", htmxOnly(handler.Func(settingsHandler.RevokeAdminAPIToken))},
		{"POST /admin/settings/updates/notice/dismiss", htmxOnly(handler.Func(settingsHandler.DismissUpdateNotice))},
		{"GET /admin/settings/about", page(handler.Func(settingsHandler.RenderAbout))},
		{"POST /admin/settings/favicon", htmxOnly(handler.Func(faviconSettingsHandler.Upload))},
		{"DELETE /admin/settings/favicon", htmxOnly(handler.Func(faviconSettingsHandler.Remove))},
		{"GET /admin/system", page(handler.Func(systemHandler.Index))},
		{"GET /admin/system/jobs", page(handler.Func(systemHandler.RenderJobs))},
		{"GET /admin/system/errors", page(handler.Func(systemHandler.RenderErrors))},
		{"POST /admin/system/jobs/{id}/retry", htmxOnly(handler.Func(systemHandler.RetryJob))},
		{"GET /admin/context", page(handler.Func(contextHandler.Index))},
		{"GET /admin/context/new", page(handler.Func(contextHandler.RenderNew))},
		{"GET /admin/context/{id}", page(handler.Func(contextHandler.RenderEdit))},
		{"POST /admin/context", htmxOnly(handler.Func(contextHandler.Create))},
		{"POST /admin/context/preview", htmxOnly(handler.Func(contextHandler.Preview))},
		{"PUT /admin/context/{id}", htmxOnly(handler.Func(contextHandler.Update))},
		{"DELETE /admin/context/{id}", htmxOnly(handler.Func(contextHandler.Delete))},
		{"GET /admin/media", page(handler.Func(mediaHandler.Index))},
		{"GET /admin/media/new", page(handler.Func(mediaHandler.RenderNew))},
		{"GET /admin/media/pending/{token}/preview", page(handler.Func(mediaHandler.ServePending))},
		{"GET /admin/media/list", htmxOnly(handler.Func(mediaHandler.RenderList))},
		{"GET /admin/media/library", htmxOnly(handler.Func(mediaHandler.RenderLibraryList))},
		{"GET /admin/media/{id}", page(handler.Func(mediaHandler.RenderShow))},
		{"POST /admin/media", htmxOnly(handler.Func(mediaHandler.Upload))},
		{"POST /admin/media/presign", htmxOnly(handler.Func(mediaHandler.PresignUpload))},
		{"POST /admin/media/complete", htmxOnly(handler.Func(mediaHandler.CompleteUpload))},
		{"POST /admin/media/confirm", htmxOnly(handler.Func(mediaHandler.ConfirmUpload))},
		{"POST /admin/media/cancel", htmxOnly(handler.Func(mediaHandler.CancelUpload))},
		{"PUT /admin/media/{id}/alias", htmxOnly(handler.Func(mediaHandler.UpdateAlias))},
		{"DELETE /admin/media/{id}", htmxOnly(handler.Func(mediaHandler.Delete))},
		{"POST /admin/options/language", htmxOnly(handler.Func(optionHandler.SaveLanguage))},
		{"POST /admin/options/not-found-page-option", htmxOnly(handler.Func(sitePageHandler.SaveNotFoundPage))},
		{"POST /admin/options/local-storage-image-upload-limit", htmxOnly(handler.Func(optionHandler.SaveLocalStorageImageUploadLimit))},
		{"POST /admin/options/robots-txt", htmxOnly(handler.Func(optionHandler.SaveRobotsTxt))},
		{"POST /admin/options/site-url", htmxOnly(handler.Func(optionHandler.SaveSiteURL))},
		{"POST /admin/options/updates", htmxOnly(handler.Func(optionHandler.SaveUpdateSettings))},
	}

	admin := http.NewServeMux()
	patterns := make([]string, 0, len(adminRoutes))
	for _, route := range adminRoutes {
		admin.Handle(route.pattern, route.handler)
		patterns = append(patterns, route.pattern)
	}

	visitor := http.NewServeMux()
	visitor.Handle("POST /login", requireDeclaredBody(loginBodyLimit, handler.Func(authHandler.Login)))
	visitor.HandleFunc("GET /uploads/variants/{path...}", mediaHandler.Serve)
	visitor.HandleFunc("GET /uploads/{filename}", mediaHandler.Serve)
	visitor.HandleFunc("GET /_umono/{file}", shellHandler.Serve)
	// /_theme/<release> has a route of its own, which answers 404. Without
	// it ServeMux would redirect it to /_theme/<release>/, the path of the
	// route below, and redirectTrailingSlash would redirect that back.
	visitor.HandleFunc("GET /_theme/{release}", themeHandler.Serve)
	visitor.HandleFunc("GET /_theme/{release}/{name...}", themeHandler.Serve)
	visitor.Handle("GET /static/", http.StripPrefix("/static", staticHandler))
	visitor.HandleFunc("GET /favicon.ico", faviconHandler.Serve)
	visitor.HandleFunc("GET /robots.txt", siteHandler.RenderRobotsTxt)
	visitor.HandleFunc("GET /sitemap.xml", siteHandler.RenderSitemap)
	visitor.HandleFunc("GET /{$}", siteHandler.RenderSitePage)
	visitor.HandleFunc("GET /{slug}", siteHandler.RenderSitePage)

	language := middleware.Language(optionService, bundle)
	site := poweredBy(language(redirectTrailingSlash(visitor)))
	adminSite := poweredBy(language(redirectTrailingSlash(faviconHandler.Href(admin))))

	// Every request under adminAPIPrefix needs a token of the Admin API,
	// also one for a path that has no route. Each route asks for its scope.
	adminAPI := http.NewServeMux()
	adminAPI.Handle("GET "+adminAPIPrefix+"updates", middleware.AdminAPIScope(service.AdminAPIScopeUpdatesRead)(handler.Func(adminAPIHandler.Updates)))
	adminAPISite := poweredBy(middleware.AdminAPIToken(adminAPITokenService)(adminAPI))

	root := dispatchAdmin(adminSite, dispatchAdminAPI(adminAPISite, site))
	if os.Getenv("APP_ENV") == "dev" {
		root = delayHTMX(root)
	}
	return &umonoApp{Handler: limitBody(bodyLimit, root), adminRoutes: patterns, updateChecks: updateChecks, updateStatus: updateStatus}, nil
}
