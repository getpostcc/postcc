package passwordmail

import (
	"fmt"
	"math"
	"time"

	"github.com/openpost/backend/internal/productbrand"
)

// PostCC: email is written in the recipient's language where the words below
// exist, and in English otherwise. The product name comes from productbrand.
//
// A %s in a sentence is filled by the builder that uses it; the comment on
// each field says with what.
type words struct {
	// minutes, hours and days hold how long something works: one, then more (%d).
	minutes, hours, days [2]string

	resetSubject string
	resetIntro   string
	resetOpen    string // followed by the link on its own line
	resetChoose  string // the link's text in HTML
	linkExpires  string // %s: how long the single-use link works
	resetIgnore  string

	verifySubject string
	verifyIntro   string
	codeExpires   string // %s: how long the code works
	verifyIgnore  string

	// subjectPrefix comes before a notification's title in the subject.
	subjectPrefix string
	review        string
	preferences   string
	// colon ends a line that introduces the link under it.
	colon string

	inviteSubject string // %s: the Workspace
	inviteIntro   string // %s, %s: the inviter, the Workspace (plain text)
	inviteHTML    string // the same with both names in <strong>
	inviteRole    string // %s: the role
	inviteAccept  string // followed by the link on its own line
	inviteButton  string // the link's text in HTML
	inviteIgnore  string
	roles         map[string]string
}

var english = words{
	minutes: [2]string{"1 minute", "%d minutes"},
	hours:   [2]string{"1 hour", "%d hours"},
	days:    [2]string{"1 day", "%d days"},

	resetSubject: "Reset your " + productbrand.Name + " password",
	resetIntro:   "A password reset was requested for your " + productbrand.Name + " account.",
	resetOpen:    "Open this link to choose a new password:",
	resetChoose:  "Choose a new password",
	linkExpires:  "This link works once and is valid for %s.",
	resetIgnore:  "If you did not request this change, you can ignore this email.",

	verifySubject: "Verify your " + productbrand.Name + " email",
	verifyIntro:   "Use this code to verify your " + productbrand.Name + " email address:",
	codeExpires:   "This code is valid for %s.",
	verifyIgnore:  "If you did not create a " + productbrand.Name + " account, you can ignore this email.",

	subjectPrefix: productbrand.Name + ": ",
	review:        "Review in " + productbrand.Name,
	preferences:   "Manage notification preferences",
	colon:         ":",

	inviteSubject: "You are invited to %s on " + productbrand.Name,
	inviteIntro:   "%s invited you to join %s on " + productbrand.Name + ".",
	inviteHTML:    "<strong>%s</strong> invited you to join <strong>%s</strong> on " + productbrand.Name + ".",
	inviteRole:    "Role: %s",
	inviteAccept:  "Accept the invitation:",
	inviteButton:  "Accept invitation",
	inviteIgnore:  "If you were not expecting this invitation, you can ignore this email.",
	roles:         map[string]string{"admin": "Administrator", "editor": "Editor", "approver": "Approver", "viewer": "Viewer"},
}

var chinese = words{
	minutes: [2]string{"1 分钟", "%d 分钟"},
	hours:   [2]string{"1 小时", "%d 小时"},
	days:    [2]string{"1 天", "%d 天"},

	resetSubject: "重设你的 " + productbrand.Name + " 密码",
	resetIntro:   "有人申请重设你的 " + productbrand.Name + " 账号密码。",
	resetOpen:    "打开下面的链接，设置新密码：",
	resetChoose:  "设置新密码",
	linkExpires:  "这个链接只能用一次，%s内有效。",
	resetIgnore:  "如果不是你本人申请的，不用理会这封邮件。",

	verifySubject: "验证你的 " + productbrand.Name + " 邮箱",
	verifyIntro:   "用下面的验证码验证你的 " + productbrand.Name + " 邮箱：",
	codeExpires:   "验证码 %s内有效。",
	verifyIgnore:  "如果你没有注册 " + productbrand.Name + " 账号，不用理会这封邮件。",

	subjectPrefix: productbrand.Name + "：",
	review:        "到 " + productbrand.Name + " 查看",
	preferences:   "管理通知设置",
	colon:         "：",

	inviteSubject: "邀请你加入 " + productbrand.Name + " 上的「%s」",
	inviteIntro:   "%s 邀请你加入 " + productbrand.Name + " 上的「%s」。",
	inviteHTML:    "<strong>%s</strong> 邀请你加入 " + productbrand.Name + " 上的「<strong>%s</strong>」。",
	inviteRole:    "角色：%s",
	inviteAccept:  "接受邀请：",
	inviteButton:  "接受邀请",
	inviteIgnore:  "如果你不知道这份邀请是怎么回事，不用理会这封邮件。",
	roles:         map[string]string{"admin": "管理员", "editor": "编辑", "approver": "审批人", "viewer": "只读成员"},
}

// validFor says how long something still works. A date would need a time zone,
// and the reader's is not known here.
func (w words) validFor(left time.Duration) string {
	minutes := max(int(math.Ceil(left.Minutes())), 1)
	count, unit := minutes, w.minutes
	switch {
	case minutes >= 48*60:
		count, unit = (minutes+12*60)/(24*60), w.days
	case minutes >= 2*60 || minutes == 60:
		count, unit = (minutes+30)/60, w.hours
	}
	if count == 1 {
		return unit[0]
	}
	return fmt.Sprintf(unit[1], count)
}

// wordsFor returns the words of a language, English when there are none.
func wordsFor(language string) words {
	if language == "zh" {
		return chinese
	}
	return english
}
