package diagnostics

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

func serverReport(place int) Report {
	return Report{
		Surface: SurfaceBackend, ErrorCode: CodeAPI5xx, HTTPMethod: http.MethodGet, HTTPStatus: http.StatusInternalServerError,
		Operation: fmt.Sprintf("/api/v1/route-%d", place),
	}
}

// realChannel takes 5 messages in 2 seconds, as Discord does, and can be away.
type realChannel struct {
	channel
	taken   []time.Time
	refused int
	away    bool
}

func (c *realChannel) RoundTrip(request *http.Request) (*http.Response, error) {
	c.mu.Lock()
	recent := 0
	for _, at := range c.taken {
		if time.Since(at) < 2*time.Second {
			recent++
		}
	}
	refuse := c.away || recent >= 5
	if refuse {
		c.refused++
	} else {
		c.taken = append(c.taken, time.Now())
	}
	c.mu.Unlock()
	if refuse {
		return &http.Response{StatusCode: http.StatusTooManyRequests, Body: http.NoBody}, nil
	}
	return c.channel.RoundTrip(request)
}

func (c *realChannel) setAway(away bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.away = away
}

// arrived returns the messages so far and how many were refused.
func (c *realChannel) arrived() ([]string, int) {
	synctest.Wait()
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.messages...), c.refused
}

func realReporter(t *testing.T, perHour int) (*Reporter, *realChannel) {
	t.Helper()
	discord := &realChannel{}
	reporter := NewReporter(Config{
		Enabled: true, DiscordWebhookURL: "https://discord.example/api/webhooks/1/secret",
		Version: "1.2.3", SendsPerHour: perHour, HTTPClient: &http.Client{Transport: discord},
	})
	t.Cleanup(func() { require.NoError(t, reporter.Close()) })
	return reporter, discord
}

func TestABurstOfErrorsArrivesInFullDespiteTheLimitOfDiscord(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		reporter, discord := realReporter(t, 0)
		for place := range 20 {
			reporter.Report(serverReport(place))
		}
		time.Sleep(10 * time.Minute)
		messages, _ := discord.arrived()
		require.Len(t, messages, 20)
	})
}

func TestAnErrorOutlastsAShortAbsenceOfDiscord(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		reporter, discord := realReporter(t, 2)
		discord.setAway(true)
		reporter.Report(appReport(1))
		time.Sleep(10*time.Minute + time.Second)
		reporter.Report(serverReport(1))
		time.Sleep(10 * time.Minute)
		discord.setAway(false)
		time.Sleep(2 * time.Minute)
		messages, refused := discord.arrived()
		require.Equal(t, 20, refused)
		require.Len(t, messages, 2, "each report has its own tries, and a refused one does not use up the hour")
		require.Contains(t, messages[0], "route-1")
		require.Contains(t, messages[1], "me.dart")
	})
}

func TestAReportIsGivenUpInTheEnd(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		reporter, discord := realReporter(t, 0)
		discord.setAway(true)
		reporter.Report(serverReport(1))
		time.Sleep(2 * time.Hour)
		messages, refused := discord.arrived()
		require.Empty(t, messages)
		require.Equal(t, deliveryTries, refused)
	})
}

func TestTheQueueHoldsAsMuchAfterDaysAsOnTheFirst(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		reporter, discord := directReporter(t)
		for place := range 300 {
			reporter.Report(serverReport(place))
			time.Sleep(5 * time.Minute)
		}
		synctest.Wait()
		discord.take(reporter)
		for place := range 10 {
			reporter.Report(serverReport(1000 + place))
		}
		require.Len(t, discord.take(reporter), 10)
	})
}

func TestAnOutageStillSaysWhatFailed(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		reporter, discord := directReporter(t)
		for place := range 40 {
			reporter.Report(serverReport(place))
		}
		messages := discord.take(reporter)
		require.Len(t, messages, floodLimit+1)
		require.Contains(t, messages[0], "/api/v1/route-0")
		require.Contains(t, messages[floodLimit], CodeReportsPaused)
	})
}

// People stay just under the pause, for longer and longer. At whichever moment
// the server then fails, its report goes out, also when the queue is full.
func TestPeopleBelowTheLimitDoNotHoldUpTheServer(t *testing.T) {
	t.Parallel()
	for _, rounds := range []int{6, 12, 15, 18, 20, 24, 30, 34} {
		t.Run(fmt.Sprintf("%d minutes", rounds*10), func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				reporter, discord := directReporter(t)
				for round := range rounds {
					for place := range floodLimit {
						reporter.Report(appReport(round*floodLimit + place))
					}
					time.Sleep(floodWindow + time.Second)
				}
				require.False(t, reporter.Paused(SurfaceBrowser))
				synctest.Wait()
				reporter.Report(serverReport(1))
				time.Sleep(2 * summaryTickInterval)
				synctest.Wait()
				discord.mu.Lock()
				defer discord.mu.Unlock()
				require.Contains(t, strings.Join(discord.messages, "\n"), "/api/v1/route-1")
			})
		})
	}
}

func TestAFullQueueMakesRoomForTheServerOnly(t *testing.T) {
	t.Parallel()
	reporter := &Reporter{queueSize: 3}
	now := time.Now()
	operations := func() []string {
		names := make([]string, 0, len(reporter.queue))
		for _, waiting := range reporter.queue {
			names = append(names, waiting.Operation)
		}
		return names
	}
	app, server := func(place int) string { return appReport(place).Operation }, func(place int) string { return serverReport(place).Operation }
	for _, report := range []Report{appReport(1), serverReport(1), appReport(2), appReport(3)} {
		reporter.enqueueLocked(report, now)
	}
	require.Equal(t, []string{app(1), server(1), app(2)}, operations(), "one more of people finds no room")
	reporter.enqueueLocked(serverReport(2), now)
	require.Equal(t, []string{app(1), server(1), server(2)}, operations())
	reporter.enqueueLocked(serverReport(3), now)
	reporter.enqueueLocked(serverReport(4), now)
	require.Equal(t, []string{server(1), server(2), server(3)}, operations(), "what the server saw first stays")
}

func TestAnOrderlyStopSendsWhatWaits(t *testing.T) {
	t.Parallel()
	reporter, discord := directReporter(t)
	reporter.Report(serverReport(1))
	require.NoError(t, reporter.Close())
	require.Len(t, discord.messages, 1)
}

type hangingChannel struct{}

func (hangingChannel) RoundTrip(request *http.Request) (*http.Response, error) {
	<-request.Context().Done()
	return nil, request.Context().Err()
}

func TestAStopDoesNotWaitForDiscord(t *testing.T) {
	t.Parallel()
	for name, before := range map[string]time.Duration{"nothing under way": 0, "a delivery under way": summaryTickInterval} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				reporter := NewReporter(Config{
					Enabled: true, DiscordWebhookURL: "https://discord.example/api/webhooks/1/secret",
					HTTPClient: &http.Client{Transport: hangingChannel{}},
				})
				for place := range 5 {
					reporter.Report(serverReport(place))
				}
				time.Sleep(before)
				synctest.Wait()
				began := time.Now()
				require.NoError(t, reporter.Close())
				require.LessOrEqual(t, time.Since(began), stopSendBudget)
			})
		})
	}
}
