package externalwebhooks

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/openpost/backend/internal/models"
	"github.com/uptrace/bun"
)

// Workspace webhooks are subscriptions a Workspace owns: an admin adds an
// address in Settings or through the API, with no external application
// between. They share the delivery job, signature and retries with
// application webhooks and have their own event names and payload.

// The events a Workspace webhook can ask for.
const (
	// EventPostPublished: a post went live on one account.
	EventPostPublished = "post.published"
	// EventPostFailed: publishing failed, on one account or before any was tried.
	EventPostFailed = "post.failed"
	// EventPostScheduled: a post was given a time to go out.
	EventPostScheduled = "post.scheduled"
	// EventPostCancelled: a scheduled post was taken off the schedule.
	EventPostCancelled = "post.cancelled"
	// EventPing is the test request; it is sent on demand and never subscribed to.
	EventPing = "ping"

	// WorkspaceSubscriptionLimit bounds the webhooks one Workspace keeps.
	WorkspaceSubscriptionLimit = 5
)

var (
	ErrInvalidURL        = errors.New("webhook URL must be a public https address")
	ErrInvalidEvents     = errors.New("webhook events are not recognized")
	ErrSubscriptionLimit = errors.New("webhook limit reached")
)

// WorkspaceEventTypes lists the events a Workspace webhook can ask for.
func WorkspaceEventTypes() []string {
	return []string{EventPostPublished, EventPostFailed, EventPostScheduled, EventPostCancelled}
}

type CreateWorkspaceInput struct {
	WorkspaceID, UserID, URL string
	EventTypes               []string
}

func (s *Service) CreateForWorkspace(ctx context.Context, input CreateWorkspaceInput) (*CreateResult, error) {
	workspaceID := strings.TrimSpace(input.WorkspaceID)
	if s.encryptor == nil || workspaceID == "" {
		return nil, ErrInvalidSubscription
	}
	parsed, err := url.Parse(strings.TrimSpace(input.URL))
	if err != nil || s.validateURL(ctx, parsed) != nil {
		return nil, ErrInvalidURL
	}
	events := uniqueSorted(input.EventTypes)
	if len(events) == 0 || slices.ContainsFunc(events, func(event string) bool { return !slices.Contains(WorkspaceEventTypes(), event) }) {
		return nil, ErrInvalidEvents
	}
	secret, err := prefixedSecret("whsec_")
	if err != nil {
		return nil, err
	}
	ciphertext, err := s.encryptor.Encrypt(secret)
	if err != nil {
		return nil, err
	}
	subscription := models.ExternalWebhookSubscription{
		ID: uuid.NewString(), WorkspaceID: workspaceID, CreatedByID: strings.TrimSpace(input.UserID),
		URL: parsed.String(), SecretHash: hash(secret), SecretEncrypted: ciphertext, EventTypes: strings.Join(events, " "), CreatedAt: s.now(),
	}
	// The Workspace row is locked so two admins adding at once cannot pass the limit together.
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if _, err := tx.NewRaw("SELECT id FROM workspaces WHERE id = ? FOR UPDATE", workspaceID).Exec(ctx); err != nil {
			return err
		}
		count, err := workspaceSubscriptions(tx, workspaceID).Count(ctx)
		if err != nil {
			return err
		}
		if count >= WorkspaceSubscriptionLimit {
			return ErrSubscriptionLimit
		}
		_, err = tx.NewInsert().Model(&subscription).Exec(ctx)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &CreateResult{Subscription: subscription, Secret: secret}, nil
}

// workspaceSubscriptions selects the webhooks a Workspace owns and has not deleted.
func workspaceSubscriptions(db bun.IDB, workspaceID string) *bun.SelectQuery {
	return db.NewSelect().Model((*models.ExternalWebhookSubscription)(nil)).
		Where("external_webhook_subscription.workspace_id = ?", strings.TrimSpace(workspaceID)).
		Where("external_webhook_subscription.installation_id IS NULL").
		Where("external_webhook_subscription.revoked_at IS NULL")
}

func (s *Service) ListForWorkspace(ctx context.Context, workspaceID string) ([]models.ExternalWebhookSubscription, error) {
	subscriptions := []models.ExternalWebhookSubscription{}
	err := workspaceSubscriptions(s.db, workspaceID).Order("created_at ASC", "id ASC").Scan(ctx, &subscriptions)
	return subscriptions, err
}

func (s *Service) RevokeForWorkspace(ctx context.Context, workspaceID, subscriptionID string) error {
	result, err := s.db.NewUpdate().Model((*models.ExternalWebhookSubscription)(nil)).Set("revoked_at = ?", s.now()).
		Where("id = ? AND workspace_id = ? AND installation_id IS NULL AND revoked_at IS NULL", subscriptionID, strings.TrimSpace(workspaceID)).Exec(ctx)
	if err != nil {
		return err
	}
	if rows, _ := result.RowsAffected(); rows != 1 {
		return ErrInvalidSubscription
	}
	return nil
}

// ListWorkspaceDeliveries returns the latest deliveries to the Workspace's webhooks, newest first.
func (s *Service) ListWorkspaceDeliveries(ctx context.Context, workspaceID string, limit int) ([]models.ExternalWebhookDelivery, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	deliveries := []models.ExternalWebhookDelivery{}
	err := s.db.NewSelect().Model(&deliveries).
		Where("external_webhook_delivery.subscription_id IN (?)", workspaceSubscriptions(s.db, workspaceID).Column("id")).
		Order("external_webhook_delivery.created_at DESC", "external_webhook_delivery.id DESC").Limit(int64(limit)).Scan(ctx)
	return deliveries, err
}

// SendTest queues a ping to one of the Workspace's webhooks, so its owner can
// check the address and the signature without publishing anything.
func (s *Service) SendTest(ctx context.Context, workspaceID, subscriptionID string) (*models.ExternalWebhookDelivery, error) {
	var subscription models.ExternalWebhookSubscription
	if err := workspaceSubscriptions(s.db, workspaceID).Where("external_webhook_subscription.id = ?", subscriptionID).Scan(ctx, &subscription); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrInvalidSubscription
		}
		return nil, err
	}
	now := s.now()
	eventID := "ping-" + uuid.NewString()
	payload, err := json.Marshal(workspacePayload{ID: eventID, Type: EventPing, CreatedAt: now.Format(time.RFC3339Nano), WorkspaceID: subscription.WorkspaceID})
	if err != nil {
		return nil, err
	}
	var delivery *models.ExternalWebhookDelivery
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		delivery, err = enqueueDelivery(ctx, tx, subscription.ID, eventID, EventPing, string(payload), now)
		return err
	})
	return delivery, err
}

// workspaceEvent is a lifecycle event as a Workspace webhook receives it. An
// empty Type means the event is not one a Workspace webhook hears about.
type workspaceEvent struct {
	Type    string
	Payload string
}

type workspacePayload struct {
	ID            string                `json:"id"`
	Type          string                `json:"type"`
	CreatedAt     string                `json:"created_at"`
	WorkspaceID   string                `json:"workspace_id"`
	PublicationID string                `json:"publication_id,omitempty"`
	Title         string                `json:"title,omitempty"`
	ScheduledAt   string                `json:"scheduled_at,omitempty"`
	Destination   *workspaceDestination `json:"destination,omitempty"`
	Error         *workspaceError       `json:"error,omitempty"`
}

type workspaceDestination struct {
	RenditionID string `json:"rendition_id"`
	Platform    string `json:"platform,omitempty"`
	AccountID   string `json:"account_id,omitempty"`
	AccountName string `json:"account_name,omitempty"`
	URL         string `json:"url,omitempty"`
	ExternalID  string `json:"external_id,omitempty"`
}

type workspaceError struct {
	Kind      string `json:"kind,omitempty"`
	Code      string `json:"code,omitempty"`
	Retryable bool   `json:"retryable"`
}

// workspaceEventType names the Workspace event a lifecycle event stands for.
// The lifecycle names are the ones services/lifecycle records; that package
// imports this one, so they are written out here.
func workspaceEventType(event models.PublicationLifecycleEvent, metadata map[string]any) string {
	switch event.Type {
	case "published":
		// A thread records one event per part and one for the account's whole
		// post. Only the last tells a receiver that the post is live there.
		if _, part := metadata["segment_id"]; part || event.RenditionID == "" {
			return ""
		}
		return EventPostPublished
	case "failed":
		return EventPostFailed
	case "scheduled":
		return EventPostScheduled
	case "cancelled":
		return EventPostCancelled
	default:
		return ""
	}
}

func workspaceEventFor(ctx context.Context, db bun.IDB, event models.PublicationLifecycleEvent, rawMetadata json.RawMessage) (*workspaceEvent, error) {
	metadata := map[string]any{}
	_ = json.Unmarshal(rawMetadata, &metadata)
	eventType := workspaceEventType(event, metadata)
	if eventType == "" {
		return &workspaceEvent{}, nil
	}
	text := func(key string) string {
		value, _ := metadata[key].(string)
		return value
	}
	payload := workspacePayload{
		ID: event.ID, Type: eventType, CreatedAt: event.CreatedAt.UTC().Format(time.RFC3339Nano),
		WorkspaceID: event.WorkspaceID, PublicationID: event.PublicationID,
	}
	var publication models.Publication
	err := db.NewSelect().Model(&publication).Column("title", "scheduled_at").Where("id = ? AND workspace_id = ?", event.PublicationID, event.WorkspaceID).Scan(ctx)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	payload.Title = publication.Title
	if eventType == EventPostScheduled && !publication.ScheduledAt.IsZero() {
		payload.ScheduledAt = publication.ScheduledAt.UTC().Format(time.RFC3339)
	}
	if event.RenditionID != "" {
		destination := workspaceDestination{RenditionID: event.RenditionID, Platform: text("platform"), URL: text("external_url"), ExternalID: text("external_id")}
		var rendition models.Rendition
		err := db.NewSelect().Model(&rendition).Column("platform", "social_account_id").Where("id = ? AND publication_id = ?", event.RenditionID, event.PublicationID).Scan(ctx)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if err == nil {
			destination.Platform, destination.AccountID = rendition.Platform, rendition.SocialAccountID
			var account models.SocialAccount
			err := db.NewSelect().Model(&account).Column("account_username").Where("id = ? AND workspace_id = ?", rendition.SocialAccountID, event.WorkspaceID).Scan(ctx)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return nil, err
			}
			destination.AccountName = account.AccountUsername
		}
		payload.Destination = &destination
	}
	if eventType == EventPostFailed {
		retryable, _ := metadata["retryable"].(bool)
		payload.Error = &workspaceError{Kind: text("error_kind"), Code: text("error_code"), Retryable: retryable}
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return &workspaceEvent{Type: eventType, Payload: string(encoded)}, nil
}
