package product_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/stripe/stripe-go/v79"

	"github.com/google/go-cmp/cmp"

	"github.com/raystack/frontier/billing/product"
	"github.com/raystack/frontier/billing/product/mocks"
	stripemock "github.com/raystack/frontier/billing/stripetest/mocks"
	"github.com/raystack/frontier/pkg/metadata"
	"github.com/stretchr/testify/mock"
	"github.com/stripe/stripe-go/v79/client"
)

func mockService(t *testing.T) (*client.API, *stripemock.Backend, *mocks.Repository, *mocks.PriceRepository, *mocks.FeatureRepository) {
	t.Helper()
	mockBackend := stripemock.NewBackend(t)
	stripeClient := client.New("key_123", &stripe.Backends{
		API: mockBackend,
	})
	mockProductRepo := mocks.NewRepository(t)
	mockPriceRepo := mocks.NewPriceRepository(t)
	mockFeatureRepo := mocks.NewFeatureRepository(t)
	return stripeClient, mockBackend, mockProductRepo, mockPriceRepo, mockFeatureRepo
}

func TestService_Create(t *testing.T) {
	ctx := context.Background()
	type args struct {
		product product.Product
	}
	tests := []struct {
		name    string
		args    args
		want    product.Product
		wantErr bool
		setup   func() *product.Service
	}{
		{
			name: "should create product with empty description",
			args: args{
				product: product.Product{
					ID:          "1",
					Name:        "product1",
					Description: "",
				},
			},
			want: product.Product{
				ID:          "1",
				Name:        "product1",
				Description: "",
			},
			wantErr: false,
			setup: func() *product.Service {
				stripeClient, mockStripeBackend, mockProductRepo, mockPriceRepo, mockFeatureRepo := mockService(t)
				mockProductRepo.EXPECT().Create(ctx, product.Product{
					ID:          "1",
					Name:        "product1",
					Description: "",
					Behavior:    product.BasicBehavior,
				}).Return(product.Product{
					ID:          "1",
					Name:        "product1",
					Description: "",
				}, nil)
				mockStripeBackend.EXPECT().Call("POST", "/v1/products", "key_123", &stripe.ProductParams{
					Params: stripe.Params{
						Context: ctx,
					},
					ID:          new(""),
					Name:        new(""),
					Description: nil,
					Metadata: map[string]string{
						"behavior":      "basic",
						"credit_amount": "0",
						"managed_by":    "frontier",
						"name":          "product1",
						"product_id":    "1",
					},
				}, &stripe.Product{}).Return(nil)
				return product.NewService(stripeClient, mockProductRepo, mockPriceRepo, mockFeatureRepo)
			},
		},
		{
			name: "should create product in repo and billing provider with no price and features",
			args: args{
				product: product.Product{
					ID:          "1",
					Name:        "product1",
					Description: "product 1",
				},
			},
			want: product.Product{
				ID:          "1",
				Name:        "product1",
				Description: "product 1",
			},
			wantErr: false,
			setup: func() *product.Service {
				stripeClient, mockStripeBackend, mockProductRepo, mockPriceRepo, mockFeatureRepo := mockService(t)
				mockProductRepo.EXPECT().Create(ctx, product.Product{
					ID:          "1",
					Name:        "product1",
					Description: "product 1",
					Behavior:    product.BasicBehavior,
				}).Return(product.Product{
					ID:          "1",
					Name:        "product1",
					Description: "product 1",
				}, nil)
				mockStripeBackend.EXPECT().Call("POST", "/v1/products", "key_123", &stripe.ProductParams{
					Params: stripe.Params{
						Context: ctx,
					},
					ID:          new(""),
					Name:        new(""),
					Description: new("product 1"),
					Metadata: map[string]string{
						"behavior":      "basic",
						"credit_amount": "0",
						"managed_by":    "frontier",
						"name":          "product1",
						"product_id":    "1",
					},
				}, &stripe.Product{}).Return(nil)
				return product.NewService(stripeClient, mockProductRepo, mockPriceRepo, mockFeatureRepo)
			},
		},
		{
			name: "honors an explicit credits behavior on a credit product",
			args: args{
				product: product.Product{
					ID:          "creditprod",
					Name:        "creditprod",
					Description: "credit product",
					Behavior:    product.CreditBehavior,
					Config:      product.BehaviorConfig{CreditAmount: 5},
				},
			},
			want: product.Product{
				ID:          "creditprod",
				Name:        "creditprod",
				Description: "credit product",
				Behavior:    product.CreditBehavior,
				Config:      product.BehaviorConfig{CreditAmount: 5},
			},
			wantErr: false,
			setup: func() *product.Service {
				stripeClient, mockStripeBackend, mockProductRepo, mockPriceRepo, mockFeatureRepo := mockService(t)
				mockProductRepo.EXPECT().Create(ctx, product.Product{
					ID:          "creditprod",
					Name:        "creditprod",
					Description: "credit product",
					Behavior:    product.CreditBehavior,
					Config:      product.BehaviorConfig{CreditAmount: 5},
				}).Return(product.Product{
					ID:          "creditprod",
					Name:        "creditprod",
					Description: "credit product",
					Behavior:    product.CreditBehavior,
					Config:      product.BehaviorConfig{CreditAmount: 5},
				}, nil)
				mockStripeBackend.EXPECT().Call("POST", "/v1/products", "key_123", &stripe.ProductParams{
					Params: stripe.Params{
						Context: ctx,
					},
					ID:          new(""),
					Name:        new(""),
					Description: new("credit product"),
					Metadata: map[string]string{
						"behavior":      "credits",
						"credit_amount": "5",
						"managed_by":    "frontier",
						"name":          "creditprod",
						"product_id":    "creditprod",
					},
				}, &stripe.Product{}).Return(nil)
				return product.NewService(stripeClient, mockProductRepo, mockPriceRepo, mockFeatureRepo)
			},
		},
		{
			name: "rejects a credit amount paired with a non-credit behavior",
			args: args{
				product: product.Product{
					ID:          "creditprod",
					Name:        "creditprod",
					Description: "credit product",
					Behavior:    product.PerSeatBehavior,
					Config:      product.BehaviorConfig{CreditAmount: 5},
				},
			},
			want:    product.Product{},
			wantErr: true,
			setup: func() *product.Service {
				// The contradiction is rejected before any provider or repo call, so
				// no expectations are set.
				stripeClient, _, mockProductRepo, mockPriceRepo, mockFeatureRepo := mockService(t)
				return product.NewService(stripeClient, mockProductRepo, mockPriceRepo, mockFeatureRepo)
			},
		},
		{
			name: "defaults an omitted behavior to credits on a credit product",
			args: args{
				product: product.Product{
					ID:          "creditprod2",
					Name:        "creditprod2",
					Description: "credit product",
					Config:      product.BehaviorConfig{CreditAmount: 5},
				},
			},
			want: product.Product{
				ID:          "creditprod2",
				Name:        "creditprod2",
				Description: "credit product",
				Behavior:    product.CreditBehavior,
				Config:      product.BehaviorConfig{CreditAmount: 5},
			},
			wantErr: false,
			setup: func() *product.Service {
				stripeClient, mockStripeBackend, mockProductRepo, mockPriceRepo, mockFeatureRepo := mockService(t)
				mockProductRepo.EXPECT().Create(ctx, product.Product{
					ID:          "creditprod2",
					Name:        "creditprod2",
					Description: "credit product",
					Behavior:    product.CreditBehavior,
					Config:      product.BehaviorConfig{CreditAmount: 5},
				}).Return(product.Product{
					ID:          "creditprod2",
					Name:        "creditprod2",
					Description: "credit product",
					Behavior:    product.CreditBehavior,
					Config:      product.BehaviorConfig{CreditAmount: 5},
				}, nil)
				mockStripeBackend.EXPECT().Call("POST", "/v1/products", "key_123", &stripe.ProductParams{
					Params: stripe.Params{
						Context: ctx,
					},
					ID:          new(""),
					Name:        new(""),
					Description: new("credit product"),
					Metadata: map[string]string{
						"behavior":      "credits",
						"credit_amount": "5",
						"managed_by":    "frontier",
						"name":          "creditprod2",
						"product_id":    "creditprod2",
					},
				}, &stripe.Product{}).Return(nil)
				return product.NewService(stripeClient, mockProductRepo, mockPriceRepo, mockFeatureRepo)
			},
		},
		{
			name: "should create product in repo and billing provider with price and features",
			args: args{
				product: product.Product{
					ID:          "1",
					Name:        "product1",
					Description: "product 1",
					Behavior:    product.BasicBehavior,
					Prices: []product.Price{
						{
							ID:            "1",
							Name:          "price1",
							Amount:        100,
							Currency:      "usd",
							UsageType:     product.PriceUsageTypeLicensed,
							BillingScheme: product.BillingSchemeFlat,
							Interval:      "month",
						},
					},
					Features: []product.Feature{
						{
							ID:   "1",
							Name: "feature1",
						},
					},
				},
			},
			want: product.Product{
				ID:          "1",
				Name:        "product1",
				Description: "product 1",
				Behavior:    product.BasicBehavior,
				Prices: []product.Price{
					{
						ID:            "1",
						Name:          "price1",
						Amount:        100,
						Currency:      "usd",
						UsageType:     product.PriceUsageTypeLicensed,
						BillingScheme: product.BillingSchemeFlat,
						Interval:      "month",
						ProductID:     "1",
					},
				},
				Features: []product.Feature{
					{
						ID:         "1",
						Name:       "feature1",
						ProductIDs: []string{"1"},
					},
				},
			},
			wantErr: false,
			setup: func() *product.Service {
				stripeClient, mockStripeBackend, mockProductRepo, mockPriceRepo, mockFeatureRepo := mockService(t)
				mockProductRepo.EXPECT().Create(ctx, product.Product{
					ID:          "1",
					Name:        "product1",
					Description: "product 1",
					Behavior:    product.BasicBehavior,
					Prices: []product.Price{
						{
							ID:               "1",
							Name:             "price1",
							Amount:           100,
							Currency:         "usd",
							BillingScheme:    product.BillingSchemeFlat,
							UsageType:        product.PriceUsageTypeLicensed,
							MeteredAggregate: "sum",
							TierMode:         product.PriceTierModeGraduated,
							Interval:         "month",
						},
					},
					Features: []product.Feature{
						{
							ID:   "1",
							Name: "feature1",
						},
					},
				}).Return(product.Product{
					ID:          "1",
					Name:        "product1",
					Description: "product 1",
					Behavior:    product.BasicBehavior,
				}, nil)
				mockStripeBackend.EXPECT().Call("POST", "/v1/products", "key_123", &stripe.ProductParams{
					Params: stripe.Params{
						Context: ctx,
					},
					ID:          new(""),
					Name:        new(""),
					Description: new("product 1"),
					Metadata: map[string]string{
						"behavior":      "basic",
						"credit_amount": "0",
						"managed_by":    "frontier",
						"name":          "product1",
						"product_id":    "1",
					},
				}, &stripe.Product{}).Return(nil)

				mockPriceRepo.EXPECT().Create(ctx, product.Price{
					ID:               "1",
					Name:             "price1",
					Amount:           100,
					Currency:         "usd",
					ProductID:        "1",
					BillingScheme:    product.BillingSchemeFlat,
					UsageType:        product.PriceUsageTypeLicensed,
					TierMode:         product.PriceTierModeGraduated,
					Interval:         "month",
					MeteredAggregate: "sum",
				}).Return(product.Price{
					ID:            "1",
					Name:          "price1",
					Amount:        100,
					Currency:      "usd",
					ProductID:     "1",
					Interval:      "month",
					BillingScheme: product.BillingSchemeFlat,
					UsageType:     product.PriceUsageTypeLicensed,
				}, nil)
				mockStripeBackend.EXPECT().Call("POST", "/v1/prices", "key_123", &stripe.PriceParams{
					Params: stripe.Params{
						Context: ctx,
					},
					Product:    new("1"),
					Currency:   new("usd"),
					UnitAmount: stripe.Int64(100),
					Metadata: map[string]string{
						"name":       "price1",
						"product_id": "1",
						"price_id":   "1",
						"managed_by": "frontier",
					},
					BillingScheme: new("per_unit"),
					Nickname:      new("price1"),
					Recurring: &stripe.PriceRecurringParams{
						Interval:  new("month"),
						UsageType: new("licensed"),
					},
				}, &stripe.Price{
					ID: "",
				}).Return(nil)

				mockFeatureRepo.EXPECT().GetByName(ctx, "feature1").Return(product.Feature{
					ID:   "1",
					Name: "feature1",
				}, nil)
				mockFeatureRepo.EXPECT().UpdateByName(ctx, product.Feature{
					ID:         "1",
					Name:       "feature1",
					ProductIDs: []string{"1"},
				}).Return(product.Feature{
					ID:         "1",
					Name:       "feature1",
					ProductIDs: []string{"1"},
				}, nil)
				return product.NewService(stripeClient, mockProductRepo, mockPriceRepo, mockFeatureRepo)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := tt.setup()
			got, err := s.Create(ctx, tt.args.product)
			if (err != nil) != tt.wantErr {
				t.Errorf("Create() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("diff (-)want (+)got:\n%s", diff)
			}
		})
	}
}

func TestService_GetByID(t *testing.T) {
	ctx := context.Background()
	type args struct {
		id string
	}
	tests := []struct {
		name    string
		args    args
		want    product.Product
		wantErr bool
		setup   func() *product.Service
	}{
		{
			name: "should get product by name",
			args: args{
				id: "product1",
			},
			want: product.Product{
				ID:          "1",
				Name:        "product1",
				Description: "product 1",
				Behavior:    product.BasicBehavior,
				Prices: []product.Price{
					{
						ID:        "1",
						Name:      "price1",
						Amount:    100,
						Currency:  "usd",
						UsageType: product.PriceUsageTypeLicensed,
					},
				},
				Features: []product.Feature{
					{
						ID:   "1",
						Name: "feature1",
					},
				},
			},
			wantErr: false,
			setup: func() *product.Service {
				stripeClient, _, mockProductRepo, mockPriceRepo, mockFeatureRepo := mockService(t)
				mockProductRepo.EXPECT().GetByName(ctx, "product1").Return(product.Product{
					ID:          "1",
					Name:        "product1",
					Description: "product 1",
					Behavior:    product.BasicBehavior,
				}, nil)

				mockPriceRepo.EXPECT().List(ctx, product.Filter{
					ProductID: "1",
				}).Return([]product.Price{
					{
						ID:        "1",
						Name:      "price1",
						Amount:    100,
						Currency:  "usd",
						UsageType: product.PriceUsageTypeLicensed,
					},
				}, nil)

				mockFeatureRepo.EXPECT().List(ctx, product.Filter{
					ProductID: "1",
				}).Return([]product.Feature{
					{
						ID:   "1",
						Name: "feature1",
					},
				}, nil)

				return product.NewService(stripeClient, mockProductRepo, mockPriceRepo, mockFeatureRepo)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := tt.setup()
			got, err := s.GetByID(ctx, tt.args.id)
			if (err != nil) != tt.wantErr {
				t.Errorf("GetByID() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("GetByID() got = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestService_Update(t *testing.T) {
	ctx := context.Background()
	type args struct {
		product product.Product
	}
	tests := []struct {
		name    string
		args    args
		want    product.Product
		wantErr bool
		setup   func() *product.Service
	}{
		{
			name: "should update product description in repo and billing provider",
			args: args{
				product: product.Product{
					ID:          "1",
					Name:        "product1",
					Description: "product 1 new description",
					Behavior:    product.BasicBehavior,
				},
			},
			want: product.Product{
				ID:          "1",
				Name:        "product1",
				Description: "product 1 new description",
				Behavior:    product.BasicBehavior,
			},
			wantErr: false,
			setup: func() *product.Service {
				stripeClient, mockStripeBackend, mockProductRepo, mockPriceRepo, mockFeatureRepo := mockService(t)

				mockProductRepo.EXPECT().GetByID(ctx, "1").Return(product.Product{
					ID:          "1",
					Name:        "product1",
					Description: "product 1",
					Behavior:    product.BasicBehavior,
				}, nil)
				mockProductRepo.EXPECT().UpdateByName(ctx, product.Product{
					ID:          "1",
					Name:        "product1",
					Description: "product 1 new description",
					Behavior:    product.BasicBehavior,
				}).Return(product.Product{
					ID:          "1",
					Name:        "product1",
					Description: "product 1 new description",
					Behavior:    product.BasicBehavior,
				}, nil)
				mockStripeBackend.EXPECT().Call("POST", "/v1/products/", "key_123", &stripe.ProductParams{
					Params: stripe.Params{
						Context: ctx,
					},
					Name:        new(""),
					Description: new("product 1 new description"),
					Metadata: map[string]string{
						"behavior":   "basic",
						"managed_by": "frontier",
						"name":       "product1",
						"product_id": "1",
						"plan_ids":   "",
					},
				}, &stripe.Product{}).Return(nil)

				mockPriceRepo.EXPECT().List(ctx, product.Filter{
					ProductID: "1",
				}).Return([]product.Price{}, nil)

				mockFeatureRepo.EXPECT().List(ctx, product.Filter{
					ProductID: "1",
				}).Return([]product.Feature{}, nil)
				return product.NewService(stripeClient, mockProductRepo, mockPriceRepo, mockFeatureRepo)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := tt.setup()
			got, err := s.Update(ctx, tt.args.product)
			if (err != nil) != tt.wantErr {
				t.Errorf("Update() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if diff := reflect.DeepEqual(tt.want, got); diff {
				t.Errorf("Update() got = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestService_Update_ResetsOmittedFields(t *testing.T) {
	ctx := context.Background()
	stripeClient, be, pr, priceRepo, fr := mockService(t)

	// the product on the server carries a title, description, and a full config
	existing := product.Product{
		ID:          "prod-1",
		Name:        "product1",
		Title:       "Old title",
		Description: "old description",
		Behavior:    product.BasicBehavior,
		Config:      product.BehaviorConfig{CreditAmount: 5, SeatLimit: 3, MinQuantity: 2, MaxQuantity: 9},
	}
	pr.EXPECT().GetByID(mock.Anything, "prod-1").Return(existing, nil)

	// the update omits the title, description, and every config field, so each is
	// written back as its zero value rather than kept from the server.
	reset := existing
	reset.Title = ""
	reset.Description = ""
	reset.Config = product.BehaviorConfig{}
	pr.EXPECT().UpdateByName(mock.Anything, mock.MatchedBy(func(p product.Product) bool {
		return p.Title == "" && p.Description == "" && p.Config == (product.BehaviorConfig{})
	})).Return(reset, nil)

	be.EXPECT().Call("POST", "/v1/products/", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	priceRepo.EXPECT().List(mock.Anything, product.Filter{ProductID: "prod-1"}).Return([]product.Price{}, nil)
	fr.EXPECT().List(mock.Anything, mock.Anything).Return([]product.Feature{}, nil)

	svc := product.NewService(stripeClient, pr, priceRepo, fr)
	if _, err := svc.Update(ctx, product.Product{
		ID:       "prod-1",
		Name:     "product1",
		Behavior: product.BasicBehavior,
	}); err != nil {
		t.Fatalf("Update() unexpected error = %v", err)
	}
}

func TestPrice_IsActive(t *testing.T) {
	tests := []struct {
		name  string
		state string
		want  bool
	}{
		{name: "explicit active state is active", state: "active", want: true},
		{name: "empty state is treated as active", state: "", want: true},
		{name: "inactive state is not active", state: "inactive", want: false},
		{name: "unknown state is not active", state: "archived", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := product.Price{State: tt.state}
			if got := p.IsActive(); got != tt.want {
				t.Errorf("IsActive() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestService_Update_ConvergesPrices(t *testing.T) {
	ctx := context.Background()
	existing := product.Product{
		ID:          "prod-1",
		Name:        "product1",
		Description: "product 1",
		Behavior:    product.BasicBehavior,
	}

	// expectProductNoise sets up the product-level mock calls every Update
	// makes, so a price test asserts only on the price calls.
	expectProductNoise := func(be *stripemock.Backend, pr *mocks.Repository, fr *mocks.FeatureRepository) {
		pr.EXPECT().GetByID(mock.Anything, "prod-1").Return(existing, nil)
		pr.EXPECT().UpdateByName(mock.Anything, mock.Anything).Return(existing, nil)
		fr.EXPECT().List(mock.Anything, mock.Anything).Return([]product.Feature{}, nil)
		be.EXPECT().Call("POST", "/v1/products/", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	}

	// expectPriceRead sets up only the reads a validation check needs. A
	// validation error must return before any product or price mutation, so no
	// other mock calls are set and a strict mock fails if the code mutates anything.
	expectPriceRead := func(pr *mocks.Repository, priceRepo *mocks.PriceRepository, current []product.Price) {
		pr.EXPECT().GetByID(mock.Anything, "prod-1").Return(existing, nil)
		priceRepo.EXPECT().List(mock.Anything, product.Filter{ProductID: "prod-1"}).Return(current, nil)
	}

	desired := func(prices ...product.Price) product.Product {
		return product.Product{
			ID:          "prod-1",
			Name:        "product1",
			Description: "product 1",
			Behavior:    product.BasicBehavior,
			Prices:      prices,
		}
	}
	monthly := product.Price{
		Name:          "monthly",
		Amount:        100,
		Currency:      "usd",
		BillingScheme: product.BillingSchemeFlat,
		UsageType:     product.PriceUsageTypeLicensed,
		Interval:      "month",
	}

	t.Run("adds a price when the desired list names one the product does not have", func(t *testing.T) {
		stripeClient, be, pr, priceRepo, fr := mockService(t)
		expectProductNoise(be, pr, fr)
		priceRepo.EXPECT().List(mock.Anything, product.Filter{ProductID: "prod-1"}).Return([]product.Price{}, nil)
		be.EXPECT().Call("POST", "/v1/prices", mock.Anything, mock.Anything, mock.Anything).Return(nil)
		priceRepo.EXPECT().Create(mock.Anything, mock.MatchedBy(func(p product.Price) bool {
			return p.Name == "monthly" && p.ProductID == "prod-1" && p.Amount == 100
		})).Return(monthly, nil)

		svc := product.NewService(stripeClient, pr, priceRepo, fr)
		if _, err := svc.Update(ctx, desired(monthly)); err != nil {
			t.Fatalf("Update() unexpected error = %v", err)
		}
	})

	t.Run("rejects an in-place amount change without mutating the product", func(t *testing.T) {
		stripeClient, _, pr, priceRepo, fr := mockService(t)
		expectPriceRead(pr, priceRepo, []product.Price{{Name: "monthly", Amount: 100, Currency: "usd", Interval: "month"}})

		svc := product.NewService(stripeClient, pr, priceRepo, fr)
		changed := monthly
		changed.Amount = 200
		if _, err := svc.Update(ctx, desired(changed)); err == nil {
			t.Fatalf("Update() expected an error for an in-place amount change, got nil")
		}
	})

	t.Run("rejects a currency change on an existing price name", func(t *testing.T) {
		stripeClient, _, pr, priceRepo, fr := mockService(t)
		expectPriceRead(pr, priceRepo, []product.Price{{Name: "monthly", Amount: 100, Currency: "usd", Interval: "month"}})

		svc := product.NewService(stripeClient, pr, priceRepo, fr)
		changed := monthly
		changed.Currency = "eur"
		if _, err := svc.Update(ctx, desired(changed)); err == nil {
			t.Fatalf("Update() expected an error for a currency change, got nil")
		}
	})

	t.Run("rejects a duplicate price name in the desired list", func(t *testing.T) {
		stripeClient, _, pr, priceRepo, fr := mockService(t)
		expectPriceRead(pr, priceRepo, []product.Price{})

		svc := product.NewService(stripeClient, pr, priceRepo, fr)
		if _, err := svc.Update(ctx, desired(monthly, monthly)); err == nil {
			t.Fatalf("Update() expected an error for a duplicate price name, got nil")
		}
	})

	t.Run("rejects an empty price name", func(t *testing.T) {
		stripeClient, _, pr, priceRepo, fr := mockService(t)
		expectPriceRead(pr, priceRepo, []product.Price{})

		svc := product.NewService(stripeClient, pr, priceRepo, fr)
		noName := monthly
		noName.Name = ""
		if _, err := svc.Update(ctx, desired(noName)); err == nil {
			t.Fatalf("Update() expected an error for an empty price name, got nil")
		}
	})

	t.Run("deactivates an active price the desired list omits", func(t *testing.T) {
		stripeClient, be, pr, priceRepo, fr := mockService(t)
		expectProductNoise(be, pr, fr)
		priceRepo.EXPECT().List(mock.Anything, product.Filter{ProductID: "prod-1"}).Return([]product.Price{
			{ID: "price-monthly", Name: "monthly", Amount: 100, Currency: "usd", Interval: "month", State: "active"},
			{ID: "price-old", ProviderID: "stripe_old", Name: "old_monthly", Amount: 100, State: "active"},
		}, nil)
		// the omitted active price is deactivated in provider and repo
		be.EXPECT().Call("POST", "/v1/prices/stripe_old", mock.Anything, mock.Anything, mock.Anything).Return(nil)
		priceRepo.EXPECT().UpdateByID(mock.Anything, mock.MatchedBy(func(p product.Price) bool {
			return p.Name == "old_monthly" && p.State == "inactive"
		})).Return(product.Price{}, nil)

		svc := product.NewService(stripeClient, pr, priceRepo, fr)
		if _, err := svc.Update(ctx, desired(monthly)); err != nil {
			t.Fatalf("Update() unexpected error = %v", err)
		}
	})

	t.Run("is a no-op when the desired price already exists unchanged", func(t *testing.T) {
		stripeClient, be, pr, priceRepo, fr := mockService(t)
		expectProductNoise(be, pr, fr)
		priceRepo.EXPECT().List(mock.Anything, product.Filter{ProductID: "prod-1"}).
			Return([]product.Price{{ID: "price-monthly", Name: "monthly", Amount: 100, Currency: "usd", Interval: "month", State: "active"}}, nil)

		// No price Create/UpdateByID or Stripe price calls are set up, so if
		// convergePrices made any change the strict mocks would fail the test.
		svc := product.NewService(stripeClient, pr, priceRepo, fr)
		if _, err := svc.Update(ctx, desired(monthly)); err != nil {
			t.Fatalf("Update() unexpected error = %v", err)
		}
	})

	t.Run("does not reject a metered price whose desired aggregate is omitted", func(t *testing.T) {
		stripeClient, be, pr, priceRepo, fr := mockService(t)
		expectProductNoise(be, pr, fr)
		priceRepo.EXPECT().List(mock.Anything, product.Filter{ProductID: "prod-1"}).
			Return([]product.Price{{ID: "price-metered", Name: "metered", Amount: 1, Currency: "usd", Interval: "month", UsageType: product.PriceUsageTypeMetered, MeteredAggregate: "sum", State: "active"}}, nil)

		// the desired price omits metered_aggregate; the "sum" default must smooth
		// it so the immutable check does not falsely reject on a later update.
		metered := product.Price{Name: "metered", Amount: 1, Currency: "usd", Interval: "month", UsageType: product.PriceUsageTypeMetered}
		svc := product.NewService(stripeClient, pr, priceRepo, fr)
		if _, err := svc.Update(ctx, desired(metered)); err != nil {
			t.Fatalf("Update() unexpected error = %v", err)
		}
	})

	t.Run("does not reject a currency-case difference", func(t *testing.T) {
		stripeClient, be, pr, priceRepo, fr := mockService(t)
		expectProductNoise(be, pr, fr)
		priceRepo.EXPECT().List(mock.Anything, product.Filter{ProductID: "prod-1"}).
			Return([]product.Price{{ID: "price-monthly", Name: "monthly", Amount: 100, Currency: "usd", Interval: "month", State: "active"}}, nil)

		upper := monthly
		upper.Currency = "USD" // server stored "usd"; must not read as a change
		svc := product.NewService(stripeClient, pr, priceRepo, fr)
		if _, err := svc.Update(ctx, desired(upper)); err != nil {
			t.Fatalf("Update() unexpected error = %v", err)
		}
	})

	t.Run("empty price list leaves existing prices untouched", func(t *testing.T) {
		stripeClient, be, pr, priceRepo, fr := mockService(t)
		expectProductNoise(be, pr, fr)
		// populateProduct still lists prices for the return value; a product with
		// an existing price must not have it deactivated just because none were sent.
		priceRepo.EXPECT().List(mock.Anything, product.Filter{ProductID: "prod-1"}).
			Return([]product.Price{{ID: "price-monthly", Name: "monthly", Amount: 100, State: "active"}}, nil)

		svc := product.NewService(stripeClient, pr, priceRepo, fr)
		if _, err := svc.Update(ctx, desired()); err != nil {
			t.Fatalf("Update() unexpected error = %v", err)
		}
	})

	t.Run("activates an inactive price the desired list names again", func(t *testing.T) {
		stripeClient, be, pr, priceRepo, fr := mockService(t)
		expectProductNoise(be, pr, fr)
		priceRepo.EXPECT().List(mock.Anything, product.Filter{ProductID: "prod-1"}).Return([]product.Price{
			{ID: "price-monthly", ProviderID: "stripe_monthly", Name: "monthly", Amount: 100, Currency: "usd", Interval: "month", State: "inactive"},
		}, nil)
		// the inactive price is activated in provider and repo, not recreated
		be.EXPECT().Call("POST", "/v1/prices/stripe_monthly", mock.Anything, mock.Anything, mock.Anything).Return(nil)
		priceRepo.EXPECT().UpdateByID(mock.Anything, mock.MatchedBy(func(p product.Price) bool {
			return p.Name == "monthly" && p.State == "active"
		})).Return(product.Price{}, nil)

		svc := product.NewService(stripeClient, pr, priceRepo, fr)
		if _, err := svc.Update(ctx, desired(monthly)); err != nil {
			t.Fatalf("Update() unexpected error = %v", err)
		}
	})

	t.Run("a name with surrounding whitespace matches the existing price", func(t *testing.T) {
		stripeClient, be, pr, priceRepo, fr := mockService(t)
		expectProductNoise(be, pr, fr)
		priceRepo.EXPECT().List(mock.Anything, product.Filter{ProductID: "prod-1"}).
			Return([]product.Price{{ID: "price-monthly", Name: "monthly", Amount: 100, Currency: "usd", Interval: "month", State: "active"}}, nil)

		// No Create/UpdateByID or Stripe price calls: "  monthly  " must resolve to
		// the existing "monthly", not a new price plus a deactivation of the real one.
		svc := product.NewService(stripeClient, pr, priceRepo, fr)
		spaced := monthly
		spaced.Name = "  monthly  "
		if _, err := svc.Update(ctx, desired(spaced)); err != nil {
			t.Fatalf("Update() unexpected error = %v", err)
		}
	})

	t.Run("rejects a metered aggregate change on an existing price name", func(t *testing.T) {
		stripeClient, _, pr, priceRepo, fr := mockService(t)
		expectPriceRead(pr, priceRepo, []product.Price{
			{Name: "usage", Currency: "usd", Interval: "month", UsageType: product.PriceUsageTypeMetered, MeteredAggregate: "sum"},
		})

		svc := product.NewService(stripeClient, pr, priceRepo, fr)
		changed := product.Price{
			Name: "usage", Currency: "usd", Interval: "month",
			UsageType: product.PriceUsageTypeMetered, MeteredAggregate: "max",
		}
		if _, err := svc.Update(ctx, desired(changed)); err == nil {
			t.Fatalf("Update() expected an error for a metered aggregate change, got nil")
		}
	})

	t.Run("adds a price before it deactivates an omitted one", func(t *testing.T) {
		stripeClient, be, pr, priceRepo, fr := mockService(t)
		expectProductNoise(be, pr, fr)
		priceRepo.EXPECT().List(mock.Anything, product.Filter{ProductID: "prod-1"}).Return([]product.Price{
			{ID: "price-old", ProviderID: "stripe_old", Name: "old", Amount: 100, Currency: "usd", Interval: "month", State: "active"},
		}, nil)

		var order []string
		be.EXPECT().Call("POST", "/v1/prices", mock.Anything, mock.Anything, mock.Anything).Return(nil)
		priceRepo.EXPECT().Create(mock.Anything, mock.MatchedBy(func(p product.Price) bool { return p.Name == "new" })).
			Run(func(_ context.Context, _ product.Price) { order = append(order, "add") }).
			Return(product.Price{Name: "new"}, nil)
		be.EXPECT().Call("POST", "/v1/prices/stripe_old", mock.Anything, mock.Anything, mock.Anything).Return(nil)
		priceRepo.EXPECT().UpdateByID(mock.Anything, mock.MatchedBy(func(p product.Price) bool { return p.Name == "old" && p.State == "inactive" })).
			Run(func(_ context.Context, _ product.Price) { order = append(order, "deactivate") }).
			Return(product.Price{}, nil)

		svc := product.NewService(stripeClient, pr, priceRepo, fr)
		newPrice := product.Price{Name: "new", Amount: 200, Currency: "usd", BillingScheme: product.BillingSchemeFlat, UsageType: product.PriceUsageTypeLicensed, Interval: "month"}
		if _, err := svc.Update(ctx, desired(newPrice)); err != nil {
			t.Fatalf("Update() unexpected error = %v", err)
		}
		if len(order) != 2 || order[0] != "add" || order[1] != "deactivate" {
			t.Fatalf("expected add before deactivate, got %v", order)
		}
	})
}

func TestService_CreatePrice(t *testing.T) {
	ctx := context.Background()
	type args struct {
		price product.Price
	}
	tests := []struct {
		name    string
		args    args
		want    product.Price
		wantErr bool
		setup   func() *product.Service
	}{
		{
			name: "should create price in repo and billing provider",
			args: args{
				price: product.Price{
					ID:            "1",
					Name:          "price1",
					Amount:        100,
					Currency:      "USD", // stored lowercased
					ProductID:     "1",
					BillingScheme: product.BillingSchemeFlat,
					UsageType:     product.PriceUsageTypeLicensed,
					Interval:      "month",
				},
			},
			want: product.Price{
				ID:            "1",
				Name:          "price1",
				Amount:        100,
				Currency:      "usd",
				ProductID:     "1",
				BillingScheme: product.BillingSchemeFlat,
				UsageType:     product.PriceUsageTypeLicensed,
				Interval:      "month",
			},
			wantErr: false,
			setup: func() *product.Service {
				stripeClient, mockStripeBackend, mockProductRepo, mockPriceRepo, mockFeatureRepo := mockService(t)
				mockPriceRepo.EXPECT().Create(ctx, product.Price{
					ID:               "1",
					Name:             "price1",
					Amount:           100,
					Currency:         "usd", // lowercased from "USD"
					ProductID:        "1",
					BillingScheme:    product.BillingSchemeFlat,
					UsageType:        product.PriceUsageTypeLicensed,
					MeteredAggregate: "sum", // defaulted
					Interval:         "month",
				}).Return(product.Price{
					ID:            "1",
					Name:          "price1",
					Amount:        100,
					Currency:      "usd",
					ProductID:     "1",
					BillingScheme: product.BillingSchemeFlat,
					UsageType:     product.PriceUsageTypeLicensed,
					Interval:      "month",
				}, nil)
				mockStripeBackend.EXPECT().Call("POST", "/v1/prices", "key_123", &stripe.PriceParams{
					Params: stripe.Params{
						Context: ctx,
					},
					Product:    new("1"),
					Currency:   new("usd"),
					UnitAmount: stripe.Int64(100),
					Metadata: map[string]string{
						"name":       "price1",
						"product_id": "1",
						"price_id":   "1",
						"managed_by": "frontier",
					},
					BillingScheme: new("per_unit"),
					Nickname:      new("price1"),
					Recurring: &stripe.PriceRecurringParams{
						Interval:  new("month"),
						UsageType: new("licensed"),
					},
				}, &stripe.Price{
					ID: "",
				}).Return(nil)
				return product.NewService(stripeClient, mockProductRepo, mockPriceRepo, mockFeatureRepo)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := tt.setup()
			got, err := s.CreatePrice(ctx, tt.args.price)
			if (err != nil) != tt.wantErr {
				t.Errorf("CreatePrice() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("CreatePrice() got = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestService_UpdatePrice(t *testing.T) {
	ctx := context.Background()
	type args struct {
		price product.Price
	}
	tests := []struct {
		name    string
		args    args
		want    product.Price
		wantErr bool
		setup   func() *product.Service
	}{
		{
			name: "should update price name in repo and billing provider",
			args: args{
				price: product.Price{
					ID:            "1",
					Name:          "price1.1",
					Amount:        100,
					Currency:      "usd",
					ProductID:     "1",
					BillingScheme: product.BillingSchemeFlat,
					UsageType:     product.PriceUsageTypeLicensed,
				},
			},
			want: product.Price{
				ID:            "1",
				Name:          "price1.1",
				Amount:        100,
				Currency:      "usd",
				ProductID:     "1",
				BillingScheme: product.BillingSchemeFlat,
				UsageType:     product.PriceUsageTypeLicensed,
			},
			wantErr: false,
			setup: func() *product.Service {
				stripeClient, mockStripeBackend, mockProductRepo, mockPriceRepo, mockFeatureRepo := mockService(t)
				mockPriceRepo.EXPECT().GetByID(ctx, "1").Return(product.Price{
					ID:            "1",
					Name:          "price1",
					Amount:        100,
					Currency:      "usd",
					ProductID:     "1",
					BillingScheme: product.BillingSchemeFlat,
					UsageType:     product.PriceUsageTypeLicensed,
				}, nil)

				mockPriceRepo.EXPECT().UpdateByID(ctx, product.Price{
					ID:            "1",
					Name:          "price1.1",
					Amount:        100,
					Currency:      "usd",
					ProductID:     "1",
					BillingScheme: product.BillingSchemeFlat,
					UsageType:     product.PriceUsageTypeLicensed,
				}).Return(product.Price{
					ID:            "1",
					Name:          "price1.1",
					Amount:        100,
					Currency:      "usd",
					ProductID:     "1",
					BillingScheme: product.BillingSchemeFlat,
					UsageType:     product.PriceUsageTypeLicensed,
				}, nil)

				mockStripeBackend.EXPECT().Call("POST", "/v1/prices/", "key_123", &stripe.PriceParams{
					Params: stripe.Params{
						Context: ctx,
					},
					Metadata: map[string]string{
						"name":       "price1.1",
						"product_id": "1",
						"price_id":   "1",
						"managed_by": "frontier",
					},
					Nickname: new("price1.1"),
				}, &stripe.Price{
					ID: "",
				}).Return(nil)

				return product.NewService(stripeClient, mockProductRepo, mockPriceRepo, mockFeatureRepo)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := tt.setup()
			got, err := s.UpdatePrice(ctx, tt.args.price)
			if (err != nil) != tt.wantErr {
				t.Errorf("UpdatePrice() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("UpdatePrice() got = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestService_UpsertFeature(t *testing.T) {
	ctx := context.Background()
	type args struct {
		feature product.Feature
	}
	tests := []struct {
		name    string
		args    args
		want    product.Feature
		wantErr bool
		setup   func() *product.Service
	}{
		{
			name: "should create feature in repo if doesn't exists",
			args: args{
				feature: product.Feature{
					ID:         "1",
					Name:       "feature1",
					Title:      "Feature 1",
					ProductIDs: []string{"1"},
				},
			},
			want: product.Feature{
				ID:         "1",
				Name:       "feature1",
				Title:      "Feature 1",
				ProductIDs: []string{"1"},
			},
			wantErr: false,
			setup: func() *product.Service {
				stripeClient, _, mockProductRepo, mockPriceRepo, mockFeatureRepo := mockService(t)
				mockFeatureRepo.EXPECT().GetByName(ctx, "feature1").Return(product.Feature{}, product.ErrFeatureNotFound)
				mockFeatureRepo.EXPECT().Create(ctx, product.Feature{
					ID:         "1",
					Name:       "feature1",
					Title:      "Feature 1",
					ProductIDs: []string{"1"},
				}).Return(product.Feature{
					ID:         "1",
					Name:       "feature1",
					Title:      "Feature 1",
					ProductIDs: []string{"1"},
				}, nil)
				return product.NewService(stripeClient, mockProductRepo, mockPriceRepo, mockFeatureRepo)
			},
		},
		{
			name: "should update feature in repo if already exists",
			args: args{
				feature: product.Feature{
					ID:         "1",
					Name:       "feature1",
					Title:      "Feature 1.1",
					ProductIDs: []string{"1"},
				},
			},
			want: product.Feature{
				ID:         "1",
				Name:       "feature1",
				Title:      "Feature 1.1",
				ProductIDs: []string{"1"},
			},
			wantErr: false,
			setup: func() *product.Service {
				stripeClient, _, mockProductRepo, mockPriceRepo, mockFeatureRepo := mockService(t)
				mockFeatureRepo.EXPECT().GetByName(ctx, "feature1").Return(product.Feature{
					ID:         "1",
					Name:       "feature1",
					Title:      "Feature 1",
					ProductIDs: []string{"1"},
				}, nil)
				mockFeatureRepo.EXPECT().UpdateByName(ctx, product.Feature{
					ID:         "1",
					Name:       "feature1",
					Title:      "Feature 1.1",
					ProductIDs: []string{"1"},
				}).Return(product.Feature{
					ID:         "1",
					Name:       "feature1",
					Title:      "Feature 1.1",
					ProductIDs: []string{"1"},
				}, nil)
				return product.NewService(stripeClient, mockProductRepo, mockPriceRepo, mockFeatureRepo)
			},
		},
		{
			name: "should keep existing product links when upserting the feature for another product",
			args: args{
				feature: product.Feature{
					Name:       "feature1",
					ProductIDs: []string{"product-c"},
				},
			},
			want: product.Feature{
				ID:         "1",
				Name:       "feature1",
				Title:      "Feature 1",
				ProductIDs: []string{"product-a", "product-b", "product-c"},
			},
			wantErr: false,
			setup: func() *product.Service {
				stripeClient, _, mockProductRepo, mockPriceRepo, mockFeatureRepo := mockService(t)
				mockFeatureRepo.EXPECT().GetByName(ctx, "feature1").Return(product.Feature{
					ID:         "1",
					Name:       "feature1",
					Title:      "Feature 1",
					ProductIDs: []string{"product-a", "product-b"},
				}, nil)
				mockFeatureRepo.EXPECT().UpdateByName(ctx, product.Feature{
					ID:         "1",
					Name:       "feature1",
					Title:      "Feature 1",
					ProductIDs: []string{"product-a", "product-b", "product-c"},
				}).Return(product.Feature{
					ID:         "1",
					Name:       "feature1",
					Title:      "Feature 1",
					ProductIDs: []string{"product-a", "product-b", "product-c"},
				}, nil)
				return product.NewService(stripeClient, mockProductRepo, mockPriceRepo, mockFeatureRepo)
			},
		},
		{
			name: "should keep existing product links when upserting with no product ids",
			args: args{
				feature: product.Feature{
					Name:       "feature1",
					ProductIDs: []string{},
				},
			},
			want: product.Feature{
				ID:         "1",
				Name:       "feature1",
				Title:      "Feature 1",
				ProductIDs: []string{"product-a", "product-b"},
			},
			wantErr: false,
			setup: func() *product.Service {
				stripeClient, _, mockProductRepo, mockPriceRepo, mockFeatureRepo := mockService(t)
				mockFeatureRepo.EXPECT().GetByName(ctx, "feature1").Return(product.Feature{
					ID:         "1",
					Name:       "feature1",
					Title:      "Feature 1",
					ProductIDs: []string{"product-a", "product-b"},
				}, nil)
				mockFeatureRepo.EXPECT().UpdateByName(ctx, product.Feature{
					ID:         "1",
					Name:       "feature1",
					Title:      "Feature 1",
					ProductIDs: []string{"product-a", "product-b"},
				}).Return(product.Feature{
					ID:         "1",
					Name:       "feature1",
					Title:      "Feature 1",
					ProductIDs: []string{"product-a", "product-b"},
				}, nil)
				return product.NewService(stripeClient, mockProductRepo, mockPriceRepo, mockFeatureRepo)
			},
		},
		{
			name: "should not duplicate product links when upserting with overlapping product ids",
			args: args{
				feature: product.Feature{
					Name:       "feature1",
					ProductIDs: []string{"product-b", "product-c"},
				},
			},
			want: product.Feature{
				ID:         "1",
				Name:       "feature1",
				Title:      "Feature 1",
				ProductIDs: []string{"product-a", "product-b", "product-c"},
			},
			wantErr: false,
			setup: func() *product.Service {
				stripeClient, _, mockProductRepo, mockPriceRepo, mockFeatureRepo := mockService(t)
				mockFeatureRepo.EXPECT().GetByName(ctx, "feature1").Return(product.Feature{
					ID:         "1",
					Name:       "feature1",
					Title:      "Feature 1",
					ProductIDs: []string{"product-a", "product-b"},
				}, nil)
				mockFeatureRepo.EXPECT().UpdateByName(ctx, product.Feature{
					ID:         "1",
					Name:       "feature1",
					Title:      "Feature 1",
					ProductIDs: []string{"product-a", "product-b", "product-c"},
				}).Return(product.Feature{
					ID:         "1",
					Name:       "feature1",
					Title:      "Feature 1",
					ProductIDs: []string{"product-a", "product-b", "product-c"},
				}, nil)
				return product.NewService(stripeClient, mockProductRepo, mockPriceRepo, mockFeatureRepo)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := tt.setup()
			got, err := s.UpsertFeature(ctx, tt.args.feature)
			if (err != nil) != tt.wantErr {
				t.Errorf("UpsertFeature() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("UpsertFeature() got = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestService_UpdateFeature(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name    string
		feature product.Feature
		want    product.Feature
		wantErr error
		setup   func() *product.Service
	}{
		{
			name: "should write title, metadata and product ids as given and ignore the request id",
			feature: product.Feature{
				ID:         "request-id",
				Name:       "feature1",
				ProductIDs: []string{"2", "2"},
			},
			want: product.Feature{
				ID:         "1",
				Name:       "feature1",
				ProductIDs: []string{"2"},
				Metadata:   metadata.Metadata{},
			},
			setup: func() *product.Service {
				stripeClient, _, mockProductRepo, mockPriceRepo, mockFeatureRepo := mockService(t)
				mockFeatureRepo.EXPECT().UpdateByName(ctx, product.Feature{
					Name:       "feature1",
					ProductIDs: []string{"2"},
					Metadata:   metadata.Metadata{},
				}).Return(product.Feature{
					ID:         "1",
					Name:       "feature1",
					ProductIDs: []string{"2"},
					Metadata:   metadata.Metadata{},
				}, nil)
				return product.NewService(stripeClient, mockProductRepo, mockPriceRepo, mockFeatureRepo)
			},
		},
		{
			name: "should write empty metadata when metadata is nil",
			feature: product.Feature{
				Name:     "feature1",
				Title:    "Feature 1",
				Metadata: nil,
			},
			want: product.Feature{
				ID:       "1",
				Name:     "feature1",
				Title:    "Feature 1",
				Metadata: metadata.Metadata{},
			},
			setup: func() *product.Service {
				stripeClient, _, mockProductRepo, mockPriceRepo, mockFeatureRepo := mockService(t)
				mockFeatureRepo.EXPECT().UpdateByName(ctx, product.Feature{
					Name:     "feature1",
					Title:    "Feature 1",
					Metadata: metadata.Metadata{},
				}).Return(product.Feature{
					ID:       "1",
					Name:     "feature1",
					Title:    "Feature 1",
					Metadata: metadata.Metadata{},
				}, nil)
				return product.NewService(stripeClient, mockProductRepo, mockPriceRepo, mockFeatureRepo)
			},
		},
		{
			name: "should write a non-empty title and metadata unchanged",
			feature: product.Feature{
				Name:       "feature1",
				Title:      "Audit logs",
				ProductIDs: []string{"1"},
				Metadata:   metadata.Metadata{"info": "x"},
			},
			want: product.Feature{
				ID:         "1",
				Name:       "feature1",
				Title:      "Audit logs",
				ProductIDs: []string{"1"},
				Metadata:   metadata.Metadata{"info": "x"},
			},
			setup: func() *product.Service {
				stripeClient, _, mockProductRepo, mockPriceRepo, mockFeatureRepo := mockService(t)
				mockFeatureRepo.EXPECT().UpdateByName(ctx, product.Feature{
					Name:       "feature1",
					Title:      "Audit logs",
					ProductIDs: []string{"1"},
					Metadata:   metadata.Metadata{"info": "x"},
				}).Return(product.Feature{
					ID:         "1",
					Name:       "feature1",
					Title:      "Audit logs",
					ProductIDs: []string{"1"},
					Metadata:   metadata.Metadata{"info": "x"},
				}, nil)
				return product.NewService(stripeClient, mockProductRepo, mockPriceRepo, mockFeatureRepo)
			},
		},
		{
			name: "should update a feature by name even when the name looks like a uuid",
			feature: product.Feature{
				Name:  "7f1c2d3e-4a5b-4c6d-8e7f-9a0b1c2d3e4f",
				Title: "Feature 1",
			},
			want: product.Feature{
				ID:       "1",
				Name:     "7f1c2d3e-4a5b-4c6d-8e7f-9a0b1c2d3e4f",
				Title:    "Feature 1",
				Metadata: metadata.Metadata{},
			},
			setup: func() *product.Service {
				stripeClient, _, mockProductRepo, mockPriceRepo, mockFeatureRepo := mockService(t)
				mockFeatureRepo.EXPECT().UpdateByName(ctx, product.Feature{
					Name:     "7f1c2d3e-4a5b-4c6d-8e7f-9a0b1c2d3e4f",
					Title:    "Feature 1",
					Metadata: metadata.Metadata{},
				}).Return(product.Feature{
					ID:       "1",
					Name:     "7f1c2d3e-4a5b-4c6d-8e7f-9a0b1c2d3e4f",
					Title:    "Feature 1",
					Metadata: metadata.Metadata{},
				}, nil)
				return product.NewService(stripeClient, mockProductRepo, mockPriceRepo, mockFeatureRepo)
			},
		},
		{
			name: "should return not found if feature does not exist",
			feature: product.Feature{
				Name: "feature1",
			},
			wantErr: product.ErrFeatureNotFound,
			setup: func() *product.Service {
				stripeClient, _, mockProductRepo, mockPriceRepo, mockFeatureRepo := mockService(t)
				mockFeatureRepo.EXPECT().UpdateByName(ctx, product.Feature{
					Name:     "feature1",
					Metadata: metadata.Metadata{},
				}).Return(product.Feature{}, product.ErrFeatureNotFound)
				return product.NewService(stripeClient, mockProductRepo, mockPriceRepo, mockFeatureRepo)
			},
		},
		{
			name:    "should return invalid detail if name is empty",
			feature: product.Feature{},
			wantErr: product.ErrInvalidFeatureDetail,
			setup: func() *product.Service {
				stripeClient, _, mockProductRepo, mockPriceRepo, mockFeatureRepo := mockService(t)
				return product.NewService(stripeClient, mockProductRepo, mockPriceRepo, mockFeatureRepo)
			},
		},
		{
			name:    "should return invalid detail if name is only spaces",
			feature: product.Feature{Name: "   "},
			wantErr: product.ErrInvalidFeatureDetail,
			setup: func() *product.Service {
				stripeClient, _, mockProductRepo, mockPriceRepo, mockFeatureRepo := mockService(t)
				return product.NewService(stripeClient, mockProductRepo, mockPriceRepo, mockFeatureRepo)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := tt.setup()
			got, err := s.UpdateFeature(ctx, tt.feature)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("UpdateFeature() error = %v, wantErr %v", err, tt.wantErr)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("UpdateFeature() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestService_AddFeatureToProduct(t *testing.T) {
	ctx := context.Background()
	type args struct {
		feature   product.Feature
		productID string
	}
	tests := []struct {
		name    string
		args    args
		wantErr bool
		setup   func() *product.Service
	}{
		{
			name: "should add feature to product",
			args: args{
				feature: product.Feature{
					ID:         "1",
					Name:       "feature1",
					Title:      "Feature 1",
					ProductIDs: []string{"1"},
				},
				productID: "2",
			},
			wantErr: false,
			setup: func() *product.Service {
				stripeClient, _, mockProductRepo, mockPriceRepo, mockFeatureRepo := mockService(t)
				mockFeatureRepo.EXPECT().GetByName(ctx, "feature1").Return(product.Feature{
					ID:         "1",
					Name:       "feature1",
					Title:      "Feature 1",
					ProductIDs: []string{"1"},
				}, nil)
				mockFeatureRepo.EXPECT().UpdateByName(ctx, product.Feature{
					ID:         "1",
					Name:       "feature1",
					Title:      "Feature 1",
					ProductIDs: []string{"1", "2"},
				}).Return(product.Feature{
					ID:         "1",
					Name:       "feature1",
					Title:      "Feature 1",
					ProductIDs: []string{"1", "2"},
				}, nil)
				return product.NewService(stripeClient, mockProductRepo, mockPriceRepo, mockFeatureRepo)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := tt.setup()
			if err := s.AddFeatureToProduct(ctx, tt.args.feature, tt.args.productID); (err != nil) != tt.wantErr {
				t.Errorf("AddFeatureToProduct() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestService_RemoveFeatureFromProduct(t *testing.T) {
	ctx := context.Background()
	type args struct {
		featureID string
		productID string
	}
	tests := []struct {
		name    string
		args    args
		wantErr bool
		setup   func() *product.Service
	}{
		{
			name: "should remove feature from product",
			args: args{
				featureID: "1",
				productID: "2",
			},
			wantErr: false,
			setup: func() *product.Service {
				stripeClient, _, mockProductRepo, mockPriceRepo, mockFeatureRepo := mockService(t)
				mockFeatureRepo.EXPECT().GetByName(ctx, "1").Return(product.Feature{
					ID:         "1",
					Name:       "feature1",
					Title:      "Feature 1",
					ProductIDs: []string{"1", "2"},
				}, nil)
				mockFeatureRepo.EXPECT().UpdateByName(ctx, product.Feature{
					ID:         "1",
					Name:       "feature1",
					Title:      "Feature 1",
					ProductIDs: []string{"1"},
				}).Return(product.Feature{
					ID:         "1",
					Name:       "feature1",
					Title:      "Feature 1",
					ProductIDs: []string{"1"},
				}, nil)
				return product.NewService(stripeClient, mockProductRepo, mockPriceRepo, mockFeatureRepo)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := tt.setup()
			if err := s.RemoveFeatureFromProduct(ctx, tt.args.featureID, tt.args.productID); (err != nil) != tt.wantErr {
				t.Errorf("RemoveFeatureFromProduct() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}
