package billing

import (
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/PaddleHQ/paddle-go-sdk/v5"
	"github.com/openpost/backend/internal/jobregistry"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/uptrace/bun"
)

const (
	ProviderPaddle = models.BillingProviderPaddle
	JobTypeWebhook = jobregistry.TypeBillingWebhook
	TrialDays      = PlanCatalogTrialDays
)

var (
	ErrFirstWorkspaceExists      = errors.New("the first Workspace has already been created")
	ErrOrganizationMemberExists  = errors.New("only an eligible new Organization Owner can confirm a first Workspace purchase")
	ErrWelcomeConfirmationReplay = errors.New("confirmed welcome details do not match the existing checkout attempt")
)

var errConfiguration = errors.New("billing provider is not configured")

// errStorage marks a failure of this service's own database, as opposed to a
// request the caller can correct.
var errStorage = errors.New("billing records are unavailable")

// IsStorageError reports a failure to read or write billing records. Its text
// names tables and constraints, so it belongs in the log, not in a response.
func IsStorageError(err error) bool {
	return errors.Is(err, errStorage)
}

// errProvider marks a failure of the payment provider that the caller cannot
// correct. Its text is the provider's and belongs in the log.
var errProvider = errors.New("the payment provider could not complete the request")

// IsProviderError reports a failure of the payment provider's own service.
func IsProviderError(err error) bool {
	return errors.Is(err, errProvider)
}

func IsConfigurationError(err error) bool {
	return errors.Is(err, errConfiguration)
}

func configurationError(format string, args ...any) error {
	return fmt.Errorf("%w: %s", errConfiguration, fmt.Sprintf(format, args...))
}

type Service struct {
	db                   *bun.DB
	webhookSecret        string
	purchaseChoiceSecret []byte
	trialSecret          string
	verifier             *paddle.WebhookVerifier
	now                  func() time.Time
	paddle               PaddleConfig
	api                  PaddleAPI
	apiInitErr           error
	// provider collects the payments. There is one now, Paddle.
	provider struct {
		Provider
		// name is what billing_subscriptions.provider stores for it.
		name string
	}
	// stores are the phone stores that sell the plans in the apps, by the name
	// billing_subscriptions.provider has for them.
	stores                  map[string]Store
	discordNotifier         *billingDiscordNotifier
	discordInitErr          error
	beforeSubscriptionApply func()
}

// PaddleConfig is what the instance's operator sets up to sell plans. The
// prices are not among it: they are found at Paddle by their key and compared
// with the plan catalogue.
type PaddleConfig struct {
	APIKey            string
	APIBaseURL        string
	Environment       string
	ClientToken       string
	AppURL            string
	ReturnURL         string
	DiscordWebhookURL string
	// PurchaseChoiceSecret signs purchase choices and keys what is remembered
	// about used trials.
	PurchaseChoiceSecret string
}

// PlanConfig is a plan of the catalogue.
type PlanConfig struct {
	Name            string
	MonthlyPriceUSD int
	AnnualPriceUSD  int
	Limits          map[entitlements.LimitKey]int64
}

// GetPlanConfig returns the plan configuration for the given plan ID.
func GetPlanConfig(planID string) (PlanConfig, bool) {
	plan, ok := canonicalPlanCatalog[planID]
	plan.Limits = maps.Clone(plan.Limits)
	return plan, ok
}

// SmallestPlanFor returns the smallest plan with room for what is in use, or
// the largest when none has.
func SmallestPlanFor(used map[entitlements.LimitKey]int64) string {
	for _, planID := range canonicalPlanOrder {
		fits := true
		for key, amount := range used {
			limit, limited := canonicalPlanCatalog[planID].Limits[key]
			fits = fits && (!limited || amount <= limit)
		}
		if fits {
			return planID
		}
	}
	return canonicalPlanOrder[len(canonicalPlanOrder)-1]
}

// NoPlanLimits is what an organization can do before it has a plan. Limits it
// leaves out are unlimited.
func NoPlanLimits() map[entitlements.LimitKey]int64 {
	return maps.Clone(canonicalNoPlanLimits)
}

func NewService(db *bun.DB, webhookSecret string, paddleConfig ...PaddleConfig) *Service {
	cfg := PaddleConfig{}
	if len(paddleConfig) > 0 {
		cfg = paddleConfig[0]
	}
	service := &Service{
		db:                   db,
		webhookSecret:        strings.TrimSpace(webhookSecret),
		purchaseChoiceSecret: []byte(strings.TrimSpace(cfg.PurchaseChoiceSecret)),
		trialSecret:          trialSecret(cfg.PurchaseChoiceSecret),
		now:                  func() time.Time { return time.Now().UTC() },
		paddle:               cfg,
	}
	service.provider.name = ProviderPaddle
	if service.webhookSecret != "" {
		service.verifier = paddle.NewWebhookVerifier(service.webhookSecret, paddle.VerifierWithTimestampTolerance(5*time.Minute))
	}
	if strings.TrimSpace(cfg.APIKey) != "" {
		api, err := newPaddleAPI(cfg)
		service.apiInitErr = err
		if err == nil {
			service.usePaddle(api)
		}
	}
	service.discordNotifier, service.discordInitErr = newBillingDiscordNotifier(cfg.DiscordWebhookURL)
	return service
}

func (s *Service) usePaddle(api PaddleAPI) {
	s.api = api
	s.provider.Provider = &paddleProvider{api: api, now: func() time.Time { return s.now() }}
}

func (s *Service) SetNowForTest(now func() time.Time) {
	if now != nil {
		s.now = now
	}
}

func (s *Service) SetPaddleClientForTest(client PaddleAPI) {
	s.usePaddle(client)
	s.apiInitErr = nil
}

// payments returns the payment provider, or says what is missing to have one.
func (s *Service) payments() (Provider, error) {
	if s.apiInitErr != nil {
		return nil, configurationError("initializing Paddle API client: %v", s.apiInitErr)
	}
	if s.provider.Provider == nil {
		return nil, configurationError("OPENPOST_PADDLE_API_KEY is required")
	}
	return s.provider.Provider, nil
}

type BrowserCheckoutConfig struct {
	ClientToken string
	Environment string
}

func (s *Service) BrowserCheckoutConfig() (BrowserCheckoutConfig, error) {
	environment := strings.ToLower(strings.TrimSpace(s.paddle.Environment))
	if environment != "sandbox" && environment != "production" {
		return BrowserCheckoutConfig{}, configurationError("OPENPOST_PADDLE_ENVIRONMENT must be explicitly set to sandbox or production")
	}
	clientToken := strings.TrimSpace(s.paddle.ClientToken)
	if clientToken == "" {
		return BrowserCheckoutConfig{}, configurationError("OPENPOST_PADDLE_CLIENT_TOKEN is required")
	}
	return BrowserCheckoutConfig{ClientToken: clientToken, Environment: environment}, nil
}

// CheckoutAvailable reports whether the payment provider is set up far enough
// for somebody to buy a plan. It asks the provider nothing.
func (s *Service) CheckoutAvailable() bool {
	if s == nil {
		return false
	}
	if _, err := s.payments(); err != nil {
		return false
	}
	_, err := s.BrowserCheckoutConfig()
	return err == nil
}
