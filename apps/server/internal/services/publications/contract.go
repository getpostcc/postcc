// Package publications defines the transport-neutral Publication application contract.
package publications

import (
	"bytes"
	"context"
	"encoding/json"
	"time"

	"github.com/openpost/backend/internal/capabilities"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/providerreadiness"
	"github.com/openpost/backend/internal/services/publicationsource"
	repostservice "github.com/openpost/backend/internal/services/reposts"
)

type PublicationMediaInput = publicationsource.PublicationMediaInput

type PublicationSegmentInput struct {
	ID          string                     `json:"id,omitempty" doc:"Client segment reference on create, or an existing server segment ID on update"`
	Body        string                     `json:"body,omitempty" doc:"Canonical segment body"`
	Title       string                     `json:"title,omitempty" doc:"Canonical segment title"`
	Description string                     `json:"description,omitempty" doc:"Canonical segment description"`
	URL         string                     `json:"url,omitempty" doc:"Canonical segment URL"`
	Settings    PublicationSegmentSettings `json:"settings,omitempty" doc:"Canonical segment settings"`
	Media       []PublicationMediaInput    `json:"media,omitempty" doc:"Ordered canonical segment media"`
	// Emptied names the words that were sent as "". An edit takes those away
	// and keeps the ones it leaves out.
	Emptied []string `json:"-"`
}

func (s *PublicationSegmentInput) UnmarshalJSON(data []byte) error {
	type plain PublicationSegmentInput
	decoder := json.NewDecoder(bytes.NewReader(data))
	// A caller's own decoder cannot refuse unknown fields in here.
	decoder.DisallowUnknownFields()
	if err := decoder.Decode((*plain)(s)); err != nil {
		return err
	}
	var sent struct{ Title, Description, URL *string }
	if err := json.Unmarshal(data, &sent); err != nil {
		return err
	}
	s.Emptied = nil
	for _, field := range []struct {
		name string
		sent *string
	}{{"title", sent.Title}, {"description", sent.Description}, {"url", sent.URL}} {
		if field.sent != nil && *field.sent == "" {
			s.Emptied = append(s.Emptied, field.name)
		}
	}
	return nil
}

type RenditionSourceOverride = publicationsource.RenditionSourceOverride

type RenditionSegmentInput struct {
	SourceOverrides      []RenditionSourceOverride  `json:"source_overrides,omitempty" doc:"Authored canonical-source overrides for a single joined destination output"`
	ID                   string                     `json:"id,omitempty" doc:"Legacy client reference; replacement IDs are server-generated"`
	PublicationSegmentID string                     `json:"publication_segment_id,omitempty" doc:"Server canonical segment ID, or its matching client segment reference in the same request"`
	PartRemoved          *bool                      `json:"part_removed,omitempty" doc:"Marks text this account keeps of a segment that is gone from the shared post. publication_segment_id then only says where the text stands, and it takes nothing from that segment. Send true back where it was read. If such text comes back without this field, the mark is put back and accounts_not_updated names the account. Send false to let the text stand for its segment"`
	Body                 string                     `json:"body,omitempty" doc:"Destination segment body override"`
	Title                string                     `json:"title,omitempty" doc:"Destination segment title override"`
	Description          string                     `json:"description,omitempty" doc:"Destination segment description override"`
	URL                  string                     `json:"url,omitempty" doc:"Destination segment URL override"`
	BodyOverride         *string                    `json:"body_override,omitempty" doc:"Explicit destination body; omit or null to inherit"`
	TitleOverride        *string                    `json:"title_override,omitempty" doc:"Explicit destination title; omit or null to inherit"`
	DescriptionOverride  *string                    `json:"description_override,omitempty" doc:"Explicit destination description; omit or null to inherit"`
	URLOverride          *string                    `json:"url_override,omitempty" doc:"Explicit destination URL; omit or null to inherit"`
	MediaInherited       *bool                      `json:"media_inherited,omitempty" doc:"Whether destination media follows the canonical segment"`
	Settings             PublicationSegmentSettings `json:"settings,omitempty" doc:"Segment-scoped destination settings"`
	Media                []PublicationMediaInput    `json:"media,omitempty" doc:"Destination segment ordered media"`
}

// Kept reports whether the row says that it is text of a removed segment.
func (s RenditionSegmentInput) Kept() bool { return s.PartRemoved != nil && *s.PartRemoved }

type RenditionInput struct {
	ID               string                  `json:"id,omitempty" doc:"Legacy client reference; replacement IDs are server-generated"`
	SocialAccountID  string                  `json:"social_account_id" doc:"Social account ID"`
	TargetKey        string                  `json:"target_key,omitempty" doc:"Provider subdestination key; defaults to the account destination"`
	Profile          string                  `json:"profile,omitempty" doc:"Content profile override"`
	OutputProfile    string                  `json:"output_profile,omitempty" doc:"Resolved provider-qualified output profile"`
	FormatLocked     *bool                   `json:"format_locked,omitempty" doc:"Preserve the selected format when source content changes. Defaults to true when output_profile is provided. Pass false to keep future format selection automatic."`
	ScheduleOverride *time.Time              `json:"schedule_override,omitempty" doc:"Optional destination-specific schedule"`
	Body             string                  `json:"body,omitempty" doc:"Platform-specific body"`
	Title            string                  `json:"title,omitempty" doc:"Platform-specific title"`
	Description      string                  `json:"description,omitempty" doc:"Platform-specific description"`
	Settings         map[string]interface{}  `json:"settings,omitempty" doc:"Provider-specific settings"`
	Media            []PublicationMediaInput `json:"media,omitempty" doc:"Rendition-specific ordered media"`
	Segments         []RenditionSegmentInput `json:"segments,omitempty" doc:"Ordered destination segments"`
}

type CreatePublicationBody struct {
	WorkspaceID        string                    `json:"workspace_id" doc:"Workspace ID"`
	Title              string                    `json:"title" doc:"Internal publication title"`
	Intent             string                    `json:"intent,omitempty" enum:"post,thread,story,short_video,video" doc:"Deprecated compatibility alias for creation_preset"`
	CreationPreset     string                    `json:"creation_preset,omitempty" enum:"post,thread,story,short_video,video" doc:"Starter preset; destination renditions own their formats"`
	SocialSetID        string                    `json:"social_set_id,omitempty" doc:"Social Set used to initialize the snapshotted destinations"`
	ContentProfile     string                    `json:"content_profile" doc:"Content profile"`
	SourceText         string                    `json:"source_text" doc:"Canonical source text"`
	SourceURL          string                    `json:"source_url,omitempty" doc:"Source URL for link shares"`
	Goal               string                    `json:"goal,omitempty" doc:"Publication goal"`
	Audience           string                    `json:"audience,omitempty" doc:"Target audience"`
	ScheduledAt        *time.Time                `json:"scheduled_at,omitempty" doc:"Optional schedule time"`
	RandomDelayMinutes *int                      `json:"random_delay_minutes,omitempty" minimum:"0" maximum:"60" doc:"Optional random schedule delay in minutes (±N); omit to inherit the Workspace setting when scheduled"`
	Metadata           map[string]interface{}    `json:"metadata,omitempty" doc:"Publication metadata"`
	SocialAccountIDs   []string                  `json:"social_account_ids,omitempty" doc:"Accounts to create default renditions for"`
	Media              []PublicationMediaInput   `json:"media,omitempty" doc:"Default ordered media"`
	Segments           []PublicationSegmentInput `json:"segments,omitempty" doc:"Ordered canonical publication segments"`
	Renditions         []RenditionInput          `json:"renditions,omitempty" doc:"Explicit platform/account renditions"`
	RepostOverride     *repostservice.Override   `json:"repost_override,omitempty" doc:"Optional per-publication repost override"`
}

type PublicationUpdateBody struct {
	ExpectedRevision   int                       `json:"expected_revision" minimum:"1" doc:"Revision loaded by the editor"`
	Title              *string                   `json:"title,omitempty" doc:"Internal publication title"`
	Intent             *string                   `json:"intent,omitempty" enum:"post,thread,story,short_video,video" doc:"Deprecated compatibility alias for creation_preset"`
	CreationPreset     *string                   `json:"creation_preset,omitempty" enum:"post,thread,story,short_video,video" doc:"Starter preset; destination renditions own their formats"`
	SocialSetID        *string                   `json:"social_set_id,omitempty" doc:"Social Set provenance; does not replace snapshotted destinations"`
	ContentProfile     *string                   `json:"content_profile,omitempty" doc:"Content profile"`
	SourceText         *string                   `json:"source_text,omitempty" doc:"Canonical source text: the body of the first segment"`
	SourceURL          *string                   `json:"source_url,omitempty" doc:"Source URL"`
	Goal               *string                   `json:"goal,omitempty" doc:"Publication goal"`
	Audience           *string                   `json:"audience,omitempty" doc:"Target audience"`
	ScheduledAt        *time.Time                `json:"scheduled_at,omitempty" doc:"Optional schedule time"`
	ClearSchedule      bool                      `json:"clear_schedule,omitempty" doc:"Clear the saved schedule and cancel its pending publication job"`
	RandomDelayMinutes *int                      `json:"random_delay_minutes,omitempty" minimum:"0" maximum:"60" doc:"Replace the random schedule delay in minutes (±N)"`
	InheritRandomDelay bool                      `json:"inherit_random_delay,omitempty" doc:"Use the Workspace random-delay setting the next time this Publication is scheduled"`
	Metadata           map[string]interface{}    `json:"metadata,omitempty" doc:"Publication metadata"`
	Segments           []PublicationSegmentInput `json:"segments,omitempty" doc:"Replacement ordered canonical segments. Each one is matched to a stored segment by ID, else by its body or position. An edit that adds or removes segments and rewords others needs the IDs if a segment has media, settings or an account's own text; without them it is refused. Without renditions, every account takes the change unless it has its own version or the post is out there already (see accounts_not_updated), and a segment keeps the title, description, url, media and settings it leaves out; an empty value removes them"`
	Renditions         []RenditionInput          `json:"renditions,omitempty" doc:"Replacement destination renditions saved in the same transaction"`
	// DestinationSchedules sets per-account times without replacing the
	// renditions, for example the times a posting plan placed.
	DestinationSchedules *[]DestinationScheduleInput `json:"destination_schedules,omitempty" maxItems:"100" doc:"Replace every per-account time of the post. Listed accounts post at their time; the others post at scheduled_at. An empty list clears them. Do not combine with renditions or clear_schedule."`
	RepostOverride       *repostservice.Override     `json:"repost_override,omitempty" doc:"Replace the per-publication repost override"`
}

// DestinationScheduleInput is the time one account of a post goes out.
type DestinationScheduleInput struct {
	SocialAccountID string    `json:"social_account_id" minLength:"1" doc:"Account of one of the post's destinations"`
	ScheduledAt     time.Time `json:"scheduled_at" doc:"Future time for this account, RFC3339"`
}

type ListPublicationsInput struct {
	WorkspaceID    string `query:"workspace_id" required:"true" doc:"Workspace ID"`
	Status         string `query:"status" doc:"Optional status filter"`
	ActivityBucket string `query:"activity_bucket" enum:"all,scheduled,published,failed,draft" doc:"Optional Publication activity bucket filter. all is every post of the other four buckets together."`
	ContentProfile string `query:"content_profile" doc:"Optional content profile filter"`
	Platform       string `query:"platform" doc:"Optional destination platform filter"`
	AccountID      string `query:"social_account_id" doc:"Only posts with a destination on this connected account"`
	CollectionID   string `query:"collection_id" doc:"Only posts in this collection, added directly or through their media"`
	Search         string `query:"search" doc:"Case-insensitive title or source-text search"`
	Cursor         string `query:"cursor" doc:"Opaque cursor for stable newest-first pagination"`
	CreatedFrom    string `query:"created_from" doc:"Include publications created at or after this RFC3339 timestamp"`
	CreatedBefore  string `query:"created_before" doc:"Include publications created before this RFC3339 timestamp"`
	CalendarFrom   string `query:"calendar_from" doc:"Include calendar occurrences at or after this RFC3339 timestamp"`
	CalendarBefore string `query:"calendar_before" doc:"Include calendar occurrences before this RFC3339 timestamp"`
	Limit          int    `query:"limit" doc:"Limit, default 50"`
	Offset         int    `query:"offset" doc:"Offset"`
}

type PublicationResponse struct {
	ID             string `json:"id"`
	WorkspaceID    string `json:"workspace_id"`
	CreatedByID    string `json:"created_by"`
	Title          string `json:"title"`
	Intent         string `json:"intent"`
	CreationPreset string `json:"creation_preset"`
	CreationSource string `json:"creation_source" enum:"web,api,sdk,mcp,cli,autopost,unknown" doc:"Low-cardinality channel that created the Publication"`
	SocialSetID    string `json:"social_set_id,omitempty"`
	ContentProfile string `json:"content_profile"`
	SourceText     string `json:"source_text"`
	SourceURL      string `json:"source_url,omitempty"`
	Goal           string `json:"goal,omitempty"`
	Audience       string `json:"audience,omitempty"`
	Status         string `json:"status"`
	Revision       int    `json:"revision"`
	ReviewID       string `json:"review_id,omitempty"`
	ReviewEpoch    int    `json:"review_epoch,omitempty"`
	ReviewState    string `json:"review_state,omitempty" enum:"pending,approved,changes_requested,needs_review"`

	ScheduledAt          string                       `json:"scheduled_at,omitempty"`
	ActualRunAt          string                       `json:"actual_run_at,omitempty"`
	HeldAt               string                       `json:"held_at,omitempty" doc:"When the post's time came while no plan was running (UTC). Nothing of it was sent; it goes out once it gets a new time."`
	FailureDismissedAt   string                       `json:"failure_dismissed_at,omitempty"`
	RandomDelayMinutes   int                          `json:"random_delay_minutes"`
	RandomDelayInherited bool                         `json:"random_delay_inherited"`
	Metadata             map[string]any               `json:"metadata"`
	CreatedAt            string                       `json:"created_at"`
	UpdatedAt            string                       `json:"updated_at"`
	Renditions           []RenditionResponse          `json:"renditions"`
	Segments             []PublicationSegmentResponse `json:"segments"`
	Media                []MediaSummary               `json:"media"`
	RepostOverride       repostservice.Override       `json:"repost_override"`
	// CollectionIDs lists every collection the post belongs to. Inherited ones
	// come from the post's media and change only with that media.
	CollectionIDs          []string `json:"collection_ids,omitempty" doc:"Collections this post belongs to, added directly or through its media. Omitted when there are none"`
	InheritedCollectionIDs []string `json:"inherited_collection_ids,omitempty" doc:"Collections this post belongs to through its media. Omitted when there are none"`
	// AccountsNotUpdated is only set in the answer to an edit.
	AccountsNotUpdated []AccountNotUpdated `json:"accounts_not_updated,omitempty" doc:"In the answer to an edit without renditions: the accounts that something in it did not reach, because they have their own version or the post is out there already. Send renditions to change an account's own version. In the answer to an edit with renditions: the accounts whose text of a removed segment came back without part_removed. Omitted when there are none"`
}

// Why an edit of the shared post did not reach an account.
const (
	NotUpdatedOwnVersion      = "own_version"
	NotUpdatedPublished       = "published"
	NotUpdatedPartlyPublished = "partly_published"
	NotUpdatedUnclear         = "unclear"
)

// What an edit of the shared post can change.
const (
	NotUpdatedText        = "text"
	NotUpdatedTitle       = "title"
	NotUpdatedDescription = "description"
	NotUpdatedLink        = "link"
	NotUpdatedMedia       = "media"
	NotUpdatedSettings    = "settings"
)

// NotUpdatedFields lists them in the order answers name them.
var NotUpdatedFields = []string{NotUpdatedText, NotUpdatedTitle, NotUpdatedDescription, NotUpdatedLink, NotUpdatedMedia, NotUpdatedSettings}

// What an account loses with a shared part whose text it keeps.
const (
	LostPoll     = "poll"
	LostLinkCard = "link_card"
)

// LostFields lists them in the order answers name them.
var LostFields = []string{LostPoll, LostLinkCard}

// AccountNotUpdated is an account of a post that kept what it had through an
// edit of the shared post.
type AccountNotUpdated struct {
	SocialAccountID string   `json:"social_account_id"`
	TargetKey       string   `json:"target_key,omitempty"`
	Platform        string   `json:"platform"`
	Username        string   `json:"username,omitempty" doc:"Provider username without the leading @"`
	Reason          string   `json:"reason" enum:"own_version,published,partly_published,unclear" doc:"own_version: the account has its own version of what changed. published: the post is out there. partly_published: the changed part of the thread is out there. unclear: it is not clear whether the post went out there"`
	Fields          []string `json:"fields" doc:"What the account did not take: text, title, description, link, media or settings"`
	Lost            []string `json:"lost,omitempty" doc:"What the account no longer sends although it kept its own text of a removed segment: poll or link_card. Both belonged to the shared segment"`
}

type PublicationSegmentResponse struct {
	ID          string                     `json:"id"`
	Position    int                        `json:"position"`
	Body        string                     `json:"body"`
	Title       string                     `json:"title"`
	Description string                     `json:"description"`
	URL         string                     `json:"url,omitempty"`
	Settings    PublicationSegmentSettings `json:"settings"`
	Media       []MediaSummary             `json:"media"`
}

type RenditionResponse struct {
	ID               string                    `json:"id"`
	PublicationID    string                    `json:"publication_id"`
	SocialAccountID  string                    `json:"social_account_id"`
	Account          *RenditionAccountIdentity `json:"account,omitempty" doc:"Bounded destination account identity resolved from stored account state; no provider I/O"`
	TargetKey        string                    `json:"target_key"`
	Platform         string                    `json:"platform"`
	Profile          string                    `json:"profile"`
	OutputProfile    string                    `json:"output_profile"`
	FormatLocked     bool                      `json:"format_locked"`
	ScheduleOverride string                    `json:"schedule_override,omitempty"`
	Body             string                    `json:"body"`
	Title            string                    `json:"title"`
	Description      string                    `json:"description"`
	Settings         map[string]interface{}    `json:"settings"`
	Status           string                    `json:"status"`
	ExternalID       string                    `json:"external_id,omitempty"`
	ExternalURL      string                    `json:"external_url,omitempty"`
	ErrorMessage     string                    `json:"error_message,omitempty"`
	ErrorKind        string                    `json:"error_kind,omitempty"`
	ErrorCode        string                    `json:"error_code,omitempty"`
	ErrorHTTPStatus  int                       `json:"error_http_status,omitempty"`
	ErrorRetryable   bool                      `json:"error_retryable"`
	ErrorRetryAt     string                    `json:"error_retry_at,omitempty"`
	ErrorAction      string                    `json:"error_action,omitempty"`
	// ReconnectWaitUntil is set while a planned destination waits.
	ReconnectWaitUntil string `json:"reconnect_wait_until,omitempty" doc:"Set while a planned post waits for this account to be reconnected. Once the account works again it goes out by itself, unless it is more than 24 hours late by then. It counts as failed at this time."`
	// LateAnswerUntil is set while its author is asked about a late one.
	LateAnswerUntil string                     `json:"late_answer_until,omitempty" doc:"Set when the account works again but the planned time is more than 24 hours ago, so PostCC does not send the post by itself. Retry this destination to send it now, give the post a new time, or cancel it. Without an answer it counts as failed at this time."`
	MissingExtras   []MissingExtraResponse     `json:"missing_extras,omitempty" doc:"What the platform did not take although the post is published there. Retrying the destination adds it and never sends the post again."`
	Delivery        *ProviderDeliveryResponse  `json:"delivery,omitempty"`
	Segments        []RenditionSegmentResponse `json:"segments"`
	Media           []MediaSummary             `json:"media"`
}

// MissingExtraResponse is a cover, caption file or playlist entry a platform
// did not take although it has the post.
type MissingExtraResponse struct {
	Extra  string `json:"extra" enum:"thumbnail,caption,playlist"`
	Reason string `json:"reason" enum:"busy,verify_phone,reconnect,permission,daily_quota,not_found,refused" doc:"Why it is missing"`
	Adding bool   `json:"adding" doc:"It is being added right now, or will be tried again without a person"`
	// WaitsUntil is set while the platform's daily quota for this instance is
	// nearly used up.
	WaitsUntil string `json:"waits_until,omitempty" doc:"Set while adding it waits for the platform's next day, because this instance used most of today's quota. It is added by itself after this time."`
}

// RenditionAccountIdentity is the bounded destination account identity
// projected into rendition reads from stored account state. The avatar URL is
// the live stored photo URL; reads never fetch provider content.
type RenditionAccountIdentity struct {
	Platform    string `json:"platform" doc:"Destination platform"`
	DisplayName string `json:"display_name" doc:"Account alias, @username, slug, or platform fallback"`
	Username    string `json:"username,omitempty" doc:"Provider username without the leading @, empty when the account has none"`
	AvatarURL   string `json:"avatar_url,omitempty" doc:"Stored account avatar URL, empty when the account has no photo"`
}

type ProviderDeliveryResponse struct {
	MediaFailure            *models.ProviderMediaFailure `json:"media_failure,omitempty"`
	TargetKey               string                       `json:"target_key"`
	State                   string                       `json:"state"`
	TerminalReason          string                       `json:"terminal_reason,omitempty"`
	CurrentAttemptID        string                       `json:"current_attempt_id"`
	CurrentAttemptNumber    int                          `json:"current_attempt_number"`
	CurrentAttemptCreatedAt string                       `json:"current_attempt_created_at"`
	ExternalID              string                       `json:"external_id,omitempty"`
	ExternalURL             string                       `json:"external_url,omitempty"`
	ErrorKind               string                       `json:"error_kind,omitempty" doc:"Safe normalized provider failure class"`
	ErrorCode               string                       `json:"error_code,omitempty" doc:"Safe normalized provider failure code"`
	ErrorHTTPStatus         int                          `json:"error_http_status,omitempty"`
	RecoveryAction          string                       `json:"recovery_action" enum:"none,retry,reconcile,manual_resolution"`
	LastReconciledAt        string                       `json:"last_reconciled_at,omitempty"`
	NextReconciliationAt    string                       `json:"next_reconciliation_at,omitempty"`
}

type RenditionActionOutcome struct {
	ID              string                    `json:"id"`
	SocialAccountID string                    `json:"social_account_id"`
	TargetKey       string                    `json:"target_key"`
	Platform        string                    `json:"platform"`
	Status          string                    `json:"status"`
	Delivery        *ProviderDeliveryResponse `json:"delivery,omitempty"`
}

type RenditionSegmentResponse struct {
	OutputMedia          []MediaSummary             `json:"output_media,omitempty" doc:"Ordered delivery media, including generated text cards. Use media for editing source attachments."`
	SourceOverrides      []RenditionSourceOverride  `json:"source_overrides,omitempty"`
	ID                   string                     `json:"id"`
	PublicationSegmentID string                     `json:"publication_segment_id"`
	PartRemoved          bool                       `json:"part_removed,omitempty" doc:"The account keeps this text although its segment is gone from the shared post. publication_segment_id then only says where the text stands"`
	Position             int                        `json:"position"`
	Body                 string                     `json:"body"`
	Title                string                     `json:"title"`
	Description          string                     `json:"description"`
	URL                  string                     `json:"url,omitempty"`
	BodyOverride         *string                    `json:"body_override,omitempty"`
	TitleOverride        *string                    `json:"title_override,omitempty"`
	DescriptionOverride  *string                    `json:"description_override,omitempty"`
	URLOverride          *string                    `json:"url_override,omitempty"`
	MediaInherited       bool                       `json:"media_inherited"`
	Settings             PublicationSegmentSettings `json:"settings"`
	Status               string                     `json:"status"`
	ExternalID           string                     `json:"external_id,omitempty"`
	ExternalURL          string                     `json:"external_url,omitempty"`
	ErrorMessage         string                     `json:"error_message,omitempty"`
	ErrorKind            string                     `json:"error_kind,omitempty"`
	ErrorCode            string                     `json:"error_code,omitempty"`
	ErrorHTTPStatus      int                        `json:"error_http_status,omitempty"`
	ErrorRetryable       bool                       `json:"error_retryable"`
	ErrorRetryAt         string                     `json:"error_retry_at,omitempty"`
	ErrorAction          string                     `json:"error_action,omitempty"`
	Media                []MediaSummary             `json:"media"`
}

type MediaSummary struct {
	ID                   string                 `json:"id"`
	MimeType             string                 `json:"mime_type"`
	Size                 int64                  `json:"size"`
	OriginalFilename     string                 `json:"original_filename"`
	Width                int                    `json:"width"`
	Height               int                    `json:"height"`
	DurationMS           int64                  `json:"duration_ms"`
	FrameRate            float64                `json:"frame_rate"`
	AspectRatio          string                 `json:"aspect_ratio"`
	DominantType         string                 `json:"dominant_type"`
	PosterThumbnailURL   string                 `json:"poster_thumbnail_url,omitempty"`
	AnalysisStatus       string                 `json:"analysis_status"`
	AnalysisError        string                 `json:"analysis_error,omitempty"`
	PublicURLReady       bool                   `json:"public_url_ready"`
	PublicURLCheckedAt   string                 `json:"public_url_checked_at,omitempty"`
	PublicURLStatus      int                    `json:"public_url_status"`
	PublicURLError       string                 `json:"public_url_error,omitempty"`
	URL                  string                 `json:"url"`
	Removed              bool                   `json:"removed,omitempty" doc:"The file is in the Trash, so its url does not open until it is restored."`
	Role                 string                 `json:"role,omitempty"`
	DisplayOrder         int                    `json:"display_order,omitempty"`
	AltText              string                 `json:"alt_text,omitempty"`
	ThumbnailTimestampMS int                    `json:"thumbnail_timestamp_ms,omitempty"`
	Settings             map[string]interface{} `json:"settings,omitempty"`
}

type PublicationLifecycleEventResponse struct {
	ID               string                           `json:"id"`
	WorkspaceID      string                           `json:"workspace_id"`
	PublicationID    string                           `json:"publication_id"`
	RenditionID      string                           `json:"rendition_id,omitempty"`
	Type             string                           `json:"type"`
	Status           string                           `json:"status"`
	Summary          string                           `json:"summary"`
	Actor            PublicationLifecycleActor        `json:"actor"`
	Platform         string                           `json:"platform,omitempty"`
	ChangedDomains   []string                         `json:"changed_domains,omitempty"`
	Revision         int                              `json:"revision,omitempty"`
	ScheduledAt      string                           `json:"scheduled_at,omitempty"`
	DestinationCount int                              `json:"destination_count,omitempty"`
	Destination      *PublicationLifecycleDestination `json:"destination,omitempty"`
	Delivery         *ProviderDeliveryResponse        `json:"delivery,omitempty"`
	Superseded       bool                             `json:"superseded"`
	Error            *PublicationLifecycleError       `json:"error,omitempty"`
	CreatedAt        string                           `json:"created_at"`
}

type PublicationLifecycleDestination struct {
	RenditionID     string `json:"rendition_id"`
	SocialAccountID string `json:"social_account_id"`
	TargetKey       string `json:"target_key"`
	Platform        string `json:"platform"`
	Label           string `json:"label"`
	AvatarURL       string `json:"avatar_url,omitempty" doc:"Stored account avatar URL, empty when the account has no photo"`
	Status          string `json:"status"`
}

type PublicationLifecycleActor struct {
	Kind   string `json:"kind" enum:"user,automation,system"`
	Name   string `json:"name,omitempty"`
	Origin string `json:"origin,omitempty"`
}

type PublicationLifecycleError struct {
	MediaFailure *models.ProviderMediaFailure `json:"media_failure,omitempty"`
	Message      string                       `json:"message,omitempty"`
	Kind         string                       `json:"kind,omitempty"`
	Code         string                       `json:"code,omitempty"`
	HTTPStatus   int                          `json:"http_status,omitempty"`
	Retryable    bool                         `json:"retryable"`
	Action       string                       `json:"action,omitempty"`
}

// Transport-neutral names keep adapters from defining the application vocabulary.
type CreateCommand = CreatePublicationBody
type UpdateCommand = PublicationUpdateBody
type ListQuery = ListPublicationsInput
type Publication = PublicationResponse
type Rendition = RenditionInput

// ListPage is one stable page of canonical Publications.
type ListPage struct {
	TotalCount   int
	Limit        int
	Offset       int
	NextOffset   int
	NextCursor   string
	HasMore      bool
	Publications []PublicationResponse
}

// EnqueueResult identifies the exact durable work and destination state accepted by a delivery command.
type EnqueueResult struct {
	JobID                   string
	Renditions              []RenditionActionOutcome
	ActivationID            string
	ActivationPublicationID string
	NewlyActivated          bool
}

// HistoryPage is one stable page of lifecycle evidence.
type HistoryPage struct {
	Events     []PublicationLifecycleEventResponse
	NextCursor string
	HasMore    bool
}

// Application is the cohesive Publication command and query boundary used by every canonical transport.
type Application interface {
	Create(context.Context, string, CreateCommand) (Publication, error)
	Get(context.Context, string, string) (Publication, error)
	List(context.Context, string, ListQuery) (ListPage, error)
	Update(context.Context, string, string, UpdateCommand) error
	Delete(context.Context, string, string, int) error
	ReplaceRenditions(context.Context, string, string, int, []Rendition) error
	Validate(context.Context, string, string) ([]capabilities.ValidationIssue, error)
	Schedule(context.Context, string, string, int, providerreadiness.ExecutionIntent) (EnqueueResult, error)
	PublishNow(context.Context, string, string, int, providerreadiness.ExecutionIntent) (EnqueueResult, error)
	Cancel(context.Context, string, string, int) error
	RetryRendition(context.Context, string, string, string, string) (string, error)
	RetryFailedRenditions(context.Context, string, string) (string, error)
	History(context.Context, string, string, int, string) (HistoryPage, error)
}
