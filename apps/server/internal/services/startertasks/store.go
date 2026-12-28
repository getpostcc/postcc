package startertasks

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/openpost/backend/internal/services/publishingrhythm"
	"github.com/openpost/backend/internal/services/usage"
	"github.com/uptrace/bun"
)

// ErrInvalidProfile means an answer is not one the sign-up questions offer.
var ErrInvalidProfile = errors.New("starter profile answer is not offered")

// Progress is an organization's starter tasks as seen from one Workspace.
type Progress struct {
	Tasks []Task
	// DraftID is the Workspace's latest draft with content, so the publish
	// task can open it; empty when there is none.
	DraftID string
	// Profile is what the organization said about itself after signing up.
	Profile Profile
}

// authored selects posts with something written or attached. A draft saved
// before anything was put in it, for example after a stray click, does not
// finish a task.
const authored = `
	SELECT p.id, p.workspace_id, p.status, p.updated_at
	FROM publications p
	JOIN workspaces w ON w.id = p.workspace_id
	WHERE w.organization_id = ? AND EXISTS (
		SELECT 1 FROM publication_segments s
		WHERE s.publication_id = p.id AND (
			btrim(s.body) <> '' OR btrim(s.title) <> '' OR s.settings_json -> 'poll' IS NOT NULL
			OR EXISTS (SELECT 1 FROM publication_segment_media sm WHERE sm.segment_id = s.id)
		)
	)`

// Load reads where the organization's tasks stand now. translation says
// whether this instance can translate copy.
func Load(ctx context.Context, db bun.IDB, workspace models.Workspace, plan entitlements.Plan, translation bool) (Progress, error) {
	organizationID := workspace.OrganizationID
	var stored models.StarterProfile
	profile := Profile{}
	switch err := db.NewSelect().Model(&stored).Where("organization_id = ?", organizationID).Scan(ctx); {
	case err == nil:
		profile = Profile{Answered: true, ContentKind: stored.ContentKind, TeamUse: stored.TeamUse}
	case !errors.Is(err, sql.ErrNoRows):
		return Progress{}, err
	}

	var draft, account, post, goal, platforms, translated, invited bool
	var draftID string
	delivered := []string{models.PublicationStatusScheduled, models.PublicationStatusPublishing, models.PublicationStatusPublished}
	err := db.NewRaw(`
		WITH authored AS (`+authored+`),
		accounts AS (
			SELECT a.platform FROM social_accounts a
			JOIN workspaces w ON w.id = a.workspace_id
			WHERE w.organization_id = ? AND a.is_active
		)
		SELECT
			EXISTS (SELECT 1 FROM authored),
			EXISTS (SELECT 1 FROM accounts),
			EXISTS (
				SELECT 1 FROM publications p JOIN workspaces w ON w.id = p.workspace_id
				WHERE w.organization_id = ? AND p.status IN (?)
			),
			EXISTS (
				SELECT 1 FROM workspace_weekly_goals g JOIN workspaces w ON w.id = g.workspace_id
				WHERE w.organization_id = ?
			),
			(SELECT count(DISTINCT platform) FROM accounts) >= 2,
			EXISTS (
				SELECT 1 FROM usage_counters u JOIN workspaces w ON w.id = u.workspace_id
				WHERE w.organization_id = ? AND u.metric = ? AND u.value > 0
			),
			EXISTS (
				SELECT 1 FROM workspace_invitations i JOIN workspaces w ON w.id = i.workspace_id
				WHERE w.organization_id = ? AND i.revoked_at IS NULL
			) OR EXISTS (
				SELECT 1 FROM workspace_members wm JOIN workspaces w ON w.id = wm.workspace_id
				WHERE w.organization_id = ? AND wm.status = ?
				GROUP BY wm.workspace_id HAVING count(*) >= 2
			),
			COALESCE((
				SELECT id FROM authored WHERE workspace_id = ? AND status = ?
				ORDER BY updated_at DESC, id LIMIT 1
			), '')`,
		organizationID, organizationID, organizationID, bun.List(delivered), organizationID,
		organizationID, string(usage.MetricPostTranslationsMonthly),
		organizationID, organizationID, models.WorkspaceMemberStatusActive,
		workspace.ID, models.PublicationStatusDraft,
	).Scan(ctx, &draft, &account, &post, &goal, &platforms, &translated, &invited, &draftID)
	if err != nil {
		return Progress{}, err
	}
	busy, err := publishingrhythm.HasBusyWeek(ctx, db, organizationID, busyWeekPosts)
	if err != nil {
		return Progress{}, err
	}

	var skippedKeys []string
	if err := db.NewSelect().Model((*models.StarterTaskSkip)(nil)).Column("task_key").
		Where("organization_id = ?", organizationID).Scan(ctx, &skippedKeys); err != nil {
		return Progress{}, err
	}
	done := map[string]bool{
		FirstDraft: draft, FirstAccount: account, InviteMember: invited, FirstPost: post,
		WeeklyGoal: goal, SecondLanguage: translated, SecondPlatform: platforms, ThreeInWeek: busy,
	}
	return Progress{
		Tasks: Evaluate(Scope{
			Translation: translation,
			Team:        profile.TeamUse == UseTeam && hasRoomForMembers(plan),
		}, done, keySet(skippedKeys)),
		DraftID: draftID,
		Profile: profile,
	}, nil
}

// hasRoomForMembers reports whether the plan is for more than one person.
func hasRoomForMembers(plan entitlements.Plan) bool {
	members, limited := plan.Limits[entitlements.LimitTeamMembers]
	return !limited || members > 1
}

// SaveProfile stores what the organization said about itself; empty answers
// record that the questions were skipped.
func SaveProfile(ctx context.Context, db bun.IDB, organizationID, userID string, profile Profile, now time.Time) error {
	if !ValidProfile(profile.ContentKind, profile.TeamUse) {
		return ErrInvalidProfile
	}
	row := models.StarterProfile{
		OrganizationID: organizationID, ContentKind: profile.ContentKind, TeamUse: profile.TeamUse,
		AnsweredBy: userID, CreatedAt: now, UpdatedAt: now,
	}
	_, err := db.NewInsert().Model(&row).
		On("CONFLICT (organization_id) DO UPDATE").
		Set("content_kind = EXCLUDED.content_kind, team_use = EXCLUDED.team_use, answered_by = EXCLUDED.answered_by, updated_at = EXCLUDED.updated_at").
		Exec(ctx)
	return err
}

func keySet(keys []string) map[string]bool {
	set := make(map[string]bool, len(keys))
	for _, key := range keys {
		set[key] = true
	}
	return set
}

// SetSkipped skips a task for the organization, or puts it back.
func SetSkipped(ctx context.Context, db bun.IDB, organizationID, key string, skipped bool, now time.Time) error {
	if !skipped {
		_, err := db.NewDelete().Model((*models.StarterTaskSkip)(nil)).
			Where("organization_id = ? AND task_key = ?", organizationID, key).Exec(ctx)
		return err
	}
	skip := models.StarterTaskSkip{OrganizationID: organizationID, TaskKey: key, CreatedAt: now}
	_, err := db.NewInsert().Model(&skip).On("CONFLICT DO NOTHING").Exec(ctx)
	return err
}
