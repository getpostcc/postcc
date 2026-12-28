package entitlements

import (
	"context"
	"fmt"
	"maps"
)

type LimitKey string

const (
	LimitWorkspaces            LimitKey = "workspaces"
	LimitSocialAccounts        LimitKey = "social_accounts"
	LimitScheduledPostsMonthly LimitKey = "scheduled_posts_monthly"
	LimitPublishedPostsMonthly LimitKey = "published_posts_monthly"
	// LimitXPostsMonthly counts the posts without a link that went to X in a
	// month, one for each entry of a thread. X charges for every one of them.
	LimitXPostsMonthly LimitKey = "x_posts_monthly"
	// LimitAIActionsMonthly counts successful AI writing actions in a month:
	// translating, shortening, building or suggesting post copy.
	LimitAIActionsMonthly          LimitKey = "ai_actions_monthly"
	LimitMediaBytesStored          LimitKey = "media_bytes_stored"
	LimitMediaBytesUploadedMonthly LimitKey = "media_bytes_uploaded_monthly"
	LimitProviderWriteCallsMonthly LimitKey = "provider_write_calls_monthly"
	LimitTeamMembers               LimitKey = "team_members"
	// LimitPlatformX says whether accounts on X are part of the plan: a plan
	// that sets it to zero leaves X out. X charges for every post.
	LimitPlatformX              LimitKey = "platform_x"
	LimitFeatureMessaging       LimitKey = "feature_messaging"
	LimitFeatureEngagement      LimitKey = "feature_engagement"
	LimitTrackedLinksMonthly    LimitKey = "tracked_links_monthly"
	LimitFeatureAnalytics       LimitKey = "feature_analytics"
	LimitFeatureGrow            LimitKey = "feature_grow"
	LimitFeatureEditorAssistant LimitKey = "feature_editor_assistant"
)

type Request struct {
	OrganizationID string
	WorkspaceID    string
	UserID         string
	Limit          LimitKey
	Current        int64
	Amount         int64
}

type Decision struct {
	Allowed   bool
	Unlimited bool
	Limit     int64
	Current   int64
	Amount    int64
	Reason    string
}

type Service interface {
	Check(context.Context, Request) (Decision, error)
}

type PlanSnapshot struct {
	PlanID string
	Limits map[LimitKey]int64
}

// Plan is the set of limits that applies to a Workspace now.
type Plan struct {
	ID string
	// Limits holds the finite limits. A key that is missing is unlimited.
	Limits map[LimitKey]int64
	// None means no plan runs. Accounts are connected and posts prepared within
	// Limits, and nothing goes out: see MayPublish.
	None bool
	// SubscriptionRequired means nothing is allowed until a subscription is active.
	SubscriptionRequired bool
}

// PlanDescriber is a Service that can say which plan its decisions come from.
type PlanDescriber interface {
	DescribePlan(context.Context, Request) (Plan, error)
}

type StaticService struct {
	snapshot PlanSnapshot
}

func NewSelfHostedService() *StaticService {
	return NewStaticService(PlanSnapshot{PlanID: "selfhost"})
}

func NewCloudBootstrapService() *StaticService {
	return NewStaticService(PlanSnapshot{
		PlanID: "cloud-bootstrap",
		Limits: map[LimitKey]int64{
			LimitWorkspaces:                1,
			LimitSocialAccounts:            0,
			LimitScheduledPostsMonthly:     0,
			LimitPublishedPostsMonthly:     0,
			LimitMediaBytesStored:          0,
			LimitMediaBytesUploadedMonthly: 0,
			LimitProviderWriteCallsMonthly: 0,
			LimitTeamMembers:               0,
			LimitTrackedLinksMonthly:       0,
			LimitFeatureEditorAssistant:    0,
		},
	})
}

func NewStaticService(snapshot PlanSnapshot) *StaticService {
	return &StaticService{snapshot: snapshot}
}

// DescribePlan returns the fixed plan, whatever the Workspace.
func (s *StaticService) DescribePlan(context.Context, Request) (Plan, error) {
	return Plan{ID: s.snapshot.PlanID, Limits: maps.Clone(s.snapshot.Limits)}, nil
}

func (s *StaticService) Check(_ context.Context, req Request) (Decision, error) {
	decision := Decision{
		Allowed: true,
		Current: req.Current,
		Amount:  req.Amount,
	}

	if req.Amount <= 0 {
		decision.Allowed = false
		return decision, fmt.Errorf("entitlement check amount must be positive")
	}

	limit, ok := s.snapshot.Limits[req.Limit]
	if !ok {
		decision.Unlimited = true
		return decision, nil
	}

	decision.Limit = limit
	if req.Current+req.Amount > limit {
		decision.Allowed = false
		decision.Reason = LimitReason(req.Limit, limit)
	}
	return decision, nil
}
