package messaging

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/platform"
	"github.com/openpost/backend/internal/services/providerinbox"
	"github.com/uptrace/bun"
)

func (s *Service) ProcessMetaReceipt(ctx context.Context, event providerinbox.Event, engagementRefresh func(context.Context, string, json.RawMessage) error) error {
	var account models.SocialAccount
	if err := s.db.NewSelect().Model(&account).Where("id=? AND is_active=?", event.AccountID, true).Scan(ctx); err != nil {
		return err
	}
	if event.Kind == "engagement" {
		if engagementRefresh == nil {
			return errors.New("comment collector is unavailable")
		}
		var payload providerinbox.MetaEvent
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			return err
		}
		return engagementRefresh(ctx, account.ID, payload.Change)
	}
	if !s.isMessagingEnabled(ctx, account.ID) {
		return nil
	}
	adapter, ok := s.provider(account).(platform.MetaMessagingWebhookAdapter)
	if !ok {
		return errors.New("provider callback adapter is unavailable")
	}
	var payload providerinbox.MetaEvent
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return err
	}
	token, err := s.messagingToken(ctx, account)
	if err != nil {
		return err
	}
	batch, err := adapter.NormalizeMessagingWebhook(ctx, token, account.AccountID, payload.Messaging)
	if err != nil {
		return err
	}
	return s.ApplyProviderEvents(ctx, account.ID, batch)
}

// RunTransports owns stream lifetimes, cancellation and joining. Durable account
// leases keep one upstream stream across replicas; no job holds an open stream.
func (s *Service) RunTransports(ctx context.Context, ingress *providerinbox.Service) {
	type running struct {
		cancel context.CancelFunc
		done   chan struct{}
	}
	streams := map[string]running{}
	var group sync.WaitGroup
	defer func() {
		for _, r := range streams {
			r.cancel()
		}
		group.Wait()
	}()
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		open := make([]string, 0, len(streams))
		for id, current := range streams {
			select {
			case <-current.done:
				delete(streams, id)
			default:
				open = append(open, id)
			}
		}
		accounts, err := s.accountsWithoutStream(ctx, open)
		if err != nil && ctx.Err() == nil {
			log.Printf("discover inbox streams: %v", err)
		}
		for _, account := range accounts {
			adapter, ok := s.provider(account).(platform.MessageStreamAdapter)
			if !ok {
				continue
			}
			streamCtx, cancel := context.WithCancel(ctx)
			done := make(chan struct{})
			streams[account.ID] = running{cancel, done}
			group.Add(1)
			go func(account models.SocialAccount, adapter platform.MessageStreamAdapter) {
				defer group.Done()
				defer close(done)
				s.runAccountStream(streamCtx, ingress, account, adapter)
			}(account, adapter)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// accountsWithoutStream returns the Mastodon accounts whose messages should be
// streamed and are not. It runs every few seconds for as long as the process
// does, and hosted databases charge for what they send, so the query itself
// leaves out accounts with an open stream and those whose messages nobody
// turned on: without that stored choice the feature is off.
func (s *Service) accountsWithoutStream(ctx context.Context, open []string) ([]models.SocialAccount, error) {
	query := s.db.NewSelect().Model((*models.SocialAccount)(nil)).Column("id").
		Where("is_active=? AND platform=?", true, "mastodon").
		Where(messagingTurnedOn)
	if len(open) > 0 {
		query.Where("id NOT IN (?)", bun.List(open))
	}
	var candidates []string
	if err := query.Scan(ctx, &candidates); err != nil {
		return nil, err
	}
	wanted := candidates[:0]
	for _, id := range candidates {
		if s.isMessagingEnabled(ctx, id) {
			wanted = append(wanted, id)
		}
	}
	if len(wanted) == 0 {
		return nil, nil
	}
	var accounts []models.SocialAccount
	err := s.db.NewSelect().Model(&accounts).Where("id IN (?) AND is_active=?", bun.List(wanted), true).Scan(ctx)
	return accounts, err
}

const (
	// messagingTurnedOn matches accounts whose owner turned messages on. The
	// feature is off without that stored choice.
	messagingTurnedOn = "EXISTS (SELECT 1 FROM account_features AS choice WHERE choice.social_account_id=social_account.id AND choice.feature='messaging' AND choice.enabled)"
	// streamGateInterval is how often an open stream asks the full feature
	// gate, which also knows the plan and the granted scopes.
	streamGateInterval = 5 * time.Minute
)

// streamEligibility checks, at every lease renewal, that a stream may stay
// open. Disconnecting the account or turning messages off ends it at the next
// renewal; what rarely changes is asked every few minutes, because the full
// gate reads the whole account and an open stream renews three times a minute.
func (s *Service) streamEligibility(account models.SocialAccount) func(context.Context) (bool, error) {
	var gateAsked time.Time
	return func(ctx context.Context) (bool, error) {
		active, err := s.db.NewSelect().Model((*models.SocialAccount)(nil)).
			Where("id=? AND is_active=? AND oauth_grant_id=?", account.ID, true, account.OAuthGrantID).
			Where(messagingTurnedOn).
			Exists(ctx)
		if err != nil || !active {
			return false, err
		}
		if now := s.now(); now.Sub(gateAsked) >= streamGateInterval {
			if !s.isMessagingEnabled(ctx, account.ID) {
				return false, nil
			}
			gateAsked = now
		}
		return true, nil
	}
}

func (s *Service) runAccountStream(streamCtx context.Context, ingress *providerinbox.Service, account models.SocialAccount, adapter platform.MessageStreamAdapter) {
	eligible := s.streamEligibility(account)
	err := ingress.RunLeasedStream(streamCtx, account.ID, eligible, func(connectionCtx context.Context) error {
		token, err := s.messagingToken(connectionCtx, account)
		if err != nil {
			return err
		}
		repair := func(repairCtx context.Context) error {
			return s.repairStreamGap(repairCtx, account, token)
		}
		return adapter.StreamMessageEvents(connectionCtx, token, account.AccountID, repair, func(applyCtx context.Context, batch platform.FetchMessageEventsResult) error {
			return s.ApplyProviderEvents(applyCtx, account.ID, batch)
		})
	})
	if err != nil && streamCtx.Err() == nil {
		log.Printf("inbox stream ended for account %s", account.ID)
	}
}

func (s *Service) repairStreamGap(ctx context.Context, account models.SocialAccount, token string) error {
	cursor := ""
	for page := 0; page < 100; page++ {
		snapshot, err := s.provider(account).FetchMessages(ctx, token, platform.FetchMessagesRequest{AccountID: account.AccountID, Cursor: cursor, Limit: 100})
		if err != nil {
			return err
		}
		if err = s.ApplyProviderEvents(ctx, account.ID, platform.FetchMessageEventsResult{Conversations: snapshot.Conversations, DeletedMessages: snapshot.DeletedMessages}); err != nil {
			return err
		}
		if snapshot.NextCursor == "" {
			return nil
		}
		if snapshot.NextCursor == cursor {
			return errors.New("provider history cursor did not advance")
		}
		cursor = snapshot.NextCursor
	}
	return errors.New("provider gap repair exceeded its page budget")
}
