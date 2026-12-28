package notifications

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/organizationguard"
	"github.com/openpost/backend/internal/userlanguage"
	"github.com/uptrace/bun"
)

// What people hear about their plan, by email and in the app: that a trial is
// about to cost money, that a payment failed, that a plan has ended and posts
// wait. These are about money, so they cannot be turned off, and each is told
// once. They go to the people who can do something about it, in their own
// language.

// PlanNoticeKind says what happened to a plan.
type PlanNoticeKind string

const (
	PlanNoticeTrialEnding PlanNoticeKind = "trial_ending"
	// PlanNoticeRenewalFailed: publishing goes on for a while.
	PlanNoticeRenewalFailed PlanNoticeKind = "renewal_failed"
	// PlanNoticePaymentFailed: nothing goes out until the payment is made.
	PlanNoticePaymentFailed PlanNoticeKind = "payment_failed"
	PlanNoticeEnded         PlanNoticeKind = "plan_ended"
)

// PlanNoticeFacts is what a notice about a plan says.
type PlanNoticeFacts struct {
	OrganizationID string
	Kind           PlanNoticeKind
	// Period tells this occasion from the next one of its kind.
	Period string
	// PlanName, Amount, ChargeAt and Yearly describe the first payment of a
	// trial. Amount is written out with its currency and includes tax.
	PlanName string
	Amount   string
	ChargeAt time.Time
	Yearly   bool
	// GraceEndsAt is until when publishing goes on after a renewal failed.
	GraceEndsAt time.Time
	// WaitingPosts are the scheduled posts that wait for a plan.
	WaitingPosts int64
}

// TellAboutPlan sends a notice to the people who manage the organization's
// plan, once.
func (s *Service) TellAboutPlan(ctx context.Context, facts PlanNoticeFacts) error {
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		// The notifications take the Organization's lock, so it comes before the
		// marker, as everywhere else.
		if err := organizationguard.LockOrganization(ctx, tx, facts.OrganizationID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return err
		}
		result, err := tx.NewInsert().Model(&models.PlanNotice{
			OrganizationID: facts.OrganizationID, Kind: string(facts.Kind), Period: facts.Period, CreatedAt: s.now().UTC(),
		}).On("CONFLICT DO NOTHING").Exec(ctx)
		if err != nil {
			return err
		}
		if inserted, err := result.RowsAffected(); err != nil || inserted == 0 {
			return err
		}
		var home models.Workspace
		if err := tx.NewSelect().Model(&home).Column("id", "timezone").
			Where("organization_id = ?", facts.OrganizationID).OrderExpr("created_at ASC, id ASC").Limit(1).Scan(ctx); err != nil {
			return fmt.Errorf("loading the organization's first Workspace: %w", err)
		}
		zone, err := time.LoadLocation(home.Timezone)
		if err != nil {
			zone = time.UTC
		}
		facts.ChargeAt, facts.GraceEndsAt = facts.ChargeAt.In(zone), facts.GraceEndsAt.In(zone)
		var managers []string
		if err := tx.NewSelect().Model((*models.OrganizationMember)(nil)).Column("user_id").
			Where("organization_id = ?", facts.OrganizationID).
			Where("role IN (?)", bun.List([]string{models.OrganizationRoleOwner, models.OrganizationRoleAdmin})).
			OrderExpr("user_id ASC").Scan(ctx, &managers); err != nil {
			return fmt.Errorf("loading who manages the plan: %w", err)
		}
		for _, userID := range managers {
			words := planWordsFor(userlanguage.Of(ctx, tx, userID))
			title, body := words.notice(facts)
			outcome, err := newOutcome(semanticOutcome{
				recipientID: userID, workspaceID: home.ID, topic: TypeCriticalBilling,
				eventID: facts.OrganizationID + ":" + string(facts.Kind) + ":" + facts.Period,
				payload: map[string]any{"title": title, "body": body, "action": words.open},
			})
			if err != nil {
				return err
			}
			if err := s.RecordWithDB(ctx, tx, outcome); err != nil {
				return err
			}
		}
		return nil
	})
}

// OperatorNotice tells the people who run this server about something about
// money that it could not do by itself. ID tells it from every other.
type OperatorNotice struct {
	ID, Title, Body string
}

// TellOperators sends a notice to every administrator of this server.
func (s *Service) TellOperators(ctx context.Context, notice OperatorNotice) error {
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		var administrators []string
		if err := tx.NewSelect().Model((*models.User)(nil)).Column("id").
			Where("is_admin").OrderExpr("id ASC").Scan(ctx, &administrators); err != nil {
			return fmt.Errorf("loading who runs the server: %w", err)
		}
		for _, userID := range administrators {
			outcome, err := newOutcome(semanticOutcome{
				recipientID: userID, topic: TypeCriticalBilling, eventID: "operators:" + notice.ID,
				payload: map[string]any{"title": notice.Title, "body": notice.Body, "action": "Open PostCC"},
			})
			if err != nil {
				return err
			}
			if err := s.RecordWithDB(ctx, tx, outcome); err != nil {
				return err
			}
		}
		return nil
	})
}

func materializePlanNoticeOutcome(value semanticOutcome) (createInput, error) {
	title, _ := value.payload["title"].(string)
	body, _ := value.payload["body"].(string)
	action, _ := value.payload["action"].(string)
	if title == "" || body == "" || action == "" {
		return createInput{}, ErrInvalidOutcome
	}
	input := baseOutcomeInput(value)
	input.Title, input.Body = title, body
	input.Href = "/"
	if value.workspaceID != "" {
		input.Href = "/settings?tab=plan&workspace_id=" + url.QueryEscape(value.workspaceID)
	}
	input.Actions = []models.NotificationAction{{Label: action, Href: input.Href, Kind: "primary"}}
	return input, nil
}

// planWords are the sentences of these notices in one language. They carry
// amounts and dates, so they are written for each reader instead of being
// looked up in the catalogue of server texts.
type planWords struct {
	open string
	date func(time.Time) string
	// hour is a date with the time of day.
	hour func(time.Time) string
	// plans are the plans' names where they differ from the catalogue's.
	plans map[string]string

	trialTitle, trialMonth, trialYear, trialCancel string
	failedTitle, failedBody, graceBody             string
	endedTitle, endedBody                          string
	waitingOne, waitingMore                        string
}

var englishPlanWords = planWords{
	open: "Open the plan page",
	date: func(at time.Time) string { return at.Format("2 January 2006") },
	hour: func(at time.Time) string { return at.Format("2 January 2006, 15:04") },

	trialTitle:  "Your free trial ends on %s",
	trialMonth:  "On %s the %s plan starts to be billed: %s a month, tax included, until you cancel.",
	trialYear:   "On %s the %s plan starts to be billed: %s a year, tax included, until you cancel.",
	trialCancel: " If you do not want to go on, cancel before then under Settings, Plan and usage. You then pay nothing.",
	failedTitle: "The payment for your plan failed",
	failedBody:  "Nothing goes out until it is made. Update the payment method on the plan page, and the plan goes on by itself.",
	graceBody:   "Your posts go out as planned until %s. Update the payment method on the plan page by then. After that they wait until the payment is made.",
	endedTitle:  "Your plan has ended",
	endedBody:   "Nothing goes out until you choose a plan again. Your accounts, drafts and results are all still here.",
	waitingOne:  " 1 scheduled post waits.",
	waitingMore: " %d scheduled posts wait. Those whose time is still ahead go out by themselves once a plan runs; the others need a new time.",
}

var chinesePlanWords = planWords{
	open:  "打开套餐页",
	date:  func(at time.Time) string { return at.Format("2006 年 1 月 2 日") },
	hour:  func(at time.Time) string { return at.Format("2006 年 1 月 2 日 15:04") },
	plans: map[string]string{"Starter": "入门", "Pro": "专业", "Team": "团队"},

	trialTitle:  "免费试用将在 %s结束",
	trialMonth:  "从 %s起，%s套餐开始收费：每月 %s，已含税，直到你取消为止。",
	trialYear:   "从 %s起，%s套餐开始收费：每年 %s，已含税，直到你取消为止。",
	trialCancel: "不想继续的话，在这之前到「设置 → 套餐与用量」取消，不扣一分钱。",
	failedTitle: "套餐扣款没有成功",
	failedBody:  "付清之前，什么都不会发出去。到套餐页更新付款方式，套餐就会自动恢复。",
	graceBody:   "你的作品会照常发布到 %s。请在这之前到套餐页更换付款方式。过了这个时间，到点的作品会停下来等，直到付清为止。",
	endedTitle:  "你的套餐已经结束",
	endedBody:   "重新选好套餐之前，什么都不会发出去。你的账号、草稿和数据都还在。",
	waitingOne:  "有 1 条排好的作品在等。",
	waitingMore: "有 %d 条排好的作品在等：还没到时间的，套餐恢复后会自己按时发出；已经过了时间的，需要重新选时间。",
}

func planWordsFor(language string) planWords {
	if language == "zh" {
		return chinesePlanWords
	}
	return englishPlanWords
}

func (w planWords) notice(facts PlanNoticeFacts) (title, body string) {
	switch facts.Kind {
	case PlanNoticeTrialEnding:
		cost := w.trialMonth
		if facts.Yearly {
			cost = w.trialYear
		}
		day, plan := w.date(facts.ChargeAt), facts.PlanName
		if name, translated := w.plans[plan]; translated {
			plan = name
		}
		return fmt.Sprintf(w.trialTitle, day), fmt.Sprintf(cost, day, plan, facts.Amount) + w.trialCancel
	case PlanNoticeRenewalFailed:
		return w.failedTitle, fmt.Sprintf(w.graceBody, w.hour(facts.GraceEndsAt))
	case PlanNoticePaymentFailed:
		return w.failedTitle, w.failedBody + w.waiting(facts.WaitingPosts)
	default:
		return w.endedTitle, w.endedBody + w.waiting(facts.WaitingPosts)
	}
}

func (w planWords) waiting(posts int64) string {
	switch {
	case posts <= 0:
		return ""
	case posts == 1:
		return w.waitingOne
	default:
		return fmt.Sprintf(w.waitingMore, posts)
	}
}
