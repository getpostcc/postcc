package notifications

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/userlanguage"
	"github.com/stretchr/testify/require"
)

// The delivery adapter writes the email; the service tells it whom it is for
// and in which language.
func TestNotificationEmailCarriesTheRecipientsLanguage(t *testing.T) {
	db := notificationsTestDB(t)
	ctx := t.Context()
	sender := &recordingNotificationSender{}
	service := NewService(db, Options{EmailDelivery: sender, PublicURL: "https://app.example.test"})
	require.NoError(t, userlanguage.Remember(ctx, db, "user-1", "zh", time.Now().UTC()))

	payload, err := json.Marshal(emailDeliveryJob{
		DeliveryID: "delivery-1", Classification: EmailClassificationRequired, UserID: "user-1",
		Type: TypeSecurityAction, Title: "Account action required", Body: "Review this required account action in PostCC.",
		Href: "/settings",
	})
	require.NoError(t, err)
	require.NoError(t, service.HandleJob(ctx, JobTypeEmailDelivery, string(payload)))
	require.Len(t, sender.messages, 1)
	require.Equal(t, "zh", sender.messages[0].Language)
	// The stored English goes to the adapter, which has the catalogue.
	require.Equal(t, "Account action required", sender.messages[0].Title)

	// The ownership nomination has no stored text to translate; it is written here.
	title, body := notificationEmailPresentation(emailDeliveryJob{
		Type:         TypeOwnershipTransfer,
		SemanticData: map[string]string{"kind": OwnershipTransferSemanticKind, "organization_name": "海边工作室"},
	}, "zh")
	require.Equal(t, "有人请你接任组织所有者", title)
	require.Equal(t, "有人请你接任「海边工作室」的所有者。请在过期前接受或拒绝。", body)
}

func TestDailyDigestIsWrittenInTheRecipientsLanguage(t *testing.T) {
	items := []models.UserNotificationDigestItem{
		{Title: "Post published", Body: "Your post went out on every account you chose.", Href: "/publications/p1"},
		{Title: "Nothing is planned for this week yet", Body: "Reconnect this account before its next scheduled post."},
	}
	require.Equal(t,
		"1. 作品发布完成 — 这条作品已经发到你选的所有账号。 https://app.example.test/publications/p1\n"+
			"2. 这周还没有排作品 — 请在下一条排好的作品发出之前，重新连接这个账号。\n"+
			"另有 3 条通知没有列出。",
		renderDailyDigestBody(items, 5, "https://app.example.test", "zh"))
	require.Equal(t, "PostCC 今日通知汇总", digestWordsFor("zh").title)
	require.Equal(t, "Your daily PostCC digest", digestWordsFor("").title)
	require.Contains(t, renderDailyDigestBody(items, 3, "", ""), "\n1 more notification is included in this digest.")
}

// An invitation goes to an address, not always to an account: it is written
// in the invited person's language when they have one, else in the inviter's.
func TestInvitationEmailUsesTheInvitedPersonsLanguageElseTheInviters(t *testing.T) {
	db := notificationsTestDB(t)
	ctx := t.Context()
	now := time.Now().UTC()
	service := NewService(db, Options{EmailDelivery: &recordingNotificationSender{}})
	_, err := db.NewInsert().Model(&models.User{ID: "user-2", Email: "known@example.com", PasswordHash: "hash"}).Exec(ctx)
	require.NoError(t, err)
	_, err = db.NewInsert().Model(&models.WorkspaceInvitation{
		ID: "invitation-1", WorkspaceID: "workspace-1", Email: "new@example.com", Role: models.WorkspaceRoleEditor,
		InvitedByUserID: "user-1", TokenHash: "hash-1", ExpiresAt: now.Add(time.Hour), CreatedAt: now,
	}).Exec(ctx)
	require.NoError(t, err)
	require.NoError(t, userlanguage.Remember(ctx, db, "user-1", "zh", now))
	require.NoError(t, userlanguage.Remember(ctx, db, "user-2", "ja", now))

	require.Equal(t, "zh", service.invitationLanguage(ctx, emailDeliveryJob{InvitationID: "invitation-1", Recipient: "new@example.com"}))
	require.Equal(t, "ja", service.invitationLanguage(ctx, emailDeliveryJob{InvitationID: "invitation-1", Recipient: "known@example.com"}))
	require.Empty(t, service.invitationLanguage(ctx, emailDeliveryJob{InvitationID: "gone", Recipient: "new@example.com"}))
}

// The ownership email is written in the reader's language: Chinese, or
// English for everyone else, never English and Portuguese together.
func TestOwnershipEmailIsInOneLanguage(t *testing.T) {
	t.Parallel()
	job := emailDeliveryJob{Type: TypeOwnershipTransfer, SemanticData: map[string]string{
		"kind": OwnershipTransferSemanticKind, "organization_name": "Seaside",
	}}
	title, body := notificationEmailPresentation(job, "en")
	require.Equal(t, "You are asked to take over an organization", title)
	require.Equal(t, "You are asked to become the owner of Seaside. Accept or decline before the request expires.", body)
	title, body = notificationEmailPresentation(job, "zh")
	require.Equal(t, "有人请你接任组织所有者", title)
	require.Contains(t, body, "「Seaside」")
}
