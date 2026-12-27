package config

import (
	"net/netip"
	"os"
	"path/filepath"
	"testing"

	"github.com/openpost/backend/internal/platform"
	"github.com/openpost/backend/internal/productbrand"
	"github.com/stretchr/testify/require"
)

func TestMain(m *testing.M) {
	for _, key := range configTestEnvKeys {
		_ = os.Unsetenv(key)
		_ = os.Unsetenv(key + "_FILE")
	}
	os.Exit(m.Run())
}

var configTestEnvKeys = []string{
	"OPENPOST_APP_URL",
	"OPENPOST_FRONTEND_URL",
	"OPENPOST_PUBLIC_URL",
	"OPENPOST_PROXY_AUTH_SECRET",
	"OPENPOST_PROXY_AUTH_WORKSPACE_NAME",
	"OPENPOST_OAUTH_DYNAMIC_REGISTRATION_ENABLED",
	"OPENPOST_MCP_MODE",
	"OPENPOST_EDITION",
	"OPENPOST_APP_E2E_HOSTED_SIGNUP",
	"OPENPOST_APP_E2E_DELIVERY_PROJECTION",
	"OPENPOST_DATABASE_PATH",
	"OPENPOST_DB_PATH",
	"OPENPOST_DATABASE_URL",
	"OPENPOST_DATABASE_MAX_CONNECTIONS",
	"DATABASE_URL",
	"OPENPOST_JWT_SECRET",
	"JWT_SECRET",
	"OPENPOST_ENCRYPTION_KEY",
	"ENCRYPTION_KEY",
	"OPENPOST_ENCRYPTION_KEY_ID",
	"OPENPOST_ENCRYPTION_PREVIOUS_KEYS",
	"OPENPOST_MEDIA_SIGNING_KEY",
	"OPENPOST_DISABLE_REGISTRATIONS",
	"OPENPOST_PUBLIC_PROFILES_ENABLED",
	"OPENPOST_LEGAL_ACCEPTANCE_REQUIRED",
	"OPENPOST_TERMS_URL",
	"OPENPOST_PRIVACY_URL",
	"OPENPOST_TERMS_VERSION",
	"OPENPOST_PRIVACY_VERSION",
	"OPENPOST_SUPPORT_EMAIL",
	"OPENROUTER_API_KEY",
	"OPENPOST_AI_API_KEY",
	"OPENPOST_AI_BASE_URL",
	"OPENPOST_CONTENT_AI_PROVIDER",
	"OPENPOST_CONTENT_AI_REQUIRE_ZDR",
	"OPENPOST_DECISION_AI_ENABLED",
	"OPENPOST_DECISION_MODEL",
	"OPENPOST_DECISION_AI_PROVIDER",
	"OPENPOST_DECISION_AI_REQUIRE_ZDR",
	"OPENPOST_IMAGE_CAPTION_MODEL",
	"OPENPOST_IMAGE_CAPTION_PROVIDER",
	"OPENPOST_IMAGE_CAPTION_REQUIRE_ZDR",
	"OPENPOST_TEXT_GENERATION_MODEL",
	"OPENPOST_EDITOR_AGENT_MODEL",
	"OPENPOST_WORKFLOW_DECISION_MODEL",
	"OPENPOST_MEME_GENERATOR_ENABLED",
	"OPENPOST_MEME_GENERATION_MODEL",
	"OPENPOST_IMAGE_EDITOR_ENABLED",
	"OPENPOST_IMAGE_EDITOR_MODEL_BASE_URL",
	"OPENPOST_STUDIO_ENABLED",
	"OPENPOST_STUDIO_MODEL_BASE_URL",
	"OPENPOST_STOCK_MEDIA_ENABLED",
	"OPENPOST_PEXELS_API_KEY",
	"OPENPOST_ZERNIO_API_KEY", "OPENPOST_ZERNIO_WORKSPACE_ID",
	"OPENPOST_UNSPLASH_ACCESS_KEY",
	"OPENPOST_PIXABAY_API_KEY",
	"OPENPOST_FEEDBACK_ENABLED",
	"OPENPOST_FEEDBACK_DESTINATION_URL",
	"OPENPOST_FEEDBACK_RECIPIENT",
	"OPENPOST_FEEDBACK_SUPPORT_URL",
	"OPENPOST_DISCORD_PRESENCE_STREAM_URL",
	"OPENPOST_TELEMETRY_ENABLED",
	"OPENPOST_POSTHOG_PROJECT_TOKEN",
	"OPENPOST_POSTHOG_API_HOST",
	"OPENPOST_POSTHOG_BROWSER_HOST",
	"OPENPOST_POSTHOG_UI_HOST",
	"OPENPOST_TELEMETRY_ENVIRONMENT",
	"OPENPOST_UPDATE_CHECK_ENABLED",
	"OPENPOST_OIDC_ISSUER",
	"OPENPOST_OIDC_CLIENT_ID",
	"OPENPOST_OIDC_CLIENT_SECRET",
	"OPENPOST_OIDC_NAME",
	"OPENPOST_OIDC_SCOPES",
	"OPENPOST_OIDC_JIT_ENABLED",
	"OPENPOST_OIDC_BOOTSTRAP_ALLOWLIST",
	"OPENPOST_SSO_BREAK_GLASS_EMAILS",
	"OPENPOST_OIDC_NATIVE_CALLBACK_URL",
	"OPENPOST_AUTH_GOOGLE_CLIENT_ID",
	"OPENPOST_AUTH_GOOGLE_CLIENT_SECRET",
	"OPENPOST_AUTH_APPLE_TEAM_ID",
	"OPENPOST_AUTH_APPLE_KEY_ID",
	"OPENPOST_AUTH_APPLE_PRIVATE_KEY",
	"OPENPOST_AUTH_APPLE_SERVICES_ID",
	"OPENPOST_AUTH_APPLE_APP_ID",
	"OPENPOST_PUSH_FCM_SERVICE_ACCOUNT",
	"OPENPOST_APP_IOS_MIN_VERSION",
	"OPENPOST_APP_IOS_LATEST_VERSION",
	"OPENPOST_APP_ANDROID_MIN_VERSION",
	"OPENPOST_APP_ANDROID_LATEST_VERSION",
	"OPENPOST_EMAIL_VERIFICATION_REQUIRED",
	"OPENPOST_EMAIL_PROVIDER",
	"OPENPOST_EMAIL_FROM",
	"OPENPOST_RESEND_API_KEY",
	"OPENPOST_CLOUDFLARE_EMAIL_ACCOUNT_ID",
	"OPENPOST_CLOUDFLARE_EMAIL_API_TOKEN",
	"OPENPOST_SMTP_HOST",
	"OPENPOST_SMTP_PORT",
	"OPENPOST_SMTP_USERNAME",
	"OPENPOST_SMTP_PASSWORD",
	"OPENPOST_SMTP_FROM",
	"OPENPOST_SMTP_TLS_MODE",
	"OPENPOST_SMTP_SERVER_NAME",
	"OPENPOST_EXTRA_CORS_ORIGINS",
	"OPENPOST_CORS_EXTRA_ORIGINS",
	"OPENPOST_TRUSTED_PROXY_CIDRS",
	"OPENPOST_ALLOWED_PRIVATE_CIDRS",
	"OPENPOST_WORKFLOWS_AI_ENABLED",
	"OPENPOST_WORKFLOWS_AI_MONTHLY_CALL_LIMIT",
	"X_CLIENT_ID",
	"TWITTER_CLIENT_ID",
	"X_CLIENT_SECRET",
	"TWITTER_CLIENT_SECRET",
	"X_OAUTH2_CLIENT_ID",
	"X_OAUTH2_CLIENT_SECRET",
	"X_REDIRECT_URI",
	"TWITTER_REDIRECT_URI",
	"OPENPOST_X_MONTHLY_BUDGET_MICROUSD",
	"OPENPOST_X_POST_CREATE_COST_MICROUSD",
	"OPENPOST_X_POST_CREATE_WITH_URL_COST_MICROUSD",
	"OPENPOST_PROVIDER_USAGE_RETENTION_DAYS",
	"MASTODON_REDIRECT_URI",
	"MASTODON_SERVERS",
	"LINKEDIN_CLIENT_ID",
	"LINKEDIN_CLIENT_SECRET",
	"LINKEDIN_REDIRECT_URI",
	"OPENPOST_LINKEDIN_AUTH_MODE",
	"LINKEDIN_DISABLE_THREAD_REPLIES",
	"OPENPOST_DISABLE_LINKEDIN_THREAD_REPLIES",
	"OPENPOST_LINKEDIN_ORGANIZATIONS_ENABLED",
	"OPENPOST_DISABLE_TIKTOK_DISPLAY_API",
	"OPENPOST_DISABLE_TIKTOK_DIRECT_POST",
	"OPENPOST_DISABLE_TIKTOK_INBOX_UPLOAD",
	"THREADS_CLIENT_ID",
	"THREADS_CLIENT_SECRET",
	"THREADS_REDIRECT_URI",
	"OPENPOST_PROVIDER_APPS",
	"OPENPOST_CONNECTORS_FILE",
	"OPENPOST_PROVIDER_CERTIFICATION_ENFORCED",
	"OPENPOST_PROVIDER_CERTIFICATION_WAIVED",
	"OPENPOST_LIMITED_PROVIDERS",
	"OPENPOST_LIMITED_PROVIDER_ACCOUNTS",
	"OPENPOST_STORAGE_DRIVER",
	"OPENPOST_MEDIA_PATH",
	"OPENPOST_MEDIA_URL",
	"OPENPOST_S3_ENDPOINT",
	"OPENPOST_S3_REGION",
	"OPENPOST_S3_BUCKET",
	"OPENPOST_S3_ACCESS_KEY_ID",
	"OPENPOST_S3_SECRET_ACCESS_KEY",
	"OPENPOST_S3_PUBLIC_BASE_URL",
	"OPENPOST_S3_FORCE_PATH_STYLE",
	"OPENPOST_PADDLE_API_KEY",
	"OPENPOST_PADDLE_API_BASE_URL",
	"OPENPOST_PADDLE_ENVIRONMENT",
	"OPENPOST_PADDLE_CLIENT_TOKEN",
	"OPENPOST_PADDLE_WEBHOOK_SECRET",
	"OPENPOST_BILLING_DISCORD_WEBHOOK_URL",
	"OPENPOST_PADDLE_CHECKOUT_RETURN_URL",
	"OPENPOST_PADDLE_FOUNDER_MONTHLY_PRICE_ID",
	"OPENPOST_PADDLE_FOUNDER_ANNUAL_PRICE_ID",
	"OPENPOST_PADDLE_TEAM_MONTHLY_PRICE_ID",
	"OPENPOST_PADDLE_TEAM_ANNUAL_PRICE_ID",
	"OPENPOST_PADDLE_AGENCY_MONTHLY_PRICE_ID",
	"OPENPOST_PADDLE_AGENCY_ANNUAL_PRICE_ID",
	"OPENPOST_PADDLE_ADDON_ACCOUNT_MONTHLY_PRICE_ID",
	"OPENPOST_PADDLE_ADDON_ACCOUNT_ANNUAL_PRICE_ID",
	"OPENPOST_PADDLE_ADDON_MEMBER_MONTHLY_PRICE_ID",
	"OPENPOST_PADDLE_ADDON_MEMBER_ANNUAL_PRICE_ID",
}

func TestLoadAndValidateAllowedPrivateNetworks(t *testing.T) {
	t.Setenv("OPENPOST_ALLOWED_PRIVATE_CIDRS", " 10.7.7.0/24, ::ffff:192.168.1.9/120 ,")

	cfg := Load()
	require.Equal(t, []string{"10.7.7.0/24", "::ffff:192.168.1.9/120"}, cfg.AllowedPrivateCIDRs)
	prefixes, err := cfg.AllowedPrivateNetworks()
	require.NoError(t, err)
	require.Equal(t, []netip.Prefix{netip.MustParsePrefix("10.7.7.0/24"), netip.MustParsePrefix("192.168.1.0/24")}, prefixes)

	cfg.AllowedPrivateCIDRs = []string{"10.7.7.5"}
	require.EqualError(t, cfg.validateSecurityRuntime(), "OPENPOST_ALLOWED_PRIVATE_CIDRS contains an invalid CIDR")
}

func TestUploadURLDefaultsToThePublicURLAndMustBeAnOrigin(t *testing.T) {
	t.Setenv("OPENPOST_PUBLIC_URL", "https://app.openpost.test")
	require.Equal(t, "https://app.openpost.test", Load().UploadURL)

	t.Setenv("OPENPOST_UPLOAD_URL", "https://upload.openpost.test/")
	cfg := Load()
	require.Equal(t, "https://upload.openpost.test", cfg.UploadURL)
	require.NoError(t, cfg.validateSecurityRuntime())

	for _, invalid := range []string{"upload.openpost.test", "ftp://upload.openpost.test", "https://upload.openpost.test/files"} {
		cfg.UploadURL = invalid
		require.EqualError(t, cfg.validateSecurityRuntime(), "OPENPOST_UPLOAD_URL must be an absolute http(s) origin", invalid)
	}
}

func TestManagedEditionRejectsAllowedPrivateNetworks(t *testing.T) {
	cfg := &Config{Edition: EditionCloud, AllowedPrivateCIDRs: []string{"10.7.7.0/24"}}

	err := cfg.ValidateManagedSettings()
	require.ErrorContains(t, err, "allowed private networks are limited to self-hosted deployments")
}

func TestTikTokPostingModesLoadIndependentlyAndKeepOneEnabled(t *testing.T) {
	t.Setenv("OPENPOST_DISABLE_TIKTOK_INBOX_UPLOAD", "true")
	cfg := Load()
	require.True(t, cfg.DisableTikTokInboxUpload)
	require.False(t, cfg.DisableTikTokDirectPost)
	require.NoError(t, cfg.ValidateManagedSettings())

	t.Setenv("OPENPOST_DISABLE_TIKTOK_DIRECT_POST", "true")
	cfg = Load()
	require.True(t, cfg.DisableTikTokDirectPost)
	require.ErrorContains(t, cfg.ValidateManagedSettings(), "TikTok needs at least one posting mode")
}

func TestValidateRuntimeRejectsInvalidEncryptionKeyringWithoutEchoingKeys(t *testing.T) {
	const previousKey = "previous-encryption-key-with-more-than-thirty-two-chars"
	t.Setenv("OPENPOST_ENCRYPTION_KEY", "current-encryption-key-with-more-than-thirty-two-chars")
	t.Setenv("OPENPOST_ENCRYPTION_KEY_ID", "current")
	t.Setenv("OPENPOST_ENCRYPTION_PREVIOUS_KEYS", `{"current":"`+previousKey+`"}`)

	err := Load().ValidateRuntime()

	require.ErrorContains(t, err, "OPENPOST_ENCRYPTION_PREVIOUS_KEYS")
	require.ErrorContains(t, err, "current primary key ID")
	require.NotContains(t, err.Error(), previousKey)

	t.Setenv("OPENPOST_ENCRYPTION_PREVIOUS_KEYS", `{`)
	err = Load().ValidateRuntime()
	require.ErrorContains(t, err, "valid JSON object")

	t.Setenv("OPENPOST_ENCRYPTION_PREVIOUS_KEYS", `null`)
	err = Load().ValidateRuntime()
	require.ErrorContains(t, err, "valid JSON object")
}

func TestEncryptionKeyringFilesFailClosedWhenUnreadableOrEmpty(t *testing.T) {
	tests := []struct {
		name    string
		fileKey string
		prepare func(*testing.T)
	}{
		{
			name:    "primary key ID",
			fileKey: "OPENPOST_ENCRYPTION_KEY_ID_FILE",
		},
		{
			name:    "previous keys",
			fileKey: "OPENPOST_ENCRYPTION_PREVIOUS_KEYS_FILE",
			prepare: func(t *testing.T) { t.Setenv("OPENPOST_ENCRYPTION_KEY_ID", "current") },
		},
		{
			name:    "media signing key",
			fileKey: "OPENPOST_MEDIA_SIGNING_KEY_FILE",
		},
	}

	for _, test := range tests {
		t.Run(test.name+" unreadable", func(t *testing.T) {
			if test.prepare != nil {
				test.prepare(t)
			}
			t.Setenv(test.fileKey, filepath.Join(t.TempDir(), "missing"))

			err := Load().ValidateEncryptionKeyring()

			require.ErrorContains(t, err, test.fileKey)
			require.ErrorContains(t, err, "readable file")
		})

		t.Run(test.name+" empty", func(t *testing.T) {
			if test.prepare != nil {
				test.prepare(t)
			}
			t.Setenv(test.fileKey, writeEnvFile(t, "empty", " \n"))

			err := Load().ValidateEncryptionKeyring()

			require.ErrorContains(t, err, test.fileKey)
			require.ErrorContains(t, err, "nonempty file")
		})
	}
}

func TestLoadSupportsHostedAndSelfHostedProviderBotContracts(t *testing.T) {
	t.Setenv("OPENPOST_APP_URL", "https://app.openpo.st")
	t.Setenv("OPENPOST_PROVIDER_APPS", `[
		{"provider":"pinterest","client_id":"pin-client","client_secret":"pin-secret"},
		{"provider":"telegram","bot_token":"telegram-token","bot_username":"@openpost_bot","webhook_secret":"telegram-webhook-secret"},
		{"provider":"discord","connection_mode":"bot","client_id":"discord-app","client_secret":"discord-secret","bot_token":"discord-token"}
	]`)

	t.Setenv("OPENPOST_EDITION", EditionSelfHost)
	cfg := Load()

	require.Len(t, cfg.ProviderApps, 10)
	require.Equal(t, "devnull", cfg.ProviderApps[1].Provider)
	require.Equal(t, "ssh_signature", cfg.ProviderApps[1].ConnectionMode)
	require.Equal(t, "webhook", cfg.ProviderApps[2].ConnectionMode)
	require.Equal(t, "peertube", cfg.ProviderApps[3].Provider)
	require.Equal(t, "lemmy", cfg.ProviderApps[4].Provider)
	require.Equal(t, "piefed", cfg.ProviderApps[5].Provider)
	require.Equal(t, "slack", cfg.ProviderApps[6].Provider)
	require.Equal(t, "pinterest", cfg.ProviderApps[7].Provider)
	require.Equal(t, "https://app.openpo.st/api/v1/accounts/pinterest/callback", cfg.ProviderApps[7].RedirectURI)
	require.Equal(t, "telegram", cfg.ProviderApps[8].Provider)
	require.Equal(t, "openpost_bot", cfg.ProviderApps[8].BotUsername)
	require.Empty(t, cfg.ProviderApps[8].RedirectURI)
	require.Equal(t, "discord", cfg.ProviderApps[9].Provider)
	require.Equal(t, "bot", cfg.ProviderApps[9].ConnectionMode)
	require.Equal(t, "https://app.openpo.st/api/v1/accounts/discord/callback", cfg.ProviderApps[9].RedirectURI)
}

func TestLoadReadsBillingDiscordWebhookFromFile(t *testing.T) {
	t.Setenv("OPENPOST_DATABASE_URL", "postgres://openpost@localhost/openpost")
	t.Setenv("OPENPOST_BILLING_DISCORD_WEBHOOK_URL_FILE", writeEnvFile(t, "billing-discord-webhook", "https://discord.com/api/webhooks/test/token\n"))

	cfg := Load()

	require.Equal(t, "https://discord.com/api/webhooks/test/token", cfg.BillingDiscordWebhookURL)
	require.NoError(t, cfg.ValidateRuntime())
}

func TestDatabaseConnectionLimitIsOptionalAndLeavesRoomToWork(t *testing.T) {
	t.Setenv("OPENPOST_DATABASE_URL", "postgres://openpost@localhost/openpost")
	require.Zero(t, Load().DatabaseMaxConnections)
	require.NoError(t, Load().ValidateRuntime())

	t.Setenv("OPENPOST_DATABASE_MAX_CONNECTIONS", "12")
	require.Equal(t, 12, Load().DatabaseMaxConnections)
	require.NoError(t, Load().ValidateRuntime())

	t.Setenv("OPENPOST_DATABASE_MAX_CONNECTIONS", "2")
	require.ErrorContains(t, Load().ValidateRuntime(), "OPENPOST_DATABASE_MAX_CONNECTIONS")
}

func TestValidateRuntimeRejectsCloudLocalDefaults(t *testing.T) {
	cfg := &Config{
		Edition:       EditionCloud,
		StorageDriver: StorageDriverLocal,
	}

	err := cfg.ValidateRuntime()

	require.Error(t, err)
	require.ErrorContains(t, err, "OPENPOST_EDITION=cloud")
	require.ErrorContains(t, err, "OPENPOST_DATABASE_URL")
	require.ErrorContains(t, err, "OPENPOST_STORAGE_DRIVER=s3")
}

// A preview is Hosted run on one machine: it may keep media on local disk, and
// still needs its own database.
func TestHostedPreviewRunsOnLocalStorage(t *testing.T) {
	local := validCloudRuntimeConfig()
	local.StorageDriver = StorageDriverLocal
	local.S3Region, local.S3Bucket, local.S3AccessKeyID, local.S3SecretAccessKey, local.S3PublicBaseURL = "", "", "", "", ""
	require.ErrorContains(t, local.ValidateRuntime(), "OPENPOST_STORAGE_DRIVER=s3")

	local.HostedPreview = true
	require.NoError(t, local.ValidateRuntime())

	local.DatabaseURL = ""
	require.ErrorContains(t, local.ValidateRuntime(), "OPENPOST_DATABASE_URL")
}

func TestHostedRegistrationLimitAppliesToHostedOnly(t *testing.T) {
	t.Setenv("OPENPOST_DATABASE_URL", "postgres://openpost@localhost/openpost")
	t.Setenv("OPENPOST_HOSTED_REGISTRATION_LIMIT", "50")
	t.Setenv("OPENPOST_HOSTED_PREVIEW", "true")
	selfHosted := Load()
	require.Zero(t, selfHosted.HostedRegistrationLimit)
	require.False(t, selfHosted.HostedPreview)

	t.Setenv("OPENPOST_EDITION", "cloud")
	hosted := Load()
	require.Equal(t, 50, hosted.HostedRegistrationLimit)
	require.True(t, hosted.HostedPreview)

	t.Setenv("OPENPOST_HOSTED_REGISTRATION_LIMIT", "-3")
	require.Zero(t, Load().HostedRegistrationLimit, "a negative number sets no limit")
}

func TestHostedTrialBelongsToTheHostedFreePlanAndCanBeChangedOrTurnedOff(t *testing.T) {
	t.Setenv("OPENPOST_DATABASE_URL", "postgres://openpost@localhost/openpost")
	t.Setenv("OPENPOST_EDITION", "cloud")
	unset := Load()
	require.Equal(t, 14, unset.HostedTrialDays, "a new sign-up gets 14 days of Pro unless the instance says otherwise")
	require.Equal(t, "team", unset.HostedTrialPlan)

	t.Setenv("OPENPOST_HOSTED_TRIAL_DAYS", "7")
	t.Setenv("OPENPOST_HOSTED_TRIAL_PLAN", " Agency ")
	hosted := Load()
	require.Equal(t, 7, hosted.HostedTrialDays)
	require.Equal(t, "agency", hosted.HostedTrialPlan)

	t.Setenv("OPENPOST_HOSTED_TRIAL_DAYS", "0")
	require.Zero(t, Load().HostedTrialDays, "zero turns the trial off")
	t.Setenv("OPENPOST_HOSTED_TRIAL_DAYS", "7")

	t.Setenv("OPENPOST_HOSTED_FREE_PLAN_ENABLED", "false")
	require.Zero(t, Load().HostedTrialDays, "without the free plan there is nothing for a trial to lift")

	t.Setenv("OPENPOST_HOSTED_FREE_PLAN_ENABLED", "true")
	t.Setenv("OPENPOST_EDITION", "selfhost")
	require.Zero(t, Load().HostedTrialDays)
}

func TestCloudWithTheFreePlanStartsBeforePaymentIsSetUp(t *testing.T) {
	withoutPayment := func() *Config {
		cfg := validCloudRuntimeConfig()
		cfg.PaddleAPIKey, cfg.PaddleEnvironment, cfg.PaddleClientToken, cfg.PaddleWebhookSecret = "", "", "", ""
		cfg.PaddleFounderMonthlyPriceID, cfg.PaddleFounderAnnualPriceID = "", ""
		cfg.PaddleTeamMonthlyPriceID, cfg.PaddleTeamAnnualPriceID = "", ""
		cfg.PaddleAgencyMonthlyPriceID, cfg.PaddleAgencyAnnualPriceID = "", ""
		return cfg
	}

	subscriptionOnly := withoutPayment()
	require.ErrorContains(t, subscriptionOnly.ValidateRuntime(), "OPENPOST_PADDLE_API_KEY")

	free := withoutPayment()
	free.HostedFreePlanEnabled = true
	require.NoError(t, free.ValidateRuntime())

	// Half a payment setup is a mistake with or without the free plan.
	partial := withoutPayment()
	partial.HostedFreePlanEnabled = true
	partial.PaddleEnvironment = "sandbox"
	require.ErrorContains(t, partial.ValidateRuntime(), "OPENPOST_PADDLE_API_KEY")
}

func validCloudRuntimeConfig() *Config {
	return &Config{
		Edition:                     EditionCloud,
		DatabaseURL:                 "postgres://openpost:secret@db.internal:5432/openpost?sslmode=require",
		StorageDriver:               StorageDriverS3,
		S3Region:                    "auto",
		S3Bucket:                    "openpost-media",
		S3AccessKeyID:               "access-key",
		S3SecretAccessKey:           "secret-key",
		S3PublicBaseURL:             "https://media.openpo.st",
		S3ForcePathStyle:            true,
		PaddleAPIKey:                "pdl_sdbx_token",
		PaddleEnvironment:           "sandbox",
		PaddleClientToken:           "test_client_token",
		PaddleWebhookSecret:         "pdl_webhook_secret",
		PaddleFounderMonthlyPriceID: "pri_founder_monthly",
		PaddleFounderAnnualPriceID:  "pri_founder_annual",
		PaddleTeamMonthlyPriceID:    "pri_team_monthly",
		PaddleTeamAnnualPriceID:     "pri_team_annual",
		PaddleAgencyMonthlyPriceID:  "pri_agency_monthly",
		PaddleAgencyAnnualPriceID:   "pri_agency_annual",
		LegalAcceptanceRequired:     true,
		TermsURL:                    productbrand.TermsURL,
		PrivacyURL:                  productbrand.PrivacyURL,
		TermsVersion:                productbrand.TermsVersion,
		PrivacyVersion:              productbrand.PrivacyVersion,
		SupportEmail:                "openpost@rgo.pt",
		EmailVerificationRequired:   true,
		EmailProvider:               "smtp",
		EmailFrom:                   "OpenPost <openpost@example.com>",
		SMTPHost:                    "smtp.example.com",
		SMTPPort:                    587,
		SMTPFrom:                    "OpenPost <openpost@example.com>",
		TelemetryEnabled:            true,
		PostHogProjectToken:         "phc_test",
		PostHogAPIHost:              "https://eu.i.posthog.com",
		PostHogBrowserHost:          "https://e.example.com",
		PostHogUIHost:               "https://eu.posthog.com",
		TelemetryEnvironment:        "test",
	}
}

// The hosted service must not send anything to the upstream project unless its
// operator points it somewhere: analytics stays off, and neither the browser
// analytics host nor the error receiver has a built-in address.
func TestHostedServiceSendsNothingOutByDefault(t *testing.T) {
	t.Setenv("OPENPOST_EDITION", EditionCloud)
	cfg := Load()
	require.False(t, cfg.TelemetryEnabled)
	require.Empty(t, cfg.PostHogBrowserHost)
	require.Empty(t, cfg.PostHogUIHost)
	require.Empty(t, cfg.DiagnosticsReceiverURL)
	require.Equal(t, "production", cfg.TelemetryEnvironment)

	quiet := validCloudRuntimeConfig()
	quiet.TelemetryEnabled = false
	quiet.PostHogProjectToken, quiet.PostHogAPIHost, quiet.PostHogBrowserHost, quiet.PostHogUIHost = "", "", "", ""
	require.NoError(t, quiet.ValidateRuntime())

	// Turning analytics on still needs a project to send to.
	half := validCloudRuntimeConfig()
	half.PostHogProjectToken = ""
	require.ErrorContains(t, half.ValidateRuntime(), "OPENPOST_POSTHOG_PROJECT_TOKEN")
}

func TestHostedAnalyticsUsesTheOperatorsOwnHost(t *testing.T) {
	t.Setenv("OPENPOST_EDITION", EditionCloud)
	t.Setenv("OPENPOST_TELEMETRY_ENABLED", "true")
	t.Setenv("OPENPOST_POSTHOG_API_HOST", "https://eu.i.posthog.com/")
	cfg := Load()
	require.True(t, cfg.TelemetryEnabled)
	require.Equal(t, "https://eu.i.posthog.com", cfg.PostHogAPIHost)
	require.Equal(t, "https://eu.i.posthog.com", cfg.PostHogBrowserHost)
}

// A hosted account accepts PostCC's own documents, whatever the environment says.
func TestHostedAccountsAcceptPostCCsOwnTerms(t *testing.T) {
	t.Setenv("OPENPOST_EDITION", EditionCloud)
	cfg := Load()
	require.Equal(t, "https://getpostcc.com/terms", cfg.TermsURL)
	require.Equal(t, "https://getpostcc.com/privacy", cfg.PrivacyURL)
	require.Equal(t, "support@getpostcc.com", cfg.SupportEmail)
	require.Equal(t, "mailto:support@getpostcc.com", cfg.FeedbackSupportURL)
	require.NotEmpty(t, cfg.TermsVersion)
	require.NotEmpty(t, cfg.PrivacyVersion)

	other := validCloudRuntimeConfig()
	other.TermsURL = "https://openpo.st/terms"
	require.ErrorContains(t, other.ValidateRuntime(), "OPENPOST_TERMS_URL=https://getpostcc.com/terms")
}

func TestOauthRedirectFromFrontendPreferesExplicitEnv(t *testing.T) {
	t.Setenv("X_REDIRECT_URI", "https://proxy.example.com/api/v1/accounts/x/callback")
	t.Setenv("TWITTER_REDIRECT_URI", "")
	got := oauthRedirectFromFrontend("X_REDIRECT_URI", "TWITTER_REDIRECT_URI", "https://openpost.example.com", "/api/v1/accounts/x/callback")
	require.Equal(t, "https://proxy.example.com/api/v1/accounts/x/callback", got)
}

// TestOauthRedirectFromFrontendFallsBackToAlias covers the case where
// the primary env var isn't set but the legacy alias is.
func TestOauthRedirectFromFrontendDerivesFromFrontendURL(t *testing.T) {
	t.Setenv("X_REDIRECT_URI", "")
	t.Setenv("TWITTER_REDIRECT_URI", "")
	got := oauthRedirectFromFrontend("X_REDIRECT_URI", "TWITTER_REDIRECT_URI", "https://openpost.example.com", "/api/v1/accounts/x/callback")
	require.Equal(t, "https://openpost.example.com/api/v1/accounts/x/callback", got)
}

// TestOauthRedirectFromFrontendStripsTrailingSlash covers the common
// case where the operator sets OPENPOST_APP_URL with a trailing slash.
func TestOauthRedirectFromFrontendStripsTrailingSlash(t *testing.T) {
	t.Setenv("LINKEDIN_REDIRECT_URI", "")
	got := oauthRedirectFromFrontend("LINKEDIN_REDIRECT_URI", "", "https://openpost.example.com/", "/api/v1/accounts/linkedin/callback")
	require.Equal(t, "https://openpost.example.com/api/v1/accounts/linkedin/callback", got)
}

func TestValidateBootstrapSecretsAcceptsIndependentGeneratedValues(t *testing.T) {
	require.NoError(t, validateBootstrapSecrets(
		"3daf47b368ac4e64b2791a807b32fc05",
		"b8d7b76210b84570bfa504515e240f66",
	))
}

func writeEnvFile(t *testing.T, name, value string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), name)
	require.NoError(t, os.WriteFile(path, []byte(value), 0o600))
	return path
}

func TestValidateRuntimeRejectsCustomAIEndpointForHosted(t *testing.T) {
	cfg := validCloudRuntimeConfig()
	cfg.AIBaseURL = "https://gateway.example.test/v1"
	require.ErrorContains(t, cfg.ValidateRuntime(), "OPENPOST_AI_BASE_URL must be empty")
}

func TestLoadReadsThePostgreSQLURLAndTheV7SQLiteImportPath(t *testing.T) {
	cfg := Load()
	require.Empty(t, cfg.DatabaseURL)
	require.Equal(t, "/data/db/openpost.db", cfg.V7SQLiteImportPath)
	require.ErrorContains(t, cfg.ValidateRuntime(), "OPENPOST_DATABASE_URL is required")

	t.Setenv("DATABASE_URL", "postgres://fallback@db/openpost")
	require.Equal(t, "postgres://fallback@db/openpost", Load().DatabaseURL)

	t.Setenv("OPENPOST_DATABASE_URL", "postgres://openpost@db/openpost")
	t.Setenv("OPENPOST_DATABASE_PATH", "/srv/openpost/v7.db")
	cfg = Load()
	require.Equal(t, "postgres://openpost@db/openpost", cfg.DatabaseURL)
	require.Equal(t, "/srv/openpost/v7.db", cfg.V7SQLiteImportPath)
	require.NoError(t, cfg.ValidateRuntime())
}

func TestLoadReadsXOAuth2ClientFromEnvAndProviderApps(t *testing.T) {
	t.Setenv("OPENPOST_APP_URL", "https://app.openpo.st")
	t.Setenv("X_OAUTH2_CLIENT_ID", "env-oauth2-client")
	t.Setenv("X_OAUTH2_CLIENT_SECRET", "env-oauth2-secret")

	xApp := func(cfg *Config) platform.AppConfig {
		for _, app := range cfg.ProviderApps {
			if app.Provider == "x" {
				return app
			}
		}
		t.Fatal("x provider app is missing")
		return platform.AppConfig{}
	}

	// OAuth 2.0 credentials alone enable X for apps that cannot use OAuth 1.0a.
	app := xApp(Load())
	require.Empty(t, app.ClientID)
	require.Equal(t, "env-oauth2-client", app.OAuth2ClientID)
	require.Equal(t, "env-oauth2-secret", app.OAuth2ClientSecret)
	require.Equal(t, "https://app.openpo.st/api/v1/accounts/x/callback", app.RedirectURI)

	t.Setenv("OPENPOST_PROVIDER_APPS", `[{"provider":"x","client_id":"consumer-key","client_secret":"consumer-secret","oauth2_client_id":"json-oauth2-client","oauth2_client_secret":"json-oauth2-secret"}]`)
	app = xApp(Load())
	require.Equal(t, "consumer-key", app.ClientID)
	require.Equal(t, "json-oauth2-client", app.OAuth2ClientID)
	require.Equal(t, "json-oauth2-secret", app.OAuth2ClientSecret)
}

func TestZernioServerKeyRequiresOneWorkspaceAndSupportsSecretFiles(t *testing.T) {
	t.Setenv("OPENPOST_EDITION", EditionSelfHost)
	t.Setenv("OPENPOST_ZERNIO_API_KEY", "test-secret")
	cfg := Load()
	err := cfg.ValidateRuntime()
	require.ErrorContains(t, err, "OPENPOST_ZERNIO_WORKSPACE_ID")
	require.NotContains(t, err.Error(), "test-secret")
	t.Setenv("OPENPOST_ZERNIO_WORKSPACE_ID", "workspace")
	direct := Load().Zernio
	require.Equal(t, "test-secret", direct.ForWorkspace("workspace"))
	require.Empty(t, direct.ForWorkspace("other"))
	other := ZernioKey{WorkspaceID: "other", APIKey: direct.APIKey}
	require.NotEmpty(t, direct.Fingerprint())
	require.NotEqual(t, direct.Fingerprint(), other.Fingerprint())
	path := filepath.Join(t.TempDir(), "secret")
	require.NoError(t, os.WriteFile(path, []byte("file-key\n"), 0600))
	t.Setenv("OPENPOST_ZERNIO_API_KEY_FILE", path)
	require.Equal(t, direct, Load().Zernio)
	t.Setenv("OPENPOST_ZERNIO_API_KEY", "")
	require.Equal(t, "file-key", Load().Zernio.ForWorkspace("workspace"))
	require.NotEqual(t, direct.Fingerprint(), Load().Zernio.Fingerprint())
	t.Setenv("OPENPOST_EDITION", EditionCloud)
	cloud := Load().Zernio
	require.Equal(t, "file-key", cloud.ForWorkspace("workspace"))
	require.Empty(t, cloud.ForWorkspace("other"))
	t.Setenv("OPENPOST_ZERNIO_WORKSPACE_ID", "")
	require.ErrorContains(t, Load().ValidateRuntime(), "OPENPOST_ZERNIO_WORKSPACE_ID")
}

func TestCloudRegistersNativeSlack(t *testing.T) {
	t.Setenv("OPENPOST_EDITION", EditionCloud)
	providers, _, err := platform.BuildAdapterRegistry(Load().ProviderApps, platform.RegistryOptions{})
	require.NoError(t, err)
	require.IsType(t, &platform.SlackAdapter{}, providers["slack"])
}

func TestDecisionAIConfigPrecedenceAndHostedPrivacyGate(t *testing.T) {
	// Default resolves pinned typesafe/jev-1.13 with implicit typesafe provider.
	cfg := Load()
	require.True(t, cfg.DecisionAIEnabled)
	require.Equal(t, "typesafe/jev-1.13", cfg.EffectiveDecisionModel())
	require.Equal(t, "typesafe", cfg.EffectiveDecisionProvider())

	// Legacy OPENPOST_WORKFLOW_DECISION_MODEL still works when canonical env is absent.
	t.Setenv("OPENPOST_WORKFLOW_DECISION_MODEL", "typesafe/jev-1.14")
	cfg = Load()
	require.Equal(t, "typesafe/jev-1.14", cfg.EffectiveDecisionModel())
	require.Equal(t, "typesafe/jev-1.14", cfg.WorkflowDecisionModel)

	// Canonical OPENPOST_DECISION_MODEL wins over legacy env var.
	t.Setenv("OPENPOST_DECISION_MODEL", "openai/gpt-6-luna-decisions")
	cfg = Load()
	require.Equal(t, "openai/gpt-6-luna-decisions", cfg.EffectiveDecisionModel())
	require.Empty(t, cfg.EffectiveDecisionProvider())

	// Explicit provider pin and ZDR inheritance work cleanly.
	t.Setenv("OPENPOST_DECISION_AI_PROVIDER", "azure/eu")
	t.Setenv("OPENPOST_CONTENT_AI_REQUIRE_ZDR", "true")
	cfg = Load()
	require.Equal(t, "azure/eu", cfg.EffectiveDecisionProvider())
	require.True(t, cfg.DecisionAIRequireZDR)

	// Custom gateway clears OpenRouter provider pin.
	t.Setenv("OPENPOST_AI_BASE_URL", "https://gateway.example.test/v1")
	require.Empty(t, Load().EffectiveDecisionProvider())

	// Hosted validation rejects unpinned provider, missing ZDR, and moving latest aliases when AI is active.
	cloud := validCloudRuntimeConfig()
	cloud.AIAPIKey = "or-key"
	cloud.ImageCaptionProvider = "azure/eu"
	cloud.ImageCaptionRequireZDR = true
	cloud.ContentAIProvider = "azure/eu"
	cloud.ContentAIRequireZDR = true
	cloud.DecisionAIEnabled = true
	cloud.DecisionModel = "typesafe/jev-latest"
	require.NoError(t, cloud.ApplyManagedValue("OPENPOST_DECISION_AI_REQUIRE_ZDR", "false"))
	err := cloud.ValidateRuntime()
	require.ErrorContains(t, err, "moving latest alias")
	require.ErrorContains(t, err, "OPENPOST_DECISION_AI_REQUIRE_ZDR=true")

	// When not explicitly overridden, stored ContentAIRequireZDR is inherited by native decisions.
	inherited := validCloudRuntimeConfig()
	inherited.AIAPIKey = "or-key"
	inherited.ImageCaptionProvider = "azure/eu"
	inherited.ImageCaptionRequireZDR = true
	inherited.ContentAIProvider = "azure/eu"
	inherited.DecisionAIEnabled = true
	inherited.DecisionModel = "typesafe/jev-1.13"
	require.NoError(t, inherited.ApplyManagedValue("OPENPOST_CONTENT_AI_REQUIRE_ZDR", "true"))
	require.True(t, inherited.EffectiveDecisionRequireZDR())
	require.NoError(t, inherited.ValidateRuntime())

	cloud.DecisionModel = "openai/gpt-6-luna-decisions"
	cloud.DecisionAIProvider = ""
	require.NoError(t, cloud.ApplyManagedValue("OPENPOST_DECISION_AI_REQUIRE_ZDR", "true"))
	err = cloud.ValidateRuntime()
	require.ErrorContains(t, err, "OPENPOST_DECISION_AI_PROVIDER")

	cloud.DecisionAIProvider = "azure/eu"
	require.NoError(t, cloud.ValidateRuntime())

	// Disabling DecisionAIEnabled allows Hosted to run content AI without decision AI.
	cloud.DecisionAIEnabled = false
	cloud.DecisionAIProvider = ""
	cloud.DecisionAIRequireZDR = false
	require.NoError(t, cloud.ValidateRuntime())
}

func TestOutreachIsOffOnTheHostedServiceOnly(t *testing.T) {
	for _, test := range []struct {
		edition, set string
		want         bool
	}{{EditionSelfHost, "", true}, {EditionSelfHost, "false", false}, {EditionCloud, "", false}, {EditionCloud, "true", true}} {
		t.Setenv("OPENPOST_EDITION", test.edition)
		t.Setenv("OPENPOST_OUTREACH_ENABLED", test.set)
		require.Equal(t, test.want, Load().OutreachEnabled, "%s %q", test.edition, test.set)
	}
}
