package testsupport

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/config"
	"github.com/walnut-cms/walnutcms/internal/crypto"
	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/deviceproof"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/plugins"
	"github.com/walnut-cms/walnutcms/internal/router"
	"github.com/walnut-cms/walnutcms/internal/services"
)

type TestEnv struct {
	DB         *gorm.DB
	Router     http.Handler
	pluginDir  string
	container  string
	startedVia string
	// The server process holds a LISTEN session that wakes background workers
	// when work is queued; the test process runs the same listener.
	stopNotifications context.CancelFunc
	notificationsDone chan struct{}
}

type TestDeviceKey struct {
	Private    *ecdsa.PrivateKey
	PublicJWK  json.RawMessage
	Thumbprint string
}

type Fixtures struct {
	Site           models.Site
	SecondarySite  models.Site
	SuperAdmin     models.User
	Admin          models.User
	Editor         models.User
	Author         models.User
	Viewer         models.User
	ScopedEditor   models.User
	PendingUser    models.User
	UnverifiedUser models.User
	DisabledUser   models.User
	ArticleType    models.ContentType
	CategoriesTax  models.TaxonomyDefinition
	TagsTax        models.TaxonomyDefinition
	CategoryTerm   models.TaxonomyTerm
	SecondaryTerm  models.TaxonomyTerm
	TagTerm        models.TaxonomyTerm
	ArticleEntry   models.ContentEntry
	ArchivedEntry  models.ContentEntry
	Form           models.Form
	Asset          models.Asset
	APIKey         models.SiteAPIKey
	APIKeySecret   string
}

var (
	envOnce                     sync.Once
	envInst                     *TestEnv
	envErr                      error
	testProofSessions           sync.Map
	testPendingTwoFactorDevices sync.Map
)

type testProofSession struct {
	Device    TestDeviceKey
	SessionID string
}

var ErrDockerUnavailable = errors.New("docker unavailable")

func Setup(tb testing.TB) *TestEnv {
	tb.Helper()

	env, err := SetupMain()
	if err != nil {
		tb.Fatalf("setup test environment: %v", err)
	}

	return env
}

func SetupMain() (*TestEnv, error) {
	envOnce.Do(func() {
		envInst, envErr = newTestEnv()
	})

	return envInst, envErr
}

func (e *TestEnv) Close() error {
	var closeErrors []error

	if manager := plugins.Get(); manager != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		if err := manager.Shutdown(ctx); err != nil {
			closeErrors = append(closeErrors, fmt.Errorf("shut down plugins: %w", err))
		}
		cancel()
	}
	plugins.ResetForTests()

	if e.stopNotifications != nil {
		e.stopNotifications()
		<-e.notificationsDone
		e.stopNotifications = nil
	}

	if e.pluginDir != "" {
		if err := os.RemoveAll(e.pluginDir); err != nil {
			closeErrors = append(closeErrors, fmt.Errorf("remove test plugin directory: %w", err))
		}
		e.pluginDir = ""
	}

	if e.container != "" && e.startedVia == "docker" {
		cmd := exec.Command("docker", "rm", "-f", e.container)
		cmd.Stdout = io.Discard
		cmd.Stderr = io.Discard
		if err := cmd.Run(); err != nil {
			closeErrors = append(closeErrors, fmt.Errorf("remove test database container: %w", err))
		}
		e.container = ""
	}

	return errors.Join(closeErrors...)
}

func (e *TestEnv) Reset(tb testing.TB) {
	tb.Helper()
	testProofSessions.Range(func(key, _ interface{}) bool {
		testProofSessions.Delete(key)
		return true
	})
	services.ResetAnalyticsForTests()

	if err := e.ResetDB(); err != nil {
		tb.Fatalf("reload settings: %v", err)
	}
}

func (e *TestEnv) Seed(tb testing.TB) Fixtures {
	tb.Helper()
	fixtures, err := e.SeedFixtures()
	if err != nil {
		tb.Fatalf("seed fixtures: %v", err)
	}
	return fixtures
}

func (e *TestEnv) ResetDB() error {
	if database.GetDB() != nil {
		e.DB = database.GetDB()
	}

	statements := []string{
		"TRUNCATE TABLE webhook_attempts, webhook_deliveries, webhook_outbox_events, webhook_headers, webhook_event_subscriptions, webhook_endpoints, restore_runs, backup_runs, backup_repositories, plugin_tokens, plugin_runners, import_refs, plugin_configs, plugins, api_cache_policies, api_usage_hourly, site_api_keys, form_responses, forms, content_slug_history, content_version_references, content_version_assets, content_version_terms, content_versions, content_entries, content_type_taxonomies, content_types, taxonomy_terms, taxonomy_definitions, workflow_transitions, workflow_stages, workflow_definitions, asset_variants, asset_folders, assets, device_proof_replays, user_sessions, user_sites, email_outbox_messages, email_verification_tokens, password_reset_tokens, instance_setup_tokens, instance_states, restore_recovery_states, audit_logs, role_permissions, roles, settings, users, sites RESTART IDENTITY CASCADE",
	}

	for _, statement := range statements {
		if err := e.DB.Exec(statement).Error; err != nil {
			return err
		}
	}

	// Roles live outside the fixture seed, so re-seed the system roles to their
	// canonical permission sets after truncation. This also clears any custom
	// roles a previous test created, keeping permission state deterministic.
	if err := middleware.EnsureSystemRoles(e.DB); err != nil {
		return err
	}

	services.FlushSiteLocaleCache()
	services.ResetSettingsForTests()
	if err := services.GetSettings().LoadAll(); err != nil {
		return err
	}
	if cache := middleware.GetCache(); cache != nil {
		cache.Flush()
	}

	plugins.ResetForTests()
	manager, err := plugins.Init(services.GetConfig())
	if err != nil {
		return err
	}

	return manager.StartEnabled(context.Background())
}

// fixturePasswordHash hashes the password every fixture user shares. Hashing is
// slow by design, so the test process does it once.
var fixturePasswordHash = sync.OnceValues(func() (*string, error) {
	var user models.User
	err := user.SetPassword("correct-horse-battery")
	return user.PasswordHash, err
})

func (e *TestEnv) SeedFixtures() (Fixtures, error) {
	create := func(value interface{}) error {
		return e.DB.Create(value).Error
	}

	execQuery := func(query string, args ...interface{}) error {
		return e.DB.Exec(query, args...).Error
	}

	createSetting := func(key string, value interface{}) error {
		return create(&models.Setting{
			Key:   key,
			Value: models.JSONValue{Data: value},
		})
	}

	createUser := func(id, email, name, role string, verified, approved, active bool) (models.User, error) {
		user := models.User{
			ID:         id,
			Email:      email,
			Name:       name,
			Role:       role,
			IsVerified: verified,
			IsApproved: approved,
			IsActive:   active,
		}
		var err error
		if user.PasswordHash, err = fixturePasswordHash(); err != nil {
			return models.User{}, err
		}
		if err := create(&user); err != nil {
			return models.User{}, err
		}
		return user, nil
	}

	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	if err := createSetting("registration_enabled", true); err != nil {
		return Fixtures{}, err
	}
	if err := createSetting("require_email_verification", false); err != nil {
		return Fixtures{}, err
	}
	if err := createSetting("require_admin_approval", false); err != nil {
		return Fixtures{}, err
	}
	if err := createSetting("default_user_role", "author"); err != nil {
		return Fixtures{}, err
	}
	if err := createSetting("site_name", "WalnutCMS"); err != nil {
		return Fixtures{}, err
	}
	if err := createSetting("max_upload_size_mb", 50); err != nil {
		return Fixtures{}, err
	}
	if err := createSetting("audit_log_retention_days", 365); err != nil {
		return Fixtures{}, err
	}
	if err := createSetting("restrict_users_to_single_site", false); err != nil {
		return Fixtures{}, err
	}
	if err := createSetting("api_default_mode", "rest"); err != nil {
		return Fixtures{}, err
	}

	services.ResetSettingsForTests()
	if err := services.GetSettings().LoadAll(); err != nil {
		return Fixtures{}, err
	}

	fixtures := Fixtures{
		Site: models.Site{
			ID:              "site-1",
			Name:            "Primary Site",
			Domain:          "primary.example.com",
			Description:     "Primary site",
			APIAccessMode:   string(models.APIAccessKeyRequired),
			StorageProvider: "r2",
			R2Bucket:        "bucket-1",
			R2AccessKey:     "access",
			R2SecretKey:     "secret",
			R2Endpoint:      "https://r2.example.com",
			R2PublicURL:     "https://cdn.example.com",
			IsActive:        true,
			CreatedAt:       now,
		},
		SecondarySite: models.Site{
			ID:              "site-2",
			Name:            "Secondary Site",
			Domain:          "secondary.example.com",
			Description:     "Secondary site",
			APIAccessMode:   string(models.APIAccessPublic),
			StorageProvider: "s3",
			S3Bucket:        "bucket-2",
			S3AccessKey:     "access",
			S3SecretKey:     "secret",
			S3Region:        "us-east-1",
			S3Endpoint:      "https://s3.example.com",
			IsActive:        true,
			CreatedAt:       now,
		},
	}

	if err := create(&fixtures.Site); err != nil {
		return Fixtures{}, err
	}
	if err := create(&fixtures.SecondarySite); err != nil {
		return Fixtures{}, err
	}
	if err := create(&models.APICachePolicy{
		Name:                        "Global default",
		Method:                      "*",
		PathPattern:                 "*",
		CacheEnabled:                true,
		BrowserMaxAgeSeconds:        60,
		SharedMaxAgeSeconds:         3600,
		StaleWhileRevalidateSeconds: 600,
		ServerTTLSeconds:            3600,
	}); err != nil {
		return Fixtures{}, err
	}

	var err error
	fixtures.SuperAdmin, err = createUser("11111111-1111-1111-1111-111111111111", "super@example.com", "Super Admin", string(models.RoleSuperAdmin), true, true, true)
	if err != nil {
		return Fixtures{}, err
	}
	fixtures.Admin, err = createUser("22222222-2222-2222-2222-222222222222", "admin@example.com", "Admin", string(models.RoleAdmin), true, true, true)
	if err != nil {
		return Fixtures{}, err
	}
	fixtures.Editor, err = createUser("33333333-3333-3333-3333-333333333333", "editor@example.com", "Editor", string(models.RoleEditor), true, true, true)
	if err != nil {
		return Fixtures{}, err
	}
	fixtures.Author, err = createUser("44444444-4444-4444-4444-444444444444", "author@example.com", "Author", string(models.RoleAuthor), true, true, true)
	if err != nil {
		return Fixtures{}, err
	}
	fixtures.Viewer, err = createUser("55555555-5555-5555-5555-555555555555", "viewer@example.com", "Viewer", string(models.RoleViewer), true, true, true)
	if err != nil {
		return Fixtures{}, err
	}
	fixtures.ScopedEditor, err = createUser("66666666-6666-6666-6666-666666666666", "scoped@example.com", "Scoped", string(models.RoleViewer), true, true, true)
	if err != nil {
		return Fixtures{}, err
	}
	fixtures.PendingUser, err = createUser("77777777-7777-7777-7777-777777777777", "pending@example.com", "Pending", string(models.RoleAuthor), true, false, true)
	if err != nil {
		return Fixtures{}, err
	}
	fixtures.UnverifiedUser, err = createUser("88888888-8888-8888-8888-888888888888", "unverified@example.com", "Unverified", string(models.RoleAuthor), false, true, true)
	if err != nil {
		return Fixtures{}, err
	}
	fixtures.DisabledUser, err = createUser("99999999-9999-9999-9999-999999999999", "disabled@example.com", "Disabled", string(models.RoleAuthor), true, true, false)
	if err != nil {
		return Fixtures{}, err
	}

	if err := create(&models.UserSite{UserID: fixtures.Admin.ID, SiteID: fixtures.Site.ID, Role: string(models.RoleAdmin), CreatedAt: now}); err != nil {
		return Fixtures{}, err
	}
	if err := create(&models.UserSite{UserID: fixtures.Editor.ID, SiteID: fixtures.Site.ID, Role: string(models.RoleEditor), CreatedAt: now}); err != nil {
		return Fixtures{}, err
	}
	if err := create(&models.UserSite{UserID: fixtures.Author.ID, SiteID: fixtures.Site.ID, Role: string(models.RoleAuthor), CreatedAt: now}); err != nil {
		return Fixtures{}, err
	}
	if err := create(&models.UserSite{UserID: fixtures.Viewer.ID, SiteID: fixtures.Site.ID, Role: string(models.RoleViewer), CreatedAt: now}); err != nil {
		return Fixtures{}, err
	}
	if err := create(&models.UserSite{UserID: fixtures.ScopedEditor.ID, SiteID: fixtures.Site.ID, Role: string(models.RoleEditor), CreatedAt: now}); err != nil {
		return Fixtures{}, err
	}
	if err := create(&models.UserSite{UserID: fixtures.Author.ID, SiteID: fixtures.SecondarySite.ID, Role: string(models.RoleAuthor), CreatedAt: now}); err != nil {
		return Fixtures{}, err
	}

	fixtures.Asset = models.Asset{
		ID:         uuid.MustParse("12121212-1212-1212-1212-121212121212"),
		SiteID:     fixtures.Site.ID,
		Filename:   "hero.png",
		StorageKey: "uploads/hero.png",
		URL:        "https://cdn.example.com/hero.png",
		MimeType:   "image/png",
		SizeBytes:  1024,
		AltText:    "Hero",
		UploadedBy: fixtures.Admin.Email,
		UploaderID: &fixtures.Admin.ID,
		CreatedAt:  now,
	}
	if err := create(&fixtures.Asset); err != nil {
		return Fixtures{}, err
	}

	contentService := services.NewContentService(e.DB)
	if err := contentService.BootstrapSiteDefaults(fixtures.Site.ID); err != nil {
		return Fixtures{}, err
	}
	if err := contentService.BootstrapSiteDefaults(fixtures.SecondarySite.ID); err != nil {
		return Fixtures{}, err
	}

	articleType, err := contentService.GetContentType(fixtures.Site.ID, "article")
	if err != nil {
		return Fixtures{}, err
	}
	fixtures.ArticleType = *articleType

	categoriesTaxonomy, err := contentService.GetTaxonomy(fixtures.Site.ID, "categories")
	if err != nil {
		return Fixtures{}, err
	}
	fixtures.CategoriesTax = *categoriesTaxonomy

	tagsTaxonomy, err := contentService.GetTaxonomy(fixtures.Site.ID, "tags")
	if err != nil {
		return Fixtures{}, err
	}
	fixtures.TagsTax = *tagsTaxonomy

	categoryTerm, err := contentService.CreateTerm(fixtures.Site.ID, "categories", services.TaxonomyTermInput{
		Name:        "News",
		Slug:        "news",
		Description: "News",
	})
	if err != nil {
		return Fixtures{}, err
	}
	fixtures.CategoryTerm = *categoryTerm

	secondaryTerm, err := contentService.CreateTerm(fixtures.Site.ID, "categories", services.TaxonomyTermInput{
		Name:        "Updates",
		Slug:        "updates",
		Description: "Updates",
	})
	if err != nil {
		return Fixtures{}, err
	}
	fixtures.SecondaryTerm = *secondaryTerm

	tagTerm, err := contentService.CreateTerm(fixtures.Site.ID, "tags", services.TaxonomyTermInput{
		Name: "Launch",
		Slug: "launch",
	})
	if err != nil {
		return Fixtures{}, err
	}
	fixtures.TagTerm = *tagTerm

	articleDetail, err := contentService.CreateContentEntry(fixtures.Site.ID, "article", fixtures.Author.ID, services.ContentEntryInput{
		Slug: new("hello-world"),
		Document: models.JSONMap{
			"title":            "Hello World",
			"excerpt":          "First article",
			"content":          models.JSONMap{"type": "doc", "content": []interface{}{models.JSONMap{"type": "paragraph"}}},
			"featured_image":   fixtures.Asset.ID.String(),
			"meta_description": "Hello world description",
		},
		TaxonomyTermIDs: map[string][]string{
			"categories": {fixtures.CategoryTerm.ID.String(), fixtures.SecondaryTerm.ID.String()},
			"tags":       {fixtures.TagTerm.ID.String()},
		},
	})
	if err != nil {
		return Fixtures{}, err
	}

	publishedDetail, err := contentService.TransitionContentEntry(
		fixtures.Site.ID,
		"article",
		articleDetail.Entry.ID.String(),
		"publish_from_draft",
		fixtures.Editor.ID,
		string(models.RoleEditor),
		true,
		articleDetail.DraftVersion.ID.String(),
		nil,
	)
	if err != nil {
		return Fixtures{}, err
	}
	fixtures.ArticleEntry = publishedDetail.Entry

	archivedDetail, err := contentService.CreateContentEntry(fixtures.Site.ID, "article", fixtures.Author.ID, services.ContentEntryInput{
		Slug: new("old-story"),
		Document: models.JSONMap{
			"title":   "Old Story",
			"content": models.JSONMap{"type": "doc", "content": []interface{}{models.JSONMap{"type": "paragraph"}}},
		},
		TaxonomyTermIDs: map[string][]string{},
	})
	if err != nil {
		return Fixtures{}, err
	}
	if err := contentService.ArchiveContentEntry(fixtures.Site.ID, "article", archivedDetail.Entry.ID.String()); err != nil {
		return Fixtures{}, err
	}
	if err := e.DB.Preload("ContentType").First(&fixtures.ArchivedEntry, "id = ?", archivedDetail.Entry.ID).Error; err != nil {
		return Fixtures{}, err
	}

	fixtures.Form = models.Form{
		ID:          uuid.MustParse("ffffffff-ffff-ffff-ffff-ffffffffffff"),
		SiteID:      fixtures.Site.ID,
		Name:        "Contact",
		Slug:        "contact",
		Description: "Contact form",
		IsActive:    true,
		Schema: map[string]interface{}{"fields": []interface{}{
			map[string]interface{}{"key": "name", "label": "Name", "type": "text", "required": true},
			map[string]interface{}{"key": "email", "label": "Email", "type": "email", "required": true},
			map[string]interface{}{"key": "message", "label": "Message", "type": "textarea"},
		}},
		Settings:  map[string]interface{}{"honeypot_field": "website"},
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := execQuery(
		"INSERT INTO forms (id, site_id, name, slug, description, is_active, schema, settings, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?::jsonb, ?::jsonb, ?, ?)",
		fixtures.Form.ID,
		fixtures.Form.SiteID,
		fixtures.Form.Name,
		fixtures.Form.Slug,
		fixtures.Form.Description,
		fixtures.Form.IsActive,
		`{"fields":[{"key":"name","label":"Name","type":"text","required":true},{"key":"email","label":"Email","type":"email","required":true},{"key":"message","label":"Message","type":"textarea"}]}`,
		`{"honeypot_field":"website"}`,
		fixtures.Form.CreatedAt,
		fixtures.Form.UpdatedAt,
	); err != nil {
		return Fixtures{}, err
	}

	fullKey, keyPrefix, keyHash, err := models.GenerateAPIKey()
	if err != nil {
		return Fixtures{}, err
	}
	fixtures.APIKey = models.SiteAPIKey{
		SiteID:    fixtures.Site.ID,
		Name:      "Primary key",
		KeyPrefix: keyPrefix,
		KeyHash:   keyHash,
		CreatedBy: &fixtures.Admin.ID,
		CreatedAt: now,
	}
	if err := create(&fixtures.APIKey); err != nil {
		return Fixtures{}, err
	}
	fixtures.APIKeySecret = fullKey

	return fixtures, nil
}

func (e *TestEnv) Request(tb testing.TB, method, path string, body interface{}, user *models.User) *httptest.ResponseRecorder {
	tb.Helper()

	var reader io.Reader
	var bootstrapDevice *TestDeviceKey
	if user == nil && method == http.MethodPost &&
		(path == "/api/auth/login" || path == "/api/auth/register") {
		if encoded, device, ok := authBootstrapPayload(tb, body); ok {
			reader = bytes.NewReader(encoded)
			bootstrapDevice = &device
		}
	}
	if user == nil && method == http.MethodPost && path == "/api/auth/two-factor/verify" {
		encoded, err := json.Marshal(body)
		if err != nil {
			tb.Fatalf("marshal two-factor request: %v", err)
		}
		var payload struct {
			ChallengeToken string `json:"challenge_token"`
		}
		if json.Unmarshal(encoded, &payload) == nil {
			if stored, ok := testPendingTwoFactorDevices.Load(payload.ChallengeToken); ok {
				device := stored.(TestDeviceKey)
				bootstrapDevice = &device
			}
		}
	}
	switch payload := body.(type) {
	case nil:
	case io.Reader:
		if reader == nil {
			reader = payload
		}
	default:
		if reader == nil {
			data, err := json.Marshal(payload)
			if err != nil {
				tb.Fatalf("marshal request body: %v", err)
			}
			reader = bytes.NewReader(data)
		}
	}

	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Content-Type", "application/json")
	if user != nil {
		addTestSessionCookies(tb, req, user)
	}

	rr := httptest.NewRecorder()
	e.Router.ServeHTTP(rr, req)
	AssertOpenAPIResponse(tb, req, rr)
	if bootstrapDevice != nil {
		captureBootstrapSession(rr, *bootstrapDevice)
	}
	return rr
}

func (e *TestEnv) MultipartRequest(tb testing.TB, method, path, fieldName, fileName, contentType string, content []byte, values map[string]string, user *models.User) *httptest.ResponseRecorder {
	tb.Helper()
	return e.MultipartFilesRequest(tb, method, path, []MultipartFile{{Field: fieldName, Name: fileName, Content: content}}, values, user)
}

type MultipartFile struct {
	Field   string
	Name    string
	Content []byte
}

// MultipartFilesRequest sends a multipart request with several file parts,
// such as an upload carrying its browser-rendered thumbnail.
func (e *TestEnv) MultipartFilesRequest(tb testing.TB, method, path string, files []MultipartFile, values map[string]string, user *models.User) *httptest.ResponseRecorder {
	tb.Helper()

	body := &bytes.Buffer{}
	writer := multipartWriter(tb, body, files, values)
	req := httptest.NewRequest(method, path, body)
	req.Header.Set("Content-Type", writer)

	if user != nil {
		addTestSessionCookies(tb, req, user)
	}

	rr := httptest.NewRecorder()
	e.Router.ServeHTTP(rr, req)
	AssertOpenAPIResponse(tb, req, rr)
	return rr
}

func DecodeJSON(tb testing.TB, rr *httptest.ResponseRecorder, target interface{}) {
	tb.Helper()
	payload := rr.Body.Bytes()
	targetType := reflect.TypeOf(target)
	expectsEnvelope := false
	if targetType != nil && targetType.Kind() == reflect.Pointer {
		elementType := targetType.Elem()
		if elementType.Kind() == reflect.Struct {
			for i := 0; i < elementType.NumField(); i++ {
				if elementType.Field(i).Tag.Get("json") == "data" {
					expectsEnvelope = true
					break
				}
			}
		}
	}
	if !expectsEnvelope {
		var envelope struct {
			Data json.RawMessage `json:"data"`
		}
		if json.Unmarshal(payload, &envelope) == nil && len(envelope.Data) > 0 {
			payload = envelope.Data
		}
	}
	if err := json.Unmarshal(payload, target); err != nil {
		tb.Fatalf("decode response: %v\nbody: %s", err, rr.Body.String())
	}
}

func addTestSessionCookies(tb testing.TB, req *http.Request, user *models.User) {
	tb.Helper()
	device := NewTestDeviceKey(tb)
	session, err := services.CreateUserSessionWithDB(database.GetDB(),
		user.ID,
		string(device.PublicJWK),
		device.Thumbprint,
		"test browser",
		"192.0.2.1",
	)
	if err != nil {
		tb.Fatalf("create test session: %v", err)
	}
	token, err := middleware.GenerateToken(user, session)
	if err != nil {
		tb.Fatalf("generate token: %v", err)
	}
	req.AddCookie(&http.Cookie{Name: middleware.AuthCookieName, Value: token, Path: "/"})
	AddDeviceProof(tb, req, device, session.ID, "")
}

func NewTestDeviceKey(tb testing.TB) TestDeviceKey {
	tb.Helper()
	privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		tb.Fatalf("generate test device key: %v", err)
	}
	point, err := privateKey.PublicKey.Bytes()
	if err != nil {
		tb.Fatalf("encode test device key: %v", err)
	}
	x, y := point[1:33], point[33:]
	raw, err := json.Marshal(map[string]string{
		"kty": "EC",
		"crv": "P-256",
		"x":   base64.RawURLEncoding.EncodeToString(x),
		"y":   base64.RawURLEncoding.EncodeToString(y),
	})
	if err != nil {
		tb.Fatalf("marshal test device key: %v", err)
	}
	_, _, thumbprint, err := deviceproof.ParsePublicJWK(raw)
	if err != nil {
		tb.Fatalf("parse test device key: %v", err)
	}
	return TestDeviceKey{
		Private:    privateKey,
		PublicJWK:  raw,
		Thumbprint: thumbprint,
	}
}

func AddDeviceProof(
	tb testing.TB,
	req *http.Request,
	device TestDeviceKey,
	sessionID string,
	accessToken string,
) {
	tb.Helper()
	now := time.Now()
	claims := jwt.MapClaims{
		"sid": sessionID,
		"jti": uuid.NewString(),
		"iat": now.Unix(),
		"m":   strings.ToUpper(req.Method),
		"u":   requestTarget(req),
	}
	if accessToken != "" {
		sum := sha256.Sum256([]byte(accessToken))
		claims["ath"] = base64.RawURLEncoding.EncodeToString(sum[:])
	}
	proof := jwt.NewWithClaims(jwt.SigningMethodES256, claims)
	proof.Header["typ"] = "cms-device-proof+jwt"
	proof.Header["kid"] = device.Thumbprint
	signed, err := proof.SignedString(device.Private)
	if err != nil {
		tb.Fatalf("sign test device proof: %v", err)
	}
	req.Header.Set(middleware.DeviceProofHeaderName, signed)
}

func AddStoredDeviceProof(tb testing.TB, req *http.Request, cookies ...*http.Cookie) {
	tb.Helper()
	for _, cookie := range cookies {
		if cookie == nil || cookie.Name != middleware.AuthCookieName {
			continue
		}
		value, ok := testProofSessions.Load(cookie.Value)
		if !ok {
			tb.Fatalf("no test device key registered for authentication cookie")
		}
		session := value.(testProofSession)
		AddDeviceProof(tb, req, session.Device, session.SessionID, "")
		return
	}
}

func CaptureRotatedAuthCookie(tb testing.TB, req *http.Request, rr *httptest.ResponseRecorder) {
	tb.Helper()
	var currentToken string
	if cookie, err := req.Cookie(middleware.AuthCookieName); err == nil {
		currentToken = cookie.Value
	}
	current, ok := testProofSessions.Load(currentToken)
	if !ok {
		return
	}
	for _, cookie := range rr.Result().Cookies() {
		if cookie.Name == middleware.AuthCookieName && cookie.Value != "" && cookie.MaxAge >= 0 {
			testProofSessions.Store(cookie.Value, current)
		}
	}
}

func authBootstrapPayload(tb testing.TB, body interface{}) ([]byte, TestDeviceKey, bool) {
	tb.Helper()
	if body == nil {
		return nil, TestDeviceKey{}, false
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		tb.Fatalf("marshal auth bootstrap request: %v", err)
	}
	var payload map[string]interface{}
	if json.Unmarshal(encoded, &payload) != nil {
		return nil, TestDeviceKey{}, false
	}
	device := NewTestDeviceKey(tb)
	var publicKey interface{}
	if err := json.Unmarshal(device.PublicJWK, &publicKey); err != nil {
		tb.Fatalf("decode test public key: %v", err)
	}
	payload["device_public_key"] = publicKey
	payload["device_name"] = "integration test browser"
	encoded, err = json.Marshal(payload)
	if err != nil {
		tb.Fatalf("marshal auth bootstrap request: %v", err)
	}
	return encoded, device, true
}

func captureBootstrapSession(rr *httptest.ResponseRecorder, device TestDeviceKey) {
	var payload struct {
		Data struct {
			ChallengeToken string `json:"challenge_token"`
			Session        struct {
				ID string `json:"id"`
			} `json:"session"`
		} `json:"data"`
	}
	if json.Unmarshal(rr.Body.Bytes(), &payload) != nil {
		return
	}
	if payload.Data.ChallengeToken != "" {
		testPendingTwoFactorDevices.Store(payload.Data.ChallengeToken, device)
		return
	}
	if payload.Data.Session.ID == "" {
		return
	}
	for _, cookie := range rr.Result().Cookies() {
		if cookie.Name == middleware.AuthCookieName && cookie.Value != "" {
			testProofSessions.Store(cookie.Value, testProofSession{
				Device:    device,
				SessionID: payload.Data.Session.ID,
			})
		}
	}
}

func requestTarget(req *http.Request) string {
	target := req.URL.EscapedPath()
	if req.URL.RawQuery != "" {
		target += "?" + req.URL.RawQuery
	}
	return target
}

func SetSetting(tb testing.TB, key string, value interface{}) {
	tb.Helper()
	setting := models.Setting{Key: key, Value: models.JSONValue{Data: value}}
	if err := database.GetDB().Save(&setting).Error; err != nil {
		tb.Fatalf("set setting %s: %v", key, err)
	}
	services.ResetSettingsForTests()
	if err := services.GetSettings().LoadAll(); err != nil {
		tb.Fatalf("reload settings: %v", err)
	}
}

func getenvDefault(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func newTestEnv() (*TestEnv, error) {
	rootDir, err := findProjectRoot()
	if err != nil {
		return nil, err
	}

	databaseURL := os.Getenv("TEST_DATABASE_URL")
	startedVia := ""
	containerID := ""
	if databaseURL == "" {
		containerID, databaseURL, err = startDockerPostgres()
		if err != nil {
			return nil, err
		}
		startedVia = "docker"
	}

	if err := database.Connect(databaseURL); err != nil {
		return nil, err
	}

	if err := os.Chdir(rootDir); err != nil {
		return nil, err
	}

	if err := database.RunMigrations(databaseURL); err != nil {
		return nil, err
	}

	services.ResetConfigForTests()
	services.ResetSettingsForTests()
	plugins.ResetForTests()
	pluginDir, err := os.MkdirTemp("", "walnutcms-test-plugins-*")
	if err != nil {
		return nil, fmt.Errorf("create test plugin directory: %w", err)
	}
	cfg := &config.Config{
		Port:        "8080",
		Env:         "test",
		DatabaseURL: databaseURL,
		JWTSecret:   "test-secret-key-at-least-32-characters",
		// Honor APP_ENCRYPTION_KEY when set so that out-of-process consumers (the
		// e2e_seed script seeds with this key while cmd/server reads it via
		// config.Load) agree on the key used to encrypt site credentials.
		AppEncryptionKey:     getenvDefault("APP_ENCRYPTION_KEY", "test-encryption-key-at-least-32-characters"),
		AppURL:               "http://127.0.0.1:5173",
		PluginDir:            pluginDir,
		PluginRunnerMode:     config.PluginRunnerExternal,
		PluginRunnerSecret:   "test-plugin-runner-secret-0123456789abcdef",
		PluginRunnerDir:      filepath.Join(pluginDir, ".runner"),
		PluginRunnerMemoryMB: 256,
		PluginRunnerMaxRuns:  2,
		PluginRunnerDiskMB:   1024,
	}
	crypto.Init(cfg.AppEncryptionKey)
	services.InitConfig(cfg)
	if _, err := plugins.Init(cfg); err != nil {
		_ = os.RemoveAll(pluginDir)
		return nil, err
	}
	middleware.InitJWT(cfg.JWTSecret)
	middleware.SetRateLimitingForTests(false)
	cache := middleware.NewCacheMiddleware()

	notificationsCtx, stopNotifications := context.WithCancel(context.Background())
	notificationsDone := make(chan struct{})
	go func() {
		defer close(notificationsDone)
		database.RunNotificationListener(notificationsCtx)
	}()

	return &TestEnv{
		DB:                database.GetDB(),
		Router:            router.New(database.GetDB(), cache),
		pluginDir:         pluginDir,
		container:         containerID,
		startedVia:        startedVia,
		stopNotifications: stopNotifications,
		notificationsDone: notificationsDone,
	}, nil
}

func findProjectRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}

	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}

		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("project root not found")
		}
		dir = parent
	}
}

func startDockerPostgres() (string, string, error) {
	if _, err := exec.LookPath("docker"); err != nil {
		return "", "", fmt.Errorf("%w: docker is required for backend tests or set TEST_DATABASE_URL: %v", ErrDockerUnavailable, err)
	}

	info := exec.Command("docker", "info")
	if output, err := info.CombinedOutput(); err != nil {
		return "", "", fmt.Errorf("%w: docker daemon is not reachable; set TEST_DATABASE_URL or start Docker: %v: %s", ErrDockerUnavailable, err, strings.TrimSpace(string(output)))
	}

	container := fmt.Sprintf("cms-test-postgres-%d", time.Now().UnixNano())
	port, err := freePort()
	if err != nil {
		return "", "", err
	}

	run := exec.Command(
		"docker",
		"run",
		"--name", container,
		"-e", "POSTGRES_USER=postgres",
		"-e", "POSTGRES_PASSWORD=postgres",
		"-e", "POSTGRES_DB=cms_test",
		"-p", port+":5432",
		"-d",
		"postgres:17-alpine",
	)
	output, err := run.CombinedOutput()
	if err != nil {
		_ = exec.Command("docker", "rm", "-f", container).Run()
		return "", "", fmt.Errorf("start postgres container: %w: %s", err, strings.TrimSpace(string(output)))
	}

	databaseURL := "postgres://postgres:postgres@localhost:" + port + "/cms_test?sslmode=disable"
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if err := database.Connect(databaseURL); err == nil {
			return container, databaseURL, nil
		}
		time.Sleep(1 * time.Second)
	}

	return "", "", errors.New("postgres container did not become ready in time")
}

func freePort() (string, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	defer listener.Close()

	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		return "", err
	}

	return port, nil
}

func multipartWriter(tb testing.TB, body *bytes.Buffer, files []MultipartFile, values map[string]string) string {
	tb.Helper()

	writer := multipart.NewWriter(body)
	for _, file := range files {
		part, err := writer.CreateFormFile(file.Field, file.Name)
		if err != nil {
			tb.Fatalf("create form file: %v", err)
		}
		if _, err := part.Write(file.Content); err != nil {
			tb.Fatalf("write form file: %v", err)
		}
	}

	for key, value := range values {
		if err := writer.WriteField(key, value); err != nil {
			tb.Fatalf("write form field: %v", err)
		}
	}

	if err := writer.Close(); err != nil {
		tb.Fatalf("close multipart writer: %v", err)
	}

	return writer.FormDataContentType()
}
