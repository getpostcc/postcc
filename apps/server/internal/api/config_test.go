package api

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/labstack/echo/v4"
	"github.com/openpost/backend/internal/config"
	"github.com/openpost/backend/internal/services/providerreadiness"
	"github.com/stretchr/testify/require"
)

func operationByID(t *testing.T, document *huma.OpenAPI, operationID string) *huma.Operation {
	t.Helper()
	for _, path := range document.Paths {
		for _, operation := range []*huma.Operation{
			path.Get, path.Put, path.Post, path.Delete, path.Options, path.Head, path.Patch, path.Trace,
		} {
			if operation != nil && operation.OperationID == operationID {
				return operation
			}
		}
	}
	t.Fatalf("operation %q not found", operationID)
	return nil
}

func TestHumaConfigDescribesCanonicalBaseAuthenticationAndAutomation(t *testing.T) {
	t.Parallel()

	e := echo.New()
	api := humaecho.NewV4WithGroup(e, e.Group("/api/v1"), OpenAPIConfig("1.0.0"))
	RegisterHumaRoutes(api, RouteDeps{PublicProfilesEnabled: true})
	FinalizeOpenAPIContract(api)
	document := api.OpenAPI()

	require.Equal(t, "/api/v1", document.Servers[1].URL)
	require.Equal(t, []map[string][]string{{"bearerAuth": {}}, {"sessionCookie": {}}}, document.Security)
	require.Equal(t, "http", document.Components.SecuritySchemes["bearerAuth"].Type)
	require.Equal(t, "bearer", document.Components.SecuritySchemes["bearerAuth"].Scheme)
	require.Equal(t, "apiKey", document.Components.SecuritySchemes["sessionCookie"].Type)
	require.Equal(t, "cookie", document.Components.SecuritySchemes["sessionCookie"].In)
	require.Equal(t, "openpost_session", document.Components.SecuritySchemes["sessionCookie"].Name)

	listWorkspaces := operationByID(t, document, "list-workspaces")
	require.Nil(t, listWorkspaces.Security, "authenticated operations inherit bearer or session cookie security")
	for _, operationID := range []string{
		"append-provider-approval-review",
		"append-provider-runtime-control",
		"append-provider-certification",
	} {
		require.Equal(t, []map[string][]string{{"sessionCookie": {}}},
			operationByID(t, document, operationID).Security, operationID)
	}
	require.Equal(t, map[string]any{
		"access":      "read",
		"exposure":    "alpha",
		"effect":      "query",
		"retry":       "transient",
		"idempotency": "none",
	}, listWorkspaces.Extensions["x-openpost-automation"])

	authConfiguration := operationByID(t, document, "get-auth-configuration")
	require.NotNil(t, authConfiguration.Security)
	require.Empty(t, authConfiguration.Security, "public operations override root bearer security")
	require.NotContains(t, authConfiguration.Extensions, "x-openpost-automation")

	bootstrap := operationByID(t, document, "get-app-bootstrap")
	require.Equal(t, []map[string][]string{
		{},
		{"bearerAuth": {}},
		{"sessionCookie": {}},
	}, bootstrap.Security, "bootstrap supports anonymous, bearer, and session-cookie responses")
	require.ElementsMatch(t, []string{"Auth", "Workspaces"}, bootstrap.Tags)
	require.NotContains(t, bootstrap.Extensions, "x-openpost-automation", "narrow REST tokens must not gain account identity access")
	bootstrapResponse := bootstrap.Responses["200"].Content["application/json"].Schema
	bootstrapSchema := document.Components.Schemas.SchemaFromRef(bootstrapResponse.Ref)
	require.ElementsMatch(t, []string{
		"authenticated",
		"user",
		"workspaces",
		"selected_workspace_id",
		"selected_workspace_settings",
	}, bootstrapSchema.Required)
	require.False(t, bootstrapSchema.Properties["workspaces"].Nullable)
	require.True(t, bootstrapSchema.Properties["selected_workspace_id"].Nullable)
	require.True(t, document.Components.Schemas.SchemaFromRef(bootstrapSchema.Properties["user"].Ref).Nullable)
	require.True(t, document.Components.Schemas.SchemaFromRef(bootstrapSchema.Properties["selected_workspace_settings"].Ref).Nullable)
	require.Contains(t, bootstrap.Responses, "503")

	sessionState := operationByID(t, document, "get-auth-session-state")
	require.Equal(t, []map[string][]string{
		{},
		{"bearerAuth": {}},
		{"sessionCookie": {}},
	}, sessionState.Security, "session state supports anonymous, bearer, and session-cookie responses")
	require.Contains(t, sessionState.Responses, "503")
}

func TestAPIReferenceLoadsItsSchemaFromTheServingInstance(t *testing.T) {
	t.Parallel()
	e := echo.New()
	api := humaecho.NewV4WithGroup(e, e.Group("/api/v1"), OpenAPIConfig("1.0.0"))
	FinalizeOpenAPIContract(api)
	page := systemGET(t, e, "/api/v1/docs")
	require.Equal(t, http.StatusOK, page.Code)
	match := regexp.MustCompile(`apiDescriptionUrl="([^"]+)"`).FindStringSubmatch(page.Body.String())
	require.Len(t, match, 2)
	schema := systemGET(t, e, match[1])
	require.Equal(t, http.StatusOK, schema.Code, "API reference must load its advertised schema: %s", match[1])
	require.Contains(t, schema.Body.String(), "openapi: 3.1.0")
}

func TestPublishingConnectionsAvailableInEveryEdition(t *testing.T) {
	for _, edition := range []string{config.EditionCloud, config.EditionSelfHost, ""} {
		e := echo.New()
		api := humaecho.NewV4WithGroup(e, e.Group("/api/v1"), OpenAPIConfig("1.0.0"))
		RegisterHumaRoutes(api, RouteDeps{Edition: edition})
		catalog := systemGET(t, e, "/api/v1/capabilities")
		require.Equal(t, 200, catalog.Code)
		for _, network := range []string{"slack", "snapchat"} {
			require.Contains(t, catalog.Body.String(), `"provider":"`+network+`"`, "%s %s", edition, network)
		}
		for _, obsolete := range []string{"/accounts/zernio/discover", "/accounts/zernio/import"} {
			require.NotContains(t, api.OpenAPI().Paths, obsolete)
		}
		for _, path := range []string{"/accounts/zernio", "/accounts/zernio/profiles", "/accounts/zernio/connect", "/accounts/zernio/complete", "/accounts/slack/channel"} {
			require.Contains(t, api.OpenAPI().Paths, path, "%s %s", edition, path)
		}
	}
}

// emptyLedger knows no reviews, certifications or switched-off platforms.
type emptyLedger struct{ providerreadiness.Ledger }

func (emptyLedger) LatestApprovalReview(context.Context, providerreadiness.Subject) (*providerreadiness.ApprovalReview, error) {
	return nil, providerreadiness.ErrLedgerFactNotFound
}

func (emptyLedger) LatestCertification(context.Context, providerreadiness.Subject, providerreadiness.EvidenceKind, string) (*providerreadiness.CertificationEvidence, error) {
	return nil, providerreadiness.ErrLedgerFactNotFound
}

func (emptyLedger) EffectiveRuntimeControl(context.Context, providerreadiness.Subject, time.Time) (providerreadiness.RuntimeControl, error) {
	return providerreadiness.RuntimeControl{}, providerreadiness.ErrLedgerFactNotFound
}

func TestOnlyTheHostedServiceTellsStrangersWhichPlatformsAreOpen(t *testing.T) {
	t.Parallel()
	for edition, told := range map[string]bool{config.EditionCloud: true, config.EditionSelfHost: false} {
		e := echo.New()
		api := humaecho.NewV4WithGroup(e, e.Group("/api/v1"), OpenAPIConfig("1.0.0"))
		RegisterHumaRoutes(api, RouteDeps{Edition: edition, ProviderReadinessService: providerreadiness.NewService(
			emptyLedger{}, providerreadiness.ServiceOptions{
				DefaultControl:               providerreadiness.RuntimeControlStateEnabled,
				DynamicRegistrationProviders: []string{"mastodon"},
			},
		)})
		response := systemGET(t, e, "/api/v1/app/bootstrap")
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		var body map[string]any
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
		if told {
			require.Equal(t, []any{"mastodon"}, body["platforms"], edition)
		} else {
			require.NotContains(t, body, "platforms", edition)
		}
	}
}

// Customers read the contract this server serves, so it names PostCC; the
// generated contract files keep the upstream metadata.
func TestServedContractNamesPostCC(t *testing.T) {
	t.Parallel()
	e := echo.New()
	api := humaecho.NewV4WithGroup(e, e.Group("/api/v1"), OpenAPIConfig("1.0.0"))
	FinalizeOpenAPIContract(api)
	require.Equal(t, "https://app.openpo.st/api/v1", api.OpenAPI().Servers[0].URL, "the generated contract keeps upstream metadata")
	BrandServedContract(api)
	document := api.OpenAPI()
	require.Equal(t, "PostCC API", document.Info.Title)
	require.Equal(t, "https://getpostcc.com/terms", document.Info.TermsOfService)
	require.Equal(t, "support@getpostcc.com", document.Info.Contact.Email)
	require.Equal(t, "https://app.getpostcc.com/api/v1", document.Servers[0].URL)
	require.Equal(t, "/api/v1", document.Servers[1].URL)
	require.NotContains(t, document.Info.Description, "OpenPost")
}

// The whole served contract is read by customers: every summary and
// description names PostCC. What remains under the upstream name is what the
// server really uses on the wire, and nothing may join that list unnoticed.
func TestServedContractKeepsTheUpstreamNameOnlyInRealIdentifiers(t *testing.T) {
	t.Parallel()
	e := echo.New()
	api := humaecho.NewV4WithGroup(e, e.Group("/api/v1"), OpenAPIConfig("1.0.0"))
	RegisterHumaRoutes(api, RouteDeps{PublicProfilesEnabled: true})
	FinalizeOpenAPIContract(api)

	// The contract is serialized here, not fetched: the first fetch is cached.
	generated, err := json.Marshal(api.OpenAPI())
	require.NoError(t, err)
	require.Contains(t, string(generated), `"x-openpost-automation"`, "the generated contract keeps the key its generators read")
	require.Contains(t, string(generated), "OpenPost Image Editor")

	BrandServedContract(api)
	response := systemGET(t, e, "/api/v1/openapi.json")
	require.Equal(t, http.StatusOK, response.Code)
	served := response.Body.String()
	require.Contains(t, served, `"x-postcc-automation"`)
	require.Contains(t, served, "PostCC Image Editor")
	require.Contains(t, served, "Create a PostCC Image Editor design", "the article follows the name")
	require.Contains(t, served, "TXT value for _postcc.")
	require.NotContains(t, served, "PostCC GitHub", "the star count belongs to the upstream repository")

	remaining := map[string]struct{}{}
	for _, mention := range regexp.MustCompile(`(?i)[a-z0-9_.-]*open[\s_-]?post[a-z0-9_.-]*`).FindAllString(served, -1) {
		remaining[mention] = struct{}{}
	}
	require.Equal(t, map[string]struct{}{
		// The session cookie's name.
		"openpost_session": {},
		// A field of the provider capability answer.
		"openpost_queued": {},
		// An environment variable an instance admin sets.
		"OPENPOST_UPDATE_CHECK_ENABLED": {},
	}, remaining)

	// Every other form the contract is served in comes from the same document.
	require.NotContains(t, systemGET(t, e, "/api/v1/openapi.yaml").Body.String(), "OpenPost")
	require.NotContains(t, systemGET(t, e, "/api/v1/openapi-3.0.json").Body.String(), "OpenPost")

	// Requests are still checked against the values the server accepts.
	list := operationByID(t, api.OpenAPI(), "list-workspaces")
	require.Contains(t, list.Extensions, "x-postcc-automation")
}
