package notifications

import (
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/servertext"
	"github.com/stretchr/testify/require"
)

// A credential failure is identified by the account plus the claimed
// generation, so every failure inside one break coalesces per recipient
// while a repaired account that breaks again starts a fresh identity.
func TestAccountCredentialFailureOutcomeIsAccountScopedByGeneration(t *testing.T) {
	outcome, err := NewAccountCredentialFailureOutcome(AccountCredentialFailureFacts{
		RecipientUserID: "connector-1", WorkspaceID: "workspace-1",
		AccountID: "account-1", Generation: 3,
		Provider: "x", AccountLabel: "X @Founder",
	})
	require.NoError(t, err)

	value := outcome.notificationOutcome()
	require.Equal(t, TypeAccountNeedsAttention, value.topic)
	require.Equal(t, "account-1:3", value.eventID)
	require.Equal(t, "connector-1", value.recipientID)
	require.Equal(t, map[string]any{
		"account_id": "account-1", "provider": "x",
		"account_label": "X @Founder", "credential_generation": "3",
	}, value.payload)

	// The transition shares the account attention presentation: the same
	// topic, the reconnect copy, and the account-scoped dedup key that
	// collapses repeated failures within one generation.
	input, err := materializeOutcome(value)
	require.NoError(t, err)
	require.Equal(t, "account_needs_attention:account-1:3", input.DedupKey)
	require.Equal(t, "Connected account needs attention", input.Title)
	require.Equal(t, "Publishing to X @Founder is paused until it is reconnected.", input.Body)
	require.Equal(t, "/settings?tab=accounts&account_id=account-1", input.Href)
	require.Equal(t, []models.NotificationAction{{Label: "Reconnect account", Href: input.Href, Kind: "primary"}}, input.Actions)

	// The per-publication warning stays publication-scoped, so the two
	// identities never collide for the same account.
	publicationOutcome, err := NewAccountNeedsAttentionOutcome(AccountAttentionFacts{
		RecipientUserID: "connector-1", WorkspaceID: "workspace-1",
		AccountID: "account-1", PublicationID: "publication-1",
		Provider: "x", AccountLabel: "X @Founder",
	})
	require.NoError(t, err)
	require.Equal(t, "account-1:publication-1", publicationOutcome.notificationOutcome().eventID)

	// A different generation is a different break and must not dedupe
	// against the claimed one.
	next, err := NewAccountCredentialFailureOutcome(AccountCredentialFailureFacts{
		RecipientUserID: "connector-1", WorkspaceID: "workspace-1",
		AccountID: "account-1", Generation: 4,
		Provider: "x", AccountLabel: "X @Founder",
	})
	require.NoError(t, err)
	nextInput, err := materializeOutcome(next.notificationOutcome())
	require.NoError(t, err)
	require.Equal(t, "account_needs_attention:account-1:4", nextInput.DedupKey)

	_, err = NewAccountCredentialFailureOutcome(AccountCredentialFailureFacts{
		WorkspaceID: "workspace-1", AccountID: "account-1", Generation: 1,
		Provider: "x", AccountLabel: "X @Founder",
	})
	require.ErrorIs(t, err, ErrInvalidOutcome, "a recipient is required")
}

func TestEngagementReceivedOutcomeUsesStableEventIDForDedup(t *testing.T) {
	outcome, err := NewEngagementReceivedOutcome(EngagementReceivedFacts{
		RecipientUserID: "user-1",
		WorkspaceID:     "workspace-1",
		EngagementID:    "row-uuid-2",
		EventID:         "account-1:remote-comment-1",
		Provider:        "instagram",
		AuthorName:      "fan",
	})
	require.NoError(t, err)

	input, err := materializeOutcome(outcome.notificationOutcome())
	require.NoError(t, err)
	require.Equal(t, "new_engagement:account-1:remote-comment-1", input.DedupKey)
	require.Equal(t, "/inbox/engagement?item=row-uuid-2", input.Href)
	require.Equal(t, "row-uuid-2", input.Payload["engagement_id"])
}

// A publishing result opens the post it is about, in its Workspace.
func TestPublishingResultLinksToThePost(t *testing.T) {
	for _, topic := range []string{TypePostPublished, TypePublishFailed} {
		input, err := materializeOutcome(semanticOutcome{
			recipientID: "user-1", workspaceID: "workspace 1", topic: topic, eventID: "post-1:delivery-1",
			payload: map[string]any{"publication_id": "post/1"},
		})
		require.NoError(t, err)
		require.Equal(t, "/publications/post%2F1?workspace_id=workspace+1", input.Href, topic)
		require.Equal(t, input.Href, input.Actions[0].Href)
	}
}

// The post is out: the notice must say so, or people publish it again.
func TestMissingExtrasOutcomeSaysThePostIsOut(t *testing.T) {
	outcome, err := NewMissingExtrasOutcome("user-1", "workspace-1", "post-1", "rendition-1", "video-1", "youtube", "YouTube @studio")
	require.NoError(t, err)
	input, err := materializeOutcome(outcome.notificationOutcome())
	require.NoError(t, err)
	require.Equal(t, TypePublishFailed, input.Type)
	require.Equal(t, "publication:post-1:rendition-1:video-1:publish_failed", input.DedupKey)
	require.Equal(t, "Post published, but something is missing", input.Title)
	require.Equal(t, "The post is out on YouTube @studio, so there is no need to publish it again. Open it to see what is missing and add it.", input.Body)
	require.Equal(t, "/publications/post-1?workspace_id=workspace-1", input.Href)
}

func TestReconnectWaitOutcomeSaysUntilWhenThePostsWait(t *testing.T) {
	facts := ReconnectWaitFacts{
		RecipientUserID: "user-1", WorkspaceID: "workspace-1", AccountID: "account-1", AccountLabel: "X @studio",
		Provider: "x", Generation: 2, Stage: WaitStarted, Until: time.Date(2027, 1, 11, 9, 0, 0, 0, time.UTC), InAppOnly: true,
	}
	word := func() createInput {
		outcome, err := NewReconnectWaitOutcome(facts)
		require.NoError(t, err)
		input, err := materializeOutcome(outcome.notificationOutcome())
		require.NoError(t, err)
		return input
	}
	started := word()
	require.Equal(t, TypeAccountNeedsAttention, started.Type)
	require.Equal(t, "account_needs_attention:account-1:2:wait:started", started.DedupKey)
	require.Equal(t, "A post waits for X @studio", started.Title)
	require.Equal(t, "Reconnect the account by 2027-01-11. Posts planned for it wait until then. Once it is back they go out by themselves; if one is more than 24 hours late, you are asked first.", started.Body)
	require.Equal(t, "Reconnect account", started.Actions[0].Label)
	require.True(t, started.SuppressEmail)
	facts.Stage, facts.InAppOnly = WaitLastDay, false
	require.Equal(t, "Last day to reconnect X @studio", word().Title)
	require.False(t, word().SuppressEmail)
	require.Equal(t, "最后一天：请重新连接 X @studio", servertext.Translate("zh", word().Title))
	require.Equal(t, "请在 2027-01-11 之前重新连接账号，排好的作品会一直保留到那时。连上后自动发布；过了原定时间 24 小时以上的，会先问你还要不要发。", servertext.Translate("zh", word().Body))
}

func TestLatePostsOutcomeAsksWhetherToStillSendThem(t *testing.T) {
	facts := LatePostsFacts{
		RecipientUserID: "user-1", WorkspaceID: "workspace-1", AccountID: "account-1", AccountLabel: "X @studio", Provider: "x",
		PublicationID: "post-1", Posts: 1, AskedAt: time.Unix(1800000000, 0), Until: time.Unix(1800604800, 0),
	}
	word := func() createInput {
		outcome, err := NewLatePostsOutcome(facts)
		require.NoError(t, err)
		input, err := materializeOutcome(outcome.notificationOutcome())
		require.NoError(t, err)
		require.Equal(t, TypePublishFailed, input.Type)
		require.Equal(t, "publication:account-1:late:1800000000:"+TypePublishFailed, input.DedupKey)
		require.Equal(t, "去决定", servertext.Translate("zh", input.Actions[0].Label))
		require.Equal(t, input.Href, input.Actions[0].Href)
		return input
	}
	one := word()
	require.Equal(t, "Still send this post to X @studio?", one.Title)
	require.Equal(t, "/publications/post-1?workspace_id=workspace-1", one.Href)
	require.Equal(t, "X @studio 的这条作品还要发吗？", servertext.Translate("zh", one.Title))
	require.Contains(t, servertext.Translate("zh", one.Body), "24 小时以上")
	facts.Posts = 3
	several := word()
	require.Equal(t, "Still send these posts to X @studio?", several.Title)
	require.Equal(t, "/publications?tab=scheduled&workspace_id=workspace-1", several.Href)
	require.Contains(t, servertext.Translate("zh", several.Body), "逐条决定")
}
