package checkout

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/raystack/frontier/billing/customer"
	"github.com/raystack/frontier/billing/plan"
	"github.com/raystack/frontier/billing/product"
	stripemock "github.com/raystack/frontier/billing/stripetest/mocks"
	"github.com/raystack/frontier/billing/subscription"
	"github.com/raystack/frontier/core/authenticate"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"github.com/stripe/stripe-go/v79"
	"github.com/stripe/stripe-go/v79/client"
)

// The fakes embed the service interfaces so only the methods a test reaches
// need real behavior; any other call would panic, which keeps each test honest
// about what it depends on.
type fakeCustomerSvc struct{ CustomerService }

func (fakeCustomerSvc) RegisterToProviderIfRequired(_ context.Context, id string) (customer.Customer, error) {
	return customer.Customer{ID: id, OrgID: "org-1"}, nil
}

func (fakeCustomerSvc) GetByID(_ context.Context, id string) (customer.Customer, error) {
	// a non-empty ProviderID means the customer is not offline, so Apply runs the
	// plan branch and reaches the inactive-plan gate.
	return customer.Customer{ID: id, OrgID: "org-1", ProviderID: "cus_test"}, nil
}

type fakeAuthnSvc struct{ AuthnService }

func (fakeAuthnSvc) GetPrincipal(_ context.Context, _ ...authenticate.ClientAssertion) (authenticate.Principal, error) {
	return authenticate.Principal{}, nil
}

type fakePlanSvc struct {
	PlanService
	p plan.Plan
}

func (f fakePlanSvc) GetByID(_ context.Context, _ string) (plan.Plan, error) {
	return f.p, nil
}

type fakeSubscriptionSvc struct{ SubscriptionService }

func (fakeSubscriptionSvc) List(_ context.Context, _ subscription.Filter) ([]subscription.Subscription, error) {
	return nil, nil
}

func (fakeSubscriptionSvc) HasUserSubscribedBefore(_ context.Context, _, _ string) (bool, error) {
	return false, nil
}

func (fakeSubscriptionSvc) Create(_ context.Context, sub subscription.Subscription) (subscription.Subscription, error) {
	return sub, nil
}

type fakeOrgSvc struct{ OrganizationService }

func (fakeOrgSvc) MemberCount(_ context.Context, _ string) (int64, error) {
	return 1, nil
}

type fakeRepository struct{ Repository }

func (fakeRepository) Create(_ context.Context, ch Checkout) (Checkout, error) {
	return ch, nil
}

// A retired (inactive) plan is closed to new checkouts: Create must reject it
// with ErrPlanInactive instead of building a subscription. The subscription
// ChangePlan path has its own test; this covers the checkout path.
func TestService_Create_RejectsInactivePlan(t *testing.T) {
	s := &Service{
		log:                 slog.New(slog.NewTextHandler(io.Discard, nil)),
		customerService:     fakeCustomerSvc{},
		authnService:        fakeAuthnSvc{},
		planService:         fakePlanSvc{p: plan.Plan{ID: "plan-1", Name: "retired", State: plan.StateInactive}},
		subscriptionService: fakeSubscriptionSvc{},
	}

	_, err := s.Create(context.Background(), Checkout{CustomerID: "cust-1", PlanID: "plan-1"})

	require.ErrorIs(t, err, plan.ErrPlanInactive)
}

// Apply (the delegated/direct path behind DelegatedCheckout) must also reject a
// retired plan, so an admin assignment cannot land a new subscription on one.
func TestService_Apply_RejectsInactivePlan(t *testing.T) {
	s := &Service{
		log:                 slog.New(slog.NewTextHandler(io.Discard, nil)),
		customerService:     fakeCustomerSvc{},
		authnService:        fakeAuthnSvc{},
		planService:         fakePlanSvc{p: plan.Plan{ID: "plan-1", Name: "retired", State: plan.StateInactive}},
		subscriptionService: fakeSubscriptionSvc{},
	}

	_, _, err := s.Apply(context.Background(), Checkout{CustomerID: "cust-1", PlanID: "plan-1"})

	require.ErrorIs(t, err, plan.ErrPlanInactive)
}

// paidPlan is an active monthly plan with one paid price, so a checkout for it
// reaches the billing provider.
func paidPlan(trialDays int64) plan.Plan {
	return plan.Plan{
		ID:        "plan-1",
		Name:      "team_monthly",
		Interval:  "month",
		TrialDays: trialDays,
		Products: []product.Product{{
			ID:       "prod-1",
			Name:     "team",
			Behavior: product.BasicBehavior,
			Prices: []product.Price{{
				ID:         "price-1",
				ProviderID: "price_team_monthly",
				Amount:     2000,
				Currency:   "usd",
				Interval:   "month",
			}},
		}},
	}
}

func newServiceWithStripe(t *testing.T, p plan.Plan) (*Service, *stripemock.Backend) {
	t.Helper()
	backend := stripemock.NewBackend(t)
	return &Service{
		log:                 slog.New(slog.NewTextHandler(io.Discard, nil)),
		stripeClient:        client.New("key_123", &stripe.Backends{API: backend}),
		repository:          fakeRepository{},
		customerService:     fakeCustomerSvc{},
		authnService:        fakeAuthnSvc{},
		planService:         fakePlanSvc{p: p},
		subscriptionService: fakeSubscriptionSvc{},
		orgService:          fakeOrgSvc{},
	}, backend
}

// A plan offers a trial only when its trial days are above zero.
func TestService_Create_TrialDays(t *testing.T) {
	tests := []struct {
		name      string
		trialDays int64
		want      *int64
	}{
		{name: "plan with trial days starts a trial", trialDays: 30, want: new(int64(30))},
		{name: "plan with zero trial days starts no trial", trialDays: 0, want: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, backend := newServiceWithStripe(t, paidPlan(tt.trialDays))
			var sent *stripe.CheckoutSessionParams
			backend.EXPECT().Call("POST", "/v1/checkout/sessions", "key_123", mock.Anything, mock.Anything).
				Run(func(_, _, _ string, params stripe.ParamsContainer, _ stripe.LastResponseSetter) {
					sent = params.(*stripe.CheckoutSessionParams)
				}).Return(nil)

			_, err := s.Create(context.Background(), Checkout{CustomerID: "cust-1", PlanID: "plan-1"})

			require.NoError(t, err)
			require.Equal(t, tt.want, sent.SubscriptionData.TrialPeriodDays)
		})
	}
}

// Apply follows the same trial rule when it creates the subscription directly.
func TestService_Apply_TrialDays(t *testing.T) {
	tests := []struct {
		name      string
		trialDays int64
		want      *int64
	}{
		{name: "plan with trial days starts a trial", trialDays: 30, want: new(int64(30))},
		{name: "plan with zero trial days starts no trial", trialDays: 0, want: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, backend := newServiceWithStripe(t, paidPlan(tt.trialDays))
			var sent *stripe.SubscriptionParams
			backend.EXPECT().Call("POST", "/v1/subscriptions", "key_123", mock.Anything, mock.Anything).
				Run(func(_, _, _ string, params stripe.ParamsContainer, _ stripe.LastResponseSetter) {
					sent = params.(*stripe.SubscriptionParams)
				}).Return(nil)

			_, _, err := s.Apply(context.Background(), Checkout{CustomerID: "cust-1", PlanID: "plan-1"})

			require.NoError(t, err)
			require.Equal(t, tt.want, sent.TrialPeriodDays)
		})
	}
}
