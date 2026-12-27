package identity

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/openpost/backend/internal/services/identity/identitytest"
)

func TestAppleSettingsBelongTogether(t *testing.T) {
	t.Parallel()
	off, err := AppleProvider(AppleConfig{})
	require.NoError(t, err)
	require.Empty(t, off.Issuer, "without settings the provider is switched off")
	require.Nil(t, off.Apple)

	complete := AppleConfig{
		TeamID: identitytest.AppleTeamID, KeyID: identitytest.AppleKeyID, PrivateKey: identitytest.NewApple(t).PrivateKey(),
		ServicesID: identitytest.AppleServicesID, AppID: identitytest.AppleAppID,
	}
	provider, err := AppleProvider(complete)
	require.NoError(t, err)
	require.Equal(t, "https://appleid.apple.com", provider.Issuer)
	require.Equal(t, identitytest.AppleServicesID, provider.ClientID)

	for name, change := range map[string]func(*AppleConfig){
		"no App ID":          func(config *AppleConfig) { config.AppID = "" },
		"no key":             func(config *AppleConfig) { config.PrivateKey = "" },
		"something else":     func(config *AppleConfig) { config.PrivateKey = "a-secret-that-is-no-key" },
		"a key cut in half":  func(config *AppleConfig) { config.PrivateKey = config.PrivateKey[:len(config.PrivateKey)/2] },
		"only the Team ID":   func(config *AppleConfig) { *config = AppleConfig{TeamID: config.TeamID} },
		"spaces for a value": func(config *AppleConfig) { config.KeyID = " " },
	} {
		config := complete
		change(&config)
		_, err := AppleProvider(config)
		require.Error(t, err, name)
		require.NotContains(t, err.Error(), "a-secret-that-is-no-key", name)
	}
}

func TestProvidedNamesAreCleaned(t *testing.T) {
	t.Parallel()
	require.Equal(t, "Ada Lovelace", cleanProvidedName("  Ada\r\n\tLovelace\x00 "))
	require.Equal(t, maxProvidedName, len([]rune(cleanProvidedName(strings.Repeat("名", 500)))))
	require.Empty(t, cleanProvidedName(" \n "))
}
