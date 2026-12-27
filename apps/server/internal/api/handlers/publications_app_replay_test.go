package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/labstack/echo/v4"
	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/appclient"
	"github.com/openpost/backend/internal/models"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

// phoneAuthenticator signs user-1 in with one session per token. Tokens that
// start with "phone" belong to the phone app.
type phoneAuthenticator struct{}

func (phoneAuthenticator) AuthenticateBearer(_ context.Context, token string) (*middleware.Principal, error) {
	if token == "" {
		return nil, errors.New("invalid token")
	}
	principal := &middleware.Principal{UserID: "user-1", Email: "user@example.com", SessionID: token}
	if strings.HasPrefix(token, "phone") {
		principal.App = appclient.Client{Platform: appclient.IOS, Version: "1.0.0"}
	}
	return principal, nil
}

type outboxServer struct {
	t    *testing.T
	echo *echo.Echo
	db   *bun.DB
}

func newOutboxServer(t *testing.T) *outboxServer {
	t.Helper()
	srv := newMCPTestServer(t)
	handler := srv.handler.publicationHandler()
	handler.auth = phoneAuthenticator{}
	server := &outboxServer{t: t, echo: echo.New(), db: srv.db}
	api := humaecho.NewV4WithGroup(server.echo, server.echo.Group("/api/v1"), huma.DefaultConfig("Test", "1.0.0"))
	handler.RegisterRoutes(api)
	return server
}

func (s *outboxServer) send(token, key, path string, body any) *httptest.ResponseRecorder {
	s.t.Helper()
	return s.request(http.MethodPost, token, key, path, body)
}

func (s *outboxServer) request(method, token, key, path string, body any) *httptest.ResponseRecorder {
	s.t.Helper()
	encoded, err := json.Marshal(body)
	require.NoError(s.t, err)
	request := httptest.NewRequestWithContext(s.t.Context(), method, "/api/v1/publications"+path, bytes.NewReader(encoded))
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Idempotency-Key", key)
	response := httptest.NewRecorder()
	s.echo.ServeHTTP(response, request)
	return response
}

var outboxDraft = map[string]any{
	"workspace_id": "ws-1", "title": "", "source_text": "Written on a train", "content_profile": "short_text",
	"social_account_ids": []string{"account-1"},
}

func (s *outboxServer) create(token, key string) PublicationResponse {
	s.t.Helper()
	response := s.send(token, key, "", outboxDraft)
	require.Equal(s.t, http.StatusOK, response.Code, response.Body.String())
	var created PublicationResponse
	require.NoError(s.t, json.Unmarshal(response.Body.Bytes(), &created))
	return created
}

// pass moves the stored replay records into the past.
func (s *outboxServer) pass(days int) {
	s.t.Helper()
	_, err := s.db.ExecContext(s.t.Context(),
		"UPDATE idempotency_records SET created_at = created_at - make_interval(days => ?), expires_at = expires_at - make_interval(days => ?)", days, days)
	require.NoError(s.t, err)
}

func (s *outboxServer) publications() int64 {
	s.t.Helper()
	count, err := s.db.NewSelect().Model((*models.Publication)(nil)).Count(s.t.Context())
	require.NoError(s.t, err)
	return count
}

func (s *outboxServer) publishJobs(publicationID string) int64 {
	s.t.Helper()
	count, err := s.db.NewSelect().Model((*models.Job)(nil)).
		Where("type = 'publish_publication' AND payload::text LIKE ?", "%"+publicationID+"%").Count(s.t.Context())
	require.NoError(s.t, err)
	return count
}

func TestAPhoneThatWasOfflineForDaysMakesOnePost(t *testing.T) {
	t.Parallel()
	server := newOutboxServer(t)
	before := server.publications()

	first := server.create("phone-1", "outbox-1")
	server.pass(3)
	require.Equal(t, first.ID, server.create("phone-1", "outbox-1").ID)
	require.Equal(t, first.ID, server.create("phone-1-signed-in-again", "outbox-1").ID, "the key survives a new sign-in")
	server.pass(26)
	require.Equal(t, first.ID, server.create("phone-1", "outbox-1").ID)
	require.Equal(t, before+1, server.publications())
	server.pass(2)
	require.NotEqual(t, first.ID, server.create("phone-1", "outbox-1").ID, "after 30 days the key is new again")

	web := server.create("browser", "web-1")
	server.pass(1)
	require.NotEqual(t, web.ID, server.create("browser", "web-1").ID, "browsers keep their 24 hours")
}

func TestAPhoneRepeatsPublishingWithoutPostingTwice(t *testing.T) {
	t.Parallel()
	server := newOutboxServer(t)
	post := server.create("phone-1", "outbox-1")
	publish := func(token, key string) *httptest.ResponseRecorder {
		return server.send(token, key, "/"+post.ID+"/publish-now", map[string]any{"expected_revision": post.Revision})
	}
	first := publish("phone-1", "publish-1")
	require.Equal(t, http.StatusOK, first.Code, first.Body.String())
	server.pass(3)
	again := publish("phone-1", "publish-1")
	require.Equal(t, http.StatusOK, again.Code, again.Body.String())
	require.JSONEq(t, first.Body.String(), again.Body.String())
	require.Equal(t, int64(1), server.publishJobs(post.ID))
}

func TestTwoPhonesPublishingTheSamePostSendItOnce(t *testing.T) {
	t.Parallel()
	server := newOutboxServer(t)
	post := server.create("phone-1", "outbox-1")
	responses := make([]*httptest.ResponseRecorder, 2)
	var group sync.WaitGroup
	for index, phone := range []string{"phone-1", "phone-2"} {
		group.Go(func() {
			responses[index] = server.send(phone, "publish-"+phone, "/"+post.ID+"/publish-now", map[string]any{"expected_revision": post.Revision})
		})
	}
	group.Wait()
	codes := []int{responses[0].Code, responses[1].Code}
	require.ElementsMatch(t, []int{http.StatusOK, http.StatusConflict}, codes, responses[0].Body.String()+responses[1].Body.String())
	require.Equal(t, int64(1), server.publishJobs(post.ID))
}

func TestPublishingAgainStillReplacesADeliveryThatWaitsOrChanged(t *testing.T) {
	t.Parallel()
	server := newOutboxServer(t)
	post := server.create("phone-1", "outbox-1")
	publish := func(key string) *httptest.ResponseRecorder {
		return server.send("phone-1", key, "/"+post.ID+"/publish-now", map[string]any{"expected_revision": post.Revision})
	}
	require.Equal(t, http.StatusOK, publish("publish-1").Code)
	require.Equal(t, http.StatusConflict, publish("publish-2").Code)
	_, err := server.db.NewUpdate().Model((*models.Job)(nil)).
		Set("attempts = 1, run_at = now() + interval '10 minutes'").
		Where("type = 'publish_publication' AND payload::text LIKE ?", "%"+post.ID+"%").Exec(t.Context())
	require.NoError(t, err)
	response := publish("publish-3")
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.Equal(t, int64(1), server.publishJobs(post.ID))
}

// A phone repeats a request days later. Whatever changed since, the answer is
// the post that request made, or the person writes it again and it goes out
// twice.
func TestARepeatedRequestFindsItsPostWhateverChangedSince(t *testing.T) {
	t.Parallel()
	for name, check := range map[string]struct {
		body   func(server *outboxServer) map[string]any
		change func(server *outboxServer)
	}{
		"the planned time has passed": {
			body: func(*outboxServer) map[string]any {
				return map[string]any{"scheduled_at": time.Now().Add(4 * time.Second), "social_account_ids": []string{"account-1"}}
			},
			change: func(*outboxServer) { time.Sleep(4100 * time.Millisecond) },
		},
		"the account was disconnected": {
			body: func(*outboxServer) map[string]any { return map[string]any{"social_account_ids": []string{"account-1"}} },
			change: func(server *outboxServer) {
				server.exec("UPDATE social_accounts SET is_active = false WHERE id = 'account-1'")
			},
		},
		"the Social Set was edited": {
			body: func(server *outboxServer) map[string]any {
				server.exec("UPDATE social_accounts SET is_active = true WHERE id = 'account-inactive'")
				server.exec("INSERT INTO social_sets (id, workspace_id, name) VALUES ('set-1', 'ws-1', 'Launch')")
				server.exec("INSERT INTO social_set_accounts (social_set_id, social_account_id) VALUES ('set-1', 'account-1')")
				return map[string]any{"social_set_id": "set-1"}
			},
			change: func(server *outboxServer) {
				server.exec("INSERT INTO social_set_accounts (social_set_id, social_account_id, display_order) VALUES ('set-1', 'account-inactive', 1)")
			},
		},
		"the Social Set is gone": {
			body: func(server *outboxServer) map[string]any {
				server.exec("INSERT INTO social_sets (id, workspace_id, name) VALUES ('set-1', 'ws-1', 'Launch')")
				server.exec("INSERT INTO social_set_accounts (social_set_id, social_account_id) VALUES ('set-1', 'account-1')")
				return map[string]any{"social_set_id": "set-1"}
			},
			change: func(server *outboxServer) { server.exec("DELETE FROM social_sets WHERE id = 'set-1'") },
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			server := newOutboxServer(t)
			body := check.body(server)
			body["workspace_id"], body["title"] = "ws-1", ""
			body["source_text"], body["content_profile"] = "Written on a train", "short_text"
			first := server.send("phone-1", "outbox-1", "", body)
			require.Equal(t, http.StatusOK, first.Code, first.Body.String())
			posts := server.publications()
			check.change(server)

			again := server.send("phone-1", "outbox-1", "", body)
			require.Equal(t, http.StatusOK, again.Code, again.Body.String())
			require.JSONEq(t, first.Body.String(), again.Body.String())
			require.Equal(t, posts, server.publications())

			body["source_text"] = "Something else"
			require.Equal(t, http.StatusConflict, server.send("phone-1", "outbox-1", "", body).Code, "a key belongs to one request")
			server.exec("UPDATE workspace_members SET role = 'viewer' WHERE workspace_id = 'ws-1' AND user_id = 'user-1'")
			body["source_text"] = "Written on a train"
			require.Equal(t, http.StatusForbidden, server.send("phone-1", "outbox-1", "", body).Code, "the key does not outlive the right to edit")
		})
	}
}

func TestARepeatedChangeAnswersAsTheFirstTime(t *testing.T) {
	t.Parallel()
	server := newOutboxServer(t)
	post := server.create("phone-1", "outbox-1")
	update := map[string]any{
		"expected_revision": post.Revision, "source_text": "Written on a train, twice",
		"renditions": []map[string]any{{"social_account_id": "account-1", "body": "Written on a train, twice"}},
	}
	first := server.request(http.MethodPut, "phone-1", "update-1", "/"+post.ID, update)
	require.Equal(t, http.StatusOK, first.Code, first.Body.String())
	var changed PublicationResponse
	require.NoError(t, json.Unmarshal(first.Body.Bytes(), &changed))
	variants := map[string]any{
		"expected_revision": changed.Revision,
		"renditions":        []map[string]any{{"social_account_id": "account-1", "body": "For X only"}},
	}
	firstVariants := server.request(http.MethodPut, "phone-1", "variants-1", "/"+post.ID+"/renditions", variants)
	require.Equal(t, http.StatusOK, firstVariants.Code, firstVariants.Body.String())

	server.pass(3)
	server.exec("UPDATE social_accounts SET is_active = false WHERE id = 'account-1'")
	server.exec("UPDATE publications SET status = 'published' WHERE id = '" + post.ID + "'")
	again := server.request(http.MethodPut, "phone-1", "update-1", "/"+post.ID, update)
	require.Equal(t, http.StatusOK, again.Code, again.Body.String())
	require.JSONEq(t, first.Body.String(), again.Body.String())
	again = server.request(http.MethodPut, "phone-1", "variants-1", "/"+post.ID+"/renditions", variants)
	require.Equal(t, http.StatusOK, again.Code, again.Body.String())
	require.JSONEq(t, firstVariants.Body.String(), again.Body.String())
	require.NotEqual(t, http.StatusOK, server.request(http.MethodPut, "phone-1", "update-2", "/"+post.ID, update).Code)
}

func TestAnAssistantRepeatingACallAfterThePlannedTimeGetsItsPost(t *testing.T) {
	t.Parallel()
	srv := newMCPTestServer(t)
	arguments := map[string]any{
		"workspace_id": "ws-1", "source_text": "Launch notes", "content_profile": "short_text",
		"social_account_ids": []string{"account-1"}, "scheduled_at": time.Now().Add(4 * time.Second).UTC().Format(time.RFC3339Nano),
		"idempotency_key": "plan-1",
	}
	create := func() string {
		ctx := context.WithValue(t.Context(), middleware.SessionIDKey, "session-1")
		result, rpcErr := srv.handler.createPublication(ctx, "user-1", arguments)
		require.Nil(t, rpcErr)
		encoded, err := json.Marshal(result)
		require.NoError(t, err)
		return string(encoded)
	}
	first := create()
	time.Sleep(4100 * time.Millisecond)
	require.JSONEq(t, first, create())

	arguments["idempotency_key"] = "plan-2"
	_, rpcErr := srv.handler.createPublication(context.WithValue(t.Context(), middleware.SessionIDKey, "session-1"), "user-1", arguments)
	require.NotNil(t, rpcErr, "a new request still needs a time to come")

	var made models.Publication
	require.NoError(t, srv.db.NewSelect().Model(&made).Where("source_text = 'Launch notes'").Scan(t.Context()))
	require.NoError(t, srv.handler.publicationHandler().publicationApplication().Delete(t.Context(), "user-1", made.ID, made.Revision))
	arguments["idempotency_key"] = "plan-1"
	_, rpcErr = srv.handler.createPublication(context.WithValue(t.Context(), middleware.SessionIDKey, "session-1"), "user-1", arguments)
	require.NotNil(t, rpcErr)
	require.Contains(t, rpcErr.Message, "was deleted")
}

func (s *outboxServer) exec(statement string) {
	s.t.Helper()
	_, err := s.db.ExecContext(s.t.Context(), statement)
	require.NoError(s.t, err)
}

// Once a post is deleted, what was kept to answer its requests again no longer
// quotes it, and sending those requests again does not bring it back.
func TestARequestRepeatedAfterItsPostWasDeletedMakesNoSecondPost(t *testing.T) {
	t.Parallel()
	server := newOutboxServer(t)
	kept := server.create("phone-1", "outbox-other")
	post := server.create("phone-1", "outbox-1")
	changed := server.request(http.MethodPut, "phone-1", "change-1", "/"+post.ID, map[string]any{
		"expected_revision": post.Revision, "source_text": "Rewritten on a train",
	})
	require.Equal(t, http.StatusOK, changed.Code, changed.Body.String())
	require.NoError(t, json.Unmarshal(changed.Body.Bytes(), &post))
	deleted := server.request(http.MethodDelete, "phone-1", "", "/"+post.ID+"?confirm=true&expected_revision="+strconv.Itoa(post.Revision), nil)
	require.Less(t, deleted.Code, 300, deleted.Body.String())

	var stored string
	require.NoError(t, server.db.NewRaw("SELECT COALESCE(string_agg(response_json, ' '), '') FROM idempotency_records WHERE resource_id = ?", post.ID).Scan(t.Context(), &stored))
	require.Empty(t, strings.TrimSpace(stored))

	for _, token := range []string{"phone-1", "phone-2"} {
		again := server.send(token, "outbox-1", "", outboxDraft)
		require.Equal(t, http.StatusGone, again.Code, again.Body.String())
		require.Contains(t, again.Body.String(), `"code":"publication_deleted"`)
	}
	require.EqualValues(t, 1, server.publications())
	require.Equal(t, kept.ID, server.create("phone-1", "outbox-other").ID, "other posts still answer as before")
	require.NotEqual(t, post.ID, server.create("phone-1", "outbox-2").ID, "a new key makes a new post")
}
