package diagnostics

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

// channel stands in for the operator's Discord channel.
type channel struct {
	mu       sync.Mutex
	messages []string
}

func (c *channel) RoundTrip(request *http.Request) (*http.Response, error) {
	body, err := io.ReadAll(request.Body)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.messages = append(c.messages, string(body))
	return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody}, nil
}

// take returns what arrived since the last call.
func (c *channel) take(reporter *Reporter) []string {
	reporter.Flush()
	c.mu.Lock()
	defer c.mu.Unlock()
	messages := c.messages
	c.messages = nil
	return messages
}

func directReporter(t *testing.T) (*Reporter, *channel) {
	t.Helper()
	discord := &channel{}
	reporter := NewReporter(Config{
		Enabled: true, DiscordWebhookURL: "https://discord.example/api/webhooks/1/secret",
		Version: "1.2.3", HTTPClient: &http.Client{Transport: discord},
	})
	t.Cleanup(func() { require.NoError(t, reporter.Close()) })
	return reporter, discord
}

func appReport(place int) Report {
	return Report{
		Surface: SurfaceBrowser, ErrorCode: CodeBrowserUncaught, ErrorKind: "range_error",
		Operation: fmt.Sprintf("app/ios/0.1.0/postcc/state/me.dart:%d", place),
		Frames:    []Frame{{Module: "postcc/state/me.dart", Function: "Me.opened.()", Line: place, Column: 9}},
	}
}

func TestReportsGoStraightToTheOperatorsOwnChannel(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		reporter, discord := directReporter(t)
		require.True(t, reporter.Enabled(), "it needs neither a receiver nor a file for the installation ID")
		reporter.Report(appReport(134))
		messages := discord.take(reporter)
		require.Len(t, messages, 1)
		for _, part := range []string{"app/ios/0.1.0", "range_error", "Me.opened.() postcc/state/me.dart:134:9", "1.2.3"} {
			require.Contains(t, messages[0], part)
		}
	})
}

func TestWithoutAWebhookOrAReceiverNothingIsReported(t *testing.T) {
	t.Parallel()
	reporter := NewReporter(Config{Enabled: true})
	defer reporter.Close()
	require.False(t, reporter.Enabled())
	off := NewReporter(Config{Enabled: false, EnvDisabled: true, DiscordWebhookURL: "https://discord.example/api/webhooks/1/secret"})
	defer off.Close()
	require.False(t, off.Enabled(), "the switch wins over the webhook")
}

func TestTheSameErrorIsOneMessageAndACount(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		reporter, discord := directReporter(t)
		for range 500 {
			reporter.Report(appReport(1))
		}
		require.Len(t, discord.take(reporter), 1)

		time.Sleep(dedupeWindow + 2*summaryTickInterval)
		synctest.Wait()
		messages := discord.take(reporter)
		require.Len(t, messages, 1, "one summary when the hour is over")
		require.Contains(t, messages[0], `{"name":"Occurrences","value":"500","inline":true}`)
	})
}

func TestAFloodFromPeoplePausesTheirReportsOnly(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		reporter, discord := directReporter(t)
		for place := range floodLimit {
			reporter.Report(appReport(place))
		}
		require.False(t, reporter.Paused(SurfaceBrowser))
		require.Len(t, discord.take(reporter), floodLimit)

		for place := range 1000 {
			reporter.Report(appReport(floodLimit + place))
		}
		require.True(t, reporter.Paused(SurfaceBrowser))
		messages := discord.take(reporter)
		require.Len(t, messages, 1, "one message says that the pause begins")
		require.Contains(t, messages[0], CodeReportsPaused)
		require.Contains(t, messages[0], "not taken until "+time.Now().Add(floodPause).UTC().Format(time.RFC3339))

		require.False(t, reporter.Paused(SurfaceBackend))
		reporter.Report(validReport())
		messages = discord.take(reporter)
		require.Len(t, messages, 1, "made-up reports do not hide the server's own")
		require.Contains(t, messages[0], CodeAPI5xx)

		time.Sleep(floodPause)
		require.False(t, reporter.Paused(SurfaceBrowser))
		reporter.Report(appReport(5000))
		require.Len(t, discord.take(reporter), 1, "then they are taken again")
	})
}

func TestAFloodThatStillWaitsIsOneMessage(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		reporter, discord := directReporter(t)
		reporter.Report(validReport())
		for place := range 1000 {
			reporter.Report(appReport(place))
		}
		messages := discord.take(reporter)
		require.Len(t, messages, 2)
		require.Contains(t, messages[0], CodeAPI5xx)
		require.Contains(t, messages[1], CodeReportsPaused)
	})
}

func TestLongNamesInCodeStayReadable(t *testing.T) {
	t.Parallel()
	for value, want := range map[string]string{
		"handlers.(*PublicationHandler).createPublication":              "",
		"publications.resolveOAuth2TokensForMe":                         "",
		"/_app/immutable/chunks/B2x9Kd1a.js:1:23456":                    "",
		"/api/v1/publications/:id/rendition-deliveries":                 "",
		"/posts/0b8f6c1e-0f0a-4a57-9a0e-2f8f3f1f7a11/edit":              "/posts/redacted/edit",
		"/invite/" + strings.Repeat("aB3", 14):                          "/invite/redacted",
		"eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjM0NTY3ODkw": "redacted.redacted",
	} {
		if want == "" {
			want = value
		}
		require.Equal(t, want, redactOpaque(value))
	}
}
