package transactionalmail

import (
	"context"
	"time"
)

// WorkspaceInvitationMessage contains the reviewed facts for one access email.
type WorkspaceInvitationMessage struct {
	Recipient      string
	WorkspaceName  string
	InviterName    string
	Role           string
	AcceptURL      string
	ExpiresAt      time.Time
	IdempotencyKey string
	// Language is the language the email is written in; empty reads as English.
	Language string
}

// WorkspaceInvitationSender is the transactional delivery capability required
// by Workspace invitation jobs.
type WorkspaceInvitationSender interface {
	SendWorkspaceInvitation(context.Context, WorkspaceInvitationMessage) error
}
