package startertasks

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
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
	// Rewards says whether days and rewards apply: the organization is on the free plan.
	Rewards bool
	// Day is the day of the organization's life, counted from 1 in the
	// Workspace's time zone.
	Day   int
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
func Load(ctx context.Context, db bun.IDB, workspace models.Workspace, plan entitlements.Plan, translation bool, now time.Time) (Progress, error) {
	organizationID := workspace.OrganizationID
	var organization models.Organization
	if err := db.NewSelect().Model(&organization).Where("id = ?", organizationID).Scan(ctx); err != nil {
		return Progress{}, err
	}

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

	var skippedKeys, rewardedKeys []string
	if err := db.NewSelect().Model((*models.StarterTaskSkip)(nil)).Column("task_key").
		Where("organization_id = ?", organizationID).Scan(ctx, &skippedKeys); err != nil {
		return Progress{}, err
	}
	if err := db.NewSelect().Model((*models.AllowanceGrant)(nil)).ColumnExpr("DISTINCT source_key").
		Where("organization_id = ? AND source = ?", organizationID, models.AllowanceGrantSourceTask).
		Scan(ctx, &rewardedKeys); err != nil {
		return Progress{}, err
	}

	loc := publishingrhythm.Location(workspace)
	day := int(publishingrhythm.Day(now, loc).Sub(publishingrhythm.Day(organization.CreatedAt, loc)).Hours()/24) + 1
	done := map[string]bool{
		FirstDraft: draft, FirstAccount: account, InviteMember: invited, FirstPost: post,
		WeeklyGoal: goal, SecondLanguage: translated, SecondPlatform: platforms, ThreeInWeek: busy,
	}
	scope := Scope{Rewards: plan.Free, Translation: translation, Team: profile.TeamUse == UseTeam}
	return Progress{
		Rewards: plan.Free,
		Day:     max(day, 1),
		Tasks:   Evaluate(day, scope, done, keySet(skippedKeys), keySet(rewardedKeys)),
		DraftID: draftID,
		Profile: profile,
	}, nil
}

// SaveProfile stores what the organization said about itself; empty answers
// record that the questions were skipped. A team on the free plan gets the
// seat its invite task needs at once, because nobody can be invited without
// one. The seat is granted once and stays when the answer changes later.
func SaveProfile(ctx context.Context, db *bun.DB, organizationID, userID string, profile Profile, plan entitlements.Plan, now time.Time) error {
	if !ValidProfile(profile.ContentKind, profile.TeamUse) {
		return ErrInvalidProfile
	}
	return db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		row := models.StarterProfile{
			OrganizationID: organizationID, ContentKind: profile.ContentKind, TeamUse: profile.TeamUse,
			AnsweredBy: userID, CreatedAt: now, UpdatedAt: now,
		}
		if _, err := tx.NewInsert().Model(&row).
			On("CONFLICT (organization_id) DO UPDATE").
			Set("content_kind = EXCLUDED.content_kind, team_use = EXCLUDED.team_use, answered_by = EXCLUDED.answered_by, updated_at = EXCLUDED.updated_at").
			Exec(ctx); err != nil {
			return err
		}
		if profile.TeamUse != UseTeam || !plan.Free {
			return nil
		}
		for _, definition := range definitions {
			if !definition.Prepaid {
				continue
			}
			if _, limited := plan.Limits[definition.Reward.Limit]; !limited {
				continue
			}
			grant := models.AllowanceGrant{
				ID: uuid.NewString(), OrganizationID: organizationID,
				LimitKey: string(definition.Reward.Limit), Amount: definition.Reward.Amount,
				Source: models.AllowanceGrantSourceTask, SourceKey: definition.Key,
				CreatedBy: userID, CreatedAt: now,
			}
			if _, err := tx.NewInsert().Model(&grant).On("CONFLICT DO NOTHING").Exec(ctx); err != nil {
				return err
			}
		}
		return nil
	})
}

func keySet(keys []string) map[string]bool {
	set := make(map[string]bool, len(keys))
	for _, key := range keys {
		set[key] = true
	}
	return set
}

// Claim pays every reward that is pending and returns the keys of the tasks
// it paid. plan is the organization's plan as it stands before the call. The
// unique index on grants makes a reward impossible to pay twice, so two calls
// at once pay once.
func Claim(ctx context.Context, db *bun.DB, organizationID, userID string, tasks []Task, plan entitlements.Plan, now time.Time) ([]string, error) {
	var paid []string
	err := db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		paid = paid[:0]
		for _, task := range tasks {
			if !task.RewardPending || !rewardApplies(task.Reward, plan) {
				continue
			}
			grant := models.AllowanceGrant{
				ID: uuid.NewString(), OrganizationID: organizationID,
				LimitKey: string(task.Reward.Limit), Amount: task.Reward.Amount,
				Source: models.AllowanceGrantSourceTask, SourceKey: task.Key,
				CreatedBy: userID, CreatedAt: now,
			}
			result, err := tx.NewInsert().Model(&grant).On("CONFLICT DO NOTHING").Exec(ctx)
			if err != nil {
				return err
			}
			inserted, err := result.RowsAffected()
			if err != nil {
				return err
			}
			if inserted > 0 {
				paid = append(paid, task.Key)
			}
		}
		return nil
	})
	return paid, err
}

// rewardApplies reports whether the plan sets the limit a reward raises. A
// limit that a trial has lifted for now still counts: the reward is there
// when the trial ends.
func rewardApplies(reward Reward, plan entitlements.Plan) bool {
	if reward.Amount <= 0 {
		return false
	}
	_, limited := plan.Limits[reward.Limit]
	return limited || plan.Lifted[reward.Limit]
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
