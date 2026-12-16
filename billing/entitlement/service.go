package entitlement

import (
	"context"
	"slices"

	"github.com/raystack/frontier/billing/plan"

	"github.com/raystack/frontier/billing/product"
	"github.com/raystack/frontier/billing/subscription"
)

type SubscriptionService interface {
	List(ctx context.Context, filter subscription.Filter) ([]subscription.Subscription, error)
}

type ProductService interface {
	List(ctx context.Context, f product.Filter) ([]product.Product, error)
	GetFeatureByID(ctx context.Context, id string) (product.Feature, error)
	GetByID(ctx context.Context, id string) (product.Product, error)
}

type PlanService interface {
	GetByID(ctx context.Context, id string) (plan.Plan, error)
}

type OrganizationService interface {
	MemberCount(ctx context.Context, orgID string) (int64, error)
}

type Service struct {
	subscriptionService SubscriptionService
	productService      ProductService
	planService         PlanService
	organizationService OrganizationService
}

func NewEntitlementService(subscriptionService SubscriptionService,
	productService ProductService, planService PlanService,
	organizationService OrganizationService) *Service {
	return &Service{
		subscriptionService: subscriptionService,
		productService:      productService,
		planService:         planService,
		organizationService: organizationService,
	}
}

// Check checks if the customer has access to the feature
func (s *Service) Check(ctx context.Context, customerID, featureID string) (bool, error) {
	// get all subscriptions for the customer
	subs, err := s.subscriptionService.List(ctx, subscription.Filter{
		CustomerID: customerID,
	})
	if err != nil {
		return false, err
	}

	// get the feature
	feature, err := s.productService.GetFeatureByID(ctx, featureID)
	if err != nil {
		return false, err
	}

	// a feature attached to no product cannot belong to any plan, so it grants no
	// entitlement. Guard explicitly: an empty ProductIDs filter would otherwise match
	// every product in the store and wrongly grant the feature to any active subscriber.
	if len(feature.ProductIDs) == 0 {
		return false, nil
	}

	// get all the products this feature is in
	products, err := s.productService.List(ctx, product.Filter{
		ProductIDs: feature.ProductIDs,
	})
	if err != nil {
		return false, err
	}

	// check if the product is in any of the subscriptions
	for _, sub := range subs {
		if !sub.IsActive() {
			continue
		}
		for _, p := range products {
			if slices.Contains(p.PlanIDs, sub.PlanID) {
				return true, nil
			}
		}
	}
	return false, nil
}

// CheckPlanEligibility checks if the customer is eligible for the plan
func (s *Service) CheckPlanEligibility(ctx context.Context, customerID, orgID string) error {
	// get all subscriptions for the customer
	subs, err := s.subscriptionService.List(ctx, subscription.Filter{
		CustomerID: customerID,
	})
	if err != nil {
		return err
	}

	for _, sub := range subs {
		if !sub.IsActive() {
			continue
		}

		planOb, err := s.planService.GetByID(ctx, sub.PlanID)
		if err != nil {
			return err
		}

		// check if the product has seat based limits
		for _, prod := range planOb.Products {
			if prod.Behavior == product.PerSeatBehavior && prod.Config.SeatLimit > 0 {
				count, err := s.organizationService.MemberCount(ctx, orgID)
				if err != nil {
					return err
				}
				if prod.IsSeatLimitBreached(count) {
					return product.ErrPerSeatLimitReached
				}
			}
		}
	}

	// default to true as we only restrict seat based plans for now
	return nil
}
