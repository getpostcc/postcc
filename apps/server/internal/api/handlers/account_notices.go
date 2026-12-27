package handlers

import (
	"context"
	"log"
	"strings"
	"time"

	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/productbrand"
	"github.com/openpost/backend/internal/services/passwordmail"
)

// PostCC: whoever exports an account's data or deletes the account is told at
// its email address, so that somebody who did not ask for it finds out.

// accountNoticeTimeout bounds how long an answer waits for the mail provider.
const accountNoticeTimeout = 10 * time.Second

// SetNotices tells people by email that their data was exported or their
// account deleted. Without a sender nothing is sent.
func (h *AccountLifecycleHandler) SetNotices(sender passwordmail.IdentitySender, publicURL, supportEmail string) {
	h.sender = sender
	h.publicURL = strings.TrimRight(strings.TrimSpace(publicURL), "/")
	h.supportEmail = strings.TrimSpace(supportEmail)
}

func (h *AccountLifecycleHandler) noticeExported(ctx context.Context, user *models.User, at time.Time) {
	message := passwordmail.IdentityMessage{
		Title: "Your " + productbrand.Name + " data was exported",
		Body: "A copy of your " + productbrand.Name + " data was downloaded at " + noticeTime(at) +
			". It holds your posts and your account details. If this was not you, change your password, sign out your other devices and contact " + h.noticeContact() + " now.",
		IdempotencyKey: "account-exported:" + user.ID + ":" + at.UTC().Format(time.RFC3339Nano),
	}
	if h.publicURL != "" {
		message.ActionURL = h.publicURL + "/settings?tab=security"
	}
	h.sendNotice(ctx, user, message)
}

func (h *AccountLifecycleHandler) noticeDeleted(ctx context.Context, user *models.User, at time.Time) {
	h.sendNotice(ctx, user, passwordmail.IdentityMessage{
		Title: "Your " + productbrand.Name + " account was deleted",
		Body: "Your " + productbrand.Name + " account was deleted at " + noticeTime(at) +
			". Posts that are already published stay on their platforms. If this was not you, contact " + h.noticeContact() + " now.",
		IdempotencyKey: "account-deleted:" + user.ID,
	})
}

// sendNotice never fails what was already done. The log names no address.
func (h *AccountLifecycleHandler) sendNotice(ctx context.Context, user *models.User, message passwordmail.IdentityMessage) {
	if h.sender == nil || strings.TrimSpace(user.Email) == "" {
		return
	}
	message.Recipient = user.Email
	message.Language = middleware.GetRequestLanguage(ctx)
	// Closing the page right after the click must not stop the notice.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), accountNoticeTimeout)
	defer cancel()
	if err := h.sender.SendIdentityEmail(ctx, message); err != nil {
		log.Printf("account %s: notice %q was not sent: %v", user.ID, message.Title, err)
	}
}

func (h *AccountLifecycleHandler) noticeContact() string {
	if h.supportEmail == "" {
		return "your server administrator"
	}
	return h.supportEmail
}

func noticeTime(at time.Time) string { return at.UTC().Format("2006-01-02 15:04") + " UTC" }
