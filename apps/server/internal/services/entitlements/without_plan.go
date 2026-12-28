package entitlements

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"sync/atomic"

	"github.com/openpost/backend/internal/services/disabledaccounts"
	"github.com/uptrace/bun"
)

// noPlanID names having no plan where a plan's ID is shown.
const noPlanID = "none"

// WithoutPlan returns a service under which an organization without a running
// plan keeps working within limits, instead of being refused everything. What
// it cannot do is send: see RequirePlanToPublish.
func (s *SubscriptionService) WithoutPlan(limits map[LimitKey]int64) *SubscriptionService {
	bound := *s
	bound.withoutPlan = maps.Clone(limits)
	return &bound
}

// WorksWithoutPlan reports whether an organization can use the service before
// it has a plan.
func (s *SubscriptionService) WorksWithoutPlan() bool {
	return s.withoutPlan != nil
}

// PlanRequiredError refuses to send something because no plan is running. Its
// text is shown to the person who tried, whichever way they tried it.
type PlanRequiredError struct {
	message string
	// AccountDisabled says that an operator turned the owner's account off. No
	// plan changes that, but everything else is as without one: what is due is
	// held, and nobody can send.
	AccountDisabled bool
}

func (e *PlanRequiredError) Error() string { return e.message }

// IsPlanRequired reports whether err, or an error it wraps, says that no plan
// is running.
func IsPlanRequired(err error) bool {
	var required *PlanRequiredError
	return errors.As(err, &required)
}

// Publishing is the rule that sending needs a plan, as this instance applies it.
type Publishing struct {
	// Plans knows whether an organization's plan is running.
	Plans *SubscriptionService
	// OnSale reports whether a plan can be bought here now.
	OnSale func() bool
	// AppURL is where the app is, to name its plan page. Empty leaves it out.
	AppURL string
}

var publishing atomic.Pointer[Publishing]

// RequirePlanToPublish makes everything that goes out need a running plan.
// Call it once at startup; nil takes the rule away, which is how a self-hosted
// instance runs.
func RequirePlanToPublish(rule *Publishing) {
	publishing.Store(rule)
}

// MayPublish is the one place that decides whether a Workspace can send
// anything to a platform: a post now or at a planned time, a reply, a message.
// It returns a *PlanRequiredError when its organization has no running plan,
// or when the accounts of all its owners are disabled.
//
// It is asked twice. Whatever puts something into a queue asks first, so the
// person hears it at once and nothing is stored as sent; the write itself asks
// again (services/providerwrite), because a plan can end in between and
// because a way in that somebody adds later may forget to ask.
func MayPublish(ctx context.Context, db bun.IDB, workspaceID string) error {
	if err := MayFinish(ctx, db, workspaceID); err != nil {
		return err
	}
	rule := publishing.Load()
	if rule == nil || rule.Plans == nil {
		return nil
	}
	bound := *rule.Plans
	bound.db = db
	plan, err := bound.DescribePlan(ctx, Request{WorkspaceID: workspaceID})
	if err != nil {
		return fmt.Errorf("checking whether a plan is running: %w", err)
	}
	if !plan.None && !plan.SubscriptionRequired {
		return nil
	}
	return &PlanRequiredError{message: rule.refusal()}
}

// MayFinish decides whether a Workspace can still send what is left of a post
// that has begun. A plan that ends does not stop that, a disabled account does,
// at once: it returns the same refusal as MayPublish.
func MayFinish(ctx context.Context, db bun.IDB, workspaceID string) error {
	disabled, err := disabledaccounts.Workspace(ctx, db, workspaceID)
	if err != nil {
		return fmt.Errorf("checking whether the owner's account is disabled: %w", err)
	}
	if disabled {
		return &PlanRequiredError{message: disabledaccounts.SendMessage, AccountDisabled: true}
	}
	return nil
}

// PlansOnSale reports whether a plan can be bought on this instance now.
func PlansOnSale() bool {
	rule := publishing.Load()
	return rule != nil && rule.OnSale != nil && rule.OnSale()
}

func (p *Publishing) refusal() string {
	if p.OnSale == nil || !p.OnSale() {
		return "Plans are not on sale yet, so nothing can be sent. Your drafts are kept."
	}
	message := "Choose a plan to publish, schedule or reply. Nothing was sent."
	if base := strings.TrimRight(strings.TrimSpace(p.AppURL), "/"); base != "" {
		message += " Plans: " + base + "/settings?tab=plan"
	}
	return message
}
