package platform

import (
	"fmt"
	"slices"
	"strings"
)

// A platform reviews an app one permission at a time, and an app may only ask
// its users for the permissions that passed. AppConfig.Scopes names those, so
// a hosted service can open a platform with its publishing permissions first
// and add comments, messages or analytics as each review passes. Features
// whose permission was not requested report it missing, as they do for an
// account that declined it.

// narrowScopes returns the scopes of own that are approved, in own's order.
// An empty approved list means no restriction. A name that is not in own is an
// error: the list can only narrow what an adapter asks for.
func narrowScopes(provider string, own, approved []string) ([]string, error) {
	if len(approved) == 0 {
		return own, nil
	}
	for _, scope := range approved {
		if !slices.Contains(own, scope) {
			return nil, fmt.Errorf("%s provider app lists scope %q, which %s connections never request", provider, scope, provider)
		}
	}
	narrowed := make([]string, 0, len(approved))
	for _, scope := range own {
		if slices.Contains(approved, scope) {
			narrowed = append(narrowed, scope)
		}
	}
	return narrowed, nil
}

func normalizeScopes(scopes []string) []string {
	var normalized []string
	for _, scope := range scopes {
		scope = strings.TrimSpace(scope)
		if scope != "" && !slices.Contains(normalized, scope) {
			normalized = append(normalized, scope)
		}
	}
	return normalized
}

// scopedProviders are the providers whose adapters honour AppConfig.Scopes.
var scopedProviders = map[string]bool{
	providerFacebook:  true,
	providerInstagram: true,
	providerThreads:   true,
	providerYouTube:   true,
}

// rejectScopes fails for a provider whose adapter does not honour
// AppConfig.Scopes, so a list is never silently ignored.
func rejectScopes(app AppConfig) error {
	if len(app.Scopes) == 0 {
		return nil
	}
	return fmt.Errorf("%s provider app does not support scopes", app.Provider)
}

// rejectScopesBesideConfiguration fails when an app names both a Facebook
// Login for Business configuration and a scope list: the configuration holds
// the permissions, and a list beside it would be silently ignored.
func rejectScopesBesideConfiguration(app AppConfig) error {
	if app.ConfigID == "" || len(app.Scopes) == 0 {
		return nil
	}
	return fmt.Errorf("%s provider app with config_id takes its permissions from that configuration, not scopes", app.Provider)
}
