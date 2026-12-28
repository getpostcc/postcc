package handlers

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/labstack/echo/v4"
	"github.com/openpost/backend/internal/appclient"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/auth"
	"github.com/openpost/backend/internal/services/sessions"
	"github.com/openpost/backend/internal/testdb"
	"github.com/stretchr/testify/require"
)

func TestAnAccountRemembersWhereItCameFrom(t *testing.T) {
	t.Parallel()
	db := testdb.New(t)
	handler := NewAuthHandler(db, auth.NewService("sign-up-origin-test"), nil, nil, nil, false)
	handler.SetSessionService(sessions.NewService(db))
	server := echo.New()
	handler.Register(humaecho.NewV4WithGroup(server, server.Group("/api/v1"), huma.DefaultConfig("Test", "1.0.0")))
	register := func(name, origin string, app ...string) *models.UserSignUp {
		t.Helper()
		body := `{"email":"` + name + `@example.com","password":"password-1234"` + origin + `}`
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/auth/register", bytes.NewBufferString(body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("CF-IPCountry", "BR")
		for _, client := range app {
			request.Header.Set(appclient.Header, client)
		}
		response := httptest.NewRecorder()
		server.ServeHTTP(response, request)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		var row models.UserSignUp
		require.NoError(t, db.NewSelect().Model(&row).
			Where("user_id = (SELECT id FROM users WHERE email = ?)", name+"@example.com").Scan(t.Context()))
		return &row
	}

	campaign := register("campaign", `,"sign_up_origin":{"source":"Newsletter","medium":"email","campaign":"January","referrer":"www.reddit.com","landing_page":"/features/calendar/?utm_source=x"}`)
	require.Equal(t, "newsletter", *campaign.Source)
	require.Equal(t, []string{"web", "email", "email", "january", "reddit.com", "/features/calendar/", "BR"},
		[]string{campaign.Surface, campaign.Method, campaign.Medium, campaign.Campaign, campaign.Referrer, campaign.LandingPage, campaign.Country})

	direct := register("direct", `,"sign_up_origin":{"landing_page":"/pricing/"}`)
	require.NotNil(t, direct.Source)
	require.Empty(t, *direct.Source)

	silent := register("silent", "")
	require.Nil(t, silent.Source, "the browser asked not to be followed")
	require.Empty(t, silent.LandingPage)

	require.Equal(t, "ios", register("phone", "", "ios/1.0.0").Surface)

	odd := register("odd", `,"sign_up_origin":{"source":"\u0000<script>","landing_page":"https://evil.example/?token=1","referrer":"a b"}`)
	require.Equal(t, "<script>", *odd.Source, "what a visitor sends is stored as text and never refuses a sign-up")
	require.Empty(t, odd.LandingPage)
	require.Empty(t, odd.Referrer)
}

func TestAnAccountFromAppleRemembersWhereItCameFrom(t *testing.T) {
	t.Parallel()
	server := newAppleServer(t)
	server.signInOnIPhone()
	var row models.UserSignUp
	require.NoError(t, server.db.NewSelect().Model(&row).Scan(t.Context()))
	require.Equal(t, []string{appclient.IOS, "apple"}, []string{row.Surface, row.Method})
	require.Nil(t, row.Source, "nobody asked the phone")
}

func TestThePhoneAnAccountWasMadeOn(t *testing.T) {
	t.Parallel()
	const iPad = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 Safari/605.1.15"
	require.Equal(t, appclient.Web, signUpOrigin(t.Context(), nil, false).Surface)
	require.Equal(t, appclient.IOS, phoneOf(iPad))
	require.Equal(t, appclient.Android, phoneOf("Mozilla/5.0 (Linux; Android 16) Chrome/140"))
}

// The page a person lands on after a failed sign-in only sees the sign-in
// service, so the server tells it again what it knew.
func TestASignInThatFailsKeepsWhereThePersonCameFrom(t *testing.T) {
	t.Parallel()
	server := newNativeSignInServer(t)
	call := func(target string, cookies ...*http.Cookie) (*url.URL, []*http.Cookie) {
		t.Helper()
		request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/auth/oidc/google/"+target, nil)
		for _, cookie := range cookies {
			request.AddCookie(cookie)
		}
		response := httptest.NewRecorder()
		server.echo.ServeHTTP(response, request)
		location, err := url.Parse(response.Header().Get("Location"))
		require.NoError(t, err)
		return location, response.Result().Cookies()
	}
	came := url.Values{"from_source": {"youtube"}, "from_medium": {"social"}, "from_campaign": {"january"}, "from_site": {"youtube.com"}, "from_page": {"/channels/youtube/"}}
	began := func(query url.Values) url.Values {
		kept := url.Values{}
		for name := range came {
			if query.Has(name) {
				kept[name] = query[name]
			}
		}
		return kept
	}

	provider, binding := call("start?" + came.Encode())
	state := provider.Query().Get("state")
	require.NotEmpty(t, state)
	refused := "callback?" + url.Values{"error": {"access_denied"}, "state": {state}}.Encode()

	stranger, _ := call(refused)
	require.NotEmpty(t, stranger.Query().Get("oidc_error"))
	require.Empty(t, began(stranger.Query()), "another browser learns nothing")

	page, _ := call(refused, binding...)
	require.Equal(t, "/login", page.Path)
	require.NotEmpty(t, page.Query().Get("oidc_error"))
	require.Equal(t, came, began(page.Query()))

	// It fails at the very end as well, when the request is used up.
	unverified := googlePerson()
	unverified["email_verified"] = false
	server.provider.SetClaims(unverified)
	page, _ = call("callback?"+server.provider.Approve(provider.String()).Encode(), binding...)
	require.NotEmpty(t, page.Query().Get("oidc_error"))
	require.Equal(t, came, began(page.Query()))

	silent, binding := call("start")
	page, _ = call("callback?"+url.Values{"error": {"access_denied"}, "state": {silent.Query().Get("state")}}.Encode(), binding...)
	require.Empty(t, began(page.Query()), "nobody told")
}
