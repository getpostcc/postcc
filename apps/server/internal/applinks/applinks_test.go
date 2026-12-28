package applinks

import (
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"

	"github.com/openpost/backend/internal/userlanguage"
)

const (
	app         = "https://app.example.test"
	second      = "https://go.example.test"
	googleKey   = "AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89"
	uploadKey   = "11:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:22"
	fromSignIn  = "?code=one-time-code&for=signin"
	fromChannel = "?connection_id=claim-1&for=channel&platform=threads&status=authorized"
)

var signedApps = Config{
	PublicURL: app, LinkURL: second, IOSAppID: "ABCDE12345.com.example.app",
	AndroidPackage: "com.example.app", AndroidFingerprints: []string{googleKey, strings.ToLower(uploadKey)},
}

func serve(t *testing.T, cfg Config) func(method, address, language string) *httptest.ResponseRecorder {
	t.Helper()
	links, err := New(cfg)
	require.NoError(t, err)
	e := echo.New()
	links.RegisterRoutes(e)
	e.GET("/*", func(c echo.Context) error { return c.String(http.StatusOK, "the web app") })
	return func(method, address, language string) *httptest.ResponseRecorder {
		request := httptest.NewRequestWithContext(t.Context(), method, address, nil)
		request.Header.Set("Accept-Language", language)
		response := httptest.NewRecorder()
		e.ServeHTTP(response, request)
		return response
	}
}

func button(t *testing.T, response *httptest.ResponseRecorder) string {
	t.Helper()
	found := regexp.MustCompile(`<a href="([^"]*)"`).FindAllStringSubmatch(response.Body.String(), -1)
	require.Len(t, found, 1)
	return html.UnescapeString(found[0][1])
}

func TestReturnURL(t *testing.T) {
	require.Equal(t, app+"/app/return"+fromSignIn, ReturnURL(app+"/", ForSignIn, url.Values{"code": {"one-time-code"}}))
	require.Equal(t, app+"/app/return?for=channel&status=cancelled", ReturnURL(app, ForChannel, url.Values{"status": {"cancelled"}, "for": {"signin"}}))
}

func TestBothDomainsNameTheSignedApps(t *testing.T) {
	get := serve(t, signedApps)
	for _, domain := range []string{app, second} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			for _, path := range []string{"/.well-known/assetlinks.json", "/.well-known/apple-app-site-association"} {
				response := get(method, domain+path, "")
				require.Equal(t, http.StatusOK, response.Code, "%s %s%s", method, domain, path)
				require.Equal(t, "application/json", response.Header().Get("Content-Type"))
			}
		}
		require.JSONEq(t, `[{"relation":["delegate_permission/common.handle_all_urls"],"target":{"namespace":"android_app","package_name":"com.example.app","sha256_cert_fingerprints":["`+googleKey+`","`+uploadKey+`"]}}]`,
			get(http.MethodGet, domain+"/.well-known/assetlinks.json", "").Body.String())
		require.JSONEq(t, `{"applinks":{"details":[{"appIDs":["ABCDE12345.com.example.app"],"components":[{"/":"/app/return"}]}]},"webcredentials":{"apps":["ABCDE12345.com.example.app"]}}`,
			get(http.MethodGet, domain+"/.well-known/apple-app-site-association", "").Body.String())
	}
}

// Until the app is signed the files are there and name nobody.
func TestWithoutSignaturesTheFilesNameNoApp(t *testing.T) {
	get := serve(t, Config{PublicURL: app, AndroidPackage: "com.example.app"})
	require.JSONEq(t, `[]`, get(http.MethodGet, app+"/.well-known/assetlinks.json", "").Body.String())
	require.JSONEq(t, `{"applinks":{"details":[]},"webcredentials":{"apps":[]}}`, get(http.MethodGet, app+"/.well-known/apple-app-site-association", "").Body.String())
}

func TestMistakesInTheSettingsAreFoundAtStartup(t *testing.T) {
	for name, change := range map[string]func(*Config){
		"no https":              func(c *Config) { c.LinkURL = "http://go.example.test" },
		"a path":                func(c *Config) { c.LinkURL = "https://go.example.test/app" },
		"the app's own domain":  func(c *Config) { c.LinkURL = "https://APP.example.test" },
		"no team":               func(c *Config) { c.IOSAppID = "com.example.app" },
		"a SHA-1 fingerprint":   func(c *Config) { c.AndroidFingerprints = []string{googleKey[:59]} },
		"no colons":             func(c *Config) { c.AndroidFingerprints = []string{strings.ReplaceAll(googleKey, ":", "")} },
		"no package":            func(c *Config) { c.AndroidPackage = "" },
		"an invalid package":    func(c *Config) { c.AndroidPackage = "example app" },
		"a scheme of our own":   func(c *Config) { c.LinkURL = "postcc://open" },
		"a domain with a login": func(c *Config) { c.LinkURL = "https://user@go.example.test" },
	} {
		cfg := signedApps
		change(&cfg)
		_, err := New(cfg)
		require.Error(t, err, name)
	}
}

// A link to the domain the page is on stays in the browser on iPhones.
func TestTheButtonLeadsToTheOtherDomain(t *testing.T) {
	get := serve(t, signedApps)
	for _, query := range []string{fromSignIn, fromChannel, "?error=cancelled&for=signin"} {
		require.Equal(t, second+ReturnPath+query, button(t, get(http.MethodGet, app+ReturnPath+query, "en")))
		require.Equal(t, app+ReturnPath+query, button(t, get(http.MethodGet, second+ReturnPath+query, "en")))
	}
	require.Equal(t, second+ReturnPath, button(t, get(http.MethodGet, app+ReturnPath, "en")))
}

// Without a second domain the button opens the app through its scheme, which
// other apps can register too, so it says nothing.
func TestTheSchemeCarriesNoResult(t *testing.T) {
	get := serve(t, Config{PublicURL: app})
	response := get(http.MethodGet, app+ReturnPath+fromSignIn, "en")
	require.Equal(t, "postcc://open", button(t, response))
	require.NotContains(t, response.Body.String(), "one-time-code")
}

func TestThePageShowsAndKeepsNothing(t *testing.T) {
	get := serve(t, signedApps)
	long := strings.Repeat("x", maxValueLength+1)
	response := get(http.MethodGet, app+ReturnPath+fromSignIn+"&next=https://evil.example&platform="+url.QueryEscape(`"><script>alert(1)</script>`)+"&reason="+long, "en")
	require.Equal(t, http.StatusOK, response.Code)
	require.Equal(t, "no-store", response.Header().Get("Cache-Control"))
	require.Equal(t, "no-referrer", response.Header().Get("Referrer-Policy"))
	require.Contains(t, response.Header().Get("Content-Security-Policy"), "default-src 'none'")
	page := response.Body.String()
	require.NotContains(t, page, "<script")
	require.NotContains(t, page, "evil.example")
	require.NotContains(t, page, long)
	require.NotContains(t, regexp.MustCompile(`<[^>]*>`).ReplaceAllString(page, ""), "one-time-code", "it is in the button's address and nowhere else")
	require.Empty(t, response.Result().Cookies()) //nolint:bodyclose // a recorder has nothing to close
}

func TestThePageSpeaksEveryLanguageOfTheApp(t *testing.T) {
	get := serve(t, signedApps)
	languages := []string{"en", "es", "fr", "de", "it", "pl", "ru", "pt", "pt-BR", "tr", "ja", "ko", "zh", "ar"}
	require.Len(t, pageTexts, len(languages)+1, "the Slovak text waits until the app is offered in it")
	require.Empty(t, userlanguage.Normalize("sk"))
	require.Contains(t, get(http.MethodGet, app+ReturnPath, "sk").Body.String(), pageTexts["en"].Button)
	for _, language := range languages {
		require.Equal(t, language, userlanguage.Normalize(language))
		text := pageTexts[language]
		for _, part := range []string{text.Lead, text.Button, text.Hint} {
			require.NotEmpty(t, part, language)
		}
		page := get(http.MethodGet, app+ReturnPath, language).Body.String()
		require.Contains(t, page, html.EscapeString(text.Button), language)
		require.Contains(t, page, `lang="`+language+`"`)
		require.Equal(t, language == "ar", strings.Contains(page, `dir="rtl"`), language)
	}
	require.Contains(t, get(http.MethodGet, app+ReturnPath, "nl").Body.String(), pageTexts["en"].Button)
	require.Contains(t, get(http.MethodGet, app+ReturnPath, "zh-CN,zh;q=0.9").Body.String(), "回到 PostCC App")
}

// Nobody signs in on the second domain.
func TestTheSecondDomainServesNothingElse(t *testing.T) {
	get := serve(t, signedApps)
	for _, path := range []string{"/login", "/api/v1/auth/login", "/app/return/more", "/index.html"} {
		require.Equal(t, http.StatusNotFound, get(http.MethodGet, second+path, "").Code, path)
		require.Equal(t, http.StatusNotFound, get(http.MethodPost, second+path, "").Code, path)
	}
	require.Equal(t, http.StatusNotFound, get(http.MethodGet, "https://GO.example.test:443/login", "").Code)
	home := get(http.MethodGet, second+"/", "")
	require.Equal(t, http.StatusFound, home.Code)
	require.Equal(t, app, home.Header().Get("Location"))
	require.Equal(t, "the web app", get(http.MethodGet, app+"/login", "").Body.String())
	var files []any
	require.NoError(t, json.Unmarshal(get(http.MethodGet, second+"/.well-known/assetlinks.json", "").Body.Bytes(), &files))
}
