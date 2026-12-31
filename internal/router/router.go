package router

import (
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	chimiddleware "github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"
	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/agentaccess"
	"github.com/walnut-cms/walnutcms/internal/agentauth"
	"github.com/walnut-cms/walnutcms/internal/config"
	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/graphqlapi"
	"github.com/walnut-cms/walnutcms/internal/handlers/admin"
	"github.com/walnut-cms/walnutcms/internal/handlers/oauth"
	"github.com/walnut-cms/walnutcms/internal/handlers/plugin"
	"github.com/walnut-cms/walnutcms/internal/handlers/public"
	"github.com/walnut-cms/walnutcms/internal/handlers/runner"
	"github.com/walnut-cms/walnutcms/internal/mcpserver"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/pluginmanifest"
	"github.com/walnut-cms/walnutcms/internal/security/clientip"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/systemupdate"
)

// New builds the HTTP router. Handlers receive db explicitly; it is the only
// database they use.
func New(db *gorm.DB, cacheMiddleware *middleware.CacheMiddleware) *chi.Mux {
	adminAPI := admin.New(db)
	publicAPI := public.New(db)
	pluginAPI := plugin.New(db)
	runnerSecret := ""

	r := chi.NewRouter()

	r.Use(chimiddleware.RequestID)
	trust := clientip.TrustConfig{}
	graphQLQueryLimit := 120
	dbConnections := 25
	if cfg := services.GetConfig(); cfg != nil {
		trust = cfg.ClientIPTrust()
		if cfg.GraphQLRateLimitPerMinute > 0 {
			graphQLQueryLimit = cfg.GraphQLRateLimitPerMinute
		}
		if cfg.DBMaxOpenConns > 0 {
			dbConnections = cfg.DBMaxOpenConns
		}
		if cfg.PluginRunnerMode == config.PluginRunnerExternal {
			runnerSecret = cfg.PluginRunnerSecret
		}
	}
	r.Use(clientip.Middleware(trust))
	r.Use(chimiddleware.Recoverer)
	r.Use(middleware.CompressResponses)
	r.Use(chimiddleware.RedirectSlashes)
	r.Use(middleware.Logger)
	r.Use(middleware.SecurityHeaders)
	r.Use(cors.Handler(middleware.CORS()))
	r.Use(middleware.MaintenanceGuard)

	r.Get("/livez", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		systemupdate.WriteProbeIdentity(w, r, "api")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("OK"))
	})
	r.Get("/readyz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if services.IsMaintenanceMode() {
			http.Error(w, "maintenance", http.StatusServiceUnavailable)
			return
		}
		if err := database.Ping(); err != nil {
			http.Error(w, "database unavailable", http.StatusServiceUnavailable)
			return
		}
		if err := database.CheckRuntimeCompatibility(); err != nil {
			http.Error(w, "schema unavailable", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("OK"))
	})

	// AI app connections: OAuth discovery and protocol endpoints at the
	// origin root, where MCP clients look for them, and the MCP server at
	// /mcp. All of them answer 404 while agent access is off.
	appURL := ""
	if cfg := services.GetConfig(); cfg != nil {
		appURL = cfg.AppURL
	}
	agentAuth := agentauth.NewService(db, agentauth.NewHTTPClientMetadataFetcher(), agentaccess.AccountCheck(db), agentauth.NewEndpoints(appURL))
	oauthAPI := oauth.New(agentAuth)
	r.Group(func(r chi.Router) {
		r.Use(oauth.RequireAgentAccess)
		r.Get("/.well-known/oauth-authorization-server", oauthAPI.AuthorizationServerMetadata)
		r.Get("/.well-known/oauth-protected-resource", oauthAPI.ProtectedResourceMetadata)
		r.Get("/.well-known/oauth-protected-resource/mcp", oauthAPI.ProtectedResourceMetadata)
		r.With(middleware.RateLimit(20, time.Minute)).Get("/oauth/authorize", oauthAPI.Authorize)
		r.With(middleware.RateLimit(60, time.Minute), middleware.LimitRequestBody(middleware.MaxJSONBodyBytes)).Post("/oauth/token", oauthAPI.Token)
		r.With(middleware.RateLimit(60, time.Minute), middleware.LimitRequestBody(middleware.MaxJSONBodyBytes)).Post("/oauth/revoke", oauthAPI.Revoke)
	})
	// Every method, because the dashboard's catch-all route would otherwise
	// answer the ones MCP does not use.
	r.Handle("/mcp", mcpserver.NewHandler(db, agentAuth))

	r.Route("/api", func(r chi.Router) {
		r.Get("/settings/public", adminAPI.GetPublicSettings)
		r.With(middleware.RateLimit(30, time.Minute)).
			Get("/setup/status", adminAPI.GetInstanceSetupStatus)
		r.With(
			middleware.RateLimit(5, 15*time.Minute),
			middleware.LimitRequestBody(middleware.MaxJSONBodyBytes),
		).Post("/setup/claim", adminAPI.ClaimInstanceSetup)
		r.With(
			middleware.RateLimit(10, 15*time.Minute),
			middleware.LimitRequestBody(middleware.MaxJSONBodyBytes),
		).Post("/setup/token/verify", adminAPI.VerifyInstanceSetupToken)

		// Separate limiters per auth action so counters are not shared.
		r.Group(func(r chi.Router) {
			r.Use(middleware.LimitRequestBody(middleware.MaxJSONBodyBytes))
			r.With(middleware.RateLimit(10, time.Minute)).Post("/auth/register", adminAPI.Register)
			r.With(middleware.RateLimit(10, time.Minute)).Post("/auth/login", adminAPI.Login)
			r.With(middleware.RateLimit(10, time.Minute)).Post("/auth/two-factor/verify", adminAPI.VerifyTwoFactorLogin)
			r.With(middleware.RateLimit(10, time.Minute)).Post("/auth/forgot-password", adminAPI.ForgotPassword)
			r.With(middleware.RateLimit(10, time.Minute)).Post("/auth/reset-password", adminAPI.ResetPassword)
			r.With(middleware.RateLimit(10, time.Minute)).Post("/auth/verify-email", adminAPI.VerifyEmail)
			r.With(middleware.RateLimit(10, time.Minute)).Post("/auth/resend-verification", adminAPI.ResendVerificationEmail)
		})
		r.Group(func(r chi.Router) {
			r.Use(middleware.JWTAuth)
			r.Use(middleware.LimitRequestBody(middleware.MaxJSONBodyBytes))
			r.Get("/auth/me", adminAPI.GetMe)
			r.Patch("/auth/me/preferences", adminAPI.UpdateMyPreferences)
			r.Patch("/auth/me/profile", adminAPI.UpdateMyProfile)
			r.Post("/auth/change-password", adminAPI.ChangePassword)
			r.Get("/auth/change-password", adminAPI.PasswordChangeStatus)
			r.Post("/auth/change-password/confirm", adminAPI.ConfirmPasswordChange)
			r.Post("/auth/reauthenticate", adminAPI.Reauthenticate)
			r.Post("/auth/logout", adminAPI.Logout)
			r.Get("/auth/sessions", adminAPI.ListSessions)
			r.Delete("/auth/sessions/{sessionId}", adminAPI.RevokeSession)
			r.Get("/auth/two-factor", adminAPI.GetTwoFactorStatus)
			r.With(middleware.RequireRecentReauthentication).Post("/auth/two-factor/totp/setup", adminAPI.BeginTOTPEnrollment)
			r.With(middleware.RequireRecentReauthentication).Post("/auth/two-factor/totp/confirm", adminAPI.ConfirmTOTPEnrollment)
			r.With(middleware.RequireRecentReauthentication).Post("/auth/two-factor/recovery-codes", adminAPI.RegenerateTwoFactorRecoveryCodes)
			r.With(middleware.RequireRecentReauthentication).Delete("/auth/two-factor", adminAPI.DisableTwoFactor)
		})

		// Assets of sites that use local storage. This is the equivalent of a
		// public bucket URL, so it sits outside the site API's key and
		// protocol gates.
		r.Get("/media/{site}/*", publicAPI.ServeMedia)
		r.Head("/media/{site}/*", publicAPI.ServeMedia)

		r.Route("/v1/{site}", func(r chi.Router) {
			r.Use(middleware.NewPublicAdmission(dbConnections).Handler)
			// Active-site gate runs before protocol selection, API-key auth,
			// cache, REST, GraphQL, and form submission.
			r.Use(middleware.RequireActivePublicSiteWithCache(cacheMiddleware.LocalCacheEnabled()))

			r.Group(func(r chi.Router) {
				r.Use(middleware.RecordAPIUsage(models.APIUsageProtocolREST))
				r.Use(middleware.RequirePublicAPIProtocol(models.APIModeREST))
				r.Use(middleware.PublicAPIAuth)
				r.Use(middleware.PublicPreview)
				r.Use(cacheMiddleware.Handler)

				r.Get("/content/{typeKey}", publicAPI.GetContent)
				r.Get("/content/{typeKey}/{slug}", publicAPI.GetContentBySlug)
				r.Get("/single/{typeKey}", publicAPI.GetSingle)
				r.Get("/locales", publicAPI.GetLocales)
				r.With(middleware.RateLimit(60, time.Minute)).Get("/preview", publicAPI.GetPreviewSession)
			})

			r.With(
				middleware.RecordAPIUsage(models.APIUsageProtocolGraphQL),
				middleware.LimitRequestBody(middleware.MaxPublicBodyBytes),
				middleware.InspectGraphQL,
				middleware.RequirePublicAPIProtocol(models.APIModeGraphQL),
				middleware.PublicAPIAuth,
				middleware.PublicPreview,
				cacheMiddleware.Handler,
				middleware.GraphQLRateLimit(graphQLQueryLimit, 20, time.Minute),
			).Handle("/graphql", graphqlapi.NewHandler(db))

			r.Route("/form/{formId}", func(r chi.Router) {
				// Reading a form follows the content read gates (API key and
				// cache); submitting keeps its own body and rate limits.
				r.With(
					middleware.RecordAPIUsage(models.APIUsageProtocolREST),
					middleware.RequirePublicAPIProtocol(models.APIModeREST),
					middleware.PublicAPIAuth,
					cacheMiddleware.Handler,
				).Get("/", publicAPI.GetForm)
				r.With(
					middleware.LimitRequestBody(middleware.MaxPublicBodyBytes),
					middleware.RateLimit(20, time.Minute),
					middleware.RequirePublicAPIProtocol(models.APIModeREST),
					middleware.TakeTurnAfterBody,
				).Post("/", publicAPI.SubmitForm)
			})
		})

		// Control API for plugin runners. Runners hold the shared runner
		// secret only; they never get database access or CMS secrets.
		r.Route("/runner/v1", func(r chi.Router) {
			r.Use(middleware.RunnerAuth(runnerSecret))
			r.With(middleware.LimitRequestBody(runner.MaxSyncBodyBytes)).Post("/sync", runner.Sync)
			r.Get("/runs/{runId}/package", runner.Package)
			r.With(middleware.LimitRequestBody(middleware.MaxPublicBodyBytes)).Post("/runs/{runId}/package-mismatch", runner.PackageMismatch)
		})

		// Machine API for sidecar plugins. Every request carries the run
		// token of one plugin run; each route requires a permission the super
		// admin approved, and the token stops working when the run ends.
		r.Route("/plugin/v1", func(r chi.Router) {
			smallBody := middleware.LimitRequestBody(middleware.MaxPublicBodyBytes)
			runtimeAuth := middleware.PluginTokenAuth(pluginmanifest.ScopeRuntime)
			runLimit := middleware.PluginRunRateLimit(pluginRunRequestsPerMinute, time.Minute)

			r.With(runtimeAuth, runLimit).Get("/run", pluginAPI.Run)
			r.With(runtimeAuth, runLimit, smallBody).Post("/heartbeat", pluginAPI.Heartbeat)
			// The egress proxy asks here before opening a connection for a
			// plugin. It is not rate limited per run: the proxy caches answers.
			r.With(middleware.PluginTokenAuth(pluginmanifest.PermissionNetworkPublic)).With(smallBody).Post("/egress/authorize", pluginAPI.AuthorizeEgress)

			// Job control: fetch the staged source file and report claim and
			// terminal transitions.
			r.Route("/jobs/{jobId}", func(r chi.Router) {
				r.Use(runtimeAuth, runLimit)
				r.Get("/file", pluginAPI.JobFile)
				r.With(smallBody).Post("/status", pluginAPI.UpdateJobStatus)
			})

			r.Route("/{site}", func(r chi.Router) {
				importAny := middleware.PluginTokenAuth(pluginmanifest.PermissionContentImport, pluginmanifest.PermissionMediaImport)
				contentImport := middleware.PluginTokenAuth(pluginmanifest.PermissionContentImport)
				mediaImport := middleware.PluginTokenAuth(pluginmanifest.PermissionMediaImport)

				r.With(importAny, runLimit).Get("/limits", pluginAPI.GetLimits)
				r.Route("/import", func(r chi.Router) {
					// Batch JSON payloads can carry up to 100 documents.
					r.With(contentImport, runLimit, middleware.LimitRequestBody(32<<20)).Post("/terms:batch", pluginAPI.ImportTerms)
					r.With(contentImport, runLimit, middleware.LimitRequestBody(32<<20)).Post("/entries:batch", pluginAPI.ImportEntries)
					// Asset uploads enforce the configured size cap in the handler.
					r.With(mediaImport, runLimit).Post("/assets", pluginAPI.ImportAsset)
					r.With(importAny, runLimit).Get("/refs", pluginAPI.ListImportRefs)
				})
			})
		})

		r.Route("/admin", func(r chi.Router) {
			r.Use(middleware.JWTAuth)
			r.Use(middleware.RequirePasswordChangeCompleted)
			r.Use(middleware.RequireTwoFactorEnrollment)
			r.Use(middleware.LimitRequestBodyUnless(middleware.MaxJSONBodyBytes, isAdminUploadRequest))
			r.Use(middleware.AdminMutationAudit)

			r.Get("/sites", middleware.RequirePermission(middleware.PermViewSites)(http.HandlerFunc(adminAPI.GetSites)).ServeHTTP)
			r.Get("/settings", middleware.RequirePermission(middleware.PermViewSettings)(http.HandlerFunc(adminAPI.GetSettings)).ServeHTTP)
			r.With(middleware.RequirePermission(middleware.PermManageSettings), middleware.RequireRecentReauthentication).Put("/settings", adminAPI.UpdateMultipleSettings)
			r.With(middleware.RequirePermission(middleware.PermManageSettings), middleware.RequireRecentReauthentication).Put("/settings/{key}", adminAPI.UpdateSetting)
			r.With(middleware.RequireSuperAdmin).Get("/system/update", adminAPI.GetSystemUpdate)
			r.With(middleware.RequireSuperAdmin, middleware.RateLimit(10, time.Minute)).Post("/system/update/check", adminAPI.CheckSystemUpdate)
			r.With(middleware.RequireSuperAdmin, middleware.RequireRecentReauthentication).Post("/system/update/apply", adminAPI.ApplySystemUpdate)
			r.With(middleware.RequireSuperAdmin).Get("/system/rollback/targets", adminAPI.GetRollbackTargets)
			r.With(middleware.RequireSuperAdmin).Get("/system/rollback/releases", adminAPI.GetEarlierReleases)
			r.With(middleware.RequireSuperAdmin, middleware.RateLimit(10, time.Minute)).Post("/system/rollback/plan", adminAPI.CreateRollbackPlan)
			r.With(middleware.RequireSuperAdmin, middleware.RequireRecentReauthentication).Post("/system/rollback/apply", adminAPI.ApplySystemRollback)
			r.With(middleware.RequireSuperAdmin).Get("/system/release/options", adminAPI.GetReleaseOptions)
			r.With(middleware.RequireSuperAdmin, middleware.RequireRecentReauthentication).Post("/system/release/resume", adminAPI.ResumeReleaseOperation)
			r.With(middleware.RequireSuperAdmin, middleware.RequireRecentReauthentication).Post("/system/recovery/confirm", adminAPI.ConfirmRecoveryRestore)
			r.With(middleware.RequireSuperAdmin, middleware.RequireRecentReauthentication).Post("/system/recovery/cancel", adminAPI.CancelRecoveryRestore)
			r.With(middleware.RequireSuperAdmin).Get("/backups/config", adminAPI.GetBackupConfig)
			r.With(middleware.RequireSuperAdmin, middleware.RequireRecentReauthentication).Put("/backups/config", adminAPI.UpdateBackupConfig)
			r.With(middleware.RequireSuperAdmin).Get("/backups", adminAPI.ListBackups)
			r.With(middleware.RequireSuperAdmin, middleware.RequireRecentReauthentication).Post("/backups", adminAPI.StartManualBackup)
			r.With(middleware.RequireSuperAdmin).Get("/backups/restores", adminAPI.ListRestoreRuns)
			r.With(middleware.RequireSuperAdmin, middleware.RequireRecentReauthentication).Post("/backups/activate", adminAPI.ActivateInstance)
			r.With(middleware.RequireSuperAdmin).Get("/backups/{id}", adminAPI.GetBackup)
			r.With(middleware.RequireSuperAdmin, middleware.RequireRecentReauthentication).Delete("/backups/{id}", adminAPI.DeleteBackup)
			r.With(middleware.RequireSuperAdmin, middleware.RequireRecentReauthentication).Post("/backups/{id}/restore", adminAPI.StartRestore)
			r.With(middleware.RequireSuperAdmin).Get("/plugins", adminAPI.GetPlugins)
			r.With(middleware.RequireSuperAdmin, middleware.RequireRecentReauthentication).Post("/plugins/sidecars/install", adminAPI.InstallSidecarPackage)
			r.With(middleware.RequireSuperAdmin).Get("/plugins/runner", adminAPI.GetPluginRunnerStatus)
			r.With(middleware.RequireSuperAdmin, middleware.RequireRecentReauthentication).Put("/plugins/runner", adminAPI.SetPluginServices)
			r.With(middleware.RequireSuperAdmin).Get("/plugins/{id}", adminAPI.GetPlugin)
			r.With(middleware.RequireSuperAdmin, middleware.RequireRecentReauthentication).Post("/plugins/{id}/approve", adminAPI.ApproveSidecar)
			r.With(middleware.RequireSuperAdmin, middleware.RequireRecentReauthentication).Post("/plugins/{id}/revoke", adminAPI.RevokeSidecarApproval)
			r.With(middleware.RequireSuperAdmin).Get("/plugins/{id}/runs", adminAPI.ListSidecarRuns)
			r.With(middleware.RequireSuperAdmin).Put("/plugins/{id}", adminAPI.UpdatePluginState)
			r.With(middleware.RequireSuperAdmin).Delete("/plugins/{id}", adminAPI.DeleteSidecar)
			r.With(middleware.RequireSuperAdmin).Post("/plugins/{id}/jobs", adminAPI.CreateSidecarJob)
			r.With(middleware.RequireSuperAdmin).Get("/plugins/{id}/jobs", adminAPI.ListSidecarJobs)
			r.With(middleware.RequireSuperAdmin).Delete("/plugins/{id}/jobs/{jobId}", adminAPI.CancelSidecarJob)
			r.With(middleware.RequireSuperAdmin, middleware.RequireRecentReauthentication).Put("/plugins/{id}/config", adminAPI.UpdateEmailPluginConfig)
			r.With(middleware.RequireSuperAdmin).Get("/api-behavior", adminAPI.GetAPIBehavior)
			r.With(middleware.RequireSuperAdmin, middleware.RequireRecentReauthentication).Put("/api-behavior", adminAPI.UpdateAPIBehavior)
			r.With(middleware.RequireSuperAdmin).Get("/api-cache-policies", adminAPI.ListAPICachePolicies)
			r.With(middleware.RequireSuperAdmin, middleware.RequireRecentReauthentication).Post("/api-cache-policies", adminAPI.CreateAPICachePolicy)
			r.With(middleware.RequireSuperAdmin, middleware.RequireRecentReauthentication).Put("/api-cache-policies/{id}", adminAPI.UpdateAPICachePolicy)
			r.With(middleware.RequireSuperAdmin, middleware.RequireRecentReauthentication).Delete("/api-cache-policies/{id}", adminAPI.DeleteAPICachePolicy)

			r.Route("/agents", func(r chi.Router) {
				r.Get("/authorizations/{id}", adminAPI.GetAgentAuthorization)
				r.With(middleware.RequireRecentReauthentication).Post("/authorizations/{id}/approve", adminAPI.ApproveAgentAuthorization)
				r.Post("/authorizations/{id}/deny", adminAPI.DenyAgentAuthorization)
				r.Get("/connections", adminAPI.ListMyAgentConnections)
				r.Delete("/connections/{id}", adminAPI.RevokeMyAgentConnection)
				r.With(middleware.RequirePermission(middleware.PermManageUsers)).Get("/all-connections", adminAPI.ListAllAgentConnections)
				r.With(middleware.RequirePermission(middleware.PermManageUsers), middleware.RequireRecentReauthentication).Delete("/all-connections/{id}", adminAPI.RevokeAgentConnection)
			})

			r.Route("/roles", func(r chi.Router) {
				// Anyone who can view users may read the role catalogue (needed to
				// populate role pickers); editing role definitions needs assign_roles.
				r.With(middleware.RequirePermission(middleware.PermViewUsers)).Get("/", adminAPI.ListRoles)
				r.With(middleware.RequirePermission(middleware.PermAssignRoles), middleware.RequireRecentReauthentication).Post("/", adminAPI.CreateRole)
				r.With(middleware.RequirePermission(middleware.PermAssignRoles), middleware.RequireRecentReauthentication).Put("/{key}", adminAPI.UpdateRole)
				r.With(middleware.RequirePermission(middleware.PermAssignRoles), middleware.RequireRecentReauthentication).Delete("/{key}", adminAPI.DeleteRole)
			})

			r.Route("/users", func(r chi.Router) {
				r.Use(middleware.RequirePermission(middleware.PermViewUsers))

				r.Get("/", adminAPI.GetUsers)
				r.With(middleware.RequirePermission(middleware.PermManageUsers), middleware.RequirePermission(middleware.PermAssignRoles), middleware.RequireRecentReauthentication).Post("/", adminAPI.CreateUser)
				r.Get("/pending", adminAPI.GetPendingUsers)
				r.Get("/{id}", adminAPI.GetUser)
				r.Route("/{id}", func(r chi.Router) {
					r.Use(middleware.RequirePermission(middleware.PermManageUsers))
					r.With(middleware.RequireRecentReauthentication).Put("/", adminAPI.UpdateUser)
					r.With(middleware.RequireSuperAdmin, middleware.RequireRecentReauthentication).Delete("/two-factor", adminAPI.AdminResetTwoFactor)
					r.With(middleware.RequireRecentReauthentication).Delete("/", adminAPI.DeleteUser)
					r.With(middleware.RequireRecentReauthentication).Post("/approve", adminAPI.ApproveUser)
					r.With(middleware.RequireRecentReauthentication).Post("/invitation", adminAPI.SendUserInvitation)
					r.Get("/sites", adminAPI.GetUserSiteRoles)
					r.With(middleware.RequirePermission(middleware.PermAssignRoles), middleware.RequireRecentReauthentication).Post("/sites", adminAPI.SetUserSiteRole)
					r.With(middleware.RequirePermission(middleware.PermAssignRoles), middleware.RequireRecentReauthentication).Delete("/sites/{siteId}", adminAPI.RemoveUserSiteRole)
				})
			})

			r.Route("/sites-management", func(r chi.Router) {
				r.Use(middleware.RequirePermission(middleware.PermManageSites))

				r.With(middleware.RequireRecentReauthentication).Post("/", adminAPI.CreateSite)
				r.Route("/{id}", func(r chi.Router) {
					r.Get("/", adminAPI.GetSite)
					r.With(middleware.RequireRecentReauthentication).Put("/", adminAPI.UpdateSite)
					r.With(middleware.RequireRecentReauthentication).Delete("/", adminAPI.DeleteSite)

					r.Get("/api-keys", adminAPI.GetAPIKeys)
					r.With(middleware.RequireRecentReauthentication).Post("/api-keys", adminAPI.CreateAPIKey)
					r.With(middleware.RequireRecentReauthentication).Post("/api-keys/{keyId}/revoke", adminAPI.RevokeAPIKey)
					r.With(middleware.RequireRecentReauthentication).Delete("/api-keys/{keyId}", adminAPI.DeleteAPIKey)
					r.Get("/email", adminAPI.GetSiteEmail)
					r.With(middleware.RequireRecentReauthentication).Put("/email", adminAPI.UpdateSiteEmail)
					r.With(middleware.RateLimitPerUser(10, time.Minute)).Post("/email/test", adminAPI.TestSiteEmail)
					r.Get("/api-behavior", adminAPI.GetSiteAPIBehavior)
					r.With(middleware.RequireRecentReauthentication).Put("/api-behavior", adminAPI.UpdateSiteAPIBehavior)

					r.Get("/locales", adminAPI.ListManagedSiteLocales)
					r.With(middleware.RequireRecentReauthentication).Post("/locales", adminAPI.CreateSiteLocale)
					r.Get("/locales/{code}/usage", adminAPI.GetSiteLocaleUsage)
					r.With(middleware.RequireRecentReauthentication).Patch("/locales/{code}", adminAPI.UpdateSiteLocale)
					r.With(middleware.RequireRecentReauthentication).Post("/locales/{code}/make-default", adminAPI.MakeDefaultSiteLocale)
					r.With(middleware.RequireRecentReauthentication).Delete("/locales/{code}", adminAPI.DeleteSiteLocale)
				})
			})

			r.Route("/{site}", func(r chi.Router) {
				r.Use(middleware.RequireSiteAccess)

				r.Get("/dashboard", middleware.RequirePermission(middleware.PermViewContent)(http.HandlerFunc(adminAPI.GetContentDashboard)).ServeHTTP)
				r.Get("/analytics", middleware.RequirePermission(middleware.PermViewAnalytics)(http.HandlerFunc(adminAPI.GetSiteAnalytics)).ServeHTTP)
				r.Get("/locales", adminAPI.ListSiteLocales)

				r.Route("/content-types", func(r chi.Router) {
					r.Get("/", middleware.RequirePermission(middleware.PermViewContentTypes)(http.HandlerFunc(adminAPI.GetContentTypes)).ServeHTTP)
					r.Post("/", middleware.RequirePermission(middleware.PermManageContentTypes)(http.HandlerFunc(adminAPI.CreateContentType)).ServeHTTP)
					r.Route("/{typeKey}", func(r chi.Router) {
						r.Get("/", middleware.RequirePermission(middleware.PermViewContentTypes)(http.HandlerFunc(adminAPI.GetContentType)).ServeHTTP)
						r.Put("/", middleware.RequirePermission(middleware.PermManageContentTypes)(http.HandlerFunc(adminAPI.UpdateContentType)).ServeHTTP)
						r.Delete("/", middleware.RequirePermission(middleware.PermManageContentTypes)(http.HandlerFunc(adminAPI.DeleteContentType)).ServeHTTP)
						r.Patch("/settings", middleware.RequirePermission(middleware.PermManageContentTypes)(http.HandlerFunc(adminAPI.UpdateContentTypeSettings)).ServeHTTP)
					})
				})

				r.Route("/workflows", func(r chi.Router) {
					r.Get("/", middleware.RequirePermission(middleware.PermViewWorkflows)(http.HandlerFunc(adminAPI.GetWorkflows)).ServeHTTP)
					r.Put("/", middleware.RequirePermission(middleware.PermManageWorkflows)(http.HandlerFunc(adminAPI.UpdateWorkflows)).ServeHTTP)
				})

				r.Route("/taxonomies", func(r chi.Router) {
					r.Get("/", middleware.RequirePermission(middleware.PermViewTaxonomies)(http.HandlerFunc(adminAPI.GetTaxonomies)).ServeHTTP)
					r.Post("/", middleware.RequirePermission(middleware.PermManageTaxonomies)(http.HandlerFunc(adminAPI.CreateTaxonomy)).ServeHTTP)
					r.Route("/{taxonomyKey}", func(r chi.Router) {
						r.Put("/", middleware.RequirePermission(middleware.PermManageTaxonomies)(http.HandlerFunc(adminAPI.UpdateTaxonomy)).ServeHTTP)
						r.Delete("/", middleware.RequirePermission(middleware.PermManageTaxonomies)(http.HandlerFunc(adminAPI.DeleteTaxonomy)).ServeHTTP)
						r.Get("/terms", middleware.RequirePermission(middleware.PermViewTaxonomies)(http.HandlerFunc(adminAPI.GetTaxonomyTerms)).ServeHTTP)
						r.Post("/terms", middleware.RequirePermission(middleware.PermManageTaxonomies)(http.HandlerFunc(adminAPI.CreateTaxonomyTerm)).ServeHTTP)
						r.Put("/terms/{termId}", middleware.RequirePermission(middleware.PermManageTaxonomies)(http.HandlerFunc(adminAPI.UpdateTaxonomyTerm)).ServeHTTP)
						r.Delete("/terms/{termId}", middleware.RequirePermission(middleware.PermManageTaxonomies)(http.HandlerFunc(adminAPI.DeleteTaxonomyTerm)).ServeHTTP)
						r.Get("/terms/{termId}/translations", middleware.RequirePermission(middleware.PermViewTaxonomies)(http.HandlerFunc(adminAPI.ListTermTranslations)).ServeHTTP)
						r.Put("/terms/{termId}/translations/{locale}", middleware.RequirePermission(middleware.PermManageTaxonomies)(http.HandlerFunc(adminAPI.PutTermTranslation)).ServeHTTP)
						r.Delete("/terms/{termId}/translations/{locale}", middleware.RequirePermission(middleware.PermManageTaxonomies)(http.HandlerFunc(adminAPI.DeleteTermTranslation)).ServeHTTP)
					})
				})

				r.Get("/audit-logs", adminAPI.GetAuditLogs)
				r.With(middleware.RequirePermission(middleware.PermViewContent)).Get("/authors", adminAPI.ListAuthors)
				r.With(middleware.RequirePermission(middleware.PermViewContent)).Get("/content-usage", adminAPI.GetContentUsage)
				r.Get("/archive", middleware.RequirePermission(middleware.PermViewContent)(http.HandlerFunc(adminAPI.GetArchivedContentEntries)).ServeHTTP)
				r.Post("/ai/generate", middleware.RequirePermission(middleware.PermEditContent)(http.HandlerFunc(adminAPI.GenerateAI)).ServeHTTP)
				r.With(middleware.RequirePermission(middleware.PermEditContent), middleware.RateLimitPerUser(30, time.Minute)).Post("/ai/translate", adminAPI.TranslateAI)
				// Whoever may edit a term, an asset or a form may translate its labels.
				r.With(
					middleware.RequireAnyPermission(middleware.PermEditContent, middleware.PermManageTaxonomies, middleware.PermUploadAssets, middleware.PermManageForms),
					middleware.RateLimitPerUser(30, time.Minute),
				).Post("/ai/translate-strings", adminAPI.TranslateAIStrings)

				r.Route("/webhooks", func(r chi.Router) {
					r.With(middleware.RequirePermission(middleware.PermViewWebhooks)).Get("/", adminAPI.ListWebhooks)
					r.With(middleware.RequirePermission(middleware.PermViewWebhooks)).Get("/metadata", adminAPI.GetWebhookMetadata)
					r.With(middleware.RequirePermission(middleware.PermViewWebhooks)).Get("/stats", adminAPI.GetWebhookStats)
					r.With(middleware.RequirePermission(middleware.PermManageWebhooks), middleware.RequireRecentReauthentication).Post("/", adminAPI.CreateWebhook)
					r.Route("/{webhookId}", func(r chi.Router) {
						r.With(middleware.RequirePermission(middleware.PermViewWebhooks)).Get("/", adminAPI.GetWebhook)
						r.With(middleware.RequirePermission(middleware.PermManageWebhooks), middleware.RequireRecentReauthentication).Put("/", adminAPI.UpdateWebhook)
						r.With(middleware.RequirePermission(middleware.PermManageWebhooks), middleware.RequireRecentReauthentication).Delete("/", adminAPI.DeleteWebhook)
						r.With(middleware.RequirePermission(middleware.PermManageWebhooks)).Post("/pause", adminAPI.PauseWebhook)
						r.With(middleware.RequirePermission(middleware.PermManageWebhooks), middleware.RequireRecentReauthentication).Post("/resume", adminAPI.ResumeWebhook)
						r.With(middleware.RequirePermission(middleware.PermRotateWebhookSecrets), middleware.RequireRecentReauthentication).Post("/rotate-secret", adminAPI.RotateWebhookSecret)
						r.With(middleware.RequirePermission(middleware.PermManageWebhooks), middleware.RequireRecentReauthentication).Post("/test", adminAPI.TestWebhook)
						r.With(middleware.RequirePermission(middleware.PermViewWebhooks)).Get("/deliveries", adminAPI.ListWebhookDeliveries)
						r.With(middleware.RequirePermission(middleware.PermViewWebhooks)).Get("/deliveries/{deliveryId}", adminAPI.GetWebhookDelivery)
						r.With(middleware.RequirePermission(middleware.PermReplayWebhooks), middleware.RequireRecentReauthentication).Post("/deliveries/{deliveryId}/replay", adminAPI.ReplayWebhookDelivery)
					})
				})

				r.Route("/content/{typeKey}", func(r chi.Router) {
					r.Get("/stats", middleware.RequirePermission(middleware.PermViewContent)(http.HandlerFunc(adminAPI.GetContentStats)).ServeHTTP)
					r.Get("/", middleware.RequirePermission(middleware.PermViewContent)(http.HandlerFunc(adminAPI.GetContentEntries)).ServeHTTP)
					r.Post("/", middleware.RequirePermission(middleware.PermCreateContent)(http.HandlerFunc(adminAPI.CreateContentEntry)).ServeHTTP)
					r.Route("/{entryId}", func(r chi.Router) {
						r.Get("/", middleware.RequirePermission(middleware.PermViewContent)(http.HandlerFunc(adminAPI.GetContentEntry)).ServeHTTP)
						r.Put("/", middleware.RequirePermission(middleware.PermEditContent)(http.HandlerFunc(adminAPI.UpdateContentEntry)).ServeHTTP)
						r.Delete("/", middleware.RequirePermission(middleware.PermDeleteContent)(http.HandlerFunc(adminAPI.DeleteContentEntry)).ServeHTTP)
						r.Post("/archive", middleware.RequirePermission(middleware.PermArchiveContent)(http.HandlerFunc(adminAPI.ArchiveContentEntry)).ServeHTTP)
						r.Post("/restore", middleware.RequirePermission(middleware.PermArchiveContent)(http.HandlerFunc(adminAPI.RestoreArchivedContentEntry)).ServeHTTP)
						r.Post("/transitions/{transitionKey}", middleware.RequirePermission(middleware.PermEditContent)(http.HandlerFunc(adminAPI.TransitionContentEntry)).ServeHTTP)
						r.Get("/versions", middleware.RequirePermission(middleware.PermViewContent)(http.HandlerFunc(adminAPI.ListContentVersions)).ServeHTTP)
						r.Get("/versions/compare", middleware.RequirePermission(middleware.PermViewContent)(http.HandlerFunc(adminAPI.CompareContentVersions)).ServeHTTP)
						r.Post("/versions/{versionId}/restore", middleware.RequirePermission(middleware.PermEditContent)(http.HandlerFunc(adminAPI.RestoreContentVersion)).ServeHTTP)
						// Copying a translation reads the source entry's draft.
						r.With(middleware.RequirePermission(middleware.PermViewContent), middleware.RequirePermission(middleware.PermCreateContent)).Post("/translations", adminAPI.CreateContentTranslation)
						r.With(middleware.RateLimitPerUser(30, time.Minute)).Post("/preview", middleware.RequirePermission(middleware.PermViewContent)(http.HandlerFunc(adminAPI.CreateContentPreview)).ServeHTTP)
					})
				})

				r.Route("/assets", func(r chi.Router) {
					r.Get("/", middleware.RequirePermission(middleware.PermViewAssets)(http.HandlerFunc(adminAPI.GetAssets)).ServeHTTP)
					r.Post("/", middleware.RequirePermission(middleware.PermUploadAssets)(http.HandlerFunc(adminAPI.UploadAsset)).ServeHTTP)
					r.Delete("/bulk", middleware.RequirePermission(middleware.PermDeleteAssets)(http.HandlerFunc(adminAPI.BulkDeleteAssets)).ServeHTTP)
					r.Put("/bulk/folder", middleware.RequirePermission(middleware.PermUploadAssets)(http.HandlerFunc(adminAPI.BulkMoveAssets)).ServeHTTP)
					r.Get("/stats", middleware.RequirePermission(middleware.PermViewAssets)(http.HandlerFunc(adminAPI.GetAssetStats)).ServeHTTP)
					r.With(middleware.RequirePermission(middleware.PermViewAssets)).Get("/usage", adminAPI.GetAssetUsage)

					r.Get("/folders", middleware.RequirePermission(middleware.PermViewAssets)(http.HandlerFunc(adminAPI.ListFolders)).ServeHTTP)
					r.Post("/folders", middleware.RequirePermission(middleware.PermUploadAssets)(http.HandlerFunc(adminAPI.CreateFolder)).ServeHTTP)
					r.Put("/folders/{id}", middleware.RequirePermission(middleware.PermUploadAssets)(http.HandlerFunc(adminAPI.RenameFolder)).ServeHTTP)
					r.Delete("/folders/{id}", middleware.RequirePermission(middleware.PermDeleteAssets)(http.HandlerFunc(adminAPI.DeleteFolder)).ServeHTTP)

					r.Get("/{id}", middleware.RequirePermission(middleware.PermViewAssets)(http.HandlerFunc(adminAPI.GetAsset)).ServeHTTP)
					r.Put("/{id}", middleware.RequirePermission(middleware.PermUploadAssets)(http.HandlerFunc(adminAPI.UpdateAsset)).ServeHTTP)
					r.Put("/{id}/folder", middleware.RequirePermission(middleware.PermUploadAssets)(http.HandlerFunc(adminAPI.MoveAsset)).ServeHTTP)
					r.Put("/{id}/variants/{name}", middleware.RequirePermission(middleware.PermUploadAssets)(http.HandlerFunc(adminAPI.PutImageVariant)).ServeHTTP)
					r.Delete("/{id}/variants/{name}", middleware.RequirePermission(middleware.PermUploadAssets)(http.HandlerFunc(adminAPI.DeleteImageVariant)).ServeHTTP)
					r.Delete("/{id}", middleware.RequirePermission(middleware.PermDeleteAssets)(http.HandlerFunc(adminAPI.DeleteAsset)).ServeHTTP)
					r.Get("/{id}/translations", middleware.RequirePermission(middleware.PermViewAssets)(http.HandlerFunc(adminAPI.ListAssetTranslations)).ServeHTTP)
					r.Put("/{id}/translations/{locale}", middleware.RequirePermission(middleware.PermUploadAssets)(http.HandlerFunc(adminAPI.PutAssetTranslation)).ServeHTTP)
					r.Delete("/{id}/translations/{locale}", middleware.RequirePermission(middleware.PermUploadAssets)(http.HandlerFunc(adminAPI.DeleteAssetTranslation)).ServeHTTP)
				})

				r.Route("/forms", func(r chi.Router) {
					r.Get("/", middleware.RequirePermission(middleware.PermViewForms)(http.HandlerFunc(adminAPI.GetForms)).ServeHTTP)
					r.Post("/", middleware.RequirePermission(middleware.PermManageForms)(http.HandlerFunc(adminAPI.CreateForm)).ServeHTTP)
					r.Get("/email/options", middleware.RequirePermission(middleware.PermManageForms)(http.HandlerFunc(adminAPI.GetFormEmailOptions)).ServeHTTP)
					r.Post("/email/preview", middleware.RequirePermission(middleware.PermManageForms)(http.HandlerFunc(adminAPI.PreviewFormEmail)).ServeHTTP)
					r.With(middleware.RequirePermission(middleware.PermManageForms), middleware.RateLimitPerUser(10, time.Minute)).Post("/email/test", adminAPI.TestFormEmail)
					r.Get("/{formId}", middleware.RequirePermission(middleware.PermViewForms)(http.HandlerFunc(adminAPI.GetForm)).ServeHTTP)
					r.Put("/{formId}", middleware.RequirePermission(middleware.PermManageForms)(http.HandlerFunc(adminAPI.UpdateForm)).ServeHTTP)
					r.Delete("/{formId}", middleware.RequirePermission(middleware.PermManageForms)(http.HandlerFunc(adminAPI.DeleteForm)).ServeHTTP)
					r.Get("/{formId}/translations", middleware.RequirePermission(middleware.PermViewForms)(http.HandlerFunc(adminAPI.ListFormTranslations)).ServeHTTP)
					r.Put("/{formId}/translations/{locale}", middleware.RequirePermission(middleware.PermManageForms)(http.HandlerFunc(adminAPI.PutFormTranslation)).ServeHTTP)
					r.Delete("/{formId}/translations/{locale}", middleware.RequirePermission(middleware.PermManageForms)(http.HandlerFunc(adminAPI.DeleteFormTranslation)).ServeHTTP)
					r.Get("/{formId}/responses", middleware.RequirePermission(middleware.PermViewForms)(http.HandlerFunc(adminAPI.GetFormResponses)).ServeHTTP)
					r.Get("/{formId}/responses/export", middleware.RequirePermission(middleware.PermManageForms)(http.HandlerFunc(adminAPI.ExportFormResponses)).ServeHTTP)
					r.Get("/{formId}/responses/{responseId}", middleware.RequirePermission(middleware.PermViewForms)(http.HandlerFunc(adminAPI.GetFormResponse)).ServeHTTP)
					r.Delete("/{formId}/responses/{responseId}", middleware.RequirePermission(middleware.PermManageForms)(http.HandlerFunc(adminAPI.DeleteFormResponse)).ServeHTTP)
					r.Put("/{formId}/responses/read", middleware.RequirePermission(middleware.PermViewForms)(http.HandlerFunc(adminAPI.SetFormResponsesRead)).ServeHTTP)
					r.Delete("/{formId}/responses/bulk", middleware.RequirePermission(middleware.PermManageForms)(http.HandlerFunc(adminAPI.BulkDeleteFormResponses)).ServeHTTP)
				})
			})
		})
	})

	r.Get("/health", func(w http.ResponseWriter, _ *http.Request) {
		if services.IsMaintenanceMode() || database.Ping() != nil || database.CheckRuntimeCompatibility() != nil {
			http.Error(w, "not ready", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("OK"))
	})

	return r
}

// pluginRunRequestsPerMinute bounds one plugin run's API calls per API
// replica. Importers batch their writes, so this is far above normal use and
// only stops a runaway plugin from starving the CMS.
const pluginRunRequestsPerMinute = 600

// isAdminUploadRequest identifies the three multipart admin endpoints that
// enforce their own larger limits in their handlers.
func isAdminUploadRequest(r *http.Request) bool {
	path := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/admin/"), "/")
	parts := strings.Split(path, "/")
	// A browser-rendered variant is uploaded as multipart; its handler owns the
	// rendition size limit. JSON variant requests keep the default cap.
	if r.Method == http.MethodPut && len(parts) == 5 && parts[1] == "assets" && parts[3] == "variants" {
		return admin.IsMultipartRequest(r)
	}
	if r.Method != http.MethodPost {
		return false
	}
	if path == "plugins/sidecars/install" {
		return true
	}
	if len(parts) == 3 && parts[0] == "plugins" && parts[2] == "jobs" {
		return true
	}
	return len(parts) == 2 && parts[1] == "assets"
}
