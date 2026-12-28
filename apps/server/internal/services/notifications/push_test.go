package notifications

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/openpost/backend/internal/jobregistry"
	"github.com/openpost/backend/internal/models"
	servicecrypto "github.com/openpost/backend/internal/services/crypto"
	"github.com/openpost/backend/internal/userlanguage"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

type fakePush struct {
	sent []PushMessage
	fail map[string]error
}

func (f *fakePush) SendPush(_ context.Context, message PushMessage) error {
	if err := f.fail[message.Token]; err != nil {
		return err
	}
	f.sent = append(f.sent, message)
	return nil
}

// phones is a person with phones, a clock and a worker that runs due pushes.
type phones struct {
	t       *testing.T
	db      *bun.DB
	service *Service
	push    *fakePush
	now     time.Time
}

func newPhones(t *testing.T) *phones {
	t.Helper()
	p := &phones{t: t, db: notificationsTestDB(t), push: &fakePush{fail: map[string]error{}}, now: time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)}
	p.service = NewService(p.db, Options{Push: p.push, Encryptor: servicecrypto.NewTokenEncryptor("push-test")})
	p.service.now = func() time.Time { return p.now }
	return p
}

func (p *phones) signIn(session string) {
	p.t.Helper()
	_, err := p.db.NewInsert().Model(&models.UserSession{
		ID: session, UserID: "user-1", Client: "ios", ExpiresAt: p.now.Add(90 * 24 * time.Hour),
	}).Exec(p.t.Context())
	require.NoError(p.t, err)
}

func (p *phones) add(session, token, language string) {
	p.t.Helper()
	p.signIn(session)
	require.NoError(p.t, p.service.SavePushDevice(p.t.Context(), PushDeviceInput{
		UserID: "user-1", SessionID: session, DeviceID: "device-" + session, Platform: "ios",
		Token: token, AppVersion: "1.0.0", Language: language, Timezone: "Europe/Lisbon",
	}))
}

func (p *phones) record(outcome Outcome, err error) {
	p.t.Helper()
	require.NoError(p.t, err)
	require.NoError(p.t, p.service.Record(p.t.Context(), outcome))
}

func (p *phones) comment(id, kind, provider string) {
	p.t.Helper()
	p.record(NewEngagementReceivedOutcome(EngagementReceivedFacts{
		Kind: kind, RecipientUserID: "user-1", WorkspaceID: "workspace-1", EngagementID: "item-" + id, EventID: id,
		PublicationID: "post-1", Provider: provider, AuthorName: "Commenter Name",
	}))
}

// pass moves the clock, runs every push job due by then and returns what was
// sent meanwhile.
func (p *phones) pass(d time.Duration) []PushMessage {
	p.t.Helper()
	p.now = p.now.Add(d)
	before := len(p.push.sent)
	for {
		var job models.Job
		err := p.db.NewSelect().Model(&job).
			Where("type IN (?) AND status = ? AND run_at <= ?", bun.List([]string{jobregistry.TypeNotificationPush, jobregistry.TypeNotificationPushEngagement}), jobregistry.StatusPending, p.now).
			Order("run_at ASC", "id ASC").Limit(1).Scan(p.t.Context())
		if err != nil {
			return p.push.sent[before:]
		}
		require.NoError(p.t, p.service.HandleJob(p.t.Context(), job.Type, job.Payload))
		_, err = p.db.NewUpdate().Model((*models.Job)(nil)).Set("status = ?", jobregistry.StatusCompleted).Where("id = ?", job.ID).Exec(p.t.Context())
		require.NoError(p.t, err)
	}
}

func (p *phones) devices() int64 {
	p.t.Helper()
	count, err := p.db.NewSelect().Model((*models.PushDevice)(nil)).Count(p.t.Context())
	require.NoError(p.t, err)
	return count
}

func (p *phones) result(id string, unsettled bool, published, failed []string) {
	p.t.Helper()
	p.record(NewPublicationResultOutcome(PublicationResultFacts{
		RecipientUserID: "user-1", WorkspaceID: "workspace-1", PublicationID: "post-1", DeliveryID: id,
		SuccessfulDestinations: published, FailedDestinations: failed,
		SuccessfulProviders: published, FailedProviders: failed, Unsettled: unsettled,
	}))
}

func TestAPostToSeveralPlatformsIsToldOnce(t *testing.T) {
	t.Parallel()
	p := newPhones(t)
	p.add("one", "token-one", "en")
	p.add("two", "token-two", "zh-CN")

	p.result("job:1", true, nil, []string{"youtube"})
	require.Empty(t, p.pass(time.Minute), "destinations still wait")
	p.result("job:2", false, []string{"x", "threads"}, []string{"youtube"})
	p.result("job:2", false, []string{"x", "threads"}, []string{"youtube"})
	sent := p.pass(time.Minute)

	require.Len(t, sent, 2, "one push for each phone")
	texts := map[string]string{}
	for _, message := range sent {
		texts[message.Token] = message.Title + " | " + message.Body
		require.Equal(t, "publishing", message.Channel)
		require.Equal(t, map[string]string{"kind": "publish_failed", "publication_id": "post-1", "workspace_id": "workspace-1"}, message.Data)
	}
	require.Equal(t, map[string]string{
		"token-one": "A post did not go out | Not published on YouTube",
		"token-two": "作品未能全部发出 | 未发出的平台：YouTube",
	}, texts)

	p.result("job:3", false, []string{"x", "youtube", "x"}, nil)
	sent = p.pass(time.Minute)
	require.Len(t, sent, 2)
	require.Equal(t, "post_published", sent[0].Data["kind"])
	require.Equal(t, "X, YouTube", strings.ReplaceAll(sent[0].Body, "、", ", "))
}

func TestCommentsOfAWorkspaceShareAPush(t *testing.T) {
	t.Parallel()
	p := newPhones(t)
	p.add("one", "token-one", "zh")

	p.comment("1", "comment", "youtube")
	p.comment("2", "comment", "youtube")
	p.comment("3", "comment", "instagram")
	p.comment("3", "comment", "instagram")
	require.Empty(t, p.pass(10*time.Second), "comments found together are told together")
	sent := p.pass(time.Minute)
	require.Len(t, sent, 1)
	require.Equal(t, "3 条新评论", sent[0].Title)
	require.Equal(t, "YouTube、Instagram", sent[0].Body)
	require.Equal(t, map[string]string{
		"kind": "new_engagement", "workspace_id": "workspace-1", "publication_id": "post-1", "engagement_item_id": "item-3",
	}, sent[0].Data)

	for minute := range 13 {
		p.comment(fmt.Sprintf("later-%d", minute), "comment", "youtube")
		require.Empty(t, p.pass(time.Minute), "at most one push in 15 minutes")
	}
	p.comment("mention", "mention", "x")
	sent = p.pass(2 * time.Minute)
	require.Len(t, sent, 1)
	require.Equal(t, "14 条新互动", sent[0].Title)

	require.Empty(t, p.pass(time.Hour), "nothing new, nothing sent")
	p.comment("next-day", "comment", "youtube")
	sent = p.pass(time.Minute)
	require.Len(t, sent, 1)
	require.Equal(t, "新评论", sent[0].Title)
}

// Saving a comment takes a moment. One that is saved late still finds the push
// it shares with the others of its window.
func TestACommentSavedLateIsToldWithTheOthers(t *testing.T) {
	t.Parallel()
	p := newPhones(t)
	p.add("one", "token-one", "en")
	p.now = p.now.Truncate(engagementPushDelay)

	p.comment("1", "comment", "youtube")
	p.now = p.now.Add(engagementPushDelay - time.Second)
	outcome, err := NewEngagementReceivedOutcome(EngagementReceivedFacts{
		Kind: "comment", RecipientUserID: "user-1", WorkspaceID: "workspace-1", EngagementID: "item-2", EventID: "2",
		PublicationID: "post-1", Provider: "youtube", AuthorName: "Commenter Name",
	})
	require.NoError(t, err)
	require.NoError(t, p.db.RunInTx(t.Context(), nil, func(ctx context.Context, tx bun.Tx) error {
		if err := p.service.RecordWithDB(ctx, tx, outcome); err != nil {
			return err
		}
		require.Empty(t, p.pass(engagementPushDelay-time.Second), "the push waits for what is still being saved")
		return nil
	}))
	sent := p.pass(2 * time.Second)
	require.Len(t, sent, 1)
	require.Equal(t, "2 new comments", sent[0].Title)
	require.Empty(t, p.pass(time.Hour))
}

// The post is out. A push that sounds like a failure makes people send it again.
func TestAPostWithoutItsCoverIsNotToldAsAFailure(t *testing.T) {
	t.Parallel()
	p := newPhones(t)
	p.add("one", "token-one", "en")
	p.add("two", "token-two", "zh")

	p.record(NewMissingExtrasOutcome("user-1", "workspace-1", "post-1", "rendition-1", "video-1", "youtube", "YouTube @studio"))
	sent := p.pass(time.Minute)
	require.Len(t, sent, 2)
	titles := make([]string, 0, len(sent))
	for _, message := range sent {
		titles = append(titles, message.Title)
		require.Equal(t, "YouTube", message.Body, "a push names no account")
		require.Equal(t, "post-1", message.Data["publication_id"])
	}
	require.ElementsMatch(t, []string{"Post published, but its cover or something else is missing", "作品已发布，还缺封面等内容"}, titles)
	var payloads string
	require.NoError(t, p.db.NewRaw("SELECT string_agg(payload::text, ' ') FROM jobs WHERE type = ?", jobregistry.TypeNotificationPush).Scan(t.Context(), &payloads))
	require.NotContains(t, payloads, "@studio")
}

// A post that waits for its account says so on the phone too, unless the phone
// just heard that the account needs reconnecting.
func TestAPostWaitingForItsAccountIsPushed(t *testing.T) {
	t.Parallel()
	p := newPhones(t)
	p.add("one", "token-one", "zh-CN")
	wait := func(stage string, justTold bool) []PushMessage {
		p.record(NewReconnectWaitOutcome(ReconnectWaitFacts{
			RecipientUserID: "user-1", WorkspaceID: "workspace-1", AccountID: "account-1", AccountLabel: "YouTube @studio",
			Provider: "youtube", Generation: 1, Stage: stage, Until: p.now.Add(72 * time.Hour), InAppOnly: justTold,
		}))
		return p.pass(time.Minute)
	}

	require.Empty(t, wait(WaitStarted, true))
	sent := wait(WaitStill, false)
	require.Len(t, sent, 1)
	require.Equal(t, "请重新连接 YouTube", sent[0].Title)
	require.Equal(t, "有一条已排期的作品需要用到该账号。", sent[0].Body)

	p.record(NewLatePostsOutcome(LatePostsFacts{
		RecipientUserID: "user-1", WorkspaceID: "workspace-1", AccountID: "account-1", AccountLabel: "YouTube @studio",
		Provider: "youtube", PublicationID: "post-1", Posts: 1, AskedAt: p.now, Until: p.now.Add(7 * 24 * time.Hour),
	}))
	sent = p.pass(time.Minute)
	require.Len(t, sent, 1)
	require.Equal(t, "还要发吗？", sent[0].Title)
	require.Equal(t, "YouTube 已重新连接，有作品过了原定时间 24 小时以上，等你决定。", sent[0].Body)
}

func TestReadNotificationsAreNotPushedAnymore(t *testing.T) {
	t.Parallel()
	p := newPhones(t)
	p.add("one", "token-one", "en")
	p.comment("1", "comment", "youtube")
	p.result("job:1", false, nil, []string{"youtube"})
	require.NoError(t, p.service.MarkRead(t.Context(), "user-1", "workspace-1", nil, true))
	p.comment("2", "comment", "youtube")

	sent := p.pass(time.Minute)
	require.Len(t, sent, 1)
	require.Equal(t, "New comment", sent[0].Title)
	require.Equal(t, "item-2", sent[0].Data["engagement_item_id"])
}

func TestPushPreferences(t *testing.T) {
	t.Parallel()
	p := newPhones(t)
	p.add("one", "token-one", "en")
	preferences, err := p.service.GetPreferences(t.Context(), "user-1")
	require.NoError(t, err)
	var on []string
	for topic, preference := range preferences {
		require.NotNil(t, preference.Push, topic)
		if *preference.Push {
			on = append(on, topic)
		}
	}
	require.ElementsMatch(t, []string{TypePostPublished, TypePublishFailed, TypeAccountNeedsAttention, TypeNewEngagement}, on)

	message := func(id string) {
		p.record(NewMessageReceivedOutcome(MessageReceivedFacts{
			RecipientUserID: "user-1", WorkspaceID: "workspace-1", ConversationID: "chat-1", MessageID: id, Provider: "x", SenderName: "Sender Name",
		}))
	}
	message("1")
	require.Empty(t, p.pass(time.Minute), "other topics start off")

	yes, no := true, false
	set := func(topic string, push *bool) {
		current, err := p.service.GetPreferences(t.Context(), "user-1")
		require.NoError(t, err)
		preference := current[topic]
		preference.Push = push
		current[topic] = preference
		_, err = p.service.UpdatePreferences(t.Context(), "user-1", current)
		require.NoError(t, err)
	}
	set(TypeNewMessage, &yes)
	message("2")
	sent := p.pass(time.Minute)
	require.Len(t, sent, 1)
	require.Equal(t, "New message", sent[0].Title)
	require.Equal(t, "chat-1", sent[0].Data["conversation_id"])

	set(TypePostPublished, &no)
	p.result("job:1", false, []string{"x"}, nil)
	require.Empty(t, p.pass(time.Minute), "a topic that is off is not pushed")

	// A page opened before the update saves without knowing about pushes.
	set(TypePostPublished, nil)
	set(TypeNewMessage, nil)
	preferences, err = p.service.GetPreferences(t.Context(), "user-1")
	require.NoError(t, err)
	require.False(t, *preferences[TypePostPublished].Push)
	require.True(t, *preferences[TypeNewMessage].Push)

	// Turning a topic off also stops what is already on its way.
	p.comment("1", "comment", "youtube")
	p.result("job:2", false, nil, []string{"x"})
	set(TypeNewEngagement, &no)
	set(TypePublishFailed, &no)
	require.Empty(t, p.pass(time.Minute))
}

func TestMutesHoldPushesBack(t *testing.T) {
	t.Parallel()
	p := newPhones(t)
	p.add("one", "token-one", "en")
	_, err := p.service.CreateMute(t.Context(), MuteActor{UserID: "user-1"}, MuteCreate{Scope: MuteScopeWorkspace, WorkspaceID: "workspace-1", EndsAt: p.now.Add(time.Hour)})
	require.NoError(t, err)
	p.result("job:1", false, []string{"x"}, nil)
	p.comment("1", "comment", "x")
	require.Empty(t, p.pass(2*time.Hour))
	p.result("job:2", false, []string{"x"}, nil)
	require.Len(t, p.pass(time.Minute), 1)
}

func TestAPhoneBelongsToWhoeverSignedInLast(t *testing.T) {
	t.Parallel()
	p := newPhones(t)
	ctx := t.Context()
	p.add("one", "token-one", "en")
	register := func(user, session, device, token string) {
		require.NoError(t, p.service.SavePushDevice(ctx, PushDeviceInput{
			UserID: user, SessionID: session, DeviceID: device, Platform: "android", Token: token, Language: "de",
		}))
	}
	register("user-1", "one", "device-one", "token-new")
	require.EqualValues(t, 1, p.devices(), "a new address replaces the old one")
	p.signIn("again")
	register("user-1", "again", "device-one", "token-new")
	require.EqualValues(t, 1, p.devices(), "signing in again keeps one registration")

	_, err := p.db.NewInsert().Model(&models.User{ID: "user-2", Email: "two@example.com", PasswordHash: "hash"}).Exec(ctx)
	require.NoError(t, err)
	_, err = p.db.NewInsert().Model(&models.UserSession{ID: "other", UserID: "user-2", Client: "android", ExpiresAt: p.now.Add(time.Hour)}).Exec(ctx)
	require.NoError(t, err)
	register("user-2", "other", "device-one", "token-other-phone")
	require.EqualValues(t, 2, p.devices(), "another person's device ID says nothing about this phone")
	register("user-2", "other", "device-one", "token-new")
	require.EqualValues(t, 1, p.devices(), "the same phone changed hands")
	p.result("job:1", false, []string{"x"}, nil)
	require.Empty(t, p.pass(time.Minute), "the first person's posts are not told on it")

	require.NoError(t, p.service.RemovePushDevice(ctx, "user-1", "device-one"))
	require.EqualValues(t, 1, p.devices(), "nobody removes another person's phone")
	require.NoError(t, p.service.RemovePushDevice(ctx, "user-2", "device-one"))
	require.Zero(t, p.devices())

	for name, input := range map[string]PushDeviceInput{
		"platform": {UserID: "user-1", SessionID: "one", DeviceID: "d", Platform: "web", Token: "t"},
		"token":    {UserID: "user-1", SessionID: "one", DeviceID: "d", Platform: "ios", Token: " "},
		"timezone": {UserID: "user-1", SessionID: "one", DeviceID: "d", Platform: "ios", Token: "t", Timezone: "Moon/Base"},
	} {
		require.ErrorIs(t, p.service.SavePushDevice(ctx, input), ErrInvalidPushDevice, name)
	}
}

func TestAPhoneThatSignedOutGetsNothingMore(t *testing.T) {
	t.Parallel()
	p := newPhones(t)
	p.add("one", "token-one", "en")
	p.result("job:1", false, []string{"x"}, nil)
	_, err := p.db.NewUpdate().Model((*models.UserSession)(nil)).Set("revoked_at = ?", p.now).Where("id = ?", "one").Exec(t.Context())
	require.NoError(t, err)
	require.Zero(t, p.devices(), "ending the session removes the phone")
	require.Empty(t, p.pass(time.Minute))

	p.add("two", "token-two", "en")
	p.result("job:2", false, []string{"x"}, nil)
	_, err = p.db.NewUpdate().Model((*models.UserSession)(nil)).Set("expires_at = ?", p.now).Where("id = ?", "two").Exec(t.Context())
	require.NoError(t, err)
	require.Empty(t, p.pass(time.Minute), "a session that ran out gets nothing either")
	require.NoError(t, p.service.PrunePushRecords(t.Context()))
	require.Zero(t, p.devices())
}

func TestADeadTokenIsRemovedAndATroubledServiceIsTriedAgain(t *testing.T) {
	t.Parallel()
	p := newPhones(t)
	p.add("dead", "token-dead", "en")
	p.add("fine", "token-fine", "en")
	p.push.fail["token-dead"] = ErrPushDeviceGone
	p.result("job:1", false, []string{"x"}, nil)
	require.Len(t, p.pass(time.Minute), 1)
	require.EqualValues(t, 1, p.devices())

	p.push.fail["token-fine"] = &PushDelayError{Reason: "busy", Delay: time.Minute}
	p.result("job:2", false, []string{"x"}, nil)
	var job models.Job
	require.NoError(t, p.db.NewSelect().Model(&job).Where("type = ? AND status = ?", jobregistry.TypeNotificationPush, jobregistry.StatusPending).Scan(t.Context()))
	var delayed *PushDelayError
	require.ErrorAs(t, p.service.HandleJob(t.Context(), job.Type, job.Payload), &delayed)
	require.EqualValues(t, 1, p.devices(), "the phone stays registered")
	delete(p.push.fail, "token-fine")
	require.Len(t, p.pass(time.Minute), 1)

	p.result("job:3", false, []string{"x"}, nil)
	require.Empty(t, p.pass(25*time.Hour), "yesterday's news is not pushed")
}

func TestPushStaysOffWithoutASender(t *testing.T) {
	t.Parallel()
	p := newPhones(t)
	p.add("one", "token-one", "en")
	p.service.push = nil
	require.False(t, p.service.PushAvailable())
	p.result("job:1", false, []string{"x"}, nil)
	p.comment("1", "comment", "x")
	jobs, err := p.db.NewSelect().Model((*models.Job)(nil)).Where("type LIKE 'notification_push%'").Count(t.Context())
	require.NoError(t, err)
	require.Zero(t, jobs)
	settings, err := p.service.GetPreferenceSettings(t.Context(), "user-1")
	require.NoError(t, err)
	require.False(t, settings.PushAvailable)
}

// A push is shown on a locked screen and passes through Google and Apple.
func TestPushesAndTheirRecordsRevealNothing(t *testing.T) {
	t.Parallel()
	p := newPhones(t)
	p.add("one", "secret-token-one", "en")
	p.record(NewAccountNeedsAttentionOutcome(AccountAttentionFacts{
		RecipientUserID: "user-1", WorkspaceID: "workspace-1", AccountID: "account-1", PublicationID: "post-1",
		Provider: "youtube", AccountLabel: "YouTube owner@example.com", ScheduledAtRisk: true, ScheduleOccurrence: "1",
	}))
	p.comment("1", "comment", "youtube")

	records := ""
	for _, query := range []string{
		"SELECT COALESCE(string_agg(payload::text, ' '), '') FROM jobs",
		"SELECT COALESCE(string_agg(row_to_json(d)::text, ' '), '') FROM push_devices d",
		"SELECT COALESCE(string_agg(row_to_json(e)::text, ' '), '') FROM push_engagement e",
	} {
		var text string
		require.NoError(t, p.db.NewRaw(query).Scan(t.Context(), &text))
		require.NotEmpty(t, text)
		records += text
	}
	sent := p.pass(time.Minute)
	require.Len(t, sent, 2)
	require.Equal(t, "Reconnect YouTube", sent[0].Title)
	require.Equal(t, "A scheduled post needs this account.", sent[0].Body)
	require.Equal(t, "account-1", sent[0].Data["account_id"])
	for _, message := range sent {
		message.Token = ""
		encoded, err := json.Marshal(message)
		require.NoError(t, err)
		records += string(encoded)
	}
	for _, private := range []string{"secret-token-one", "Commenter Name", "@example.com"} {
		require.NotContains(t, records, private)
	}

	p.push.fail["secret-token-one"] = errors.New("the push service answered 500")
	p.result("job:1", false, []string{"x"}, nil)
	var job models.Job
	require.NoError(t, p.db.NewSelect().Model(&job).Where("type = ? AND status = ?", jobregistry.TypeNotificationPush, jobregistry.StatusPending).Scan(t.Context()))
	require.NotContains(t, p.service.HandleJob(t.Context(), job.Type, job.Payload).Error(), "secret-token-one")
}

func TestPushesAreWrittenInEveryLanguageOfTheApp(t *testing.T) {
	t.Parallel()
	texts := loadPushText()
	english := texts["en"]
	languages := []string{"en", "es", "fr", "de", "it", "pl", "ru", "pt", "pt-BR", "tr", "ja", "ko", "zh", "ar"}
	// The Slovak texts are kept until the app is offered in Slovak again.
	require.Len(t, texts, len(languages)+1)
	for _, language := range languages {
		require.Equal(t, language, userlanguage.Normalize(language))
		words := texts[language]
		require.Len(t, words, len(english), language)
		for key, source := range english {
			require.NotEmpty(t, strings.TrimSpace(words[key]), "%s %s", language, key)
			for _, part := range []string{"{platforms}", "{count}"} {
				require.Equal(t, strings.Count(source, part), strings.Count(words[key], part), "%s %s", language, key)
			}
		}
	}
	for _, definition := range TopicDefinitions() {
		title, _ := english.of(definition.ID, pushFacts{Providers: []string{"X"}, Count: 2, Activity: "comment"})
		require.NotEmpty(t, title, definition.ID)
		require.NotContains(t, title, "{", definition.ID)
	}
	require.Equal(t, english, pushTextFor("nl"), "other languages read English")
}
