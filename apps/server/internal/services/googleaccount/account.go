// Package googleaccount signs requests to Google's APIs with the JSON key of a
// service account (PostCC).
package googleaccount

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/jwt"
)

const tokenURL = "https://oauth2.googleapis.com/token"

// Account is what a service account key says about itself.
type Account struct {
	ProjectID string
	Email     string
}

// Client reads a key and returns an HTTP client that is signed in with it for
// one scope. No error quotes the key.
func Client(key, scope string, timeout time.Duration) (*http.Client, Account, error) {
	var account struct {
		Type         string `json:"type"`
		ProjectID    string `json:"project_id"`
		ClientEmail  string `json:"client_email"`
		PrivateKey   string `json:"private_key"`
		PrivateKeyID string `json:"private_key_id"`
		TokenURI     string `json:"token_uri"`
	}
	if json.Unmarshal([]byte(key), &account) != nil || account.Type != "service_account" ||
		account.ProjectID == "" || account.ClientEmail == "" || account.PrivateKey == "" {
		return nil, Account{}, errors.New("it must be the JSON key of a Google service account")
	}
	if account.TokenURI == "" {
		account.TokenURI = tokenURL
	}
	credentials := &jwt.Config{
		Email: account.ClientEmail, PrivateKey: []byte(account.PrivateKey), PrivateKeyID: account.PrivateKeyID,
		Scopes: []string{scope}, TokenURL: account.TokenURI,
	}
	base := &http.Client{Timeout: timeout}
	client := credentials.Client(context.WithValue(context.Background(), oauth2.HTTPClient, base))
	client.Timeout = timeout
	return client, Account{ProjectID: account.ProjectID, Email: account.ClientEmail}, nil
}
