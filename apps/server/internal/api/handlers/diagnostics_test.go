package handlers

import (
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/labstack/echo/v4"
	"github.com/openpost/backend/internal/diagnostics"
	"github.com/stretchr/testify/require"
)

// reportChannel stands in for our Discord channel.
type reportChannel struct {
	mu   sync.Mutex
	text strings.Builder
}

func (c *reportChannel) RoundTrip(request *http.Request) (*http.Response, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, err := io.Copy(&c.text, request.Body); err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody}, nil
}

type reportServer struct {
	t        *testing.T
	echo     *echo.Echo
	reporter *diagnostics.Reporter
	channel  *reportChannel
}

func newReportServer(t *testing.T) *reportServer {
	t.Helper()
	channel := &reportChannel{}
	reporter := diagnostics.NewReporter(diagnostics.Config{
		Enabled: true, DiscordWebhookURL: "https://discord.example/api/webhooks/1/secret", Version: "1.2.3",
		HTTPClient: &http.Client{Transport: channel},
	})
	t.Cleanup(func() { require.NoError(t, reporter.Close()) })
	e := echo.New()
	api := humaecho.NewV4WithGroup(e, e.Group("/api/v1"), huma.DefaultConfig("Test", "1.0.0"))
	NewDiagnosticsHandler(reporter, testAuthenticator{}).RegisterRoutes(api)
	return &reportServer{t: t, echo: e, reporter: reporter, channel: channel}
}

// report is what the phone app sends, with some fields changed.
func (s *reportServer) report(changes map[string]any) int {
	s.t.Helper()
	body := map[string]any{
		"surface": "browser", "operation": "app/ios/0.1.0/postcc/state/me.dart:134", "error_code": "browser_uncaught", "error_kind": "range_error",
		"frames": []map[string]any{{"module": "postcc/state/me.dart", "function": "Me.opened.()", "line": 134, "column": 9}},
	}
	maps.Copy(body, changes)
	return jsonRequest(s.t, s.echo, http.MethodPost, "/api/v1/diagnostics/report", body, "web-token").Code
}

// told returns everything the channel has received.
func (s *reportServer) told() string {
	s.reporter.Flush()
	s.channel.mu.Lock()
	defer s.channel.mu.Unlock()
	return s.channel.text.String()
}

func TestAReportCarriesNothingPrivate(t *testing.T) {
	t.Parallel()
	private := map[string]string{
		"words of a post":    "Our summer sale starts on Friday",
		"Chinese words":      "周五开始夏季大促",
		"an email address":   "mia.chenwei@example.com",
		"a session token":    "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U",
		"an API token":       "pcc_12345678_a1B2c3D4e5F6g7H8i9J0",
		"a one-time code":    "Xq3vT8mZ1kR7wP5nL2cY9bD4fG6hJ0sA-uE_iOaKzQv",
		"a header":           "Authorization: Bearer abc.def",
		"an address":         "https://app.getpostcc.com/app/return?for=signin&code=one-time",
		"a path with a code": "/app/return?for=signin&code=one-time",
		"a fragment":         "/settings#access_token=one-time",
	}
	place := func(field, value string) map[string]any {
		frame := map[string]any{"module": "postcc/state/me.dart", "function": "Me.opened.()", "line": 134}
		switch field {
		case "operation":
			return map[string]any{"operation": value}
		case "operation after the version":
			return map[string]any{"operation": "app/ios/0.1.0/" + value}
		case "module", "function":
			frame[field] = value
			return map[string]any{"frames": []map[string]any{frame}}
		}
		return map[string]any{field: value}
	}
	fields := []string{
		"operation", "operation after the version", "module", "function", "error_code", "error_kind", "provider",
		"http_method", "surface", "message", "title", "url", "user_id", "installation_id", "version",
	}
	for name, value := range private {
		for _, field := range fields {
			t.Run(name+" as "+field, func(t *testing.T) {
				t.Parallel()
				server := newReportServer(t)
				server.report(place(field, value))
				told := server.told()
				// Every piece that would still say something.
				for _, piece := range strings.FieldsFunc(value, func(char rune) bool { return strings.ContainsRune(" ./?&=#:@", char) }) {
					if len(piece) < 6 || slices.Contains([]string{"return", "signin", "settings"}, piece) {
						continue
					}
					require.NotContains(t, told, piece)
				}
			})
		}
	}

	server := newReportServer(t)
	require.Equal(t, http.StatusOK, server.report(nil))
	told := server.told()
	require.Contains(t, told, "app/ios/0.1.0/postcc/state/me.dart:134")
	require.NotContains(t, told, "user-1", "nor who sent it")
	require.NotContains(t, told, "user@example.com")
}

func TestReportsHaveALimitPerPersonAndPauseWhenTheyFlood(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		server := newReportServer(t)
		taken := 0
		for place := range 60 {
			if server.report(map[string]any{"operation": fmt.Sprintf("app/ios/0.1.0/%d", place)}) == http.StatusOK {
				taken++
			}
			time.Sleep(10 * time.Second)
		}
		require.Equal(t, 20, taken, "one person alone cannot start the pause")
		require.False(t, server.reporter.Paused(diagnostics.SurfaceBrowser))

		time.Sleep(time.Hour)
		for place := range 100 {
			server.reporter.Report(diagnostics.Report{
				Surface: diagnostics.SurfaceBrowser, ErrorCode: diagnostics.CodeBrowserUncaught, Operation: fmt.Sprintf("made-up/%d", place),
			})
		}
		require.Equal(t, http.StatusTooManyRequests, server.report(nil), "the app keeps its report and sends it later")
		time.Sleep(time.Hour)
		require.Equal(t, http.StatusOK, server.report(nil))
	})
}

func TestOnePersonCannotFillTheChannelDayAfterDay(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		server := newReportServer(t)
		taken := 0
		for place := range 24 * 12 { // one every five minutes
			if server.report(map[string]any{"operation": fmt.Sprintf("app/ios/0.1.0/%d", place)}) == http.StatusOK {
				taken++
			}
			time.Sleep(5 * time.Minute)
		}
		require.Equal(t, 40, taken)
		require.Equal(t, http.StatusOK, server.report(nil), "and the next day begins anew")
	})
}

func TestPeopleReportOnlyWhatHappenedInTheirApp(t *testing.T) {
	t.Parallel()
	server := newReportServer(t)
	for _, code := range []string{diagnostics.CodeReportsPaused, diagnostics.CodeAPI5xx, diagnostics.CodeStartupFailed} {
		require.Equal(t, http.StatusBadRequest, server.report(map[string]any{"error_code": code}), code)
	}
	require.Equal(t, http.StatusBadRequest, server.report(map[string]any{"surface": "backend"}))
	require.Empty(t, server.told())
}
