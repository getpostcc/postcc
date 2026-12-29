package platform

// What Dribbble, Kick, Tumblr, Twitch and Whop share: all five sign in
// through an ordinary OAuth 2.0 redirect to one registered app.
// Ported from PostMovo, commit 3249c1e (see NOTICE.md).

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/openpost/backend/internal/textutil"
)

// PKCEAuthorizer is an adapter whose sign-in needs a PKCE verifier. The
// caller keeps the verifier encrypted in the one-time OAuth state and hands it
// back to ExchangeCode as extra["code_verifier"].
type PKCEAuthorizer interface {
	Adapter
	PKCEAuthorizationURL(state, codeVerifier string) string
}

const oauthParamCodeVerifier = "code_verifier"

// oauthNetworkApp is one registered app and its OAuth endpoints. Embedding it
// gives an adapter the whole sign-in.
type oauthNetworkApp struct {
	name         string
	clientID     string
	clientSecret string
	redirectURI  string
	authorizeURL string
	tokenURL     string
	// jsonToken is set where the token request is documented as JSON, not a form.
	jsonToken bool
	scopes    []string
}

func (a oauthNetworkApp) AuthorizationGrantDescriptor() AuthorizationGrantDescriptor {
	return AuthorizationGrantDescriptor{
		ProjectID:     a.clientID,
		ExecutionMode: "oauth2",
		Evidence:      map[string]string{"protocol": "oauth2", "exchange": oauthGrantAuthCode},
	}
}

func (a oauthNetworkApp) authorizationURL(state string, extra url.Values) string {
	query := url.Values{
		oauthParamClientID:    {a.clientID},
		oauthParamRedirectURI: {a.redirectURI},
		"response_type":       {oauthResponseType},
		"scope":               {strings.Join(a.scopes, " ")},
		"state":               {state},
	}
	for key, values := range extra {
		query[key] = values
	}
	return a.authorizeURL + "?" + query.Encode()
}

func (a oauthNetworkApp) GenerateAuthURL(state string) (string, map[string]string) {
	return a.authorizationURL(state, nil), nil
}

// pkceChallenge is the S256 challenge of RFC 7636.
func pkceChallenge(codeVerifier string) url.Values {
	digest := sha256.Sum256([]byte(codeVerifier))
	return url.Values{
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(digest[:])},
		"code_challenge_method": {"S256"},
	}
}

func (a oauthNetworkApp) ExchangeCode(ctx context.Context, code string, extra map[string]string) (*TokenResult, error) {
	if strings.TrimSpace(code) == "" {
		return nil, fmt.Errorf("%s token exchange requires an authorization code", a.name)
	}
	values := map[string]string{
		grantType:             oauthGrantAuthCode,
		oauthParamCode:        code,
		oauthParamRedirectURI: a.redirectURI,
	}
	if verifier := extra[oauthParamCodeVerifier]; verifier != "" {
		values[oauthParamCodeVerifier] = verifier
	}
	return a.token(ctx, values, "token exchange")
}

// exchangePKCECode refuses a code that arrives without its verifier.
func (a oauthNetworkApp) exchangePKCECode(ctx context.Context, code string, extra map[string]string) (*TokenResult, error) {
	if extra[oauthParamCodeVerifier] == "" {
		return nil, fmt.Errorf("%s token exchange requires a PKCE verifier", a.name)
	}
	return a.ExchangeCode(ctx, code, extra)
}

func (oauthNetworkApp) RefreshCapability() RefreshCapability {
	return RefreshCapability{Supported: true, CredentialSource: RefreshCredentialRefreshToken}
}

func (a oauthNetworkApp) RefreshToken(ctx context.Context, input RefreshTokenInput) (*TokenResult, error) {
	if strings.TrimSpace(input.RefreshToken) == "" {
		return nil, fmt.Errorf("%s refresh requires a refresh token", a.name)
	}
	return a.token(ctx, map[string]string{
		grantType:         oauthGrantRefresh,
		oauthGrantRefresh: input.RefreshToken,
	}, "token refresh")
}

func (a oauthNetworkApp) token(ctx context.Context, values map[string]string, step string) (*TokenResult, error) {
	values[oauthParamClientID] = a.clientID
	values[oauthParamClientSecret] = a.clientSecret
	send := DoFormURLEncoded
	if a.jsonToken {
		send = func(ctx context.Context, method, address string, values, headers map[string]string) ([]byte, error) {
			return DoJSON(ctx, method, address, values, headers)
		}
	}
	body, err := send(ctx, http.MethodPost, a.tokenURL, values, nil)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", a.name, step, err)
	}
	var response struct {
		AccessToken  string      `json:"access_token"`
		RefreshToken string      `json:"refresh_token"`
		ExpiresIn    json.Number `json:"expires_in"`
		// Twitch lists scopes as an array, the others as one string.
		Scope json.RawMessage `json:"scope"`
	}
	if json.Unmarshal(body, &response) != nil || strings.TrimSpace(response.AccessToken) == "" {
		return nil, fmt.Errorf("%s %s returned no access token", a.name, step)
	}
	expires, _ := response.ExpiresIn.Int64()
	return &TokenResult{
		AccessToken:  response.AccessToken,
		RefreshToken: response.RefreshToken,
		ExpiresIn:    int(expires),
		TokenType:    tokenTypeBearer,
		Extra:        map[string]string{"scope": oauthScopeText(response.Scope)},
	}, nil
}

func oauthScopeText(raw json.RawMessage) string {
	var list []string
	if json.Unmarshal(raw, &list) == nil {
		return strings.Join(list, " ")
	}
	var text string
	_ = json.Unmarshal(raw, &text)
	return text
}

// UploadMedia is refused: these networks take files with the post or not at all.
func (a oauthNetworkApp) UploadMedia(context.Context, string, string, string, io.Reader) (string, error) {
	return "", fmt.Errorf("%s has no separate media upload", a.name)
}

// oauthNetworkContract is the app contract of these networks. ValidateAppConfig
// enforces it before an adapter is built.
func oauthNetworkContract(provider string) ProviderAppContract {
	return ProviderAppContract{
		Provider: provider, ConnectionMode: ConnectionModeOAuth,
		RequiredFields: []string{"client_id", "client_secret", "redirect_uri"}, AdapterBacked: true,
	}
}

func oauthNetworkProfile(id, username, displayName, avatar string) (*UserProfile, error) {
	if id == "" || username == "" {
		return nil, errors.New("the network returned no profile")
	}
	return &UserProfile{ID: id, Username: username, DisplayName: textutil.FirstNonEmpty(displayName, username), AvatarURL: avatar}, nil
}

// oauthNetworkContentURL is the public page of a post. Chat messages and Whop
// posts have none that the stored ID leads to.
func oauthNetworkContentURL(provider, externalID string) string {
	switch provider {
	case providerDribbble:
		return dribbbleContentURL(externalID)
	case providerTumblr:
		return tumblrContentURL(externalID)
	default:
		return ""
	}
}

// alreadyInvalid recognises the answer to revoking a dead token. The caller
// then goes on to the refresh token, which may still be alive. A refusal of our
// own app says nothing about the token.
func alreadyInvalid(err error, statuses ...int) error {
	var providerErr *HTTPError
	if errors.As(err, &providerErr) && slices.Contains(statuses, providerErr.StatusCode) && providerErr.Code != "invalid_client" {
		return fmt.Errorf("%w: %w", ErrAuthorizationAlreadyInvalid, err)
	}
	return err
}

// networkTags reads the tags setting, stored as a list or as separated text.
func networkTags(settings map[string]interface{}) []string {
	var raw []string
	switch value := settings["tags"].(type) {
	case []string:
		raw = value
	case []interface{}:
		for _, item := range value {
			if text, ok := item.(string); ok {
				raw = append(raw, text)
			}
		}
	case string:
		raw = strings.FieldsFunc(value, func(r rune) bool { return r == ',' || r == '\n' })
	}
	tags := make([]string, 0, len(raw))
	seen := map[string]bool{}
	for _, item := range raw {
		item = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(item), "#"))
		if key := strings.ToLower(item); item != "" && !seen[key] {
			seen[key] = true
			tags = append(tags, item)
		}
	}
	return tags
}

// networkMediaTimeout covers a request that carries a video.
const networkMediaTimeout = 10 * time.Minute

// streamNetworkForm sends a form while it is written, so a video never sits in
// memory as a whole. A refusal returns its body as well, so the caller can
// read the network's own reason.
func streamNetworkForm(ctx context.Context, endpoint string, headers map[string]string, write func(*multipart.Writer) error) ([]byte, error) {
	reader, writer := io.Pipe()
	form := multipart.NewWriter(writer)
	headers[headerContentType] = form.FormDataContentType()
	written := make(chan struct{})
	var formErr error
	go func() {
		// A form that failed is not closed. Its end is what tells the network
		// that it has the whole post.
		if formErr = write(form); formErr == nil {
			formErr = form.Close()
		}
		_ = writer.CloseWithError(formErr)
		close(written)
	}()
	client := *httpClient
	client.Timeout = networkMediaTimeout
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, _, err := sendProviderRequest(ctx, &client, http.MethodPost, endpoint, reader, headers)
	// The files belong to the caller, so nothing may still read them.
	_ = reader.Close()
	<-written
	var local *LocalMediaError
	if err != nil && errors.As(formErr, &local) {
		return nil, local
	}
	return response, err
}

// localFile marks what goes wrong while our own file is read, which a failed
// write to the network would otherwise look like.
type localFile struct{ io.Reader }

func (f localFile) Read(buffer []byte) (int, error) {
	count, err := f.Reader.Read(buffer)
	if err != nil && !errors.Is(err, io.EOF) {
		err = &LocalMediaError{Err: err}
	}
	return count, err
}

func writeNetworkFormPart(form *multipart.Writer, field, filename, mimeType string, content io.Reader) error {
	disposition := `form-data; name="` + field + `"`
	if filename != "" {
		disposition += `; filename="` + strings.NewReplacer(`"`, "", "\\", "", "\r", "", "\n", "").Replace(filename) + `"`
	}
	part, err := form.CreatePart(textproto.MIMEHeader{"Content-Disposition": {disposition}, headerContentType: {mimeType}})
	if err != nil {
		return err
	}
	_, err = io.Copy(part, localFile{content})
	return err
}
