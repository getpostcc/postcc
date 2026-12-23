package handlers

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/platform"
	"github.com/openpost/backend/internal/services/providerreadiness"
	"github.com/stretchr/testify/require"
)

// newMCPPublishTestServer is the MCP fixture as PostCC runs it: the default
// endpoint lists the publishing tools, and a YouTube channel is connected.
func newMCPPublishTestServer(t *testing.T) *mcpTestServer {
	t.Helper()
	srv := newMCPTestServer(t)
	srv.handler.SetToolMode("publish")
	srv.handler.SetCapabilityResolver(NewCapabilityResolverHandler(srv.db, testAuthenticator{}, nil, nil))
	_, err := srv.db.NewInsert().Model(&models.SocialAccount{
		ID:              "account-youtube",
		WorkspaceID:     "ws-1",
		Platform:        "youtube",
		AccountID:       "UC-1",
		AccountUsername: "Seaside Studio",
		Slug:            "youtube-seaside",
		AccessTokenEnc:  []byte("token"),
		IsActive:        true,
		CreatedAt:       time.Date(2026, 6, 30, 15, 0, 0, 0, time.UTC),
	}).Exec(t.Context())
	require.NoError(t, err)
	return srv
}

func mcpListedTools(t *testing.T, srv *mcpTestServer, path, token string) (map[string]bool, string) {
	t.Helper()
	resp := srv.requestPath(t, path, token, map[string]any{"jsonrpc": "2.0", "id": "list", "method": "tools/list"})
	require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
	var out struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &out))
	names := map[string]bool{}
	for _, tool := range out.Result.Tools {
		names[tool.Name] = true
	}
	return names, resp.Body.String()
}

func TestMCPPublishModeListsWhatPublishingNeeds(t *testing.T) {
	t.Parallel()
	srv := newMCPPublishTestServer(t)

	listed, body := mcpListedTools(t, srv, "/mcp", "web-token")
	for _, name := range []string{"list_workspaces", "list_accounts", "describe_destinations", "list_media", "create_post", "validate_post", "schedule_post", "publish_post_now", "list_post_events"} {
		require.True(t, listed[name], "an assistant publishing a post needs %s", name)
	}
	for _, name := range []string{"video_edit", "image_edit", "list_inbox", "list_scratchpad", "create_tracked_links"} {
		require.False(t, listed[name], "%s is not part of publishing a post", name)
	}
	require.NotContains(t, body, "OpenPost", "the tools name the product its users signed up for")
	require.NotContains(t, body, `"examples"`, "sample values repeat what the descriptions say")

	everything, fullBody := mcpListedTools(t, srv, "/mcp/all", "web-token")
	for _, name := range []string{"video_edit", "list_inbox", "list_scratchpad", "create_post", "describe_destinations"} {
		require.True(t, everything[name], "/mcp/all lists %s", name)
	}
	require.Less(t, len(body)*3, len(fullBody), "the default list must stay a fraction of the full one")

	// A tool left off the list is still callable, so a client that cached the
	// full list keeps working.
	result := mcpRequireToolSuccess(t, srv, "unlisted", "list_scratchpad", map[string]any{"workspace_id": "ws-1"})
	require.Contains(t, result, "structuredContent")
}

func TestMCPPublishModeHidesChangesFromReadOnlyConnections(t *testing.T) {
	t.Parallel()
	srv := newMCPPublishTestServer(t)
	srv.handler.auth = mcpScopeAuthenticator{"reader": {UserID: "user-1", Scope: "mcp:read"}}

	listed, _ := mcpListedTools(t, srv, "/mcp", "reader")
	require.True(t, listed["describe_destinations"])
	require.True(t, listed["list_posts"])
	for _, name := range []string{"create_post", "schedule_post", "publish_post_now", "delete_post", "upload_media_from_url", "create_local_media_upload_ticket"} {
		require.False(t, listed[name], "a read-only connection is not offered %s", name)
	}
}

func TestMCPPublishModeIntroducesItselfAsPostCC(t *testing.T) {
	t.Parallel()
	srv := newMCPPublishTestServer(t)
	resp := srv.request(t, "web-token", map[string]any{
		"jsonrpc": "2.0", "id": "init", "method": "initialize",
		"params": map[string]any{"protocolVersion": mcpProtocolVersion, "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "test", "version": "0"}},
	})
	require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
	var out struct {
		Result struct {
			ServerInfo   map[string]string `json:"serverInfo"`
			Instructions string            `json:"instructions"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &out))
	require.Equal(t, "postcc", out.Result.ServerInfo["name"])
	require.NotContains(t, out.Result.Instructions, "OpenPost")
	require.Contains(t, out.Result.Instructions, "describe_destinations")
	// Nothing in the opening guidance may point at a tool the list leaves out.
	require.NotContains(t, out.Result.Instructions, "editor_sessions")
	require.NotContains(t, out.Result.Instructions, "list_scratchpad")
}

type describedDestination struct {
	AccountID  string `json:"account_id"`
	Platform   string `json:"platform"`
	Format     string `json:"format"`
	Agreements []struct {
		Text string `json:"text"`
	} `json:"agreements"`
	Fields []struct {
		Name      string `json:"name"`
		Required  bool   `json:"required"`
		MaxLength int    `json:"max_length"`
	} `json:"fields"`
	Settings []struct {
		Key      string   `json:"key"`
		Required bool     `json:"required"`
		SetIn    string   `json:"set_in"`
		Options  []string `json:"options"`
		Format   string   `json:"format"`
	} `json:"settings"`
}

func describeDestinations(t *testing.T, srv *mcpTestServer, args map[string]any) []describedDestination {
	t.Helper()
	result := mcpRequireToolSuccess(t, srv, "describe", "describe_destinations", args)
	encoded, err := json.Marshal(result["structuredContent"])
	require.NoError(t, err)
	var out struct {
		Destinations []describedDestination `json:"destinations"`
	}
	require.NoError(t, json.Unmarshal(encoded, &out))
	return out.Destinations
}

// The facts asserted here are YouTube's own: a title of at most 100
// characters, and the three privacy statuses of the Data API.
func TestMCPDescribeDestinationsSaysWhatYouTubeAsksFor(t *testing.T) {
	t.Parallel()
	srv := newMCPPublishTestServer(t)

	destinations := describeDestinations(t, srv, map[string]any{
		"workspace_id": "ws-1", "account_ids": []string{"account-youtube"}, "content_profile": "short_video",
	})
	require.Len(t, destinations, 1)
	youtube := destinations[0]
	require.Equal(t, "account-youtube", youtube.AccountID)
	require.Equal(t, "youtube", youtube.Platform)
	require.Equal(t, "youtube.short", youtube.Format)

	fields := map[string]int{}
	required := map[string]bool{}
	for _, field := range youtube.Fields {
		fields[field.Name] = field.MaxLength
		required[field.Name] = field.Required
	}
	require.Equal(t, 100, fields["title"])
	require.True(t, required["title"])
	require.Contains(t, fields, "description", "YouTube's long text is its description")
	require.NotContains(t, fields, "body")

	var privacy *struct {
		Key      string   `json:"key"`
		Required bool     `json:"required"`
		SetIn    string   `json:"set_in"`
		Options  []string `json:"options"`
		Format   string   `json:"format"`
	}
	for index := range youtube.Settings {
		if youtube.Settings[index].Key == "tags" {
			require.Contains(t, youtube.Settings[index].Format, "A list of strings")
		}
		require.NotContains(t, []string{"title", "description"}, youtube.Settings[index].Key, "a text field is listed once, as a field")
		if youtube.Settings[index].Key == "privacy" {
			privacy = &youtube.Settings[index]
		}
	}
	require.NotNil(t, privacy)
	require.True(t, privacy.Required)
	require.Equal(t, "settings.privacy", privacy.SetIn)
	require.ElementsMatch(t, []string{"public", "unlisted", "private"}, privacy.Options)

	// YouTube's API terms have every uploading client show this certification.
	require.NotEmpty(t, youtube.Agreements)
	require.Contains(t, youtube.Agreements[0].Text, "YouTube Terms of Service")

	onlyRequired := describeDestinations(t, srv, map[string]any{
		"workspace_id": "ws-1", "account_ids": []string{"account-youtube"}, "include": "required",
	})
	require.Len(t, onlyRequired, 1)
	require.NotEmpty(t, onlyRequired[0].Settings)
	require.Less(t, len(onlyRequired[0].Settings), len(youtube.Settings))
	for _, setting := range onlyRequired[0].Settings {
		require.True(t, setting.Required, "%s was asked for although it is optional", setting.Key)
	}
}

// What the tool offers is what the publishing checks accept: an assistant that
// follows it gets no complaint about the setting, and one that guesses does.
func TestMCPDescribedValuesPassValidation(t *testing.T) {
	t.Parallel()
	srv := newMCPPublishTestServer(t)

	issuesFor := func(id, privacy string) []map[string]any {
		t.Helper()
		created := mcpRequireToolSuccess(t, srv, id+"-create", "create_post", map[string]any{
			"workspace_id": "ws-1", "content_profile": "short_video", "source_text": "One slot left",
			"variants": []any{map[string]any{
				"social_account_id": "account-youtube", "title": "One slot left", "description": "A new level.",
				"settings": map[string]any{"privacy": privacy},
			}},
		})
		post, ok := created["structuredContent"].(map[string]any)["post"].(map[string]any)
		require.True(t, ok)
		validated := mcpRequireToolSuccess(t, srv, id+"-validate", "validate_post", map[string]any{"post_id": post["id"]})
		raw, ok := validated["structuredContent"].(map[string]any)["issues"].([]any)
		require.True(t, ok)
		about := []map[string]any{}
		for _, item := range raw {
			issue, ok := item.(map[string]any)
			require.True(t, ok)
			if issue["field"] == "privacy" {
				about = append(about, issue)
			}
		}
		return about
	}

	youtube := describeDestinations(t, srv, map[string]any{"workspace_id": "ws-1", "account_ids": []string{"account-youtube"}})[0]
	offered := ""
	for _, setting := range youtube.Settings {
		if setting.Key == "privacy" {
			offered = setting.Options[len(setting.Options)-1]
		}
	}
	require.NotEmpty(t, offered)
	require.Empty(t, issuesFor("offered", offered))

	guessed := issuesFor("guessed", "secret")
	require.Len(t, guessed, 1)
	require.Equal(t, "setting_option_invalid", guessed[0]["code"])
}

func TestMCPDescribeDestinationsStaysInsideTheWorkspace(t *testing.T) {
	t.Parallel()
	srv := newMCPPublishTestServer(t)

	// The user belongs to both workspaces; the call names one of them.
	foreign := mcpCallToolResult(t, srv, "foreign", "describe_destinations", map[string]any{
		"workspace_id": "ws-1", "account_ids": []string{"account-other-workspace"},
	})
	result, ok := foreign["result"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, true, result["isError"], "an account of another workspace must not be described")

	inactive := mcpCallToolResult(t, srv, "inactive", "describe_destinations", map[string]any{
		"workspace_id": "ws-1", "account_ids": []string{"account-inactive"},
	})
	result, ok = inactive["result"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, true, result["isError"])

	// A connection bound to one workspace cannot ask about another.
	srv.handler.auth = mcpScopeAuthenticator{"bound": {UserID: "user-1", Scope: "mcp:read", WorkspaceID: "ws-2"}}
	resp := srv.request(t, "bound", map[string]any{
		"jsonrpc": "2.0", "id": "bound", "method": "tools/call",
		"params": map[string]any{"name": "describe_destinations", "arguments": map[string]any{
			"workspace_id": "ws-1", "account_ids": []string{"account-youtube"},
		}},
	})
	require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
	require.NotContains(t, resp.Body.String(), "youtube.short")
	require.Contains(t, resp.Body.String(), `"isError":true`)
}

// An assistant with a shell uploads a local file itself: the tool hands it a
// command that works once, for the file it declared.
func TestMCPCreateMediaUploadSendsALocalFileOnce(t *testing.T) {
	t.Parallel()
	srv := newMCPPublishTestServer(t)
	srv.handler.SetUploadURL("https://upload.postcc.test/")
	_, err := srv.db.NewInsert().Model(&models.UserSession{ID: "session-1", UserID: "user-1", ExpiresAt: time.Now().Add(time.Hour), CreatedAt: time.Now()}).Exec(t.Context())
	require.NoError(t, err)
	srv.handler.auth = mcpScopeAuthenticator{
		"writer": {UserID: "user-1", Scope: "mcp:full", WorkspaceID: "ws-1", SessionID: "session-1", ClientID: "client-1"},
		"reader": {UserID: "user-1", Scope: "mcp:read", WorkspaceID: "ws-1", SessionID: "session-1", ClientID: "client-1"},
	}
	png, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=")
	require.NoError(t, err)

	prepare := func(token string, size int) (int, string) {
		t.Helper()
		resp := srv.request(t, token, map[string]any{
			"jsonrpc": "2.0", "id": "prepare", "method": "tools/call",
			"params": map[string]any{"name": "create_media_upload", "arguments": map[string]any{
				"workspace_id": "ws-1", "filename": "cover.png", "mime_type": "image/png", "size": size,
			}},
		})
		return resp.Code, resp.Body.String()
	}
	send := func(authorization string, body []byte) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPut, "/mcp/media-upload", bytes.NewReader(body))
		req.Header.Set("Authorization", authorization)
		req.Header.Set("Content-Type", "image/png")
		rec := httptest.NewRecorder()
		srv.echo.ServeHTTP(rec, req)
		return rec
	}
	prepared := func(body string) (string, string) {
		t.Helper()
		var out struct {
			Result struct {
				Structured struct {
					Command string `json:"command"`
					Upload  struct {
						Method  string            `json:"method"`
						URL     string            `json:"url"`
						Headers map[string]string `json:"headers"`
					} `json:"upload"`
				} `json:"structuredContent"`
			} `json:"result"`
		}
		require.NoError(t, json.Unmarshal([]byte(body), &out))
		require.Equal(t, http.MethodPut, out.Result.Structured.Upload.Method)
		require.Equal(t, "https://upload.postcc.test/mcp/media-upload", out.Result.Structured.Upload.URL)
		return out.Result.Structured.Upload.Headers["Authorization"], out.Result.Structured.Command
	}

	status, body := prepare("writer", len(png))
	require.Equal(t, http.StatusOK, status, body)
	authorization, command := prepared(body)
	require.True(t, strings.HasPrefix(authorization, "Upload "), body)
	// The command an assistant runs carries everything the upload needs.
	require.Contains(t, command, authorization)
	require.Contains(t, command, "https://upload.postcc.test/mcp/media-upload")

	first := send(authorization, png)
	require.Equal(t, http.StatusCreated, first.Code, first.Body.String())
	require.Contains(t, first.Body.String(), `"original_filename":"cover.png"`)
	require.Equal(t, http.StatusUnauthorized, send(authorization, png).Code, "the command works once")

	// A file of another size than the one declared is turned away.
	status, body = prepare("writer", len(png)+1)
	require.Equal(t, http.StatusOK, status, body)
	other, _ := prepared(body)
	require.Equal(t, http.StatusBadRequest, send(other, png).Code)

	// A read-only connection gets no upload command.
	status, body = prepare("reader", len(png))
	require.Equal(t, http.StatusOK, status, body)
	require.NotContains(t, body, "Upload ")
	stored, countErr := srv.db.NewSelect().Model((*models.MCPMediaUploadTicket)(nil)).Count(t.Context())
	require.NoError(t, countErr)
	require.EqualValues(t, 2, stored, "only the two prepared uploads left a ticket")
}

// The publishing list describes a post's ordered parts in a sentence. The
// server still takes them in full, so a thread sent through /mcp is stored
// part by part.
func TestMCPPublishModeStillAcceptsAThread(t *testing.T) {
	t.Parallel()
	srv := newMCPPublishTestServer(t)

	created := mcpRequireToolSuccess(t, srv, "thread", "create_post", map[string]any{
		"workspace_id": "ws-1", "content_profile": "thread", "source_text": "First part",
		"social_account_ids": []string{"account-1"},
		"segments":           []any{map[string]any{"body": "First part"}, map[string]any{"body": "Second part"}},
	})
	post, ok := created["structuredContent"].(map[string]any)["post"].(map[string]any)
	require.True(t, ok)
	var parts []string
	require.NoError(t, srv.db.NewSelect().TableExpr("publication_segments").Column("body").
		Where("publication_id = ?", post["id"]).OrderExpr("position ASC").Scan(t.Context(), &parts))
	require.Equal(t, []string{"First part", "Second part"}, parts)
}

func TestMCPListSettingOptionsReadsTheAccountsOwnList(t *testing.T) {
	t.Parallel()
	srv := newMCPPublishTestServer(t)
	adapter := &destinationOptionsTestAdapter{}
	tokens := &destinationOptionsTokenSource{}
	srv.handler.SetDestinationOptions(NewDestinationOptionsHandler(srv.db, testAuthenticator{}, map[string]platform.Adapter{"youtube": adapter}, tokens))

	result := mcpRequireToolSuccess(t, srv, "options", "list_setting_options", map[string]any{
		"workspace_id": "ws-1", "account_id": "account-youtube", "source": "youtube_playlists", "search": "lis",
	})
	encoded, err := json.Marshal(result["structuredContent"])
	require.NoError(t, err)
	require.JSONEq(t, `{"options":[{"value":"playlist-2","label":"Lisbon launches"}],"next_cursor":"next-page"}`, string(encoded))
	// The platform was asked, with this account's authorization.
	require.Equal(t, "account-youtube", tokens.accountID)
	require.Equal(t, "valid-access-token", adapter.token)
	require.Equal(t, "youtube_playlists", adapter.searchInput.Source)
	require.Equal(t, "lis", adapter.searchInput.Search)

	// An account of another workspace the user belongs to is not read.
	tokens.accountID = ""
	foreign := mcpCallToolResult(t, srv, "foreign-options", "list_setting_options", map[string]any{
		"workspace_id": "ws-1", "account_id": "account-other-workspace", "source": "youtube_playlists",
	})
	failed, ok := foreign["result"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, true, failed["isError"])
	require.Empty(t, tokens.accountID, "the platform must not be asked for an account outside the workspace")
}

// An account that has to be reconnected is reported with the description of
// the destination, not only when the finished post is validated.
func TestMCPDestinationReportsALapsedAuthorization(t *testing.T) {
	t.Parallel()
	lapsed := ResolvedAccountCapability{AccountID: "account-youtube"}
	lapsed.ImmediateReadiness = providerreadiness.Decision{
		Blockers: []providerreadiness.Blocker{{Code: providerreadiness.BlockerLiveEvidenceMissing}, {Code: providerreadiness.BlockerAuthorizationExpired}},
	}
	described := mcpDestinationFrom(lapsed, false)
	require.False(t, described.Ready)
	require.Len(t, described.Problems, 1)
	require.Equal(t, "authorization_expired", described.Problems[0].Code)
	require.Contains(t, described.Problems[0].Message, "reconnect")

	working := ResolvedAccountCapability{AccountID: "account-youtube"}
	working.ImmediateReadiness = providerreadiness.Decision{Publishable: true}
	require.Empty(t, mcpDestinationFrom(working, false).Problems)
}

func TestMCPMessagesNameTheProductAndLeavePostsAlone(t *testing.T) {
	t.Parallel()
	payload := []byte(`{"post":{"title":"OpenPost review","revision":9007199254740993,"renditions":[{"error_message":"OpenPost will check its status."}]},"issues":[{"message":"OpenPost needs a video."}]}`)
	encoded, result := mcpBrandedMessages(payload, nil)
	require.JSONEq(t, `{"post":{"title":"OpenPost review","revision":9007199254740993,"renditions":[{"error_message":"PostCC will check its status."}]},"issues":[{"message":"PostCC needs a video."}]}`, string(encoded))
	require.Contains(t, string(encoded), "9007199254740993", "a number keeps every digit")
	require.NotNil(t, result)

	untouched := []byte(`{"title":"A title"}`)
	encoded, result = mcpBrandedMessages(untouched, "as it was")
	require.Equal(t, untouched, encoded)
	require.Equal(t, "as it was", result)

	failed, err := json.Marshal(mcpToolErrorResult(&mcpError{Message: "Reconnect the account in OpenPost."}))
	require.NoError(t, err)
	require.NotContains(t, string(failed), "OpenPost")
}

func TestMCPListMediaLeavesOutTheTrash(t *testing.T) {
	t.Parallel()
	srv := newMCPPublishTestServer(t)
	file := func(id string, trashedAt time.Time) models.MediaAttachment {
		return models.MediaAttachment{ID: id, WorkspaceID: "ws-1", FilePath: id, FileHash: id, MimeType: "video/mp4", OriginalFilename: id, TrashedAt: trashedAt}
	}
	media := []models.MediaAttachment{file("clip-kept", time.Time{}), file("clip-deleted", time.Now().UTC())}
	_, err := srv.db.NewInsert().Model(&media).Exec(t.Context())
	require.NoError(t, err)

	listed, err := json.Marshal(mcpRequireToolSuccess(t, srv, "media", "list_media", map[string]any{"workspace_id": "ws-1"})["structuredContent"])
	require.NoError(t, err)
	require.Contains(t, string(listed), "clip-kept")
	require.NotContains(t, string(listed), "clip-deleted")
}

func TestMCPPublishDryRunNeedsNoConfirmation(t *testing.T) {
	t.Parallel()
	srv := newMCPPublishTestServer(t)
	ensurePermissiveProviderReadinessFixture(t, srv.db)
	mcpRequireToolSuccess(t, srv, "create", "create_post", map[string]any{
		"workspace_id": "ws-1", "content_profile": "short_text", "source_text": "Not sent.",
	})
	var post models.Publication
	require.NoError(t, srv.db.NewSelect().Model(&post).Where("workspace_id = ?", "ws-1").Scan(t.Context()))

	call := func(args map[string]any) string {
		args["post_id"], args["expected_revision"] = post.ID, post.Revision
		return mcpResultText(t, mcpCallToolResult(t, srv, "publish", "publish_post_now", args)["result"].(map[string]any))
	}
	require.Contains(t, call(map[string]any{"dry_run": true}), "Choose at least one account.")
	require.Contains(t, call(map[string]any{}), "confirm=true")
}
