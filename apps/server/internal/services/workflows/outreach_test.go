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
