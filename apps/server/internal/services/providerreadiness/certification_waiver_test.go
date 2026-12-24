package providerreadiness

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/openpost/backend/internal/capabilities"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/platform"
	"github.com/stretchr/testify/require"
)

// waiverFixture is a hosted instance with a Telegram bot configured and two
// connected channels: the operator's test channel and a customer's.
type waiverFixture struct {
	service    *Service
	capability capabilities.Capability
	tested     models.SocialAccount
	customer   models.SocialAccount
	now        time.Time
}

func newWaiverFixture(t *testing.T, options ServiceOptions) waiverFixture {
	t.Helper()
	db := newProviderReadinessRepositoryTestDB(t)
	now := time.Now().UTC().Truncate(time.Second)
	workspace := models.Workspace{ID: "workspace-1", Name: "Waiver"}
	_, err := db.NewInsert().Model(&workspace).Exec(t.Context())
	require.NoError(t, err)
	connect := func(id, chatID string) models.SocialAccount {
		account := models.SocialAccount{
			ID: id, WorkspaceID: workspace.ID, Platform: capabilities.ProviderTelegram, AccountID: chatID,
			Slug: id, AccessTokenEnc: []byte{}, IsActive: true, CreatedAt: now,
		}
		_, err := db.NewInsert().Model(&account).Exec(t.Context())
		require.NoError(t, err)
		_, err = db.NewInsert().Model(&models.TelegramConnection{
			SocialAccountID: account.ID, WorkspaceID: workspace.ID, ChatID: chatID, ChatType: "channel",
			InstalledAt: now, CoverageStartedAt: now, CoverageKind: "since_installation",
			PermissionsVerifiedAt: now, CreatedAt: now,
		}).Exec(t.Context())
		require.NoError(t, err)
		return account
	}
	tested, customer := connect("tested-account", "-100111"), connect("customer-account", "-100222")

	catalog, err := NewConfigurationCatalog(RuntimeApps(
		[]platform.AppConfig{{Provider: capabilities.ProviderTelegram, BotUsername: "test_bot", BotToken: "test-token"}},
		ConfigurationSourceEnvironment, ProviderEnvironmentProduction,
	))
	require.NoError(t, err)
	options.Configurations = catalog
	options.ManagedProduction = true
	options.CurrentRevision = strings.Repeat("a", 40)
	options.DefaultControl = RuntimeControlStateEnabled
	options.Now = func() time.Time { return now }
	capability, found := capabilities.Find(capabilities.ProviderTelegram, models.ContentProfileShortText)
	require.True(t, found)
	return waiverFixture{
		service: NewService(NewRepository(db), options), capability: capability,
		tested: tested, customer: customer, now: now,
	}
}

// certify records the approval review and both kinds of passing evidence for
// publishing to account at once, as an operator's own live test would.
func (f waiverFixture) certify(t *testing.T, account models.SocialAccount) {
	t.Helper()
	resolved, err := f.service.ResolveCertificationContext(
		t.Context(), account, f.capability.OutputProfile, OperationPublishImmediate,
		map[string]any{"chat_id": account.AccountID}, "",
	)
	require.NoError(t, err)
	review := ApprovalReview{
		ID: "review-" + account.ID, Provider: capabilities.ProviderTelegram,
		AppFingerprint: resolved.Subject.AppFingerprint, ProviderEnvironment: ProviderEnvironmentProduction,
		OperatorRef: "operator-1", CreatedAt: f.now,
		Evidence: ApprovalEvidence{
			State: ApprovalStateApproved, Tier: "registered_bot", SourceURL: "https://openpost.test/provider-review",
			ReviewedAt: f.now.Add(-time.Hour), ExpiresAt: f.now.Add(24 * time.Hour),
		},
	}
	require.NoError(t, f.service.AppendApprovalReview(t.Context(), review))
	digest, err := resolved.Contract.Digest()
	require.NoError(t, err)
	reference := "sha256:" + strings.Repeat("b", 64)
	checks := make([]CheckResult, 0, 6)
	for _, kind := range []CheckKind{CheckConnect, CheckAuthorization, CheckPublishImmediate, CheckFinalResult, CheckRevoke} {
		checks = append(checks, CheckResult{Kind: kind, Outcome: CheckOutcomePassed, CompletedAt: f.now, ExternalRefHash: reference})
	}
	checks = append(checks, CheckResult{
		Kind: CheckRefresh, Outcome: CheckOutcomeNotApplicable, CompletedAt: f.now,
		ExternalRefHash: reference, NotApplicableReason: "protocol_not_supported",
	})
	for _, kind := range []EvidenceKind{EvidenceKindLocal, EvidenceKindLive} {
		require.NoError(t, f.service.AppendCertification(t.Context(), review.ID, CertificationEvidence{
			ID: "evidence-" + string(kind) + "-" + account.ID, Kind: kind, Subject: resolved.Subject,
			AccountReferenceHash: resolved.AccountReferenceHash, TestedRevision: f.service.CurrentRevision(),
			ContractDigest: digest, TestedAt: f.now, ExpiresAt: f.now.Add(time.Hour),
			ApprovalStateAtTest: review.Evidence.State, ApprovalTierAtTest: review.Evidence.Tier,
			RequiredScopes: resolved.Contract.Requirements.RequiredScopes,
			GrantedScopes:  resolved.Authorization.GrantedScopes, Checks: checks, OperatorRef: "operator-1",
		}))
	}
}

func (f waiverFixture) publish(t *testing.T, account models.SocialAccount) Decision {
	t.Helper()
	mode := PublicationPolicyMode(account, f.capability, map[string]any{"chat_id": account.AccountID})
	return f.service.DecideAccountPublication(
		t.Context(), account, f.capability, OperationPublishImmediate, ExecutionIntentProduction, mode,
	)
}

func (f waiverFixture) connect(t *testing.T) Decision {
	t.Helper()
	return f.service.DecideConnection(t.Context(), capabilities.ProviderTelegram, "", ExecutionIntentProduction)
}

func TestTelegramCertificationCoversOnlyTheTestedAccount(t *testing.T) {
	t.Parallel()
	fixture := newWaiverFixture(t, ServiceOptions{})
	require.False(t, fixture.connect(t).Connectable, "Telegram stays closed until an approval review is recorded")

	fixture.certify(t, fixture.tested)

	tested := fixture.publish(t, fixture.tested)
	require.True(t, tested.Publishable, "the tested channel publishes: %s %#v", tested.State, tested.Blockers)
	customer := fixture.publish(t, fixture.customer)
	require.False(t, customer.Publishable, "a test on the operator's channel must not stand in for a customer's")
	require.Equal(t, EffectiveStateCertificationNeeded, customer.State)
}

func TestWaivedTelegramCertificationOpensEveryAccount(t *testing.T) {
	t.Parallel()
	fixture := newWaiverFixture(t, ServiceOptions{CertificationWaivedProviders: []string{" Telegram "}})

	connection := fixture.connect(t)
	require.True(t, connection.Connectable, "blockers: %#v", connection.Blockers)
	for _, account := range []models.SocialAccount{fixture.tested, fixture.customer} {
		decision := fixture.publish(t, account)
		require.True(t, decision.Publishable, "%s blockers: %#v", account.ID, decision.Blockers)
		require.Equal(t, EffectiveStateHealthy, decision.State)
	}
}

func TestGlobalEnforcementStillCoversWaivedTelegram(t *testing.T) {
	t.Parallel()
	fixture := newWaiverFixture(t, ServiceOptions{
		CertificationWaivedProviders: []string{capabilities.ProviderTelegram}, EnforceCertification: true,
	})

	require.False(t, fixture.connect(t).Connectable)
	require.False(t, fixture.publish(t, fixture.customer).Publishable)
}

func TestCertificationWaiverIsLimitedToTelegram(t *testing.T) {
	t.Parallel()
	require.NoError(t, ValidateCertificationWaiver(nil))
	require.NoError(t, ValidateCertificationWaiver([]string{capabilities.ProviderTelegram}))
	for _, provider := range []string{capabilities.ProviderPinterest, capabilities.ProviderGoogleBusiness, capabilities.ProviderYouTube, "telegrm"} {
		require.Error(t, ValidateCertificationWaiver([]string{capabilities.ProviderTelegram, provider}), provider)
	}

	// A waiver start-up validation did not see must still leave the provider
	// certified, never open.
	service := NewService(&fakeLedger{}, ServiceOptions{
		CertificationWaivedProviders: []string{capabilities.ProviderPinterest, capabilities.ProviderGoogleBusiness},
	})
	for _, provider := range []string{capabilities.ProviderPinterest, capabilities.ProviderGoogleBusiness, capabilities.ProviderTelegram} {
		require.True(t, service.requiresMandatoryCertification(provider), provider)
	}
}

func TestSandboxPinterestNeedsNoCertificationOutsideHostedProduction(t *testing.T) {
	t.Parallel()
	apps := []platform.AppConfig{
		{Provider: capabilities.ProviderPinterest, ClientID: "id", ClientSecret: "secret", Sandbox: true},
		// Only Pinterest has a sandbox, so the setting opens nothing else.
		{Provider: capabilities.ProviderTelegram, BotUsername: "test_bot", BotToken: "token", Sandbox: true},
	}
	sandboxed := platform.SandboxProviders(apps)
	require.Equal(t, []string{capabilities.ProviderPinterest}, sandboxed)
	require.Empty(t, platform.SandboxProviders([]platform.AppConfig{{Provider: capabilities.ProviderPinterest}}))

	catalog, err := NewConfigurationCatalog(RuntimeApps(apps, ConfigurationSourceEnvironment, ProviderEnvironmentDevelopment))
	require.NoError(t, err)
	connect := func(options ServiceOptions) Decision {
		options.Configurations, options.DefaultControl = catalog, RuntimeControlStateEnabled
		return NewService(&fakeLedger{control: RuntimeControl{State: RuntimeControlStateEnabled}}, options).
			DecideConnection(t.Context(), capabilities.ProviderPinterest, "", ExecutionIntentProduction)
	}
	open := connect(ServiceOptions{SandboxProviders: sandboxed})
	require.True(t, open.Connectable, "blockers: %#v", open.Blockers)
	require.False(t, connect(ServiceOptions{}).Connectable, "the live platform still needs Standard access")
	require.False(t, connect(ServiceOptions{SandboxProviders: sandboxed, ManagedProduction: true}).Connectable)
}

func TestLimitedProviderLooksUnconfiguredToEveryoneButTheChosen(t *testing.T) {
	t.Parallel()
	type chosen struct{}
	apps := []platform.AppConfig{
		{Provider: capabilities.ProviderTikTok, ClientID: "id", ClientSecret: "secret"},
		{Provider: capabilities.ProviderPinterest, ClientID: "id", ClientSecret: "secret", Sandbox: true},
		{Provider: capabilities.ProviderYouTube, ClientID: "id", ClientSecret: "secret"},
	}
	limited := []string{capabilities.ProviderTikTok, capabilities.ProviderPinterest}
	service := func(apps []platform.AppConfig, mayConnect func(context.Context) bool) *Service {
		catalog, err := NewConfigurationCatalog(RuntimeApps(apps, ConfigurationSourceEnvironment, ProviderEnvironmentProduction))
		require.NoError(t, err)
		return NewService(&fakeLedger{control: RuntimeControl{State: RuntimeControlStateEnabled}}, ServiceOptions{
			Configurations: catalog, DefaultControl: RuntimeControlStateEnabled, ManagedProduction: true,
			SandboxProviders: platform.SandboxProviders(apps),
			LimitedProviders: limited, MayConnectLimited: mayConnect,
		})
	}
	open := service(apps, func(ctx context.Context) bool { return ctx.Value(chosen{}) != nil })
	reviewer := context.WithValue(t.Context(), chosen{}, true)
	without := service(nil, nil)

	for _, provider := range limited {
		allowed := open.DecideConnection(reviewer, provider, "", ExecutionIntentProduction)
		require.True(t, allowed.Connectable, "%s blockers: %#v", provider, allowed.Blockers)
		require.Equal(t, ConfigurationStateConfigured, open.Configuration(reviewer, provider, "").Evidence.State)

		refused := open.DecideConnection(t.Context(), provider, "", ExecutionIntentProduction)
		require.False(t, refused.Connectable, provider)
		unconfigured := without.DecideConnection(t.Context(), provider, "", ExecutionIntentProduction)
		require.Equal(t, unconfigured.State, refused.State, provider)
		require.Equal(t, unconfigured.Facts, refused.Facts, provider)
		require.Equal(t, unconfigured.Blockers[0], refused.Blockers[0], provider)
		require.Equal(t, without.Configuration(t.Context(), provider, ""), open.Configuration(t.Context(), provider, ""), provider)

		require.False(t, service(apps, nil).DecideConnection(reviewer, provider, "", ExecutionIntentProduction).Connectable,
			"nobody is chosen until someone is named")
	}
	require.True(t, open.DecideConnection(t.Context(), capabilities.ProviderYouTube, "", ExecutionIntentProduction).Connectable)
}
