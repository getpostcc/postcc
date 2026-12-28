package billing

import (
	"fmt"
	"testing"
	"time"

	paddle "github.com/PaddleHQ/paddle-go-sdk/v5"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/billing/paddletest"
	"github.com/openpost/backend/internal/testdb"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

// newFakePaddle is a Paddle with the prices of the plan catalogue.
func newFakePaddle(now func() time.Time) *paddletest.Paddle {
	plans := make([]paddletest.Plan, 0, len(canonicalPlanOrder))
	for _, id := range canonicalPlanOrder {
		plan := canonicalPlanCatalog[id]
		plans = append(plans, paddletest.Plan{ID: id, Monthly: plan.MonthlyPriceUSD, Annual: plan.AnnualPriceUSD})
	}
	return paddletest.New(now, plans...)
}

// shop is a service that sells plans through the fake, and an organization
// whose owner is "owner".
type shop struct {
	*Service
	t      *testing.T
	db     *bun.DB
	paddle *paddletest.Paddle
	clock  time.Time
}

func newShop(t *testing.T) *shop {
	t.Helper()
	s := &shop{t: t, db: newBillingTestDB(t), clock: time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)}
	now := func() time.Time { return s.clock }
	s.Service = NewService(s.db, "", PaddleConfig{
		Environment: "sandbox", ClientToken: "test_token", AppURL: "https://app.example", PurchaseChoiceSecret: "secret",
	})
	s.paddle = newFakePaddle(now)
	s.SetNowForTest(now)
	s.SetPaddleClientForTest(s.paddle)
	return s
}

func newBillingTestDB(t *testing.T) *bun.DB {
	t.Helper()
	db := testdb.New(t)
	now := time.Now().UTC()
	insert(t, db,
		&models.User{ID: "owner", Email: "owner@example.com", Username: "owner", DisplayName: "Owner Example", AvatarURL: "/avatars/owner.png", PasswordHash: "hash"},
		&models.User{ID: "user-1", Email: "user-1@example.com", PasswordHash: "hash"},
		&models.Organization{ID: "org-1", Name: "OpenPost", CreatedByID: "owner", CreatedAt: now, UpdatedAt: now},
		&models.OrganizationMember{OrganizationID: "org-1", UserID: "owner", Role: models.OrganizationRoleOwner, CreatedAt: now},
		&models.Workspace{ID: "ws-1", OrganizationID: "org-1", Name: "Launch"},
	)
	return db
}

func insert(t *testing.T, db bun.IDB, rows ...any) {
	t.Helper()
	for _, row := range rows {
		_, err := db.NewInsert().Model(row).Exec(t.Context())
		require.NoError(t, err)
	}
}

func (s *shop) checkout(planID, period string) CheckoutResult {
	s.t.Helper()
	result, err := s.CreateCheckout(s.t.Context(), CreateCheckoutInput{
		OrganizationID: "org-1", UserID: "owner", CustomerEmail: "owner@example.com",
		PlanID: planID, BillingPeriod: period, ReturnPath: "/compose?draft=launch",
	})
	require.NoError(s.t, err)
	return result
}

// subscribe checks out by the month, pays and confirms.
func (s *shop) subscribe(planID string) *paddle.Subscription {
	s.t.Helper()
	order := s.checkout(planID, "monthly")
	subscription := s.paddle.Pay(order.TransactionID)
	confirmed, err := s.ConfirmCheckout(s.t.Context(), order.ID, "owner")
	require.NoError(s.t, err)
	require.Equal(s.t, "success", confirmed.Status)
	return subscription
}

func (s *shop) stored() models.BillingSubscription {
	s.t.Helper()
	var stored models.BillingSubscription
	require.NoError(s.t, s.db.NewSelect().Model(&stored).Where("organization_id = ?", "org-1").Scan(s.t.Context()))
	return stored
}

// reload applies a subscription as Paddle has it now, as a webhook does.
func (s *shop) reload(subscriptionID string) error {
	state, err := s.provider.Subscription(s.t.Context(), subscriptionID)
	require.NoError(s.t, err)
	return s.applySubscription(s.t.Context(), state)
}

func (s *shop) event(eventType, data string) error {
	return s.HandleJob(s.t.Context(), JobTypeWebhook, fmt.Sprintf(
		`{"event_id":"evt_1","event_type":%q,"occurred_at":%q,"data":%s}`, eventType, s.clock.Format(time.RFC3339), data))
}
