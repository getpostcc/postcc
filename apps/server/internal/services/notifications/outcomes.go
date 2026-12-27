package notifications

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/openpost/backend/internal/capabilities"
	"github.com/openpost/backend/internal/models"
	"github.com/uptrace/bun"
)

// Outcome is sealed so only notification-owned constructors can create domain
// outcomes. Producers provide semantic facts and cannot select policy or copy.
type Outcome interface {
	notificationOutcome() semanticOutcome
}

type semanticOutcome struct {
	recipientID string
	workspaceID string
	topic       string
	eventID     string
	payload     map[string]any
	// pushProviders and unsettled are for the push alone (PostCC); see createInput.
	pushProviders []string
	unsettled     bool
}

type sealedOutcome struct{ value semanticOutcome }

func (outcome sealedOutcome) notificationOutcome() semanticOutcome { return outcome.value }

type PublicationResultFacts struct {
	RecipientUserID        string
	WorkspaceID            string
	PublicationID          string
	DeliveryID             string
	SuccessfulDestinations []string
	FailedDestinations     []string
	Retryable              bool
	RequiresReconnect      bool
	// SuccessfulProviders and FailedProviders are the destinations' platforms,
	// which a push names instead of the accounts.
	SuccessfulProviders []string
	FailedProviders     []string
	// Unsettled means destinations still wait for a result. The push waits too,
	// so a post to several platforms is told once.
	Unsettled bool
}

func NewPublicationResultOutcome(facts PublicationResultFacts) (Outcome, error) {
	topic := TypePostPublished
	if len(facts.FailedDestinations) > 0 {
		topic = TypePublishFailed
	} else if len(facts.SuccessfulDestinations) == 0 {
		return nil, ErrInvalidOutcome
	}
	providers := facts.SuccessfulProviders
	if topic == TypePublishFailed {
		providers = facts.FailedProviders
	}
	return newOutcome(semanticOutcome{
		pushProviders: providerNames(providers), unsettled: facts.Unsettled,
		recipientID: facts.RecipientUserID, workspaceID: facts.WorkspaceID, topic: topic,
		eventID: facts.PublicationID + ":" + facts.DeliveryID,
		payload: map[string]any{
			"publication_id": facts.PublicationID, "successful_destinations": facts.SuccessfulDestinations,
			"failed_destinations": facts.FailedDestinations, "retryable": facts.Retryable,
			"requires_reconnect": facts.RequiresReconnect,
		},
	})
}

// MissingExtrasKind marks the notice about a published post whose platform did
// not take everything. The app words it from the payload in every language.
const MissingExtrasKind = "post_missing_extras"

// NewMissingExtrasOutcome tells the author that a post is out without its
// cover, captions or playlist. One published post gives one notice. The
// destination may hold the account's handle; a push names the provider alone.
func NewMissingExtrasOutcome(recipientUserID, workspaceID, publicationID, renditionID, postID, provider, destination string) (Outcome, error) {
	return newOutcome(semanticOutcome{
		pushProviders: providerNames([]string{provider}),
		recipientID:   recipientUserID, workspaceID: workspaceID, topic: TypePublishFailed,
		eventID: publicationID + ":" + renditionID + ":" + postID,
		payload: map[string]any{"kind": MissingExtrasKind, "publication_id": publicationID, "destination": destination},
	})
}

type AccountAttentionFacts struct {
	RecipientUserID    string
	WorkspaceID        string
	AccountID          string
	PublicationID      string
	Provider           string
	AccountLabel       string
	ScheduledAtRisk    bool
	ScheduleOccurrence string
}

func NewAccountNeedsAttentionOutcome(facts AccountAttentionFacts) (Outcome, error) {
	eventID := facts.AccountID + ":" + facts.PublicationID
	if occurrence := strings.TrimSpace(facts.ScheduleOccurrence); occurrence != "" {
		eventID += ":" + occurrence
	}
	return newOutcome(semanticOutcome{
		recipientID: facts.RecipientUserID, workspaceID: facts.WorkspaceID,
		topic: TypeAccountNeedsAttention, eventID: eventID,
		payload: map[string]any{
			"account_id": facts.AccountID, "publication_id": facts.PublicationID,
			"provider": facts.Provider, "account_label": facts.AccountLabel,
			"scheduled_at_risk": facts.ScheduledAtRisk,
		},
	})
}

// AccountCredentialFailureFacts reports one healthy-to-failing credential
// transition for a connected account. Generation scopes the event so every
// failure inside one break coalesces per recipient, while a reconnected
// account that breaks again starts a fresh generation.
type AccountCredentialFailureFacts struct {
	RecipientUserID string
	WorkspaceID     string
	AccountID       string
	Generation      int64
	Provider        string
	AccountLabel    string
}

// NewAccountCredentialFailureOutcome records the account-scoped credential
// break that routes to the people who can reconnect the account. It shares
// the account attention topic and copy, but its event identity is the
// account plus the claimed generation instead of a publication.
func NewAccountCredentialFailureOutcome(facts AccountCredentialFailureFacts) (Outcome, error) {
	generation := strconv.FormatInt(facts.Generation, 10)
	return newOutcome(semanticOutcome{
		recipientID: facts.RecipientUserID, workspaceID: facts.WorkspaceID,
		topic: TypeAccountNeedsAttention, eventID: facts.AccountID + ":" + generation,
		payload: map[string]any{
			"account_id": facts.AccountID, "provider": facts.Provider,
			"account_label": facts.AccountLabel, "credential_generation": generation,
		},
	})
}

// The notices about posts that wait for their account to be reconnected: when
// the wait starts, while it lasts, and a day before it ends. The app words
// them from the payload in every language.
const (
	ReconnectWaitKind = "reconnect_wait"
	WaitStarted       = "started"
	WaitStill         = "still"
	WaitLastDay       = "last_day"
)

// ReconnectWaitFacts reports that planned posts wait for one account. Each
// stage is told once for each break of the account, however many posts wait.
type ReconnectWaitFacts struct {
	RecipientUserID string
	WorkspaceID     string
	AccountID       string
	AccountLabel    string
	Provider        string
	Generation      int64
	Stage           string
	// Until is when the posts stop waiting.
	Until time.Time
	// InAppOnly leaves out the email and the push for people who just got them
	// about the same break.
	InAppOnly bool
}

// NewReconnectWaitOutcome asks to reconnect an account posts wait for.
func NewReconnectWaitOutcome(facts ReconnectWaitFacts) (Outcome, error) {
	generation := strconv.FormatInt(facts.Generation, 10)
	return newOutcome(semanticOutcome{
		recipientID: facts.RecipientUserID, workspaceID: facts.WorkspaceID,
		topic: TypeAccountNeedsAttention, eventID: strings.Join([]string{facts.AccountID, generation, "wait", facts.Stage}, ":"),
		payload: map[string]any{
			"kind": ReconnectWaitKind, "account_id": facts.AccountID, "account_label": facts.AccountLabel, "provider": facts.Provider,
			"wait_stage": facts.Stage, "wait_until": facts.Until.UTC().Format(time.RFC3339), "in_app_only": facts.InAppOnly,
		},
	})
}

// LatePostsKind marks the question whether posts should still go out although
// their account came back more than a day after their planned time.
const LatePostsKind = "late_posts"

// LatePostsFacts names the posts of one author and one account that were too
// late to go out by themselves when the account worked again.
type LatePostsFacts struct {
	RecipientUserID string
	WorkspaceID     string
	AccountID       string
	AccountLabel    string
	Provider        string
	// PublicationID is one of the posts, the only one when Posts is 1.
	PublicationID string
	Posts         int
	AskedAt       time.Time
	// Until is when the posts count as failed without an answer.
	Until time.Time
}

// NewLatePostsOutcome asks an author once about all these posts.
func NewLatePostsOutcome(facts LatePostsFacts) (Outcome, error) {
	payload := map[string]any{
		"kind": LatePostsKind, "account_id": facts.AccountID, "account_label": facts.AccountLabel,
		"several": facts.Posts > 1, "answer_until": facts.Until.UTC().Format(time.RFC3339),
	}
	if facts.Posts == 1 {
		payload["publication_id"] = facts.PublicationID
	}
	return newOutcome(semanticOutcome{
		pushProviders: providerNames([]string{facts.Provider}),
		recipientID:   facts.RecipientUserID, workspaceID: facts.WorkspaceID, topic: TypePublishFailed,
		eventID: strings.Join([]string{facts.AccountID, "late", strconv.FormatInt(facts.AskedAt.Unix(), 10)}, ":"),
		payload: payload,
	})
}

// AccountCredentialFailureRecipients resolves who can reconnect an account:
// the user who consented to its OAuth grant plus every active administrator
// of the account's workspace. The set is deduplicated, keeps the connector
// first, and may be empty; producers fall back to their existing recipients.
func AccountCredentialFailureRecipients(ctx context.Context, db bun.IDB, account *models.SocialAccount) ([]string, error) {
	recipients := make([]string, 0, 4)
	seen := make(map[string]struct{}, 4)
	addRecipient := func(userID string) {
		userID = strings.TrimSpace(userID)
		if userID == "" {
			return
		}
		if _, ok := seen[userID]; ok {
			return
		}
		seen[userID] = struct{}{}
		recipients = append(recipients, userID)
	}
	if grantID := strings.TrimSpace(account.OAuthGrantID); grantID != "" {
		grant := struct {
			ConsentedByID string `bun:"consented_by_id"`
		}{}
		err := db.NewSelect().Model((*models.OAuthGrant)(nil)).
			Column("consented_by_id").
			Where("id = ?", grantID).
			Scan(ctx, &grant)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("resolve account connector: %w", err)
		}
		if err == nil {
			addRecipient(grant.ConsentedByID)
		}
	}
	var admins []models.WorkspaceMember
	if err := db.NewSelect().Model(&admins).
		Column("user_id").
		Where("workspace_id = ?", account.WorkspaceID).
		Where("role = ?", models.WorkspaceRoleAdmin).
		Where("status = ?", models.WorkspaceMemberStatusActive).
		Scan(ctx); err != nil {
		return nil, fmt.Errorf("resolve workspace administrators: %w", err)
	}
	for _, admin := range admins {
		addRecipient(admin.UserID)
	}
	return recipients, nil
}

// AccountLabel names an account the way a notice about it should: the platform
// and, when known, the account, for example "X @founder".
func AccountLabel(account models.SocialAccount) string {
	return DestinationLabel(account.Platform, account)
}

// DestinationLabel names a destination whose account may no longer exist; the
// platform then stands alone.
func DestinationLabel(platform string, account models.SocialAccount) string {
	label := "Destination"
	normalized := strings.ToLower(strings.TrimSpace(platform))
	if name := capabilities.ProviderDisplayName(normalized); name != "" && name != normalized {
		label = name
	}
	username := strings.TrimSpace(account.AccountUsername)
	if username == "" {
		username = strings.TrimSpace(account.Slug)
	}
	switch {
	case username == "":
		return label
	case strings.HasPrefix(username, "@"), strings.ContainsAny(username, " \t"):
		// A name with spaces, such as a Discord webhook's, is not a handle.
		return label + " " + username
	default:
		return label + " @" + username
	}
}

// putOptionalFact keeps an empty descriptive fact out of the payload entirely.
// Semantic payloads reject empty strings, and a missing detail must never be
// able to fail the transition that is reporting it.
func putOptionalFact(payload map[string]any, key, value string) {
	if trimmed := strings.TrimSpace(value); trimmed != "" {
		payload[key] = trimmed
	}
}

type EngagementReceivedFacts struct {
	Kind            string
	RecipientUserID string
	WorkspaceID     string
	EngagementID    string
	EventID         string
	PublicationID   string
	RenditionID     string
	Provider        string
	AuthorName      string
}

func NewEngagementReceivedOutcome(facts EngagementReceivedFacts) (Outcome, error) {
	kind := strings.TrimSpace(facts.Kind)
	if kind == "" {
		kind = "comment"
	}
	eventID := strings.TrimSpace(facts.EventID)
	if eventID == "" {
		eventID = facts.EngagementID
	}
	payload := map[string]any{"engagement_id": facts.EngagementID, "provider": facts.Provider, "activity_kind": kind}
	putOptionalFact(payload, "publication_id", facts.PublicationID)
	putOptionalFact(payload, "rendition_id", facts.RenditionID)
	putOptionalFact(payload, "author_name", facts.AuthorName)
	return newOutcome(semanticOutcome{
		recipientID: facts.RecipientUserID, workspaceID: facts.WorkspaceID,
		topic: TypeNewEngagement, eventID: eventID,
		payload: payload,
	})
}

type MessageReceivedFacts struct {
	RecipientUserID string
	WorkspaceID     string
	ConversationID  string
	MessageID       string
	Provider        string
	SenderName      string
}

func NewMessageReceivedOutcome(facts MessageReceivedFacts) (Outcome, error) {
	return newOutcome(semanticOutcome{
		recipientID: facts.RecipientUserID, workspaceID: facts.WorkspaceID,
		topic: TypeNewMessage, eventID: facts.MessageID,
		payload: map[string]any{"conversation_id": facts.ConversationID, "message_id": facts.MessageID, "provider": facts.Provider, "sender_name": facts.SenderName},
	})
}

type ReplyFailedFacts struct {
	RecipientUserID string
	WorkspaceID     string
	EngagementID    string
	AttemptID       string
	Provider        string
}

func NewReplyFailedOutcome(facts ReplyFailedFacts) (Outcome, error) {
	return newOutcome(semanticOutcome{
		recipientID: facts.RecipientUserID, workspaceID: facts.WorkspaceID,
		topic: TypeReplyFailed, eventID: facts.AttemptID,
		payload: map[string]any{"engagement_id": facts.EngagementID, "attempt_id": facts.AttemptID, "provider": facts.Provider},
	})
}

type MessageSendFailedFacts struct {
	RecipientUserID string
	WorkspaceID     string
	ConversationID  string
	MessageID       string
	Provider        string
}

func NewMessageSendFailedOutcome(facts MessageSendFailedFacts) (Outcome, error) {
	return newOutcome(semanticOutcome{
		recipientID: facts.RecipientUserID, workspaceID: facts.WorkspaceID,
		topic: TypeReplyFailed, eventID: facts.MessageID,
		payload: map[string]any{
			"conversation_id": facts.ConversationID, "message_id": facts.MessageID, "provider": facts.Provider,
		},
	})
}

type WorkspaceInvitationFacts struct {
	RecipientUserID string
	InvitationID    string
	DeliveryID      string
	WorkspaceName   string
}

func NewWorkspaceInvitationOutcome(facts WorkspaceInvitationFacts) (Outcome, error) {
	return newOutcome(semanticOutcome{
		recipientID: facts.RecipientUserID, topic: TypeWorkspaceInvite,
		eventID: facts.InvitationID + ":" + facts.DeliveryID,
		payload: map[string]any{"invitation_id": facts.InvitationID, "workspace_name": facts.WorkspaceName},
	})
}

// NewOwnershipTransferOutcome records a nomination for one Organization
// ownership transfer. The transfer identifier is the semantic idempotency key.
func NewOwnershipTransferOutcome(recipientUserID, transferID, organizationName string) (Outcome, error) {
	return newOutcome(semanticOutcome{
		recipientID: recipientUserID,
		topic:       TypeOwnershipTransfer,
		eventID:     transferID,
		payload: map[string]any{
			"kind":              OwnershipTransferSemanticKind,
			"organization_name": organizationName,
		},
	})
}

func newOutcome(value semanticOutcome) (Outcome, error) {
	value.recipientID = strings.TrimSpace(value.recipientID)
	value.workspaceID = strings.TrimSpace(value.workspaceID)
	value.eventID = strings.TrimSpace(value.eventID)
	if value.recipientID == "" || value.eventID == "" {
		return nil, ErrInvalidOutcome
	}
	if _, ok := topicPolicyFor(value.topic); !ok {
		return nil, ErrInvalidOutcome
	}
	payload, err := normalizeSemanticPayload(value.payload)
	if err != nil {
		return nil, err
	}
	value.payload = payload
	return sealedOutcome{value: value}, nil
}

func normalizeSemanticPayload(payload map[string]any) (map[string]any, error) {
	cleanPayload := make(map[string]any, len(payload))
	for key, raw := range payload {
		switch typed := raw.(type) {
		case string:
			text := strings.TrimSpace(typed)
			if text == "" || len([]rune(text)) > 500 || containsUnsafeControl(text) {
				return nil, fmt.Errorf("%w: invalid %s", ErrInvalidOutcome, key)
			}
			cleanPayload[key] = text
		case []string:
			clean := make([]string, 0, len(typed))
			if len(typed) > 50 {
				return nil, fmt.Errorf("%w: invalid %s", ErrInvalidOutcome, key)
			}
			for _, item := range typed {
				item = strings.TrimSpace(item)
				if item == "" || len([]rune(item)) > 160 || containsUnsafeControl(item) {
					return nil, fmt.Errorf("%w: invalid %s", ErrInvalidOutcome, key)
				}
				clean = append(clean, item)
			}
			cleanPayload[key] = clean
		case bool:
			cleanPayload[key] = typed
		default:
			return nil, fmt.Errorf("%w: invalid %s", ErrInvalidOutcome, key)
		}
	}
	return cleanPayload, nil
}

func containsUnsafeControl(value string) bool {
	return strings.IndexFunc(value, func(character rune) bool {
		return unicode.IsControl(character) && character != '\n' && character != '\t'
	}) >= 0
}

// Record stores a typed semantic outcome through the notification policy.
func (s *Service) Record(ctx context.Context, outcome Outcome) error {
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		return s.RecordWithDB(ctx, tx, outcome)
	})
}

// RecordWithDB stores a typed outcome atomically with its producing change.
func (s *Service) RecordWithDB(ctx context.Context, db bun.IDB, outcome Outcome) error {
	if outcome == nil {
		return ErrInvalidOutcome
	}
	value := outcome.notificationOutcome()
	input, err := materializeOutcome(value)
	if err != nil {
		return err
	}
	return s.createWithDB(ctx, db, input)
}

func materializeOutcome(value semanticOutcome) (createInput, error) {
	policy, ok := topicPolicyFor(value.topic)
	if !ok || policy.materialize == nil {
		return createInput{}, ErrInvalidOutcome
	}
	return policy.materialize(value)
}

func baseOutcomeInput(value semanticOutcome) createInput {
	return createInput{
		UserID: value.recipientID, WorkspaceID: value.workspaceID, Type: value.topic,
		DedupKey: value.topic + ":" + value.eventID, Payload: value.payload,
		pushProviders: value.pushProviders, unsettled: value.unsettled,
	}
}

func materializePublicationOutcome(value semanticOutcome) (createInput, error) {
	input := baseOutcomeInput(value)
	publicationID, _ := value.payload["publication_id"].(string)
	// The post's own page, in its Workspace; the list does not open a post.
	input.Href = "/publications/" + url.PathEscape(publicationID) + "?workspace_id=" + url.QueryEscape(value.workspaceID)
	input.DedupKey = "publication:" + value.eventID + ":" + value.topic
	action := "View results"
	switch {
	case value.payload["kind"] == LatePostsKind:
		action = wordLatePosts(&input, value.payload, value.workspaceID)
	case value.payload["kind"] == MissingExtrasKind:
		destination, _ := value.payload["destination"].(string)
		input.Title = "Post published, but something is missing"
		input.Body = "The post is out on " + destination + ", so there is no need to publish it again. Open it to see what is missing and add it."
	case value.topic == TypePostPublished:
		input.Title = "Post published"
		input.Body = "Your post went out on every account you chose."
	default:
		input.Title = "Post needs attention"
		input.Body = "Some accounts could not publish this post."
	}
	input.Actions = []models.NotificationAction{{Label: action, Href: input.Href, Kind: "primary"}}
	return input, nil
}

// wordLatePosts asks about one post on its page and about several in the list
// of scheduled posts. It returns what the button says.
func wordLatePosts(input *createInput, payload map[string]any, workspaceID string) string {
	label, _ := payload["account_label"].(string)
	if several, _ := payload["several"].(bool); several {
		input.Title = "Still send these posts to " + label + "?"
		input.Body = "The account works again, but these posts are more than 24 hours past their planned time, so they were not sent. Decide for each one."
		input.Href = "/publications?tab=scheduled&workspace_id=" + url.QueryEscape(workspaceID)
	} else {
		input.Title = "Still send this post to " + label + "?"
		input.Body = "The account works again, but the post is more than 24 hours past its planned time, so it was not sent. Decide whether it should still go out."
	}
	return "Decide"
}

func materializeAccountAttentionOutcome(value semanticOutcome) (createInput, error) {
	input := baseOutcomeInput(value)
	accountID, _ := value.payload["account_id"].(string)
	label, _ := value.payload["account_label"].(string)
	scheduledAtRisk, _ := value.payload["scheduled_at_risk"].(bool)
	switch {
	case value.payload["kind"] == ReconnectWaitKind:
		if err := wordReconnectWait(&input, value.payload, label); err != nil {
			return createInput{}, err
		}
	case scheduledAtRisk:
		input.Title = "Scheduled post at risk"
		input.Body = "Reconnect " + label + " before its next scheduled post."
	default:
		input.Title = "Connected account needs attention"
		input.Body = "Publishing to " + label + " is paused until it is reconnected."
	}
	input.Href = "/settings?tab=accounts&account_id=" + url.QueryEscape(accountID)
	input.Actions = []models.NotificationAction{{Label: "Reconnect account", Href: input.Href, Kind: "primary"}}
	return input, nil
}

func wordReconnectWait(input *createInput, payload map[string]any, label string) error {
	raw, _ := payload["wait_until"].(string)
	until, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return ErrInvalidOutcome
	}
	switch payload["wait_stage"] {
	case WaitStarted:
		input.Title = "A post waits for " + label
	case WaitStill:
		input.Title = "Posts still wait for " + label
	case WaitLastDay:
		input.Title = "Last day to reconnect " + label
	default:
		return ErrInvalidOutcome
	}
	input.Body = "Reconnect the account by " + until.Format("2006-01-02") + ". Posts planned for it wait until then. Once it is back they go out by themselves; if one is more than 24 hours late, you are asked first."
	input.SuppressEmail, _ = payload["in_app_only"].(bool)
	input.unsettled = input.SuppressEmail
	return nil
}

func materializeEngagementOutcome(value semanticOutcome) (createInput, error) {
	input := baseOutcomeInput(value)
	engagementID, _ := value.payload["engagement_id"].(string)
	input.Title = "New engagement"
	input.Body = "Someone replied to your post."
	switch value.payload["activity_kind"] {
	case "mention":
		input.Title, input.Body = "New mention", "Someone mentioned your account."
	case "review":
		input.Title, input.Body = "New review", "Your business received a review."
	}
	input.Href = "/inbox/engagement?item=" + url.QueryEscape(engagementID)
	input.Actions = []models.NotificationAction{{Label: "Open reply", Href: input.Href, Kind: "primary"}}
	if value.payload["activity_kind"] == "mention" || value.payload["activity_kind"] == "review" {
		input.Actions[0].Label = "Open item"
	}
	return input, nil
}

func materializeMessageOutcome(value semanticOutcome) (createInput, error) {
	input := baseOutcomeInput(value)
	conversationID, _ := value.payload["conversation_id"].(string)
	input.Title = "New message"
	input.Body = "A connected inbox received a new message."
	input.Href = "/inbox/messages?conversation=" + url.QueryEscape(conversationID)
	input.Actions = []models.NotificationAction{{Label: "Open conversation", Href: input.Href, Kind: "primary"}}
	return input, nil
}

func materializeReplyFailedOutcome(value semanticOutcome) (createInput, error) {
	input := baseOutcomeInput(value)
	if conversationID, ok := value.payload["conversation_id"].(string); ok {
		input.Title = "Message failed"
		input.Body = "PostCC could not send a direct message."
		input.Href = "/inbox/messages?conversation=" + url.QueryEscape(conversationID)
		input.Actions = []models.NotificationAction{{Label: "Review message", Href: input.Href, Kind: "primary"}}
		return input, nil
	}
	engagementID, _ := value.payload["engagement_id"].(string)
	input.Title = "Reply failed"
	input.Body = "PostCC could not send a reply or engagement action."
	input.Href = "/inbox/engagement?item=" + url.QueryEscape(engagementID)
	input.Actions = []models.NotificationAction{{Label: "Review reply", Href: input.Href, Kind: "primary"}}
	return input, nil
}

func materializeWorkspaceInvitationOutcome(value semanticOutcome) (createInput, error) {
	input := baseOutcomeInput(value)
	// Workspace team enqueues the encrypted Transactional invitation email.
	// This outcome adds the account-wide in-app record for registered users.
	input.SuppressEmail = true
	invitationID, _ := value.payload["invitation_id"].(string)
	input.Title = "Workspace invitation"
	input.Body = "You were invited to a Workspace."
	input.Href = "/invite?id=" + url.QueryEscape(invitationID)
	input.Actions = []models.NotificationAction{{Label: "Review invitation", Href: input.Href, Kind: "primary"}}
	return input, nil
}

func materializeOwnershipTransferOutcome(value semanticOutcome) (createInput, error) {
	input := baseOutcomeInput(value)
	input.DedupKey = "ownership-transfer:" + value.eventID
	input.Href = "/ownership-transfer?id=" + value.eventID
	input.Actions = []models.NotificationAction{{
		Label: OwnershipTransferReviewAction, Href: input.Href, Kind: "primary",
	}}
	return input, nil
}

func materializeRequiredAccountOutcome(value semanticOutcome) (createInput, error) {
	input := baseOutcomeInput(value)
	input.Title = "Account action required"
	input.Body = "Review this required account action in PostCC."
	input.Href = "/settings"
	input.Actions = []models.NotificationAction{{Label: "Review settings", Href: input.Href, Kind: "primary"}}
	return input, nil
}
