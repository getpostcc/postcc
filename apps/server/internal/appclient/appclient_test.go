package appclient_test

import (
	"testing"

	"github.com/openpost/backend/internal/appclient"
	"github.com/stretchr/testify/require"
)

func TestParseReadsOnlyKnownApps(t *testing.T) {
	t.Parallel()
	for header, want := range map[string]appclient.Client{
		"ios/1.0.0":          {Platform: appclient.IOS, Version: "1.0.0"},
		"Android/2.14.3.501": {Platform: appclient.Android, Version: "2.14.3.501"},
		"ios":                {Platform: appclient.IOS},
		"ios/latest":         {Platform: appclient.IOS},
		"android/1.0.0 beta": {Platform: appclient.Android},
	} {
		client, ok := appclient.Parse(header)
		require.True(t, ok, header)
		require.Equal(t, want, client, header)
	}
	for _, header := range []string{"", "web/1.0.0", "windows/1.0", "/1.0.0"} {
		_, ok := appclient.Parse(header)
		require.False(t, ok, header)
	}
}

func TestOlderComparesNumbersAndNotText(t *testing.T) {
	t.Parallel()
	for _, check := range []struct {
		version, other string
		want           bool
	}{
		{"1.9.0", "1.10.0", true}, {"1.10.0", "1.9.0", false}, {"1.2", "1.2.0", false}, {"1.2.0", "1.2", false},
		{"1.2", "1.2.1", true}, {"2", "10", true}, {"", "1.0", false}, {"1.0", "", false}, {"1.0", "newest", false}, {"beta", "1.0", false},
	} {
		require.Equal(t, check.want, appclient.Older(check.version, check.other), check)
	}
}
