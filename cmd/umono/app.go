package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"

	"github.com/gofiber/fiber/v2"
	umonocrypto "github.com/umono-cms/crypto"
	"github.com/umono-cms/umono"
	"github.com/umono-cms/umono/internal/config"
	"github.com/umono-cms/umono/internal/handler"
	"github.com/umono-cms/umono/internal/handler/middleware"
	"github.com/umono-cms/umono/internal/i18n"
	"github.com/umono-cms/umono/internal/migration"
	"github.com/umono-cms/umono/internal/models"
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
}

// bodyLimit is the longest request body: the largest image upload.
const bodyLimit = service.LocalStorageImageUploadBodyLimitMB * 1024 * 1024

// newApp migrates db, wires the services and handlers and registers the
// routes. It does not listen.
func newApp(db *gorm.DB, umonoSecret *umonocrypto.Secret, devRoot string, registryURL string) (*umonoApp, error) {
	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("migrate err: %w", err)
	}
	// The record of the migrations is read before anything changes the
	// database, so a database that is newer than the binary is not touched.
	if err := migration.Run(context.Background(), sqlDB); err != nil {
		return nil, fmt.Errorf("migrate err: %w", err)
	}

	if err := db.AutoMigrate(
		&models.Component{},
		&models.SiteContext{},
		&models.Contract{},
		&models.SitePage{},
		&models.PageDiagnostic{},
		&models.Option{},
		&models.Favicon{},
		&models.Storage{},
		&models.Media{},
		&models.MediaVariant{},
		&models.Secret{},
		&models.Job{},
	); err != nil {
		return nil, fmt.Errorf("migrate err: %w", err)
	}

	if err := migration.GlobalParamLine(db); err != nil {
		return nil, fmt.Errorf("global param line migration err: %w", err)
	}
	notFoundPageID, err := migration.NotFoundPage(db)
	if err != nil {
		return nil, fmt.Errorf("not found page migration err: %w", err)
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
	if notFoundPageID != 0 {
		if err := sitePageService.RecomputeDiagnostics(context.Background(), notFoundPageID); err != nil {
			log.Printf("recompute diagnostics of the 404 page: %v", err)
		}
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
	settingsHandler := handler.NewSettingsHandler(settingsService, optionService, sitePageService, storageService, themeService)
	systemHandler := handler.NewSystemHandler(systemService, jobService, sitePageService)
	contextHandler := handler.NewContextHandler(siteContextService, sitePageService)
	optionHandler := handler.NewOptionHandler(optionService)
	faviconHandler := handler.NewFaviconHandler(faviconService)
	faviconSettingsHandler := handler.NewFaviconSettingsHandler(faviconService)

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

	// app is the Fiber app of the handlers of the admin interface that are
	// not on net/http yet. Its routes are matched again after the routes of
	// admin below, which run the middlewares.
	app := fiber.New(fiber.Config{
		BodyLimit: bodyLimit,
		// Request values such as FormValue point into a buffer that the next
		// request reuses. Services keep some of them in memory, for example
		// the globals of the content compiler.
		Immutable: true,
	})

	app.Get("/admin", adminHandler.Index)
	app.Get("/admin/site-pages/new", sitePageHandler.RenderNewPageSiteEditor)
	app.Get("/admin/components/new", componentHandler.RenderComponentEditor)
	app.Get("/admin/site-pages/list", adminHandler.RenderSitePageList)
	app.Get("/admin/site-pages/layout-info", sitePageHandler.LayoutInfo)
	app.Get("/admin/site-pages/:id", adminHandler.RenderAdminSitePage)
	app.Get("/admin/site-pages/:id/editor", adminHandler.RenderAdminSitePageEditor)
	app.Post("/admin/site-pages", sitePageHandler.Create)
	app.Put("/admin/site-pages/:id", sitePageHandler.Update)
	app.Delete("/admin/site-pages/:id", sitePageHandler.Delete)
	app.Get("/admin/components/list", adminHandler.RenderComponentList)
	app.Get("/admin/components/:id", adminHandler.RenderAdminComponent)
	app.Get("/admin/components/:id/editor", adminHandler.RenderAdminComponentEditor)
	app.Post("/admin/components", componentHandler.Create)
	app.Put("/admin/components/:id", componentHandler.Update)
	app.Delete("/admin/components/:id", componentHandler.Delete)
	app.Post("/admin/site-pages/preview", previewHandler.RenderSitePagePreview)
	app.Post("/admin/components/preview", previewHandler.RenderComponentPreview)
	app.Post("/admin/not-found-page/preview", previewHandler.NotFoundPagePreview)
	app.Get("/admin/settings", settingsHandler.Index)
	app.Get("/admin/settings/general", settingsHandler.RenderGeneral)
	app.Get("/admin/settings/404-page", settingsHandler.Render404Page)
	app.Get("/admin/settings/themes", settingsHandler.RenderThemes)
	app.Get("/admin/settings/themes/pages", settingsHandler.RenderThemePages)
	app.Get("/admin/settings/robots-txt", settingsHandler.RenderRobotsTxt)
	app.Get("/admin/settings/storage", settingsHandler.RenderStorageIndex)
	app.Get("/admin/settings/storage/new", settingsHandler.RenderStorageNew)
	app.Get("/admin/settings/storage/:id", settingsHandler.RenderStorageShow)
	app.Post("/admin/settings/storage", settingsHandler.CreateStorage)
	app.Put("/admin/settings/storage/:id", settingsHandler.UpdateStorage)
	app.Post("/admin/settings/storage/:id/test", settingsHandler.TestStorage)
	app.Delete("/admin/settings/storage/:id", settingsHandler.DeleteStorage)
	app.Post("/admin/settings/themes/activate", settingsHandler.ActivateTheme)
	app.Post("/admin/settings/themes/deactivate", settingsHandler.DeactivateTheme)
	app.Post("/admin/settings/themes/retry", settingsHandler.RetryTheme)
	app.Post("/admin/settings/themes/pending/apply", settingsHandler.ApplyPending)
	app.Post("/admin/settings/themes/pending/reject", settingsHandler.RejectPending)
	app.Post("/admin/settings/themes/records/delete", settingsHandler.DeleteContractRecord)
	app.Get("/admin/settings/about", settingsHandler.RenderAbout)
	app.Post("/admin/settings/favicon", faviconSettingsHandler.Upload)
	app.Delete("/admin/settings/favicon", faviconSettingsHandler.Remove)
	app.Get("/admin/system", systemHandler.Index)
	app.Get("/admin/system/jobs", systemHandler.RenderJobs)
	app.Get("/admin/system/errors", systemHandler.RenderErrors)
	app.Post("/admin/system/jobs/:id/retry", systemHandler.RetryJob)
	app.Get("/admin/context", contextHandler.Index)
	app.Get("/admin/context/new", contextHandler.RenderNew)
	app.Get("/admin/context/:id", contextHandler.RenderEdit)
	app.Post("/admin/context", contextHandler.Create)
	app.Post("/admin/context/preview", contextHandler.Preview)
	app.Put("/admin/context/:id", contextHandler.Update)
	app.Delete("/admin/context/:id", contextHandler.Delete)
	app.Get("/admin/media", mediaHandler.Index)
	app.Get("/admin/media/new", mediaHandler.RenderNew)
	app.Get("/admin/media/pending/:token/preview", mediaHandler.ServePending)
	app.Get("/admin/media/list", mediaHandler.RenderList)
	app.Get("/admin/media/library", mediaHandler.RenderLibraryList)
	app.Get("/admin/media/:id", mediaHandler.RenderShow)
	app.Post("/admin/media", mediaHandler.Upload)
	app.Post("/admin/media/presign", mediaHandler.PresignUpload)
	app.Post("/admin/media/complete", mediaHandler.CompleteUpload)
	app.Post("/admin/media/confirm", mediaHandler.ConfirmUpload)
	app.Post("/admin/media/cancel", mediaHandler.CancelUpload)
	app.Put("/admin/media/:id/alias", mediaHandler.UpdateAlias)
	app.Delete("/admin/media/:id", mediaHandler.Delete)
	app.Post("/admin/options/language", optionHandler.SaveLanguage)
	app.Post("/admin/options/not-found-page-option", sitePageHandler.SaveNotFoundPage)
	app.Post("/admin/options/local-storage-image-upload-limit", optionHandler.SaveLocalStorageImageUploadLimit)
	app.Post("/admin/options/robots-txt", optionHandler.SaveRobotsTxt)
	app.Post("/admin/options/site-url", optionHandler.SaveSiteURL)

	onFiber := fiberHandler(app)

	logged := middleware.Logged(store)
	// page is a route of a signed-in admin, htmxOnly one that only htmx
	// requests reach.
	page := func(h http.Handler) http.Handler { return logged(h) }
	htmxOnly := func(h http.Handler) http.Handler { return logged(middleware.OnlyHTMX(h)) }

	adminRoutes := []struct {
		pattern string
		handler http.Handler
	}{
		{"GET /admin/login", middleware.Guest(store)(handler.Func(authHandler.RenderLogin))},
		{"POST /admin/logout", htmxOnly(handler.Func(authHandler.Logout))},

		{"GET /admin", page(onFiber)},
		{"GET /admin/site-pages/new", page(onFiber)},
		{"GET /admin/components/new", page(onFiber)},
		{"GET /admin/site-pages/list", htmxOnly(onFiber)},
		{"GET /admin/site-pages/layout-info", htmxOnly(onFiber)},
		{"GET /admin/site-pages/{id}", page(onFiber)},
		{"GET /admin/site-pages/{id}/editor", htmxOnly(onFiber)},
		{"POST /admin/site-pages", htmxOnly(onFiber)},
		{"PUT /admin/site-pages/{id}", htmxOnly(onFiber)},
		{"DELETE /admin/site-pages/{id}", htmxOnly(onFiber)},
		{"GET /admin/components/list", htmxOnly(onFiber)},
		{"GET /admin/components/{id}", page(onFiber)},
		{"GET /admin/components/{id}/editor", htmxOnly(onFiber)},
		{"POST /admin/components", htmxOnly(onFiber)},
		{"PUT /admin/components/{id}", htmxOnly(onFiber)},
		{"DELETE /admin/components/{id}", htmxOnly(onFiber)},
		{"POST /admin/site-pages/preview", htmxOnly(onFiber)},
		{"POST /admin/components/preview", htmxOnly(onFiber)},
		{"POST /admin/not-found-page/preview", htmxOnly(onFiber)},
		{"GET /admin/settings", page(onFiber)},
		{"GET /admin/settings/general", page(onFiber)},
		{"GET /admin/settings/404-page", page(onFiber)},
		{"GET /admin/settings/themes", page(onFiber)},
		{"GET /admin/settings/themes/pages", page(onFiber)},
		{"GET /admin/settings/robots-txt", page(onFiber)},
		{"GET /admin/settings/storage", page(onFiber)},
		{"GET /admin/settings/storage/new", page(onFiber)},
		{"GET /admin/settings/storage/{id}", page(onFiber)},
		{"POST /admin/settings/storage", htmxOnly(onFiber)},
		{"PUT /admin/settings/storage/{id}", htmxOnly(onFiber)},
		{"POST /admin/settings/storage/{id}/test", htmxOnly(onFiber)},
		{"DELETE /admin/settings/storage/{id}", htmxOnly(onFiber)},
		{"POST /admin/settings/themes/activate", htmxOnly(onFiber)},
		{"POST /admin/settings/themes/deactivate", htmxOnly(onFiber)},
		{"POST /admin/settings/themes/retry", htmxOnly(onFiber)},
		{"POST /admin/settings/themes/pending/apply", htmxOnly(onFiber)},
		{"POST /admin/settings/themes/pending/reject", htmxOnly(onFiber)},
		{"POST /admin/settings/themes/records/delete", htmxOnly(onFiber)},
		{"GET /admin/settings/about", page(onFiber)},
		{"POST /admin/settings/favicon", htmxOnly(onFiber)},
		{"DELETE /admin/settings/favicon", htmxOnly(onFiber)},
		{"GET /admin/system", page(onFiber)},
		{"GET /admin/system/jobs", page(onFiber)},
		{"GET /admin/system/errors", page(onFiber)},
		{"POST /admin/system/jobs/{id}/retry", htmxOnly(onFiber)},
		{"GET /admin/context", page(onFiber)},
		{"GET /admin/context/new", page(onFiber)},
		{"GET /admin/context/{id}", page(onFiber)},
		{"POST /admin/context", htmxOnly(onFiber)},
		{"POST /admin/context/preview", htmxOnly(onFiber)},
		{"PUT /admin/context/{id}", htmxOnly(onFiber)},
		{"DELETE /admin/context/{id}", htmxOnly(onFiber)},
		{"GET /admin/media", page(onFiber)},
		{"GET /admin/media/new", page(onFiber)},
		{"GET /admin/media/pending/{token}/preview", page(onFiber)},
		{"GET /admin/media/list", htmxOnly(onFiber)},
		{"GET /admin/media/library", htmxOnly(onFiber)},
		{"GET /admin/media/{id}", page(onFiber)},
		{"POST /admin/media", htmxOnly(onFiber)},
		{"POST /admin/media/presign", htmxOnly(onFiber)},
		{"POST /admin/media/complete", htmxOnly(onFiber)},
		{"POST /admin/media/confirm", htmxOnly(onFiber)},
		{"POST /admin/media/cancel", htmxOnly(onFiber)},
		{"PUT /admin/media/{id}/alias", htmxOnly(onFiber)},
		{"DELETE /admin/media/{id}", htmxOnly(onFiber)},
		{"POST /admin/options/language", htmxOnly(onFiber)},
		{"POST /admin/options/not-found-page-option", htmxOnly(onFiber)},
		{"POST /admin/options/local-storage-image-upload-limit", htmxOnly(onFiber)},
		{"POST /admin/options/robots-txt", htmxOnly(onFiber)},
		{"POST /admin/options/site-url", htmxOnly(onFiber)},
	}

	admin := http.NewServeMux()
	patterns := make([]string, 0, len(adminRoutes))
	for _, route := range adminRoutes {
		admin.Handle(route.pattern, route.handler)
		patterns = append(patterns, route.pattern)
	}

	visitor := http.NewServeMux()
	visitor.Handle("POST /login", handler.Func(authHandler.Login))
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
	root := dispatchAdmin(adminSite, site)
	if os.Getenv("APP_ENV") == "dev" {
		root = delayHTMX(root)
	}
	return &umonoApp{Handler: limitBody(bodyLimit, root), adminRoutes: patterns}, nil
}
