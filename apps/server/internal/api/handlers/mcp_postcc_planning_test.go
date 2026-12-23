package handlers

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	analyticsservice "github.com/openpost/backend/internal/services/analytics"
	"github.com/stretchr/testify/require"
)

type describedSetting struct {
	Key      string `json:"key"`
	Format   string `json:"format"`
	LastUsed any    `json:"last_used"`
}

func describedSettings(t *testing.T, srv *mcpTestServer) map[string]describedSetting {
	t.Helper()
	result := mcpRequireToolSuccess(t, srv, "describe", "describe_destinations", map[string]any{
		"workspace_id": "ws-1", "account_ids": []string{"account-youtube"}, "content_profile": "long_video", "include": "all",
	})
	encoded, err := json.Marshal(result["structuredContent"])
	require.NoError(t, err)
	var out struct {
		Destinations []struct {
			Settings []describedSetting `json:"settings"`
		} `json:"destinations"`
	}
	require.NoError(t, json.Unmarshal(encoded, &out))
	require.Len(t, out.Destinations, 1)
	settings := map[string]describedSetting{}
	for _, setting := range out.Destinations[0].Settings {
		settings[setting.Key] = setting
	}
	return settings
}

// An assistant starts from what the account chose on its last sent post, as
// the publish page does for a person, and learns how to write other-language
// versions of the title and description.
func TestMCPDescribeDestinationsCarriesLastChoicesAndLanguageVersions(t *testing.T) {
	t.Parallel()
	srv := newMCPPublishTestServer(t)

	before := describedSettings(t, srv)
	require.Nil(t, before["privacy"].LastUsed, "an account with no earlier post has nothing to carry over")
	require.Contains(t, before["localizations"].Format, `"language"`)
	require.Contains(t, before["localizations"].Format, "default_language")

	ctx := t.Context()
	sent := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	_, err := srv.db.NewInsert().Model(&models.Publication{
		ID: "sent", WorkspaceID: "ws-1", CreatedByID: "user-1", Title: "sent", Intent: "post",
		ContentProfile: "long_video", SourceText: "sent", SourceContent: "sent", Status: models.PublicationStatusPublished,
		CreatedAt: sent, UpdatedAt: sent,
	}).Exec(ctx)
	require.NoError(t, err)
	_, err = srv.db.NewInsert().Model(&models.Rendition{
		ID: "sent-youtube", PublicationID: "sent", SocialAccountID: "account-youtube", TargetKey: "account-youtube",
		Platform: "youtube", Profile: "long_video", Status: models.PublicationStatusPublished, CreatedAt: sent, UpdatedAt: sent,
		SettingsJSON: `{"privacy":"unlisted","category_id":"20","default_language":"zh-Hans","playlist_id":"launches"}`,
	}).Exec(ctx)
	require.NoError(t, err)

	after := describedSettings(t, srv)
	require.Equal(t, "unlisted", after["privacy"].LastUsed)
	require.Equal(t, "20", after["category_id"].LastUsed)
	require.Equal(t, "zh-Hans", after["default_language"].LastUsed)
	// A playlist is picked for one video, so it does not carry over.
	require.Nil(t, after["playlist_id"].LastUsed)
}

func TestMCPRecommendPostTimesFallsBackToCustomaryHours(t *testing.T) {
	t.Parallel()
	srv := newMCPPublishTestServer(t)
	srv.handler.SetAnalytics(analyticsservice.NewService(srv.db, nil))

	result := mcpRequireToolSuccess(t, srv, "times", "recommend_post_times", map[string]any{
		"workspace_id": "ws-1", "account_ids": []string{"account-youtube"},
	})
	encoded, err := json.Marshal(result["structuredContent"])
	require.NoError(t, err)
	var out struct {
		TimeZone string `json:"time_zone"`
		Sample   int    `json:"sample"`
		Times    []struct {
			At    string `json:"at"`
			Basis string `json:"basis"`
		} `json:"times"`
	}
	require.NoError(t, json.Unmarshal(encoded, &out))
	require.NotEmpty(t, out.TimeZone)
	require.Zero(t, out.Sample)
	// No stored results: three customary hours, soonest first, on the hour.
	require.Len(t, out.Times, 3)
	var previous time.Time
	for _, offered := range out.Times {
		require.Equal(t, "common", offered.Basis)
		at, err := time.Parse(time.RFC3339, offered.At)
		require.NoError(t, err)
		require.Zero(t, at.Minute())
		require.True(t, at.After(previous))
		previous = at
	}
	content, ok := result["content"].([]any)
	require.True(t, ok)
	require.NotEmpty(t, content)
	text, _ := content[0].(map[string]any)["text"].(string)
	require.True(t, strings.Contains(text, "a customary hour"), text)

	// An account of another workspace is refused.
	foreign := mcpCallToolResult(t, srv, "foreign-times", "recommend_post_times", map[string]any{
		"workspace_id": "ws-1", "account_ids": []string{"account-other-workspace"},
	})
	failed, ok := foreign["result"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, true, failed["isError"])
}
