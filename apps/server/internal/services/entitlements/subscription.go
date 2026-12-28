package entitlements

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/uptrace/bun"
)

type SubscriptionService struct {
	db       bun.IDB
	fallback Service
	// withoutPlan is what an organization without a running plan can use. Nil
	// refuses such an organization everything instead.
	withoutPlan map[LimitKey]int64
}

func NewSubscriptionService(db *bun.DB, fallback Service) *SubscriptionService {
	return &SubscriptionService{db: db, fallback: fallback}
}

type subscriptionSnapshot struct {
	Limits map[LimitKey]int64 `json:"limits"`
}

func (s *SubscriptionService) Check(ctx context.Context, req Request) (Decision, error) {
	organizationID, err := s.resolveOrganizationID(ctx, req)
	if err != nil {
		return Decision{}, err
	}
	if strings.TrimSpace(req.WorkspaceID) == "" && organizationID == "" {
		return s.checkUnscoped(ctx, req)
	}
	if req.Amount <= 0 {
		return Decision{Allowed: false, Current: req.Current, Amount: req.Amount}, fmt.Errorf("entitlement check amount must be positive")
	}

	plan, err := s.plan(ctx, req, organizationID)
	if err != nil {
		return Decision{}, err
	}
	if plan.SubscriptionRequired {
		return Decision{
			Allowed: false,
			Current: req.Current,
			Amount:  req.Amount,
			Reason:  "active subscription required",
		}, nil
	}
	decision, err := NewStaticService(PlanSnapshot{PlanID: plan.ID, Limits: plan.Limits}).Check(ctx, req)
	if plan.None && !decision.Allowed && err == nil {
		decision.Reason = LimitReasonWithoutPlan(req.Limit, decision.Limit)
	}
	return decision, err
}

// plan resolves the limits that apply to the request's organization: those of
// its running plan, whoever collects the payment for it, else what is allowed
// without one.
func (s *SubscriptionService) plan(ctx context.Context, req Request, organizationID string) (Plan, error) {
	sub, err := s.loadSubscription(ctx, organizationID, strings.TrimSpace(req.WorkspaceID))
	if err == nil && sub == nil && strings.TrimSpace(req.UserID) != "" && s.userOwnsWorkspaceOrganization(ctx, strings.TrimSpace(req.UserID), strings.TrimSpace(req.WorkspaceID)) {
		sub, err = s.loadRunningUserPlan(ctx, strings.TrimSpace(req.UserID))
	}
	if err != nil {
		return Plan{}, fmt.Errorf("loading subscription: %w", err)
	}
	if sub == nil || !sub.Runs {
		if s.withoutPlan != nil {
			return Plan{ID: noPlanID, Limits: maps.Clone(s.withoutPlan), None: true}, nil
		}
		return Plan{SubscriptionRequired: true}, nil
	}
	snapshot, err := parseSubscriptionSnapshot(sub.EntitlementSnapshot)
	if err != nil {
		return Plan{}, err
	}
	return Plan{ID: sub.PlanID, Limits: snapshot.Limits}, nil
}

// DescribePlan names the plan and limits that apply to a Workspace now.
func (s *SubscriptionService) DescribePlan(ctx context.Context, req Request) (Plan, error) {
	organizationID, err := s.resolveOrganizationID(ctx, req)
	if err != nil {
		return Plan{}, err
	}
	return s.plan(ctx, req, organizationID)
}

func (s *SubscriptionService) userOwnsWorkspaceOrganization(ctx context.Context, userID, workspaceID string) bool {
	if userID == "" || workspaceID == "" {
		return false
	}
	owned, err := s.db.NewSelect().
		TableExpr("workspaces AS w").
		Join("JOIN organizations AS o ON o.id = w.organization_id").
		Where("w.id = ?", workspaceID).
		Where("o.created_by = ?", userID).
		Exists(ctx)
	return err == nil && owned
}

func (s *SubscriptionService) loadRunningUserPlan(ctx context.Context, userID string) (*StoredPlan, error) {
	now := time.Now()
	return loadPlan(ctx, s.db, now, func(query *bun.SelectQuery) *bun.SelectQuery {
		return query.
			Join("JOIN organization_members AS om ON om.organization_id = billing_subscription.organization_id").
			Join("JOIN organizations AS o ON o.id = billing_subscription.organization_id").
			Where("om.user_id = ?", userID).
			Where("o.created_by = ?", userID).
			Where("om.role IN (?)", bun.List([]string{models.OrganizationRoleOwner, models.OrganizationRoleAdmin})).
			Where("?", RunningPlan("billing_subscription", now)).
			OrderExpr("billing_subscription.updated_at DESC")
	})
}

func (s *SubscriptionService) resolveOrganizationID(ctx context.Context, req Request) (string, error) {
	organizationID := strings.TrimSpace(req.OrganizationID)
	if organizationID != "" || strings.TrimSpace(req.WorkspaceID) == "" {
		return organizationID, nil
	}
	return s.organizationForWorkspace(ctx, strings.TrimSpace(req.WorkspaceID))
}

func (s *SubscriptionService) checkUnscoped(ctx context.Context, req Request) (Decision, error) {
	if req.Limit == LimitWorkspaces && strings.TrimSpace(req.UserID) != "" {
		decision, found, err := s.checkUserWorkspaceLimit(ctx, req)
		if err != nil {
			return Decision{}, err
		}
		if found {
			return decision, nil
		}
	}
	if s.fallback != nil {
		return s.fallback.Check(ctx, req)
	}
	return Decision{Allowed: false, Current: req.Current, Amount: req.Amount}, fmt.Errorf("workspace id is required")
}

func (s *SubscriptionService) loadSubscription(ctx context.Context, organizationID, workspaceID string) (*StoredPlan, error) {
	now := time.Now()
	sub, err := LoadPlan(ctx, s.db, organizationID, now)
	if err != nil || sub != nil || workspaceID == "" {
		return sub, err
	}
	return loadPlan(ctx, s.db, now, func(query *bun.SelectQuery) *bun.SelectQuery {
		return query.
			Where("billing_subscription.workspace_id = ?", workspaceID).
			Where("(billing_subscription.organization_id = '' OR billing_subscription.organization_id = ?)", organizationID)
	})
}

func (s *SubscriptionService) organizationForWorkspace(ctx context.Context, workspaceID string) (string, error) {
	var workspace models.Workspace
	err := s.db.NewSelect().
		Model(&workspace).
		Column("id", "organization_id").
		Where("id = ?", workspaceID).
		Scan(ctx)
	if err == sql.ErrNoRows {
		return "org_" + workspaceID, nil
	}
	if err != nil {
		return "", fmt.Errorf("loading workspace organization: %w", err)
	}
	if strings.TrimSpace(workspace.OrganizationID) != "" {
		return strings.TrimSpace(workspace.OrganizationID), nil
	}
	return "org_" + workspaceID, nil
}

func (s *SubscriptionService) checkUserWorkspaceLimit(ctx context.Context, req Request) (Decision, bool, error) {
	now := time.Now()
	var subscriptions []models.BillingSubscription
	query := s.db.NewSelect().
		Model(&subscriptions).
		ModelTableExpr("billing_subscriptions AS bs").
		ColumnExpr("bs.*").
		Join("JOIN organization_members AS om ON om.organization_id = bs.organization_id").
		Where("om.user_id = ?", req.UserID).
		Where("?", RunningPlan("bs", now))
	err := query.Scan(ctx)
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "organization_members") {
		err = s.db.NewSelect().
			Model(&subscriptions).
			ModelTableExpr("billing_subscriptions AS bs").
			ColumnExpr("bs.*").
			Join("JOIN workspace_members AS wm ON wm.workspace_id = bs.workspace_id").
			Where("wm.user_id = ? AND wm.status = ?", req.UserID, models.WorkspaceMemberStatusActive).
			Where("?", RunningPlan("bs", now)).
			Scan(ctx)
	}
	if err != nil {
		return Decision{}, false, fmt.Errorf("loading user subscriptions: %w", err)
	}

	var maxLimit int64
	foundLimit := false
	for _, sub := range subscriptions {
		snapshot, err := parseSubscriptionSnapshot(sub.EntitlementSnapshot)
		if err != nil {
			return Decision{}, false, err
		}
		limit, ok := snapshot.Limits[LimitWorkspaces]
		if !ok {
			continue
		}
		if !foundLimit || limit > maxLimit {
			maxLimit = limit
			foundLimit = true
		}
	}
	if !foundLimit {
		return Decision{}, false, nil
	}

	static := NewStaticService(PlanSnapshot{
		PlanID: "user-subscription",
		Limits: map[LimitKey]int64{
			LimitWorkspaces: maxLimit,
		},
	})
	decision, err := static.Check(ctx, req)
	return decision, true, err
}

func parseSubscriptionSnapshot(raw string) (subscriptionSnapshot, error) {
	if strings.TrimSpace(raw) == "" {
		return subscriptionSnapshot{Limits: map[LimitKey]int64{}}, nil
	}
	var decoded struct {
		Limits map[string]any `json:"limits"`
	}
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		return subscriptionSnapshot{}, fmt.Errorf("invalid entitlement snapshot: %w", err)
	}
	limits := make(map[LimitKey]int64, len(decoded.Limits))
	for key, value := range decoded.Limits {
		amount, ok := limitValueAsInt64(value)
		if !ok {
			return subscriptionSnapshot{}, fmt.Errorf("invalid limit value for %s", key)
		}
		limits[LimitKey(key)] = amount
	}
	return subscriptionSnapshot{Limits: limits}, nil
}

func limitValueAsInt64(value any) (int64, bool) {
	switch typed := value.(type) {
	case float64:
		return int64(typed), typed >= 0 && typed == float64(int64(typed))
	case int64:
		return typed, typed >= 0
	case int:
		return int64(typed), typed >= 0
	case json.Number:
		parsed, err := typed.Int64()
		return parsed, err == nil && parsed >= 0
	default:
		return 0, false
	}
}

// CheckWithDB evaluates stored entitlements through the mutation's transaction.
// Static policies have no database state and retain their ordinary Check path.
func CheckWithDB(ctx context.Context, service Service, db bun.IDB, req Request) (Decision, error) {
	if subscription, ok := service.(*SubscriptionService); ok {
		bound := *subscription
		bound.db = db
		return bound.Check(ctx, req)
	}
	return service.Check(ctx, req)
}

// DescribeWithDB names the plan that applies to a Workspace, read through the
// mutation's transaction. A service that cannot say describes no plan.
func DescribeWithDB(ctx context.Context, service Service, db bun.IDB, workspaceID string) (Plan, error) {
	if subscription, ok := service.(*SubscriptionService); ok {
		bound := *subscription
		bound.db = db
		return bound.DescribePlan(ctx, Request{WorkspaceID: workspaceID})
	}
	if describer, ok := service.(PlanDescriber); ok {
		return describer.DescribePlan(ctx, Request{WorkspaceID: workspaceID})
	}
	return Plan{}, nil
}

// RequiresTransactionalAdmission reports whether quota checks for service are
// backed by mutable stored state and must therefore run inside a locked
// workspace transaction rather than an unlocked preflight shortcut.
func RequiresTransactionalAdmission(service Service) bool {
	_, stored := service.(*SubscriptionService)
	return stored
}
