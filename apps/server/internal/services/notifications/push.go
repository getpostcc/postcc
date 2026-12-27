package notifications

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/openpost/backend/internal/appclient"
	"github.com/openpost/backend/internal/capabilities"
	"github.com/openpost/backend/internal/jobregistry"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/userlanguage"
	"github.com/uptrace/bun"
)

// PostCC: notifications also go to the phones a person is signed in on. The
// devices and the sending follow PostMovo's push service (AGPL-3.0, see
// NOTICE.md); what is told, when and how often is PostCC's own.
//
// A push says that something happened and names the platforms. It never carries
// what a post or a comment says, a person's name or an email address: it is
// shown on a locked screen and passes through Google and Apple.

const (
	// pushKeepFor is how long a push is worth delivering.
	pushKeepFor = 24 * time.Hour
	// engagementPushInterval is the least time between two pushes about new
	// comments in one workspace.
	engagementPushInterval = 15 * time.Minute
	// engagementPushDelay lets the comments one sync finds share a push. It is
	// also how long a comment has at least to be saved before that push.
	engagementPushDelay = 30 * time.Second
	// engagementKeepFor keeps told comments long enough to recognise them when
	// a webhook and a sync both report them.
	engagementKeepFor = 7 * 24 * time.Hour

	maxPushTokenLength  = 4096
	maxPushDeviceLength = 128
)

var (
	// ErrPushDeviceGone means the app no longer receives pushes under this token.
	ErrPushDeviceGone = errors.New("the push device is gone")
	// ErrInvalidPushDevice reports a registration that cannot be stored.
	ErrInvalidPushDevice = errors.New("invalid push device")
)

// PushDelayError is a push service failure worth trying again after Delay.
type PushDelayError struct {
	Reason string
	Delay  time.Duration
}

func (e *PushDelayError) Error() string { return e.Reason }

// RetryDelay tells the worker how long the push service asked to wait.
func (e *PushDelayError) RetryDelay() time.Duration { return e.Delay }

// PushMessage is one push to one phone.
type PushMessage struct {
	Token string
	Title string
	Body  string
	// Channel is the topic's group, the category Android lets a person turn off.
	Channel string
	// ID lets a phone show a push once although it was sent twice.
	ID string
	// Data says what the app opens.
	Data map[string]string
}

// PushPort sends a push. A token that no longer works answers
// ErrPushDeviceGone. An error never quotes the token.
type PushPort interface {
	SendPush(context.Context, PushMessage) error
}

// PushDeviceInput describes the phone of a signed-in app session.
type PushDeviceInput struct {
	UserID, SessionID, DeviceID, Platform, Token, AppVersion, Language, Timezone string
}

// pushFacts is what a push may say and open.
type pushFacts struct {
	// Providers are platform names. For a post that did not go out everywhere
	// they are the ones it is missing from.
	Providers []string `json:"providers,omitempty"`
	// Activity is comment, mention, review, or empty for a mix.
	Activity string `json:"activity,omitempty"`
	Count    int    `json:"count,omitempty"`
	AtRisk   bool   `json:"at_risk,omitempty"`
	// Incomplete means the post is out and only lacks its cover, captions or
	// playlist, although the topic is the one of failed posts.
	Incomplete bool `json:"incomplete,omitempty"`
	// Late asks whether a post should still go out, because its account came
	// back too late for it.
	Late         bool   `json:"late,omitempty"`
	Publication  string `json:"publication_id,omitempty"`
	Account      string `json:"account_id,omitempty"`
	Engagement   string `json:"engagement_item_id,omitempty"`
	Conversation string `json:"conversation_id,omitempty"`
}

// pushJob is one push to one phone. It holds no token and no content.
type pushJob struct {
	DeviceID    string    `json:"device_id"`
	UserID      string    `json:"user_id"`
	WorkspaceID string    `json:"workspace_id,omitempty"`
	Topic       string    `json:"topic"`
	DedupKey    string    `json:"dedup_key,omitempty"`
	Facts       pushFacts `json:"facts"`
	CreatedAt   time.Time `json:"created_at"`
}

// engagementPushJob collects a workspace's new comments into one push.
type engagementPushJob struct {
	UserID      string `json:"user_id"`
	WorkspaceID string `json:"workspace_id"`
}

// PushAvailable reports whether this server can send pushes.
func (s *Service) PushAvailable() bool { return s != nil && s.push != nil && s.encryptor != nil }

// SavePushDevice registers the phone of an app session, or updates it. A
// session has one phone and a phone one owner: whoever signed in on it last
// gets its pushes.
func (s *Service) SavePushDevice(ctx context.Context, input PushDeviceInput) error {
	device, err := s.pushDevice(input)
	if err != nil {
		return err
	}
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if _, err := tx.NewDelete().Model((*models.PushDevice)(nil)).
			Where("token_hash = ? OR session_id = ?", device.TokenHash, device.SessionID).
			Where("NOT (user_id = ? AND device_id = ?)", device.UserID, device.DeviceID).Exec(ctx); err != nil {
			return err
		}
		_, err := tx.NewInsert().Model(device).
			On("CONFLICT (user_id, device_id) DO UPDATE").
			Set("session_id = EXCLUDED.session_id").Set("platform = EXCLUDED.platform").
			Set("token_encrypted = EXCLUDED.token_encrypted").Set("token_hash = EXCLUDED.token_hash").
			Set("app_version = EXCLUDED.app_version").Set("language = EXCLUDED.language").
			Set("timezone = EXCLUDED.timezone").Set("updated_at = EXCLUDED.updated_at").
			Exec(ctx)
		return err
	})
}

func (s *Service) pushDevice(input PushDeviceInput) (*models.PushDevice, error) {
	token, deviceID := strings.TrimSpace(input.Token), strings.TrimSpace(input.DeviceID)
	timezone := strings.TrimSpace(input.Timezone)
	if input.UserID == "" || input.SessionID == "" || !appclient.IsApp(input.Platform) ||
		token == "" || len(token) > maxPushTokenLength || deviceID == "" || len(deviceID) > maxPushDeviceLength {
		return nil, ErrInvalidPushDevice
	}
	if timezone != "" {
		if _, err := time.LoadLocation(timezone); err != nil {
			return nil, ErrInvalidPushDevice
		}
	}
	encrypted, err := s.encryptor.Encrypt(token)
	if err != nil {
		return nil, errors.New("encrypt push token")
	}
	hash := sha256.Sum256([]byte(token))
	now := s.now()
	return &models.PushDevice{
		ID: uuid.NewString(), UserID: input.UserID, SessionID: input.SessionID, DeviceID: deviceID,
		Platform: input.Platform, TokenEncrypted: encrypted, TokenHash: hex.EncodeToString(hash[:]),
		AppVersion: strings.TrimSpace(input.AppVersion), Language: userlanguage.Normalize(input.Language),
		Timezone: timezone, CreatedAt: now, UpdatedAt: now,
	}, nil
}

// RemovePushDevice stops the pushes to one of a person's phones. Removing it
// again changes nothing.
func (s *Service) RemovePushDevice(ctx context.Context, userID, deviceID string) error {
	_, err := s.db.NewDelete().Model((*models.PushDevice)(nil)).
		Where("user_id = ? AND device_id = ?", userID, strings.TrimSpace(deviceID)).Exec(ctx)
	return err
}

// PrunePushRecords forgets phones whose session ran out and comments that were
// told long ago.
func (s *Service) PrunePushRecords(ctx context.Context) error {
	now := s.now()
	if _, err := s.db.NewDelete().Model((*models.PushDevice)(nil)).
		Where("session_id IN (?)", s.db.NewSelect().Model((*models.UserSession)(nil)).Column("id").Where("expires_at <= ?", now)).
		Exec(ctx); err != nil {
		return fmt.Errorf("prune push devices: %w", err)
	}
	if _, err := s.db.NewDelete().Model((*models.PushEngagement)(nil)).
		Where("created_at < ?", now.Add(-engagementKeepFor)).Exec(ctx); err != nil {
		return fmt.Errorf("prune push engagement: %w", err)
	}
	return nil
}

// RecordPushWithDB tells the phones about an outcome whose notification and
// email were recorded earlier, when it was not yet settled.
func (s *Service) RecordPushWithDB(ctx context.Context, db bun.IDB, outcome Outcome) error {
	if outcome == nil {
		return ErrInvalidOutcome
	}
	if !s.PushAvailable() {
		return nil
	}
	input, err := materializeOutcome(outcome.notificationOutcome())
	if err != nil {
		return err
	}
	admitted, err := workspaceAdmitsRecipient(ctx, db, input)
	if err != nil || !admitted {
		return err
	}
	preferences, err := s.getPreferences(ctx, db, input.UserID)
	if err != nil {
		return err
	}
	return s.enqueuePushWithDB(ctx, db, input, preferences[input.Type])
}

// enqueuePushWithDB queues a push for each of the person's phones, one job per
// phone so that a retry never repeats it on another.
func (s *Service) enqueuePushWithDB(ctx context.Context, db bun.IDB, input createInput, preference ChannelPreference) error {
	if !s.PushAvailable() || !preference.wantsPush() || input.unsettled {
		return nil
	}
	muted, err := s.pushMuted(ctx, db, input.Type, input.UserID, input.WorkspaceID)
	if err != nil || muted {
		return err
	}
	if input.Type == TypeNewEngagement {
		return s.collectEngagementPush(ctx, db, input)
	}
	return s.enqueuePushJobs(ctx, db, pushJob{
		UserID: input.UserID, WorkspaceID: strings.TrimSpace(input.WorkspaceID), Topic: input.Type,
		DedupKey: strings.TrimSpace(input.DedupKey), Facts: pushFactsOf(input), CreatedAt: s.now(),
	})
}

func (s *Service) pushMuted(ctx context.Context, db bun.IDB, topic, userID, workspaceID string) (bool, error) {
	if policy, known := topicPolicyFor(topic); known && !policy.definition.MuteApplies {
		return false, nil
	}
	return s.isMutedWithDB(ctx, db, userID, workspaceID, true)
}

func (s *Service) enqueuePushJobs(ctx context.Context, db bun.IDB, job pushJob) error {
	var deviceIDs []string
	if err := db.NewSelect().Model((*models.PushDevice)(nil)).Column("id").
		Where("user_id = ?", job.UserID).Order("id ASC").Scan(ctx, &deviceIDs); err != nil {
		return err
	}
	for _, deviceID := range deviceIDs {
		job.DeviceID = deviceID
		payload, err := json.Marshal(job)
		if err != nil {
			return fmt.Errorf("encode push job: %w", err)
		}
		id := uuid.NewString()
		if job.DedupKey != "" {
			id = pushJobID("push", job.UserID, job.DedupKey, deviceID)
		}
		if _, _, err := jobregistry.Enqueue(ctx, db, jobregistry.Spec{
			Type: jobregistry.TypeNotificationPush, Payload: string(payload), RunAt: s.now(), ID: id, Coalesce: true,
		}); err != nil {
			return err
		}
	}
	return nil
}

func pushJobID(parts ...string) string {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte("notification-"+strings.Join(parts, "\x00"))).String()
}

// pushFactsOf picks what a push may say out of a notification's facts.
func pushFactsOf(input createInput) pushFacts {
	text := func(key string) string {
		value, _ := input.Payload[key].(string)
		return value
	}
	atRisk, _ := input.Payload["scheduled_at_risk"].(bool)
	facts := pushFacts{
		Providers: input.pushProviders, AtRisk: atRisk || text("kind") == ReconnectWaitKind, Activity: text("activity_kind"),
		Incomplete:  text("kind") == MissingExtrasKind,
		Late:        text("kind") == LatePostsKind,
		Publication: text("publication_id"), Account: text("account_id"),
		Engagement: text("engagement_id"), Conversation: text("conversation_id"),
	}
	if provider := text("provider"); provider != "" && len(facts.Providers) == 0 {
		facts.Providers = providerNames([]string{provider})
	}
	return facts
}

// providerNames turns platform keys into the names people know, each once.
func providerNames(providers []string) []string {
	names := make([]string, 0, len(providers))
	seen := make(map[string]bool, len(providers))
	for _, provider := range providers {
		name := capabilities.ProviderDisplayName(provider)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		names = append(names, name)
	}
	return names
}

// collectEngagementPush keeps a new comment for the workspace's next push.
func (s *Service) collectEngagementPush(ctx context.Context, db bun.IDB, input createInput) error {
	reachable, err := db.NewSelect().Model((*models.PushDevice)(nil)).Where("user_id = ?", input.UserID).Exists(ctx)
	if err != nil || !reachable {
		return err
	}
	facts, now := pushFactsOf(input), s.now()
	provider := ""
	if len(facts.Providers) > 0 {
		provider = facts.Providers[0]
	}
	result, err := db.NewInsert().Model(&models.PushEngagement{
		UserID: input.UserID, EventID: strings.TrimSpace(input.DedupKey), WorkspaceID: strings.TrimSpace(input.WorkspaceID),
		EngagementID: facts.Engagement, PublicationID: facts.Publication, ActivityKind: facts.Activity,
		Provider: provider, CreatedAt: now,
	}).On("CONFLICT DO NOTHING").Exec(ctx)
	if err != nil {
		return err
	}
	if added, err := result.RowsAffected(); err != nil || added == 0 {
		return err
	}
	return s.scheduleEngagementPush(ctx, db, engagementPushJob{UserID: input.UserID, WorkspaceID: strings.TrimSpace(input.WorkspaceID)})
}

// scheduleEngagementPush queues the workspace's next push about comments: soon,
// or when the interval since the last one is over. Everything that arrives
// until then shares the job.
func (s *Service) scheduleEngagementPush(ctx context.Context, db bun.IDB, job engagementPushJob) error {
	last, err := s.lastEngagementPush(ctx, db, job)
	if err != nil {
		return err
	}
	now := s.now()
	runAt, window := last.Add(engagementPushInterval), "after:"+last.UTC().Format(time.RFC3339Nano)
	// The comments of one window share a job, so it runs a full delay after the
	// window's end: a comment saved late in it must not find the job done.
	opened := now.UTC().Truncate(engagementPushDelay)
	if soon := opened.Add(2 * engagementPushDelay); !runAt.After(soon) {
		runAt, window = soon, "soon:"+opened.Format(time.RFC3339)
	}
	payload, err := json.Marshal(job)
	if err != nil {
		return fmt.Errorf("encode engagement push job: %w", err)
	}
	_, _, err = jobregistry.Enqueue(ctx, db, jobregistry.Spec{
		Type: jobregistry.TypeNotificationPushEngagement, Payload: string(payload), RunAt: runAt,
		ID: pushJobID("push-engagement", job.UserID, job.WorkspaceID, window), Coalesce: true,
	})
	return err
}

func (s *Service) lastEngagementPush(ctx context.Context, db bun.IDB, job engagementPushJob) (time.Time, error) {
	var last bun.NullTime
	err := db.NewSelect().Model((*models.PushEngagement)(nil)).ColumnExpr("MAX(sent_at)").
		Where("user_id = ? AND workspace_id = ?", job.UserID, job.WorkspaceID).Scan(ctx, &last)
	return last.Time, err
}

// handleEngagementPush sends what a workspace collected since its last push.
func (s *Service) handleEngagementPush(ctx context.Context, payload string) error {
	if !s.PushAvailable() {
		return nil
	}
	var job engagementPushJob
	if err := json.Unmarshal([]byte(payload), &job); err != nil {
		return fmt.Errorf("decode engagement push job: %w", err)
	}
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if _, err := tx.NewRaw("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))",
			"push_engagement:"+job.UserID+":"+job.WorkspaceID).Exec(ctx); err != nil {
			return err
		}
		waiting, err := s.takeWaitingEngagement(ctx, tx, job)
		if err != nil || len(waiting) == 0 {
			return err
		}
		last, err := s.lastEngagementPush(ctx, tx, job)
		if err != nil {
			return err
		}
		now := s.now()
		if last.Add(engagementPushInterval).After(now) {
			return s.scheduleEngagementPush(ctx, tx, job)
		}
		if _, err := tx.NewUpdate().Model((*models.PushEngagement)(nil)).Set("sent_at = ?", now).
			Where("user_id = ? AND workspace_id = ? AND sent_at IS NULL", job.UserID, job.WorkspaceID).Exec(ctx); err != nil {
			return err
		}
		return s.enqueuePushJobs(ctx, tx, pushJob{
			UserID: job.UserID, WorkspaceID: job.WorkspaceID, Topic: TypeNewEngagement,
			Facts: engagementPushFacts(waiting), CreatedAt: now,
		})
	})
}

// takeWaitingEngagement returns the comments nobody was told about yet, oldest
// first. It drops those the person has read meanwhile, and all of them when the
// person has turned these pushes off.
func (s *Service) takeWaitingEngagement(ctx context.Context, tx bun.Tx, job engagementPushJob) ([]models.PushEngagement, error) {
	preferences, err := s.getPreferences(ctx, tx, job.UserID)
	if err != nil {
		return nil, err
	}
	muted, err := s.pushMuted(ctx, tx, TypeNewEngagement, job.UserID, job.WorkspaceID)
	if err != nil {
		return nil, err
	}
	drop := tx.NewDelete().Model((*models.PushEngagement)(nil)).
		Where("user_id = ? AND workspace_id = ? AND sent_at IS NULL", job.UserID, job.WorkspaceID)
	if !muted && preferences[TypeNewEngagement].wantsPush() {
		drop = drop.Where("event_id IN (?)", tx.NewSelect().Model((*models.UserNotification)(nil)).Column("dedup_key").
			Where("user_id = ? AND type = ? AND read_at IS NOT NULL", job.UserID, TypeNewEngagement))
	}
	if _, err := drop.Exec(ctx); err != nil {
		return nil, err
	}
	var waiting []models.PushEngagement
	err = tx.NewSelect().Model(&waiting).
		Where("user_id = ? AND workspace_id = ? AND sent_at IS NULL", job.UserID, job.WorkspaceID).
		Order("created_at ASC", "event_id ASC").Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return waiting, err
}

func engagementPushFacts(items []models.PushEngagement) pushFacts {
	latest := items[len(items)-1]
	facts := pushFacts{
		Count: len(items), Activity: latest.ActivityKind,
		Engagement: latest.EngagementID, Publication: latest.PublicationID,
	}
	providers := make([]string, 0, len(items))
	for _, item := range items {
		providers = append(providers, item.Provider)
		if item.ActivityKind != facts.Activity {
			facts.Activity = ""
		}
	}
	facts.Providers = providerNames(providers)
	return facts
}

func (s *Service) handlePush(ctx context.Context, payload string) error {
	if !s.PushAvailable() {
		return nil
	}
	var job pushJob
	if err := json.Unmarshal([]byte(payload), &job); err != nil {
		return fmt.Errorf("decode push job: %w", err)
	}
	wanted, err := s.pushStillWanted(ctx, job)
	if err != nil || !wanted {
		return err
	}
	var device models.PushDevice
	err = s.db.NewSelect().Model(&device).
		Where("push_device.id = ? AND push_device.user_id = ?", job.DeviceID, job.UserID).
		Join("JOIN user_sessions AS session ON session.id = push_device.session_id").
		Where("session.revoked_at IS NULL AND session.expires_at > ?", s.now()).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return nil // The phone signed out.
	}
	if err != nil {
		return err
	}
	token, err := s.encryptor.Decrypt(device.TokenEncrypted)
	if err != nil {
		return errors.New("push token could not be decrypted")
	}
	language := device.Language
	if language == "" {
		language = userlanguage.Of(ctx, s.db, job.UserID)
	}
	message := pushMessage(job, language)
	message.Token = token
	err = s.push.SendPush(ctx, message)
	if errors.Is(err, ErrPushDeviceGone) {
		log.Printf("[Push] Device %s no longer receives pushes; removing it", device.ID)
		_, err = s.db.NewDelete().Model((*models.PushDevice)(nil)).
			Where("id = ? AND token_hash = ?", device.ID, device.TokenHash).Exec(ctx)
	}
	return err
}

// pushStillWanted reports whether a queued push is still news: the person has
// not turned it off, muted the workspace or read the notification meanwhile.
func (s *Service) pushStillWanted(ctx context.Context, job pushJob) (bool, error) {
	if s.now().Sub(job.CreatedAt) > pushKeepFor {
		return false, nil
	}
	preferences, err := s.GetPreferences(ctx, job.UserID)
	if err != nil || !preferences[job.Topic].wantsPush() {
		return false, err
	}
	muted, err := s.pushMuted(ctx, s.db, job.Topic, job.UserID, job.WorkspaceID)
	if err != nil || muted {
		return false, err
	}
	if job.DedupKey == "" {
		return true, nil
	}
	read, err := s.db.NewSelect().Model((*models.UserNotification)(nil)).
		Where("user_id = ? AND dedup_key = ? AND read_at IS NOT NULL", job.UserID, job.DedupKey).Exists(ctx)
	return !read, err
}

func pushMessage(job pushJob, language string) PushMessage {
	title, body := pushTextFor(language).of(job.Topic, job.Facts)
	policy, _ := topicPolicyFor(job.Topic)
	data := map[string]string{"kind": job.Topic}
	for key, value := range map[string]string{
		"workspace_id": job.WorkspaceID, "publication_id": job.Facts.Publication, "account_id": job.Facts.Account,
		"engagement_item_id": job.Facts.Engagement, "conversation_id": job.Facts.Conversation,
	} {
		if value != "" {
			data[key] = value
		}
	}
	id := pushJobID("push-message", job.UserID, job.Topic, job.DedupKey, job.CreatedAt.UTC().Format(time.RFC3339Nano))
	return PushMessage{Title: title, Body: body, Channel: policy.definition.Group, ID: id, Data: data}
}
