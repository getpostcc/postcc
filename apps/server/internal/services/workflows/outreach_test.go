package workflows

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/stretchr/testify/require"
)

// Where outreach is off, a workflow that would contact people by itself can be
// written down but not switched on.
func TestWorkflowsThatContactPeopleAreRefusedWhereOutreachIsOff(t *testing.T) {
	t.Parallel()
	s, actor := workflowTestService(t, nil)
	s.TurnOffOutreach()
	_, err := s.db.NewInsert().Model(&models.SocialAccount{ID: "ig", WorkspaceID: "ws", Platform: "instagram", AccountID: "owner", AccessTokenEnc: []byte("test"), CreatedAt: time.Now().UTC()}).Exec(t.Context())
	require.NoError(t, err)

	publish := func(kind, channel, delivery string) error {
		step := fmt.Sprintf(`{"id":"reply","kind":%q,"inputs":{"engagement_id":{"reference":"source.engagement_id"},"text":{"literal":"Hello"},"channel":{"literal":%q},"delivery":{"literal":%q}}}`, kind, channel, delivery)
		var def Definition
		require.NoError(t, json.Unmarshal([]byte(`{"schema":1,"source":{"kind":"comment_received","account_ids":["ig"],"keywords":["hi"],"match_mode":"word","daily_limit":20},"steps":[
			{"id":"check","kind":"condition","inputs":{"left":{"literal":"a"},"operator":{"literal":"equals"},"right":{"literal":"a"}},"then":[`+step+`]}]}`), &def))
		workflow, err := s.Save(t.Context(), actor, "ws", "", SaveRequest{Name: "Campaign", Definition: def})
		require.NoError(t, err)
		_, err = s.Publish(t.Context(), actor, "ws", workflow.ID, workflow.Revision)
		return err
	}

	require.ErrorContains(t, publish("private_comment_reply", "private", "review"), "private messages are not available")
	require.ErrorContains(t, publish("comment_reply", "private", "review"), "private messages are not available")
	require.ErrorContains(t, publish("comment_reply", "public", "automatic"), "choose Inbox review")
	require.NotErrorIs(t, publish("comment_reply", "public", "review"), ErrInvalid)
}

// A campaign with private messages that was on before the switch was turned
// starts no more runs, and says why instead of still looking switched on.
func TestARunningPrivateCampaignStartsNoMoreRunsWhereOutreachIsOff(t *testing.T) {
	t.Parallel()
	for _, reply := range []struct {
		kind, channel string
		runs          int
	}{{"private_comment_reply", "", 0}, {"comment_reply", "private", 0}, {"comment_reply", "public", 1}} {
		t.Run(reply.kind+" "+reply.channel, func(t *testing.T) {
			t.Parallel()
			s, actor := workflowTestService(t, nil)
			now := time.Now().UTC()
			_, err := s.db.NewInsert().Model(&models.SocialAccount{ID: "ig", WorkspaceID: "ws", Platform: "instagram", AccountID: "owner", AccessTokenEnc: []byte("test"), CreatedAt: now}).Exec(t.Context())
			require.NoError(t, err)
			definition := Definition{Schema: 1, Source: Source{Kind: "comment_received", AccountIDs: []string{"ig"}, Keywords: []string{"GRIND"}, MatchMode: "word", DailyLimit: 20},
				Steps: []Step{{ID: "wait", Kind: KindWait, Inputs: map[string]Value{"minutes": literal(0)}}}}
			workflow, err := s.Save(t.Context(), actor, "ws", "", SaveRequest{Name: "Playbook", Definition: definition})
			require.NoError(t, err)
			workflow, err = s.Publish(t.Context(), actor, "ws", workflow.ID, workflow.Revision)
			require.NoError(t, err)
			definition.Steps = []Step{{ID: "reply", Kind: reply.kind, Inputs: map[string]Value{"engagement_id": literal("match"), "text": literal("Hello"), "channel": literal(reply.channel), "delivery": literal("automatic")}}}
			published, err := json.Marshal(definition)
			require.NoError(t, err)
			_, err = s.db.NewUpdate().Model((*workflowRecord)(nil)).Set("published_json = ?, source_initialized = ?, source_started_at = ?", string(published), true, now.Add(-time.Minute)).Where("id = ?", workflow.ID).Exec(t.Context())
			require.NoError(t, err)
			_, err = s.db.NewInsert().Model(&models.EngagementItem{ID: "match", WorkspaceID: "ws", SocialAccountID: "ig", Platform: "instagram", Kind: "comment", RemoteID: "match", Body: "GRIND", CanReply: true, RemoteCreatedAt: now, CreatedAt: now, LastSeenAt: now}).Exec(t.Context())
			require.NoError(t, err)

			s.TurnOffOutreach()
			require.NoError(t, s.poll(t.Context(), workflow.ID))
			runs, err := s.Runs(t.Context(), actor, "ws", workflow.ID)
			require.NoError(t, err)
			require.Len(t, runs, reply.runs)
			current, err := s.Get(t.Context(), actor, "ws", workflow.ID)
			require.NoError(t, err)
			if reply.runs == 0 {
				require.Equal(t, "automatic private messages are not available on this service", current.SourceError)
			} else {
				require.Empty(t, current.SourceError)
			}
		})
	}
}
