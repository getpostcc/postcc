package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// metaTokenInspection is what debug_token says about a token of this app.
type metaTokenInspection struct {
	AppID   string `json:"app_id"`
	IsValid bool   `json:"is_valid"`
	Type    string `json:"type"`
	// UserID is the person who granted the token, also when it is a Page's.
	UserID json.RawMessage `json:"user_id"`
}

func (t metaTokenInspection) userID() string {
	id := strings.Trim(string(t.UserID), `"`)
	if id == "" || strings.Trim(id, "0123456789") != "" || strings.Trim(id, "0") == "" {
		return ""
	}
	return id
}

// inspectMetaToken asks as the app, so an expired token can be inspected too.
// https://developers.facebook.com/docs/graph-api/reference/debug_token/
func inspectMetaToken(ctx context.Context, graphURL func(string) string, clientID, clientSecret, label, token string) (metaTokenInspection, error) {
	query := url.Values{
		"input_token":         {token},
		oauthParamAccessToken: {clientID + "|" + clientSecret},
	}
	body, err := doMetaRequest(ctx, http.MethodGet, graphURL("debug_token")+"?"+query.Encode(), nil, nil)
	if err != nil {
		return metaTokenInspection{}, fmt.Errorf("%s token inspection: %w", label, err)
	}
	var response struct {
		Data  metaTokenInspection `json:"data"`
		Error json.RawMessage     `json:"error"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return metaTokenInspection{}, fmt.Errorf("decoding %s token inspection: %w", label, err)
	}
	if err := metaGraphEmbeddedError(response.Error); err != nil {
		return metaTokenInspection{}, fmt.Errorf("%s token inspection: %w", label, err)
	}
	return response.Data, nil
}

// RevokeAuthorization withdraws everything the person who connected the Page
// granted this app.
func (f *FacebookAdapter) RevokeAuthorization(ctx context.Context, accessToken string) error {
	return revokeMetaAuthorization(ctx, f.graphURL, f.clientID, f.clientSecret, "facebook", accessToken)
}

// RevokeAuthorization withdraws what the person granted this app through
// Facebook Login. Meta documents no such request for Instagram Login: there
// the person removes the app in their Instagram settings.
func (i *InstagramAdapter) RevokeAuthorization(ctx context.Context, accessToken string) error {
	if i.instagramLogin {
		return fmt.Errorf("instagram login has no request that withdraws an authorization: %w", ErrRevocationRefused)
	}
	return revokeMetaAuthorization(ctx, i.graphURL, i.clientID, i.clientSecret, "instagram", accessToken)
}

// revokeMetaAuthorization revokes the login behind a Page token. Only a user
// or the app may ask for that, and only the Page's token is stored, so the app
// asks for the person the token names.
// https://developers.facebook.com/docs/facebook-login/guides/permissions/request-revoke
func revokeMetaAuthorization(ctx context.Context, graphURL func(string) string, clientID, clientSecret, label, accessToken string) error {
	inspected, err := inspectMetaToken(ctx, graphURL, clientID, clientSecret, label, accessToken)
	if err != nil {
		return metaRevocationError(err, ErrRevocationRefused)
	}
	// A person whose token expired still has the app in their settings.
	definite := ErrRevocationRefused
	if !inspected.IsValid {
		definite = ErrAuthorizationAlreadyInvalid
	}
	person := inspected.userID()
	if person == "" || inspected.Type == "SYSTEM_USER" {
		return fmt.Errorf("%s token names nobody whose login can be revoked: %w", label, definite)
	}
	query := url.Values{oauthParamAccessToken: {clientID + "|" + clientSecret}}
	body, err := doMetaRequest(ctx, http.MethodDelete, graphURL(person+"/permissions")+"?"+query.Encode(), nil, nil)
	if err != nil {
		return metaRevocationError(fmt.Errorf("%s login revocation: %w", label, err), definite)
	}
	var answer struct {
		Success *bool           `json:"success"`
		Error   json.RawMessage `json:"error"`
	}
	// Older Graph versions answer with a bare true.
	if json.Unmarshal(body, &answer) != nil {
		return nil
	}
	if err := metaGraphEmbeddedError(answer.Error); err != nil {
		return metaRevocationError(fmt.Errorf("%s login revocation: %w", label, err), definite)
	}
	if answer.Success != nil && !*answer.Success {
		return fmt.Errorf("%s login revocation was not carried out: %w", label, definite)
	}
	return nil
}

// metaRevocationError keeps an outage or a rate limit retryable. Any other
// answer stays the same when asked again, so it must not keep a person from
// removing the connection here.
func metaRevocationError(err, definite error) error {
	err = normalizeMetaPublishError(err)
	var providerErr *HTTPError
	if !errors.As(err, &providerErr) || providerErr.StatusCode == http.StatusTooManyRequests || isMetaServerStatus(providerErr.StatusCode) {
		return err
	}
	return fmt.Errorf("%w: %w", definite, err)
}
