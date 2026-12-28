// Package appclient reads which phone app, if any, sent a request.
package appclient

import (
	"context"
	"regexp"
	"strconv"
	"strings"
)

// Header names the app and its version on every request the phone app sends,
// for example "ios/1.0.0".
const Header = "X-PostCC-App"

// How a session or an event names the client it came from.
const (
	Web     = "web"
	IOS     = "ios"
	Android = "android"
	// Other is an AI assistant, the API or the server itself.
	Other = "other"
)

// Client is what sent a request, mostly a phone app. Version is empty when the
// app sent none that can be read, and for everything that is no app.
type Client struct {
	Platform string
	Version  string
}

var versionPattern = regexp.MustCompile(`^[0-9]{1,6}(\.[0-9]{1,6}){0,3}$`)

// Parse reads a Header value. A header that names no known app is not one.
func Parse(header string) (Client, bool) {
	platform, version, _ := strings.Cut(strings.TrimSpace(header), "/")
	platform = strings.ToLower(strings.TrimSpace(platform))
	if !IsApp(platform) {
		return Client{}, false
	}
	version = strings.TrimSpace(version)
	if !IsVersion(version) {
		version = ""
	}
	return Client{Platform: platform, Version: version}, true
}

// IsVersion reports whether a text is a version number, such as 1.4.0.
func IsVersion(version string) bool { return versionPattern.MatchString(version) }

// Older reports whether version comes before other. Missing parts count as 0,
// and nothing is older or newer than something that is no version number.
func Older(version, other string) bool {
	if !IsVersion(version) || !IsVersion(other) {
		return false
	}
	left, right := strings.Split(version, "."), strings.Split(other, ".")
	for index := range max(len(left), len(right)) {
		if a, b := versionPart(left, index), versionPart(right, index); a != b {
			return a < b
		}
	}
	return false
}

func versionPart(parts []string, index int) int {
	if index >= len(parts) {
		return 0
	}
	number, _ := strconv.Atoi(parts[index])
	return number
}

// IsApp reports whether a stored client name is a phone app.
func IsApp(platform string) bool {
	return platform == IOS || platform == Android
}

type contextKey struct{}

// NewContext notes the client a request came from.
func NewContext(ctx context.Context, client Client) context.Context {
	return context.WithValue(ctx, contextKey{}, client)
}

// FromContext returns the client a request came from, and Other for work that
// no web or app request started.
func FromContext(ctx context.Context) Client {
	if client, ok := ctx.Value(contextKey{}).(Client); ok {
		return client
	}
	return Client{Platform: Other}
}
