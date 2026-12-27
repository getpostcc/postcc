// Package fcm sends a push to one phone through Firebase Cloud Messaging's
// HTTP v1 API, which reaches iPhones and Android phones alike (PostCC).
//
// It is based on PostMovo's push sender (AGPL-3.0, see NOTICE.md). Google's
// documentation, read 2026-12-27:
// https://firebase.google.com/docs/reference/fcm/rest/v1/projects.messages,
// https://firebase.google.com/docs/cloud-messaging/error-codes and
// https://firebase.google.com/docs/cloud-messaging/migrate/tokens-to-fids.
package fcm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/jwt"

	"github.com/openpost/backend/internal/services/notifications"
)

const (
	messagingScope = "https://www.googleapis.com/auth/firebase.messaging"
	googleTokenURL = "https://oauth2.googleapis.com/token"
	apiURL         = "https://fcm.googleapis.com"
	// keepFor is how long Firebase holds a push for a phone that is off.
	keepFor        = 24 * time.Hour
	requestTimeout = 20 * time.Second
	// overloadedDelay is the least time Google asks to wait after a rate limit.
	overloadedDelay = time.Minute
	maxAnswer       = 1 << 16
)

// Sender sends pushes for one Firebase project.
type Sender struct {
	endpoint string
	client   *http.Client
}

// New reads a service account key. An empty key returns nil: pushes are off.
func New(serviceAccount string) (*Sender, error) { return newSender(serviceAccount, apiURL) }

func newSender(serviceAccount, api string) (*Sender, error) {
	if strings.TrimSpace(serviceAccount) == "" {
		return nil, nil
	}
	var account struct {
		Type         string `json:"type"`
		ProjectID    string `json:"project_id"`
		ClientEmail  string `json:"client_email"`
		PrivateKey   string `json:"private_key"`
		PrivateKeyID string `json:"private_key_id"`
		TokenURI     string `json:"token_uri"`
	}
	// The key itself must never reach an error text.
	if json.Unmarshal([]byte(serviceAccount), &account) != nil || account.Type != "service_account" ||
		account.ProjectID == "" || account.ClientEmail == "" || account.PrivateKey == "" {
		return nil, errors.New("it must be the JSON key of a Google service account")
	}
	if account.TokenURI == "" {
		account.TokenURI = googleTokenURL
	}
	credentials := &jwt.Config{
		Email: account.ClientEmail, PrivateKey: []byte(account.PrivateKey), PrivateKeyID: account.PrivateKeyID,
		Scopes: []string{messagingScope}, TokenURL: account.TokenURI,
	}
	base := &http.Client{Timeout: requestTimeout}
	client := credentials.Client(context.WithValue(context.Background(), oauth2.HTTPClient, base))
	client.Timeout = requestTimeout
	return &Sender{
		endpoint: strings.TrimRight(api, "/") + "/v1/projects/" + url.PathEscape(account.ProjectID) + "/messages:send",
		client:   client,
	}, nil
}

type message struct {
	// FID is a Firebase installation ID, which replaces the older registration
	// Token. An app sends one or the other, depending on its Firebase version.
	FID          string            `json:"fid,omitempty"`
	Token        string            `json:"token,omitempty"`
	Notification text              `json:"notification"`
	Data         map[string]string `json:"data,omitempty"`
	Android      android           `json:"android"`
	APNS         apns              `json:"apns"`
}

type text struct {
	Title string `json:"title"`
	Body  string `json:"body,omitempty"`
}

type android struct {
	Priority     string              `json:"priority"`
	TTL          string              `json:"ttl"`
	Notification androidNotification `json:"notification"`
}

type androidNotification struct {
	ChannelID string `json:"channelId,omitempty"`
	Tag       string `json:"tag,omitempty"`
}

type apns struct {
	Headers map[string]string `json:"headers,omitempty"`
	Payload struct {
		APS struct {
			Sound    string `json:"sound"`
			ThreadID string `json:"thread-id,omitempty"`
		} `json:"aps"`
	} `json:"payload"`
}

func newMessage(push notifications.PushMessage) message {
	out := message{
		Notification: text{Title: push.Title, Body: push.Body},
		Data:         push.Data,
		Android: android{
			Priority: "HIGH", TTL: strconv.Itoa(int(keepFor.Seconds())) + "s",
			// The tag, like Apple's collapse ID, replaces a push that arrives twice.
			Notification: androidNotification{ChannelID: push.Channel, Tag: push.ID},
		},
	}
	// Registration tokens contain a colon, installation IDs never do.
	if strings.Contains(push.Token, ":") {
		out.Token = push.Token
	} else {
		out.FID = push.Token
	}
	if push.ID != "" {
		out.APNS.Headers = map[string]string{"apns-collapse-id": push.ID}
	}
	out.APNS.Payload.APS.Sound, out.APNS.Payload.APS.ThreadID = "default", push.Channel
	return out
}

// SendPush delivers one push. A token Firebase no longer knows answers
// notifications.ErrPushDeviceGone. No error quotes the token.
func (s *Sender) SendPush(ctx context.Context, push notifications.PushMessage) error {
	body, err := json.Marshal(map[string]any{"message": newMessage(push)})
	if err != nil {
		return errors.New("encode push message")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, s.endpoint, bytes.NewReader(body))
	if err != nil {
		return errors.New("build push request")
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := s.client.Do(request)
	if err != nil {
		var denied *oauth2.RetrieveError
		if errors.As(err, &denied) {
			return errors.New("the push service account was refused by Google")
		}
		return errors.New("the push service could not be reached")
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, maxAnswer))
		return nil
	}
	return failure(response)
}

func failure(response *http.Response) error {
	var answer struct {
		Error struct {
			Status  string `json:"status"`
			Details []struct {
				ErrorCode       string `json:"errorCode"`
				FieldViolations []struct {
					Field string `json:"field"`
				} `json:"fieldViolations"`
			} `json:"details"`
		} `json:"error"`
	}
	_ = json.NewDecoder(io.LimitReader(response.Body, maxAnswer)).Decode(&answer)
	code := answer.Error.Status
	for _, detail := range answer.Error.Details {
		if detail.ErrorCode != "" {
			code = detail.ErrorCode
		}
		// A malformed token is reported as a bad field, not with its own code.
		for _, violation := range detail.FieldViolations {
			if violation.Field == "message.fid" || violation.Field == "message.token" {
				return notifications.ErrPushDeviceGone
			}
		}
	}
	reason := fmt.Sprintf("the push service answered %d %s", response.StatusCode, code)
	switch {
	case code == "UNREGISTERED", code == "SENDER_ID_MISMATCH":
		return notifications.ErrPushDeviceGone
	case response.StatusCode == http.StatusTooManyRequests:
		return &notifications.PushDelayError{Reason: reason, Delay: max(overloadedDelay, retryAfter(response))}
	case response.StatusCode >= http.StatusInternalServerError:
		return &notifications.PushDelayError{Reason: reason, Delay: retryAfter(response)}
	}
	return errors.New(reason)
}

func retryAfter(response *http.Response) time.Duration {
	value := strings.TrimSpace(response.Header.Get("Retry-After"))
	if seconds, err := strconv.Atoi(value); err == nil && seconds > 0 {
		return time.Duration(seconds) * time.Second
	}
	if at, err := http.ParseTime(value); err == nil {
		return max(0, time.Until(at))
	}
	return 0
}
