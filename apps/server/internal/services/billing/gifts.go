package billing

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/uptrace/bun"
)

// A gifted plan is one nobody pays for: our own workspaces, and the accounts
// with which the platforms review PostCC. It is a subscription like any other,
// whose provider is "admin", so nothing else has to know about it and no
// address is written into the program.

// GiftedPlanID is the plan a gift gives unless another is named: the largest.
const GiftedPlanID = "agency"

// ErrPaysForPlan refuses a gift to an organization that has a subscription at a
// payment provider. The gift would hide it here while the provider goes on
// charging; the subscription has to end first.
var ErrPaysForPlan = errors.New("this organization has a subscription that is paid for or on trial; end it first, then give the plan")

// AdminOverrideSubscriptionID is the provider subscription id of the plan an
// administrator gave to an organization.
func AdminOverrideSubscriptionID(organizationID string) string {
	return "admin_override_" + organizationID
}

// UpsertAdminSubscription gives an organization a plan without a checkout.
// planID must name a known plan. It returns ErrPaysForPlan rather than replace
// a subscription that somebody pays for.
func UpsertAdminSubscription(ctx context.Context, db bun.IDB, organizationID, planID string, now time.Time) error {
	if _, ok := GetPlanConfig(planID); !ok {
		return fmt.Errorf("unknown plan %q", planID)
	}
	now = now.UTC()
	subscription := &models.BillingSubscription{
		OrganizationID:         organizationID,
		Provider:               models.BillingProviderAdmin,
		ProviderCustomerID:     "admin_override",
		ProviderSubscriptionID: AdminOverrideSubscriptionID(organizationID),
		Status:                 subscriptionActive,
		PlanID:                 planID,
		EntitlementSnapshot:    entitlementSnapshot(models.BillingProviderAdmin, subscriptionActive, planID),
		CurrentPeriodEnd:       now.AddDate(10, 0, 0),
		ProviderUpdatedAt:      now,
		CreatedAt:              now,
		UpdatedAt:              now,
	}
	result, err := db.NewInsert().Model(subscription).
		On("CONFLICT (organization_id) DO UPDATE").
		Set("workspace_id = NULL").
		Set("provider = EXCLUDED.provider").
		Set("provider_customer_id = EXCLUDED.provider_customer_id").
		Set("provider_subscription_id = EXCLUDED.provider_subscription_id").
		Set("provider_product_id = NULL").
		Set("provider_price_id = NULL").
		Set("status = EXCLUDED.status").
		Set("plan_id = EXCLUDED.plan_id").
		Set("billing_period = EXCLUDED.billing_period").
		Set("entitlement_snapshot = EXCLUDED.entitlement_snapshot").
		Set("current_period_end = EXCLUDED.current_period_end").
		Set("cancel_at_period_end = FALSE").
		Set("past_due_since = NULL").
		Set("ended_at = NULL").
		Set("sandbox = FALSE").
		Set("provider_updated_at = EXCLUDED.provider_updated_at").
		Set("raw_payload = EXCLUDED.raw_payload").
		Set("updated_at = EXCLUDED.updated_at").
		Where("billing_subscription.provider = ? OR LOWER(billing_subscription.status) = ?",
			models.BillingProviderAdmin, subscriptionCanceled).
		Exec(ctx)
	if err != nil {
		return err
	}
	if rows, err := result.RowsAffected(); err != nil || rows == 0 {
		return errors.Join(err, ErrPaysForPlan)
	}
	return nil
}

// RemoveAdminSubscription takes a gifted plan back. It reports whether there
// was one.
func RemoveAdminSubscription(ctx context.Context, db bun.IDB, organizationID string) (bool, error) {
	result, err := db.NewDelete().Model((*models.BillingSubscription)(nil)).
		Where("organization_id = ? AND provider = ?", organizationID, models.BillingProviderAdmin).Exec(ctx)
	if err != nil {
		return false, err
	}
	rows, err := result.RowsAffected()
	return rows > 0, err
}

// Gift is an organization with a gifted plan.
type Gift struct {
	OrganizationID   string    `bun:"organization_id" json:"organization_id"`
	OrganizationName string    `bun:"organization_name" json:"organization_name"`
	OwnerEmail       string    `bun:"owner_email" json:"owner_email"`
	PlanID           string    `bun:"plan_id" json:"plan_id"`
	Since            time.Time `bun:"since" json:"since"`
}

// Gifts lists every gifted plan with the people who own its organization.
func Gifts(ctx context.Context, db bun.IDB) ([]Gift, error) {
	gifts := []Gift{}
	err := db.NewRaw(`
		SELECT organization.id AS organization_id, organization.name AS organization_name,
			COALESCE((
				SELECT string_agg(person.email, ', ' ORDER BY person.email)
				FROM organization_members member JOIN users person ON person.id = member.user_id
				WHERE member.organization_id = organization.id AND member.role = ?
			), '') AS owner_email,
			subscription.plan_id, subscription.provider_updated_at AS since
		FROM billing_subscriptions subscription
		JOIN organizations organization ON organization.id = subscription.organization_id
		WHERE subscription.provider = ?
		ORDER BY owner_email, organization.name, organization.id`,
		models.OrganizationRoleOwner, models.BillingProviderAdmin,
	).Scan(ctx, &gifts)
	return gifts, err
}

// ownedOrganizations are the organizations an account owns.
func ownedOrganizations(ctx context.Context, db bun.IDB, email string) ([]models.Organization, error) {
	email = strings.TrimSpace(email)
	var user models.User
	if err := db.NewSelect().Model(&user).Column("id").Where("LOWER(email) = LOWER(?)", email).Scan(ctx); err != nil {
		return nil, fmt.Errorf("no account uses %s: %w", email, err)
	}
	var organizations []models.Organization
	err := db.NewSelect().Model(&organizations).
		Where("id IN (SELECT organization_id FROM organization_members WHERE user_id = ? AND role = ?)", user.ID, models.OrganizationRoleOwner).
		OrderExpr("name ASC, id ASC").Scan(ctx)
	if err != nil {
		return nil, err
	}
	if len(organizations) == 0 {
		return nil, fmt.Errorf("%s owns no organization", email)
	}
	return organizations, nil
}

// GiveToAccount gives a plan to every organization an account owns, all or
// none of them.
func GiveToAccount(ctx context.Context, db *bun.DB, email, planID string, now time.Time) ([]models.Organization, error) {
	organizations, err := ownedOrganizations(ctx, db, email)
	if err != nil {
		return nil, err
	}
	err = db.RunInTx(ctx, nil, func(txCtx context.Context, tx bun.Tx) error {
		for _, organization := range organizations {
			if err := UpsertAdminSubscription(txCtx, tx, organization.ID, planID, now); err != nil {
				return fmt.Errorf("%s (%s): %w", organization.Name, organization.ID, err)
			}
		}
		return nil
	})
	return organizations, err
}

// TakeFromAccount takes the gifted plans of an account's organizations back.
func TakeFromAccount(ctx context.Context, db *bun.DB, email string) ([]models.Organization, error) {
	organizations, err := ownedOrganizations(ctx, db, email)
	if err != nil {
		return nil, err
	}
	taken := []models.Organization{}
	err = db.RunInTx(ctx, nil, func(txCtx context.Context, tx bun.Tx) error {
		for _, organization := range organizations {
			removed, err := RemoveAdminSubscription(txCtx, tx, organization.ID)
			if err != nil {
				return err
			}
			if removed {
				taken = append(taken, organization)
			}
		}
		return nil
	})
	return taken, err
}

// GiveDuePlans gives a plan to every organization that was here before sending
// needed one (migration 9016), so nobody is stopped in the minute the rule
// begins. The hosted service calls it when it starts, before it asks anybody
// for a plan. It returns how many it gave; the second time there are none.
func GiveDuePlans(ctx context.Context, db *bun.DB, now time.Time) (int, error) {
	given := 0
	err := db.RunInTx(ctx, nil, func(txCtx context.Context, tx bun.Tx) error {
		var due []string
		if err := tx.NewSelect().Model((*models.PlanGiftDue)(nil)).Column("organization_id").
			OrderExpr("organization_id ASC").For("UPDATE").Scan(txCtx, &due); err != nil {
			return err
		}
		for _, organizationID := range due {
			err := UpsertAdminSubscription(txCtx, tx, organizationID, GiftedPlanID, now)
			if errors.Is(err, ErrPaysForPlan) {
				continue
			}
			if err != nil {
				return fmt.Errorf("giving organization %s a plan: %w", organizationID, err)
			}
			given++
		}
		_, err := tx.NewDelete().Model((*models.PlanGiftDue)(nil)).Where("TRUE").Exec(txCtx)
		return err
	})
	return given, err
}
