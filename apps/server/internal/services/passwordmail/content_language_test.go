package passwordmail

import (
	"testing"
	"time"

	"github.com/openpost/backend/internal/services/transactionalmail"
	"github.com/stretchr/testify/require"
)

func TestMailSaysHowLongACodeOrLinkWorks(t *testing.T) {
	for left, want := range map[time.Duration][2]string{
		10*time.Minute - time.Second: {"10 minutes", "10 分钟"},
		time.Hour - time.Second:      {"1 hour", "1 小时"},
		24*time.Hour - time.Second:   {"24 hours", "24 小时"},
		7*24*time.Hour - time.Second: {"7 days", "7 天"},
		-time.Second:                 {"1 minute", "1 分钟"},
	} {
		require.Equal(t, want[0], english.validFor(left))
		require.Equal(t, want[1], chinese.validFor(left))
	}
}

// Email names the product as this distribution does, and is written in the
// recipient's language where the words exist.
func TestIdentityEmailIsWrittenInTheRecipientsLanguage(t *testing.T) {
	hour, tenMinutes := time.Now().Add(time.Hour), time.Now().Add(10*time.Minute)
	reset, err := resetContent(ResetMessage{ResetURL: "https://app.example.test/reset-password#token=abc", ExpiresAt: hour, Language: "zh"})
	require.NoError(t, err)
	require.Equal(t, "重设你的 PostCC 密码", reset.Subject)
	require.Equal(t, "有人申请重设你的 PostCC 账号密码。\n\n"+
		"打开下面的链接，设置新密码：\nhttps://app.example.test/reset-password#token=abc\n\n"+
		"这个链接只能用一次，1 小时内有效。\n"+
		"如果不是你本人申请的，不用理会这封邮件。\n", reset.Text)
	require.Contains(t, reset.HTML, `<a href="https://app.example.test/reset-password#token=abc">设置新密码</a>`)

	code, err := verificationContent(VerificationMessage{Code: "482913", ExpiresAt: tenMinutes, Language: "zh"})
	require.NoError(t, err)
	require.Equal(t, "验证你的 PostCC 邮箱", code.Subject)
	require.Contains(t, code.Text, "用下面的验证码验证你的 PostCC 邮箱：\n\n482913\n\n验证码 10 分钟内有效。")

	// A language without words, and no language at all, read as English.
	for _, language := range []string{"", "de"} {
		english, err := verificationContent(VerificationMessage{Code: "482913", ExpiresAt: tenMinutes, Language: language})
		require.NoError(t, err)
		require.Equal(t, "Verify your PostCC email", english.Subject)
		require.Contains(t, english.Text, "This code is valid for 10 minutes.")
	}
}

func TestNotificationEmailTranslatesWhatTheServerWroteAndNamesTheProduct(t *testing.T) {
	message := notificationMessage{
		Title:          "Nothing is planned for this week yet",
		Body:           "2 posts ready for your review",
		ActionURL:      "https://app.example.test/home",
		PreferencesURL: "https://app.example.test/settings?tab=notifications",
		Language:       "zh",
	}
	content, err := notificationContent(message)
	require.NoError(t, err)
	require.Equal(t, "PostCC：这周还没有排作品", content.Subject)
	require.Equal(t, "这周还没有排作品\n\n有 2 条作品等你审核\n\n"+
		"到 PostCC 查看：\nhttps://app.example.test/home\n\n"+
		"管理通知设置：\nhttps://app.example.test/settings?tab=notifications\n", content.Text)
	require.Contains(t, content.HTML, `<a href="https://app.example.test/home">到 PostCC 查看</a>`)

	// English keeps the server's words, with this distribution's name in them.
	message.Language = ""
	message.Title, message.Body = "Message failed", "PostCC could not send a direct message."
	english, err := notificationContent(message)
	require.NoError(t, err)
	require.Equal(t, "PostCC: Message failed", english.Subject)
	require.Contains(t, english.Text, "PostCC could not send a direct message.")
	require.Contains(t, english.Text, "Review in PostCC:\nhttps://app.example.test/home")
	require.NotContains(t, english.Text+english.HTML+english.Subject, "OpenPost")
}

func TestALongerEmailKeepsItsParagraphs(t *testing.T) {
	content, err := notificationContent(notificationMessage{Title: "Hello", Body: "One & two.\n\nThree."})
	require.NoError(t, err)
	require.Contains(t, content.Text, "One & two.\n\nThree.")
	require.Contains(t, content.HTML, "<p>One &amp; two.</p><p>Three.</p>")
}

func TestInvitationEmailIsWrittenInTheChosenLanguage(t *testing.T) {
	content, err := workspaceInvitationContent(transactionalmail.WorkspaceInvitationMessage{
		WorkspaceName: "海边工作室", InviterName: "米拉", Role: "editor",
		AcceptURL: "https://app.example.test/invite?token=abc", ExpiresAt: time.Now().Add(7 * 24 * time.Hour), Language: "zh",
	})
	require.NoError(t, err)
	require.Equal(t, "邀请你加入 PostCC 上的「海边工作室」", content.Subject)
	require.Equal(t, "米拉 邀请你加入 PostCC 上的「海边工作室」。\n\n角色：编辑\n"+
		"接受邀请：\nhttps://app.example.test/invite?token=abc\n\n"+
		"这个链接只能用一次，7 天内有效。\n"+
		"如果你不知道这份邀请是怎么回事，不用理会这封邮件。\n", content.Text)
	require.Contains(t, content.HTML, "<strong>米拉</strong> 邀请你加入 PostCC 上的「<strong>海边工作室</strong>」。")
}
