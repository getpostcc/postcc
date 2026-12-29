package notifications

import (
	"context"
	"fmt"

	"github.com/openpost/backend/internal/productbrand"
	"github.com/openpost/backend/internal/userlanguage"
)

// PostCC: notification email is written in the recipient's language. Titles
// and bodies come from the server-text catalogue; the few sentences this
// package writes for email alone are here.

type digestWords struct {
	title   string
	oneMore string
	more    string // %d: how many notifications are not listed
}

func digestWordsFor(language string) digestWords {
	if language == "zh" {
		return digestWords{
			title:   productbrand.Name + " 今日通知汇总",
			oneMore: "另有 1 条通知没有列出。",
			more:    "另有 %d 条通知没有列出。",
		}
	}
	return digestWords{
		title:   "Your daily " + productbrand.Name + " digest",
		oneMore: "1 more notification is included in this digest.",
		more:    "%d more notifications are included in this digest.",
	}
}

// ownershipEmailIn writes the ownership nomination email in a language this
// package has words for. Other languages keep the bilingual text.
func ownershipEmailIn(language, organizationName string) (string, string, bool) {
	if language != "zh" {
		return "", "", false
	}
	return "有人请你接任组织所有者", fmt.Sprintf("有人请你接任「%s」的所有者。请在过期前接受或拒绝。", organizationName), true
}

// invitationLanguage picks the language of an invitation email: the invited
// person's own when they already have an account, else the inviter's, since
// colleagues mostly share one.
func (s *Service) invitationLanguage(ctx context.Context, job emailDeliveryJob) string {
	if language := userlanguage.OfEmail(ctx, s.db, job.Recipient); language != "" {
		return language
	}
	var inviterID string
	err := s.db.NewRaw(`SELECT invited_by_user_id FROM workspace_invitations WHERE id = ?`, job.InvitationID).Scan(ctx, &inviterID)
	if err != nil {
		return ""
	}
	return userlanguage.Of(ctx, s.db, inviterID)
}
