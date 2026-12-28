// Package applinks brings a person from the phone's browser back into the
// phone app (PostCC).
//
// A sign-in and an account connection end at one fixed https address. The
// system hands it to the app only when the app carries our signature, which it
// checks against the two files served here. Any app can register a scheme such
// as postcc://, so no result ever travels in one: it opens the app and says
// nothing.
//
// When the system does not recognise the address, the browser shows a page with
// a button instead. A link to the domain a page is already on stays in the
// browser on iPhones, so the button leads to the same address on a second
// domain, which the app is registered for as well.
package applinks

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/labstack/echo/v4"

	"github.com/openpost/backend/internal/productbrand"
	"github.com/openpost/backend/internal/userlanguage"
)

const (
	// ReturnPath is the address the app is opened with, on both domains.
	ReturnPath = "/app/return"

	androidPath = "/.well-known/assetlinks.json"
	applePath   = "/.well-known/apple-app-site-association"

	// ForSignIn and ForChannel tell the app what came back.
	ForSignIn  = "signin"
	ForChannel = "channel"

	maxValueLength = 512
)

// returned are the values the page hands on to the app. It passes nothing else.
var returned = []string{"for", "code", "error", "platform", "status", "reason", "connection_id"}

var (
	appleAppID         = regexp.MustCompile(`^[A-Z0-9]{10}\.[A-Za-z0-9.-]+$`)
	androidPackage     = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z][A-Za-z0-9_]*)+$`)
	androidFingerprint = regexp.MustCompile(`^[0-9A-F]{2}(:[0-9A-F]{2}){31}$`)
)

// ReturnURL is the address that ends a sign-in or a connection the app started.
func ReturnURL(publicURL, purpose string, values url.Values) string {
	query := url.Values{}
	for name := range values {
		query.Set(name, values.Get(name))
	}
	query.Set("for", purpose)
	return strings.TrimRight(publicURL, "/") + ReturnPath + "?" + query.Encode()
}

// Config says which signed apps the addresses belong to. Whatever is still
// unknown stays empty: the files then name no app and the page still works.
type Config struct {
	PublicURL string
	// LinkURL is the second domain, such as https://go.getpostcc.com.
	LinkURL string
	// IOSAppID is the team ID and the bundle ID, such as
	// ABCDE12345.com.getpostcc.app.
	IOSAppID       string
	AndroidPackage string
	// AndroidFingerprints are the SHA-256 fingerprints of the certificates the
	// app is signed with: all of Google's and the one for uploads.
	AndroidFingerprints []string
}

// Links serves the two files and the page.
type Links struct {
	publicURL    string
	linkURL      string
	linkHost     string
	androidFile  []byte
	appleFile    []byte
	pageTemplate *template.Template
}

// New checks the configuration, so that a mistyped fingerprint is found at
// startup and not by the first person who cannot sign in.
func New(cfg Config) (*Links, error) {
	links := &Links{publicURL: strings.TrimRight(strings.TrimSpace(cfg.PublicURL), "/"), pageTemplate: pageTemplate}
	if raw := strings.TrimRight(strings.TrimSpace(cfg.LinkURL), "/"); raw != "" {
		parsed, err := url.Parse(raw)
		if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
			return nil, fmt.Errorf("the app link address must be an https address without a path")
		}
		links.linkURL, links.linkHost = raw, strings.ToLower(parsed.Hostname())
		if public, err := url.Parse(links.publicURL); err == nil && strings.EqualFold(public.Hostname(), links.linkHost) {
			return nil, fmt.Errorf("the app link address must be on another domain than the app's own")
		}
	}
	var err error
	if links.androidFile, err = assetLinks(cfg); err != nil {
		return nil, err
	}
	links.appleFile, err = siteAssociation(strings.TrimSpace(cfg.IOSAppID))
	return links, err
}

type assetLink struct {
	Relation []string `json:"relation"`
	Target   struct {
		Namespace    string   `json:"namespace"`
		PackageName  string   `json:"package_name"`
		Fingerprints []string `json:"sha256_cert_fingerprints"`
	} `json:"target"`
}

func assetLinks(cfg Config) ([]byte, error) {
	statements := []assetLink{}
	fingerprints := make([]string, 0, len(cfg.AndroidFingerprints))
	for _, fingerprint := range cfg.AndroidFingerprints {
		fingerprint = strings.ToUpper(strings.TrimSpace(fingerprint))
		if fingerprint == "" {
			continue
		}
		if !androidFingerprint.MatchString(fingerprint) {
			return nil, fmt.Errorf("an Android certificate fingerprint must be 32 hexadecimal pairs separated by colons")
		}
		fingerprints = append(fingerprints, fingerprint)
	}
	if len(fingerprints) > 0 {
		name := strings.TrimSpace(cfg.AndroidPackage)
		if !androidPackage.MatchString(name) {
			return nil, fmt.Errorf("the Android package name is missing or invalid")
		}
		statement := assetLink{Relation: []string{"delegate_permission/common.handle_all_urls"}}
		statement.Target.Namespace = "android_app"
		statement.Target.PackageName = name
		statement.Target.Fingerprints = fingerprints
		statements = append(statements, statement)
	}
	return json.Marshal(statements)
}

type appleDetail struct {
	AppIDs     []string            `json:"appIDs"`
	Components []map[string]string `json:"components"`
}

type appleAssociation struct {
	AppLinks struct {
		Details []appleDetail `json:"details"`
	} `json:"applinks"`
	// WebCredentials lets the system's sign-in window end at our address.
	WebCredentials struct {
		Apps []string `json:"apps"`
	} `json:"webcredentials"`
}

func siteAssociation(appID string) ([]byte, error) {
	var association appleAssociation
	association.AppLinks.Details = []appleDetail{}
	association.WebCredentials.Apps = []string{}
	if appID != "" {
		if !appleAppID.MatchString(appID) {
			return nil, fmt.Errorf("the iPhone app must be named by its team ID and bundle ID, such as ABCDE12345.com.example.app")
		}
		association.AppLinks.Details = append(association.AppLinks.Details, appleDetail{
			AppIDs: []string{appID}, Components: []map[string]string{{"/": ReturnPath}},
		})
		association.WebCredentials.Apps = append(association.WebCredentials.Apps, appID)
	}
	return json.Marshal(association)
}

// LinkURL is the second domain's address, or "" when there is none.
func (l *Links) LinkURL() string { return l.linkURL }

// RegisterRoutes serves the files and the page.
func (l *Links) RegisterRoutes(e *echo.Echo) {
	e.Pre(l.onlyLinks)
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		e.Add(method, androidPath, serveFile(l.androidFile))
		e.Add(method, applePath, serveFile(l.appleFile))
		e.Add(method, ReturnPath, l.servePage)
	}
}

// onlyLinks keeps the second domain to what it is for: nobody signs in there.
func (l *Links) onlyLinks(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		if l.linkHost == "" || requestHost(c.Request()) != l.linkHost {
			return next(c)
		}
		switch c.Request().URL.Path {
		case androidPath, applePath, ReturnPath:
			return next(c)
		case "", "/":
			return c.Redirect(http.StatusFound, l.publicURL)
		}
		return c.NoContent(http.StatusNotFound)
	}
}

func requestHost(request *http.Request) string {
	host := request.Host
	if name, _, err := net.SplitHostPort(host); err == nil {
		host = name
	}
	return strings.TrimSuffix(strings.ToLower(host), ".")
}

func serveFile(content []byte) echo.HandlerFunc {
	return func(c echo.Context) error {
		c.Response().Header().Set(echo.HeaderCacheControl, "public, max-age=3600")
		return c.Blob(http.StatusOK, echo.MIMEApplicationJSON, content)
	}
}

//go:embed page.html
var pageSource string

//go:embed page_text.json
var pageTextFile []byte

var pageTemplate = template.Must(template.New("return").Parse(pageSource))

type pageText struct {
	Lead   string `json:"lead"`
	Button string `json:"button"`
	Hint   string `json:"hint"`
}

var pageTexts = func() map[string]pageText {
	texts := map[string]pageText{}
	if err := json.Unmarshal(pageTextFile, &texts); err != nil {
		panic(err)
	}
	return texts
}()

func (l *Links) servePage(c echo.Context) error {
	request := c.Request()
	language := userlanguage.FromRequest(request.Header.Get("Cookie"), request.Header.Get("Accept-Language"))
	text, found := pageTexts[language]
	if !found {
		language, text = "en", pageTexts["en"]
	}
	direction := "ltr"
	if language == "ar" {
		direction = "rtl"
	}
	var page bytes.Buffer
	if err := l.pageTemplate.Execute(&page, map[string]any{
		"Language": language, "Direction": direction, "Product": productbrand.Name, "Text": text,
		// The scheme is ours and the rest is encoded, so this is no address a
		// visitor could have chosen.
		"Address": template.URL(l.buttonAddress(request)), //nolint:gosec // see above
	}); err != nil {
		return err
	}
	header := c.Response().Header()
	header.Set(echo.HeaderCacheControl, "no-store")
	header.Set("Referrer-Policy", "no-referrer")
	header.Set("X-Robots-Tag", "noindex")
	header.Set(echo.HeaderContentSecurityPolicy, "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	return c.HTMLBlob(http.StatusOK, page.Bytes())
}

// buttonAddress leads to the same address on the other domain. Without a second
// domain the button can only open the app, which then starts again.
func (l *Links) buttonAddress(request *http.Request) string {
	target := l.linkURL
	switch {
	case l.linkURL == "":
		return productbrand.AppOpenURL
	case requestHost(request) == l.linkHost:
		target = l.publicURL
	}
	given, query := request.URL.Query(), url.Values{}
	for _, name := range returned {
		if value := given.Get(name); value != "" && len(value) <= maxValueLength {
			query.Set(name, value)
		}
	}
	if len(query) == 0 {
		return target + ReturnPath
	}
	return target + ReturnPath + "?" + query.Encode()
}
