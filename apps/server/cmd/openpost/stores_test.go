package main

import (
	"testing"

	"github.com/openpost/backend/internal/config"
	"github.com/openpost/backend/internal/services/billing"
	"github.com/stretchr/testify/require"
)

// A store whose settings are half there would look open and sell nothing.
func TestAHalfFilledPhoneStoreStopsTheServer(t *testing.T) {
	start := func(cfg config.Config) error {
		return sellInPhoneStores(billing.NewService(nil, "", billing.PaddleConfig{}), &cfg)
	}
	require.NoError(t, start(config.Config{}), "a server without the stores")
	for name, cfg := range map[string]config.Config{
		"OPENPOST_APP_STORE_PRIVATE_KEY":       {AppStorePrivateKey: "key"},
		"OPENPOST_APP_STORE_KEY_ID":            {AppStoreKeyID: "id"},
		"OPENPOST_APP_STORE_ISSUER_ID":         {AppStoreIssuerID: "id"},
		"OPENPOST_APP_STORE_BUNDLE_ID":         {AppStoreBundleID: "id"},
		"OPENPOST_GOOGLE_PLAY_SERVICE_ACCOUNT": {GooglePlayServiceAccount: "key"},
		"OPENPOST_GOOGLE_PLAY_PACKAGE":         {GooglePlayPackage: "id"},
		"OPENPOST_GOOGLE_PLAY_NEWS_AUDIENCE":   {GooglePlayNewsAudience: "id"},
		"OPENPOST_GOOGLE_PLAY_NEWS_EMAIL":      {GooglePlayNewsEmail: "id"},
	} {
		require.ErrorContains(t, start(cfg), name[:len("OPENPOST_APP")], name)
	}
}
