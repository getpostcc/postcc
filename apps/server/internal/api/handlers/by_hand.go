package handlers

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/byhand"
	"github.com/openpost/backend/internal/services/postingplans"
	"github.com/uptrace/bun"
)

// byHandProblem turns the refusal of a platform left to people into the answer
// every way in gives. Any other error, nil included, stays as it is.
func byHandProblem(err error) error {
	if !errors.Is(err, byhand.ErrWithheld) {
		return err
	}
	return newProblem(http.StatusForbidden, problemPersonOnlyPlatform, err.Error())
}

func byHandUnverified() error {
	return newProblem(http.StatusInternalServerError, problemAccountGrantsUnverified, "failed to check which accounts this request may reach")
}

// accountsWithinReach leaves out the accounts of platforms left to people, and
// reports whether the request is held to such a limit at all.
func accountsWithinReach(ctx context.Context, db bun.IDB, accountIDs []string) (within []string, limited bool, err error) {
	withheld := byhand.Withheld(ctx)
	if len(withheld) == 0 || len(accountIDs) == 0 {
		return accountIDs, len(withheld) > 0, nil
	}
	var kept []string
	if err := db.NewSelect().Model((*models.SocialAccount)(nil)).Column("id").
		Where("id IN (?) AND platform IN (?)", bun.List(accountIDs), bun.List(withheld)).
		Scan(ctx, &kept); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, true, byHandUnverified()
	}
	within = make([]string, 0, len(accountIDs))
	for _, id := range accountIDs {
		if !slices.Contains(kept, id) {
			within = append(within, id)
		}
	}
	return within, true, nil
}

// requireAccountsWithinReach refuses a request that names an account of a
// platform left to people.
func requireAccountsWithinReach(ctx context.Context, db bun.IDB, accountIDs []string) error {
	withheld := byhand.Withheld(ctx)
	if len(withheld) == 0 || len(accountIDs) == 0 {
		return nil
	}
	return requireNoneWithheld(ctx, db.NewSelect().Model((*models.SocialAccount)(nil)).Column("platform").
		Where("id IN (?) AND platform IN (?)", bun.List(accountIDs), bun.List(withheld)))
}

// requirePublicationWithinReach refuses to act on a post that also goes to a
// platform left to people.
func requirePublicationWithinReach(ctx context.Context, db bun.IDB, publicationID string) error {
	withheld := byhand.Withheld(ctx)
	if len(withheld) == 0 {
		return nil
	}
	return requireNoneWithheld(ctx, db.NewSelect().Model((*models.Rendition)(nil)).Column("platform").
		Where("publication_id = ? AND platform IN (?)", publicationID, bun.List(withheld)))
}

func requireNoneWithheld(ctx context.Context, found *bun.SelectQuery) error {
	var name string
	switch err := found.Limit(1).Scan(ctx, &name); {
	case errors.Is(err, sql.ErrNoRows):
		return nil
	case err != nil:
		return byHandUnverified()
	}
	return byHandProblem(byhand.Refusal(name))
}

// historyWithinReach leaves out what happened on a platform left to people.
func historyWithinReach(ctx context.Context, events *bun.SelectQuery) *bun.SelectQuery {
	withheld := byhand.Withheld(ctx)
	if len(withheld) == 0 {
		return events
	}
	return events.Where(`NOT EXISTS (SELECT 1 FROM renditions AS by_hand
		WHERE by_hand.id = publication_lifecycle_event.rendition_id AND by_hand.platform IN (?))`, bun.List(withheld))
}

// mcpReadsPosts are the operations that may name a post which also goes to a
// platform left to people. Their answers leave that platform out.
var mcpReadsPosts = []string{
	mcpToolGetPub, mcpToolPostMetrics, mcpToolPubEvents, mcpToolDashboardLink,
	mcpToolInboxList, mcpToolInboxRead, mcpToolLinkList, mcpToolLinkReport,
	mcpToolLinkCreate, mcpToolLinkUpdate, mcpToolGetScratchpad, mcpToolWritingContext,
}

// requireMCPCallWithinReach refuses a tool call that names a platform left to
// people, or an account, post, variant, comment or inbox item on one. One check
// in front of every tool also covers the tools added later.
func (h *MCPHandler) requireMCPCallWithinReach(ctx context.Context, userID, operation string, args map[string]any) *mcpError {
	withheld := byhand.Withheld(ctx)
	if len(withheld) == 0 || operation == mcpToolSearchDocs {
		return nil
	}
	named := mcpNamedTargets{}
	named.collect("", args)
	for _, name := range named.platforms {
		if err := byHandProblem(byhand.Require(ctx, name)); err != nil {
			return mcpErrorFromProblem(err)
		}
	}
	if len(named.ids) == 0 {
		return nil
	}
	ids, platforms := bun.List(named.ids), bun.List(withheld)
	checks := []*bun.SelectQuery{
		h.db.NewSelect().Model((*models.SocialAccount)(nil)).Column("platform", "workspace_id").
			Where("id IN (?) AND platform IN (?)", ids, platforms),
		h.db.NewSelect().Model((*models.EngagementItem)(nil)).Column("platform", "workspace_id").
			Where("id IN (?) AND platform IN (?)", ids, platforms),
		h.db.NewSelect().Model((*models.Rendition)(nil)).ColumnExpr("rendition.platform, publication.workspace_id").
			Join("JOIN publications AS publication ON publication.id = rendition.publication_id").
			Where("rendition.id IN (?) AND rendition.platform IN (?)", ids, platforms),
	}
	if !slices.Contains(mcpReadsPosts, operation) {
		checks = append(checks, h.db.NewSelect().Model((*models.Rendition)(nil)).ColumnExpr("rendition.platform, publication.workspace_id").
			Join("JOIN publications AS publication ON publication.id = rendition.publication_id").
			Where("publication.id IN (?) AND rendition.platform IN (?)", ids, platforms))
	}
	for _, check := range checks {
		var name, workspaceID string
		switch err := check.Limit(1).Scan(ctx, &name, &workspaceID); {
		case errors.Is(err, sql.ErrNoRows):
			continue
		case err != nil:
			return mcpErrorFromProblem(byHandUnverified())
		}
		// Say nothing about what the user cannot see: the tool answers that.
		if h.ensureWorkspaceAccess(ctx, userID, workspaceID) != nil {
			return nil
		}
		return mcpErrorFromProblem(byHandProblem(byhand.Refusal(name)))
	}
	return nil
}

// mcpNamedTargets gathers what the arguments of a tool call point at.
type mcpNamedTargets struct {
	ids       []string
	platforms []string
}

func (named *mcpNamedTargets) collect(key string, value any) {
	switch value := value.(type) {
	case map[string]any:
		for name, item := range value {
			named.collect(name, item)
		}
	case []any:
		for _, item := range value {
			named.collect(key, item)
		}
	case []string:
		for _, item := range value {
			named.collect(key, item)
		}
	case string:
		if value = strings.TrimSpace(value); value != "" {
			named.add(key, value)
		}
	}
}

func (named *mcpNamedTargets) add(key, value string) {
	switch key {
	case "platform", "provider", "platforms", "providers":
		named.platforms = append(named.platforms, value)
	case "comment_id":
		if ref, err := decodeCommentReference(value); err == nil {
			named.ids = append(named.ids, ref.RenditionID)
		}
	default:
		if key == "id" || key == "ids" || strings.HasSuffix(key, "_id") || strings.HasSuffix(key, "_ids") {
			named.ids = append(named.ids, value)
		}
	}
}

// planWithinReach leaves out the times a plan keeps for accounts the request
// may not reach, and returns them apart.
func planWithinReach(ctx context.Context, db bun.IDB, plan postingplans.Plan) (postingplans.Plan, []postingplans.TimeInput, error) {
	var accountIDs []string
	for _, at := range plan.Times {
		if at.AccountID != "" {
			accountIDs = append(accountIDs, at.AccountID)
		}
	}
	within, limited, err := accountsWithinReach(ctx, db, accountIDs)
	if err != nil || !limited {
		return plan, nil, err
	}
	var kept []postingplans.TimeInput
	times := make([]postingplans.Time, 0, len(plan.Times))
	for _, at := range plan.Times {
		if at.AccountID == "" || slices.Contains(within, at.AccountID) {
			times = append(times, at)
			continue
		}
		kept = append(kept, postingplans.TimeInput{Days: []int{at.Day}, Hour: at.Hour, Minute: at.Minute, AccountID: at.AccountID, Label: at.Label})
	}
	plan.Times = times
	return plan, kept, nil
}

func plansWithinReach(ctx context.Context, db bun.IDB, plans []postingplans.Plan) ([]postingplans.Plan, error) {
	for i := range plans {
		plan, _, err := planWithinReach(ctx, db, plans[i])
		if err != nil {
			return nil, err
		}
		plans[i] = plan
	}
	return plans, nil
}

// keepPlanTimesOutOfReach carries the times a request could not see into the
// list that replaces the plan's times, so that saving does not drop them.
func keepPlanTimesOutOfReach(ctx context.Context, db bun.IDB, workspaceID string, save *postingplans.SaveInput) error {
	if save.Times == nil || len(byhand.Withheld(ctx)) == 0 {
		return nil
	}
	var accountIDs []string
	for _, at := range *save.Times {
		if at.AccountID != "" {
			accountIDs = append(accountIDs, at.AccountID)
		}
	}
	if err := requireAccountsWithinReach(ctx, db, accountIDs); err != nil {
		return err
	}
	if save.PlanID == "" {
		return nil
	}
	current, err := postingplans.Get(ctx, db, workspaceID, save.PlanID)
	if err != nil {
		return postingPlanError(err)
	}
	_, kept, err := planWithinReach(ctx, db, current)
	if err != nil {
		return err
	}
	times := append(slices.Clone(*save.Times), kept...)
	save.Times = &times
	return nil
}
