package cmd

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/raystack/frontier/core/aggregates/orgbilling"
	"github.com/raystack/frontier/core/aggregates/orginvoices"
	"github.com/raystack/frontier/core/aggregates/orgpats"
	"github.com/raystack/frontier/core/aggregates/orgprojects"
	"github.com/raystack/frontier/core/aggregates/orgserviceuser"
	"github.com/raystack/frontier/core/aggregates/orgserviceusercredentials"
	"github.com/raystack/frontier/core/aggregates/orgtokens"
	"github.com/raystack/frontier/core/aggregates/orgusers"
	"github.com/raystack/frontier/core/aggregates/projectusers"
	"github.com/raystack/frontier/core/aggregates/userorgs"
	"github.com/raystack/frontier/core/aggregates/userprojects"
	"github.com/raystack/frontier/core/auditrecord"

	"github.com/raystack/frontier/core/kyc"
	"github.com/raystack/frontier/core/prospect"
	"github.com/raystack/frontier/core/userpat"

	"github.com/doug-martin/goqu/v9"
	"github.com/jackc/pgx/v5"
	"github.com/stripe/stripe-go/v79"

	prometheusmiddleware "github.com/grpc-ecosystem/go-grpc-middleware/providers/prometheus"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/raystack/frontier/internal/metrics"

	"github.com/prometheus/client_golang/prometheus/collectors"

	"github.com/raystack/frontier/core/webhook"

	"github.com/raystack/frontier/core/event"

	"github.com/raystack/frontier/billing/invoice"

	"github.com/raystack/frontier/billing/usage"

	"github.com/raystack/frontier/billing/credit"

	"github.com/raystack/frontier/billing/checkout"

	"github.com/raystack/frontier/billing/entitlement"

	"github.com/raystack/frontier/billing/plan"
	"github.com/raystack/frontier/billing/product"

	"github.com/raystack/frontier/billing/customer"
	"github.com/raystack/frontier/billing/subscription"
	"github.com/stripe/stripe-go/v79/client"

	"github.com/raystack/frontier/core/preference"

	"github.com/raystack/frontier/core/audit"
	"github.com/raystack/frontier/core/domain"

	"github.com/raystack/frontier/core/serviceuser"

	"github.com/lestrrat-go/jwx/v2/jwk"
	"github.com/raystack/frontier/core/authenticate/token"

	"github.com/raystack/frontier/pkg/server"

	"github.com/raystack/frontier/core/invitation"

	"github.com/raystack/frontier/pkg/mailer"

	"github.com/raystack/frontier/core/permission"
	"github.com/raystack/frontier/internal/bootstrap"

	"github.com/raystack/frontier/core/deleter"

	_ "github.com/authzed/authzed-go/proto/authzed/api/v0"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/raystack/frontier/core/authenticate"
	"github.com/raystack/frontier/core/authenticate/session"
	"github.com/raystack/frontier/core/metaschema"

	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/raystack/frontier/config"
	"github.com/raystack/frontier/core/consent"
	"github.com/raystack/frontier/core/group"
	"github.com/raystack/frontier/core/membership"
	"github.com/raystack/frontier/core/namespace"
	"github.com/raystack/frontier/core/organization"
	"github.com/raystack/frontier/core/policy"
	"github.com/raystack/frontier/core/project"
	"github.com/raystack/frontier/core/relation"
	"github.com/raystack/frontier/core/resource"
	"github.com/raystack/frontier/core/role"
	"github.com/raystack/frontier/core/user"
	"github.com/raystack/frontier/internal/api"
	"github.com/raystack/frontier/internal/store/postgres"
	"github.com/raystack/frontier/internal/store/spicedb"
	"github.com/raystack/frontier/pkg/db"

	"github.com/pkg/profile"
)

var GetStripeClientFunc func(logger *slog.Logger, cfg *config.Frontier) *client.API

func StartServer(logger *slog.Logger, cfg *config.Frontier) error {
	logger.Info("frontier starting", "version", config.Version)
	if profiling := os.Getenv("FRONTIER_PROFILE"); profiling == "true" || profiling == "1" {
		defer profile.Start(profile.CPUProfile, profile.ProfilePath("."), profile.NoShutdownHook).Stop()
	}

	ctx, cancelFunc := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer cancelFunc()

	dbClient, err := setupDB(cfg.DB, logger)
	if err != nil {
		return err
	}
	defer func() {
		logger.Debug("cleaning up db")
		if err := dbClient.Close(); err != nil {
			logger.Warn("db cleanup failed", "err", err)
		}
	}()

	promRegistry := prometheus.NewRegistry()
	promMetrics := prometheusmiddleware.NewClientMetrics(
		prometheusmiddleware.WithClientHandlingTimeHistogram(),
	)
	promRegistry.MustRegister(promMetrics)
	if cfg.App.MetricsPort > 0 {
		var dbName string
		if parsedUrl, err := pgx.ParseConfig(cfg.DB.URL); err == nil {
			dbName = parsedUrl.Database
		}
		dbPromCollector := collectors.NewDBStatsCollector(dbClient.DB.DB, dbName)
		promRegistry.MustRegister(
			dbPromCollector,
			collectors.NewGoCollector(),
			collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		)
		prometheus.DefaultRegisterer = promRegistry
		metrics.Init()
	}

	spiceDBClient, err := spicedb.New(cfg.SpiceDB, logger, promMetrics)
	if err != nil {
		return err
	}

	deps, err := buildAPIDependencies(logger, cfg, dbClient, spiceDBClient)
	if err != nil {
		return err
	}

	// prime the metaschema cache and start its periodic refresh. A failed prime
	// means validation would be silently off, so stop startup like a failed
	// migration rather than come up with an empty cache.
	if err := deps.MetaSchemaService.Init(ctx); err != nil {
		return fmt.Errorf("metaschemas initialization: %w", err)
	}
	defer func() {
		logger.Debug("cleaning up metaschemas")
		if err := deps.MetaSchemaService.Close(); err != nil {
			logger.Warn("metaschema service cleanup failed", "err", err)
		}
	}()

	// apply schema
	if err = deps.BootstrapService.MigrateSchema(ctx); err != nil {
		return err
	}
	logger.Info("migrated authz schema")

	// apply roles over nil org id
	// nil org is the default org of platform
	if err = deps.BootstrapService.MigrateRoles(ctx); err != nil {
		return err
	}
	// ensure the config-seeded bootstrap superuser service account (for automation/GitOps).
	// all other platform-user management is handled out-of-band via the GitOps reconcile flow.
	if err = deps.BootstrapService.EnsureBootstrapSuperUser(ctx); err != nil {
		return err
	}

	// Backfill legacy SU org policies. Non-fatal: this runs over unbounded
	// customer data and a single stuck row shouldn't brick the server.
	if err := deps.BootstrapService.MigrateServiceUserOrgPolicies(ctx); err != nil {
		logger.Warn("serviceuser org policy backfill had partial failures, continuing",
			"err", err)
	} else {
		logger.Info("backfilled serviceuser org policies")
	}

	// session service initialization and cleanup
	if err := deps.SessionService.InitSessions(ctx); err != nil {
		logger.Warn("sessions initialization failed", "err", err)
	}
	defer func() {
		logger.Debug("cleaning up sessions")
		if err := deps.SessionService.Close(); err != nil {
			logger.Warn("sessions cleanup failed", "err", err)
		}
	}()

	if err := deps.DomainService.InitDomainVerification(ctx); err != nil {
		logger.Warn("domain initialization failed", "err", err)
	}
	defer func() {
		logger.Debug("cleaning up domains")
		if err := deps.DomainService.Close(); err != nil {
			logger.Warn("domain cleanup failed", "err", err)
		}
	}()

	if err := deps.AuthnService.InitFlows(ctx); err != nil {
		logger.Warn("Authn initialization failed", "err", err)
	}
	defer func() {
		logger.Debug("cleaning up authn")
		if err := deps.AuthnService.Close(); err != nil {
			logger.Warn("Authn cleanup failed", "err", err)
		}
	}()

	if err := deps.PATAlertService.Init(ctx); err != nil {
		logger.Warn("PAT expiry alert service initialization failed", "err", err)
	}
	defer func() {
		logger.Debug("cleaning up PAT expiry alert service")
		if err := deps.PATAlertService.Close(); err != nil {
			logger.Warn("PAT alert service cleanup failed", "err", err)
		}
	}()

	// periodic cleanup of expired invitations (removes the row + both SpiceDB tuples)
	if err := deps.InvitationService.InitInvitationCleanup(ctx); err != nil {
		logger.Warn("invitation cleanup initialization failed", "err", err)
	}
	defer func() {
		logger.Debug("cleaning up expired invitations job")
		if err := deps.InvitationService.Close(); err != nil {
			logger.Warn("invitation cleanup shutdown failed", "err", err)
		}
	}()

	if cfg.Billing.StripeKey != "" {
		// billing services initialization and cleanup
		if err := deps.CustomerService.Init(ctx); err != nil {
			return err
		}
		defer func() {
			logger.Debug("cleaning up customers")
			if err := deps.CustomerService.Close(); err != nil {
				logger.Warn("customer service cleanup failed", "err", err)
			}
		}()

		if err := deps.CheckoutService.Init(ctx); err != nil {
			return err
		}
		defer func() {
			logger.Debug("cleaning up checkouts")
			if err := deps.CheckoutService.Close(); err != nil {
				logger.Warn("checkout service cleanup failed", "err", err)
			}
		}()

		if err := deps.SubscriptionService.Init(ctx); err != nil {
			return err
		}
		defer func() {
			logger.Debug("cleaning up subscriptions")
			if err := deps.SubscriptionService.Close(); err != nil {
				logger.Warn("subscription service cleanup failed", "err", err)
			}
		}()

		if err := deps.InvoiceService.Init(ctx); err != nil {
			return err
		}
		defer func() {
			logger.Debug("cleaning up invoices")
			if err := deps.InvoiceService.Close(); err != nil {
				logger.Warn("invoice service cleanup failed", "err", err)
			}
		}()
	}

	// gctx is cancelled when ctx is cancelled or when any member returns an
	// error, so a connect server failure also winds down the UI and listener.
	g, gctx := errgroup.WithContext(ctx)

	g.Go(func() error {
		if err := deps.LogListener.Listen(gctx); err != nil && !errors.Is(err, context.Canceled) {
			logger.Warn("log listener failed", "err", err)
		}
		return nil
	})

	g.Go(func() error {
		server.ServeUI(gctx, logger, cfg.UI, cfg.App)
		return nil
	})

	g.Go(func() error {
		return server.ServeConnect(gctx, logger, cfg.App, deps, promRegistry)
	})

	// Once shutdown starts, unregister the signal handler so a second
	// SIGINT/SIGTERM gets default handling and can kill a stuck drain
	// instead of being swallowed.
	go func() {
		<-gctx.Done()
		cancelFunc()
	}()

	// Wait for every server to finish draining before the deferred cleanup
	// above closes the database and other dependencies under them.
	return g.Wait()
}

func buildAPIDependencies(
	logger *slog.Logger,
	cfg *config.Frontier,
	dbc *db.Client,
	sdb *spicedb.SpiceDB,
) (api.Deps, error) {
	// Load additional traits from config file if specified
	traits, err := preference.LoadTraitsFromFile(cfg.App.AdditionalTraitsPath)
	if err != nil {
		return api.Deps{}, fmt.Errorf("failed to load additional traits: %w", err)
	}
	preferenceService := preference.NewService(postgres.NewPreferenceRepository(dbc), traits)

	// validated here so a deployment that asks for documents it cannot serve
	// fails at boot instead of at someone's signup
	if err := cfg.App.Consent.Validate(); err != nil {
		return api.Deps{}, err
	}
	if err := cfg.App.Deletion.Validate(); err != nil {
		return api.Deps{}, err
	}

	var tokenKeySet jwk.Set
	if len(cfg.App.Authentication.Token.RSAPath) > 0 {
		if ks, err := jwk.ReadFile(cfg.App.Authentication.Token.RSAPath); err != nil {
			return api.Deps{}, fmt.Errorf("failed to parse rsa key: %w", err)
		} else {
			tokenKeySet = ks
		}
	}
	if len(cfg.App.Authentication.Token.RSABase64) > 0 {
		rawDecoded, err := base64.StdEncoding.DecodeString(cfg.App.Authentication.Token.RSABase64)
		if err != nil {
			return api.Deps{}, fmt.Errorf("failed to decode rsa key as std-base64: %w", err)
		}
		if ks, err := jwk.Parse(rawDecoded); err != nil {
			return api.Deps{}, fmt.Errorf("failed to parse rsa key: %w", err)
		} else {
			tokenKeySet = ks
		}
	}
	tokenService := token.NewService(tokenKeySet, cfg.App.Authentication.Token.Issuer,
		cfg.App.Authentication.Token.Validity)
	sessionService := session.NewService(logger, postgres.NewSessionRepository(logger, dbc), cfg.App.Authentication.Session.Validity)

	namespaceRepository := postgres.NewNamespaceRepository(dbc)
	namespaceService := namespace.NewService(namespaceRepository)

	authzSchemaRepository := spicedb.NewSchemaRepository(logger, sdb)
	consistencyLevel := spicedb.ConsistencyLevel(cfg.SpiceDB.Consistency)
	if cfg.SpiceDB.FullyConsistent { //nolint:staticcheck
		consistencyLevel = spicedb.ConsistencyLevelFull
	}
	if !slices.Contains([]spicedb.ConsistencyLevel{
		spicedb.ConsistencyLevelFull,
		spicedb.ConsistencyLevelBestEffort,
		spicedb.ConsistencyLevelMinimizeLatency}, consistencyLevel) {
		return api.Deps{}, fmt.Errorf("invalid consistency level: %s", consistencyLevel)
	}
	authzRelationRepository := spicedb.NewRelationRepository(sdb, consistencyLevel, cfg.SpiceDB.CheckTrace)

	relationPGRepository := postgres.NewRelationRepository(dbc)
	relationService := relation.NewService(relationPGRepository, authzRelationRepository)

	permissionRepository := postgres.NewPermissionRepository(dbc)
	permissionService := permission.NewService(logger, permissionRepository, relationService)

	auditRecordRepository := postgres.NewAuditRecordRepository(dbc)

	consentService := consent.NewService(logger, cfg.App.Consent, auditRecordRepository)
	logConsentDocuments(logger, consentService)

	roleRepository := postgres.NewRoleRepository(dbc)
	policyPGRepository := postgres.NewPolicyRepository(dbc)
	userRepository := postgres.NewUserRepository(dbc)

	prospectRepository := postgres.NewProspectRepository(dbc)
	prospectService := prospect.NewService(prospectRepository, cfg.App.Prospect)

	userPATRepo := postgres.NewUserPATRepository(dbc)

	svUserRepo := postgres.NewServiceUserRepository(dbc)
	scUserCredRepo := postgres.NewServiceUserCredentialRepository(dbc)
	serviceUserService := serviceuser.NewService(logger, svUserRepo, scUserCredRepo, relationService, auditRecordRepository)

	var mailDialer mailer.Dialer = mailer.NewMockDialer()
	if cfg.App.Mailer.SMTPHost != "" && cfg.App.Mailer.SMTPHost != "smtp.example.com" {
		mailDialer = mailer.NewDialerImpl(cfg.App.Mailer.SMTPHost,
			cfg.App.Mailer.SMTPPort,
			cfg.App.Mailer.SMTPUsername,
			cfg.App.Mailer.SMTPPassword,
			cfg.App.Mailer.SMTPInsecure,
			cfg.App.Mailer.Headers,
			cfg.App.Mailer.TLSPolicy(),
		)
		logger.Info("mailer enabled", "host", cfg.App.Mailer.SMTPHost, "port", cfg.App.Mailer.SMTPPort)
	}

	wconfig := &webauthn.Config{
		RPDisplayName: cfg.App.Authentication.PassKey.RPDisplayName,
		RPID:          cfg.App.Authentication.PassKey.RPID,
		RPOrigins:     cfg.App.Authentication.PassKey.RPOrigins,
	}
	webAuthConfig, err := webauthn.New(wconfig)
	if err != nil {
		if wconfig.RPDisplayName == "" && wconfig.RPID == "" && wconfig.RPOrigins == nil {
			webAuthConfig = nil
		} else {
			return api.Deps{}, fmt.Errorf("failed to parse passkey config: %w", err)
		}
	}

	groupRepository := postgres.NewGroupRepository(dbc)
	organizationRepository := postgres.NewOrganizationRepository(dbc)

	roleService := role.NewService(roleRepository, relationService, permissionService, auditRecordRepository, cfg.App.PAT.DeniedPermissionsSet())
	// permission deletion prunes the deleted slug from role definitions; wired
	// back here because role.Service depends on permission.Service
	permissionService.SetRoleService(roleService)
	policyService := policy.NewService(policyPGRepository, relationService, roleService)
	userService := user.NewService(userRepository, relationService, sessionService, auditRecordRepository)
	patValidator := userpat.NewValidator(logger, userPATRepo, cfg.App.PAT)
	authnService := authenticate.NewService(logger, cfg.App.Authentication,
		postgres.NewFlowRepository(logger, dbc), mailDialer, tokenService, sessionService, userService, serviceUserService, webAuthConfig, patValidator,
		consentService)
	groupService := group.NewService(groupRepository, relationService, authnService, policyService)
	organizationService := organization.NewService(organizationRepository, relationService, userService,
		authnService, policyService, preferenceService, roleService)
	authnService.SetOrgService(organizationService)
	projectRepository := postgres.NewProjectRepository(dbc)
	projectService := project.NewService(projectRepository, relationService, policyService, authnService)

	membershipService := membership.NewService(logger, policyService, relationService, roleService, organizationService, userService, projectService, groupService, serviceUserService, auditRecordRepository)
	// Setter injection: org/group/project → membership is circular (membership
	// needs them for validation; they need membership for resource-by-principal
	// listing). Break the cycle post-init.
	organizationService.SetMembershipService(membershipService)
	serviceUserService.SetMembershipService(membershipService)
	groupService.SetMembershipService(membershipService)
	projectService.SetMembershipService(membershipService)

	orgKycRepository := postgres.NewOrgKycRepository(dbc)
	orgKycService := kyc.NewService(orgKycRepository)

	orgBillingRepository := postgres.NewOrgBillingRepository(dbc)
	orgBillingService := orgbilling.NewService(orgBillingRepository)

	orgInvoicesRepository := postgres.NewOrgInvoicesRepository(dbc)
	orgInvoicesService := orginvoices.NewService(orgInvoicesRepository)

	orgTokensRepository := postgres.NewOrgTokensRepository(dbc)
	orgTokensService := orgtokens.NewService(orgTokensRepository)

	orgUsersRepository := postgres.NewOrgUsersRepository(dbc)
	orgUserService := orgusers.NewService(orgUsersRepository)

	projectUsersRepository := postgres.NewProjectUsersRepository(dbc)
	projectUserService := projectusers.NewService(projectUsersRepository)

	orgProjectsRepository := postgres.NewOrgProjectsRepository(dbc)
	orgProjectsService := orgprojects.NewService(orgProjectsRepository)

	orgServiceUserCredentialsRepository := postgres.NewOrgServiceUserCredentialsRepository(dbc)
	orgServiceUserCredentialsService := orgserviceusercredentials.NewService(orgServiceUserCredentialsRepository)

	orgServiceUserRepository := postgres.NewOrgServiceUserRepository(dbc)
	orgServiceUserService := orgserviceuser.NewService(orgServiceUserRepository)

	userOrgsRepository := postgres.NewUserOrgsRepository(dbc)
	userOrgsService := userorgs.NewService(userOrgsRepository)

	userProjectsRepository := postgres.NewUserProjectsRepository(dbc)
	userProjectsService := userprojects.NewService(userProjectsRepository)

	domainRepository := postgres.NewDomainRepository(logger, dbc)
	domainService := domain.NewService(logger, domainRepository, userService, organizationService, membershipService, auditRecordRepository)

	metaschemaRepository := postgres.NewMetaSchemaRepository(logger, dbc)
	metaschemaService := metaschema.NewService(metaschemaRepository, logger, cfg.App.Metaschema.RefreshInterval)

	userPATService := userpat.NewService(logger, userPATRepo, cfg.App.PAT, organizationService, roleService, membershipService, projectService, auditRecordRepository)
	membershipService.SetUserPATService(userPATService)
	patAlertService := userpat.NewAlertService(userPATRepo, userService, organizationService, mailDialer, dbc, cfg.App.PAT.Alert, logger, auditRecordRepository)
	auditRecordService := auditrecord.NewService(auditRecordRepository, userService, serviceUserService, sessionService, userPATService)

	orgPATsRepository := postgres.NewOrgPATsRepository(dbc)
	orgPATsService := orgpats.NewService(orgPATsRepository, projectService)

	resourcePGRepository := postgres.NewResourceRepository(dbc)
	resourceService := resource.NewService(
		resourcePGRepository,
		relationService,
		authnService,
		projectService,
		organizationService,
		userPATService,
		policyService,
		auditRecordRepository,
	)
	membershipService.SetResourceService(resourceService)

	invitationService := invitation.NewService(mailDialer, postgres.NewInvitationRepository(logger, dbc),
		organizationService, groupService, userService, relationService, preferenceService,
		auditRecordRepository, membershipService)

	if GetStripeClientFunc == nil {
		// allow to override the stripe client creation function in tests
		GetStripeClientFunc = getStripeClient
	}
	stripeClient := GetStripeClientFunc(logger, cfg)

	billingCustomerRepository := postgres.NewBillingCustomerRepository(dbc)
	creditService := credit.NewService(
		postgres.NewBillingTransactionRepository(dbc),
		billingCustomerRepository,
		auditRecordRepository,
	)
	customerService := customer.NewService(logger,
		stripeClient,
		billingCustomerRepository, cfg.Billing, creditService)
	featureRepository := postgres.NewBillingFeatureRepository(dbc)
	priceRepository := postgres.NewBillingPriceRepository(dbc)
	productService := product.NewService(
		stripeClient,
		postgres.NewBillingProductRepository(dbc),
		priceRepository,
		featureRepository,
	)
	planService := plan.NewService(
		stripeClient,
		postgres.NewBillingPlanRepository(dbc),
		productService,
		featureRepository,
		priceRepository,
	)
	subscriptionService := subscription.NewService(logger,
		stripeClient, cfg.Billing,
		postgres.NewBillingSubscriptionRepository(dbc),
		customerService, planService, organizationService,
		productService, creditService)
	entitlementService := entitlement.NewEntitlementService(subscriptionService, productService,
		planService, organizationService)
	checkoutService := checkout.NewService(logger, stripeClient, cfg.Billing, postgres.NewBillingCheckoutRepository(dbc),
		customerService, planService, subscriptionService, productService, creditService, organizationService,
		authnService)

	invoiceService := invoice.NewService(logger, stripeClient, postgres.NewBillingInvoiceRepository(dbc),
		customerService, creditService, productService, dbc, cfg.Billing)

	usageService := usage.NewService(creditService)

	bootstrapService := bootstrap.NewBootstrapService(
		logger,
		cfg.App.Admin,
		namespaceService,
		roleService,
		permissionService,
		authzSchemaRepository,
		relationService,
		policyService,
		svUserRepo,
		cfg.App.PAT.DeniedPermissionsSet(),
		svUserRepo,
		scUserCredRepo,
		serviceUserService,
	)

	cascadeDeleter := deleter.NewCascadeDeleter(organizationService, projectService, resourceService,
		groupService, membershipService, policyService, roleService, invitationService, userService, userPATService,
		domainService, serviceUserService, customerService, subscriptionService, invoiceService, checkoutService,
		creditService, orgKycService, planService, auditRecordService,
		mailDialer, cfg.Billing.OrgDeleteNotice, cfg.App.Deletion,
	)

	// we should default it with a stdout logger repository as postgres can start to bloat really fast
	var auditRepository audit.Repository
	switch cfg.Log.AuditEvents {
	case "db":
		auditRepository = postgres.NewAuditRepository(dbc)
	case "stdout":
		auditRepository = audit.NewWriteOnlyRepository(os.Stdout)
	default:
		auditRepository = audit.NewNoopRepository()
	}
	eventProcessor := event.NewService(cfg.Billing, organizationService, checkoutService, customerService,
		planService, userService, membershipService, roleService, subscriptionService, creditService, invoiceService)
	eventChannel := make(chan audit.Log, 10) // buffered channel to avoid blocking the event processor
	logPublisher := event.NewChanPublisher(eventChannel)
	logListener := event.NewChanListener(eventChannel, eventProcessor)

	webhookService := webhook.NewService(postgres.NewWebhookEndpointRepository(dbc, []byte(cfg.App.Webhook.EncryptionKey)))
	auditService := audit.NewService("frontier",
		auditRepository, webhookService,
		audit.WithLogPublisher(logPublisher),
		audit.WithIgnoreList(slices.Concat(cfg.Log.IgnoredAuditEvents, []string{audit.ProspectCreatedEvent.String(), audit.UserProspectCreatedEvent.String()})),
	)

	dependencies := api.Deps{
		OrgService:                       organizationService,
		OrgKycService:                    orgKycService,
		ProjectService:                   projectService,
		GroupService:                     groupService,
		RoleService:                      roleService,
		PolicyService:                    policyService,
		UserService:                      userService,
		NamespaceService:                 namespaceService,
		PermissionService:                permissionService,
		RelationService:                  relationService,
		ResourceService:                  resourceService,
		SessionService:                   sessionService,
		AuthnService:                     authnService,
		ConsentService:                   consentService,
		DeleterService:                   cascadeDeleter,
		MetaSchemaService:                metaschemaService,
		BootstrapService:                 bootstrapService,
		InvitationService:                invitationService,
		ServiceUserService:               serviceUserService,
		AuditService:                     auditService,
		DomainService:                    domainService,
		PreferenceService:                preferenceService,
		CustomerService:                  customerService,
		SubscriptionService:              subscriptionService,
		ProductService:                   productService,
		PlanService:                      planService,
		EntitlementService:               entitlementService,
		CheckoutService:                  checkoutService,
		CreditService:                    creditService,
		UsageService:                     usageService,
		InvoiceService:                   invoiceService,
		LogListener:                      logListener,
		WebhookService:                   webhookService,
		EventService:                     eventProcessor,
		ProspectService:                  prospectService,
		OrgBillingService:                orgBillingService,
		OrgInvoicesService:               orgInvoicesService,
		OrgTokensService:                 orgTokensService,
		OrgPATsService:                   orgPATsService,
		OrgUsersService:                  orgUserService,
		OrgProjectsService:               orgProjectsService,
		OrgServiceUserCredentialsService: orgServiceUserCredentialsService,
		OrgServiceUserService:            orgServiceUserService,
		ProjectUsersService:              projectUserService,
		UserOrgsService:                  userOrgsService,
		UserProjectsService:              userProjectsService,
		AuditRecordService:               auditRecordService,
		UserPATService:                   userPATService,
		PATAlertService:                  patAlertService,
		MembershipService:                membershipService,
	}
	return dependencies, nil
}

// logConsentDocuments records the set resolved at boot. Any field can be
// overridden through the environment, so this log, not the config repository,
// is what says which documents a deployment was actually serving.
func logConsentDocuments(logger *slog.Logger, consentService *consent.Service) {
	if !consentService.Enabled() {
		logger.Info("consent disabled, no documents required at signup")
		return
	}
	documents := consentService.Documents()
	logger.Info("consent enabled", "documents", len(documents))
	for _, document := range documents {
		logger.Info("consent document",
			"id", document.ID,
			"title", document.Title,
			"version", document.Version,
			"url", document.URL)
	}
}

// StripeTransport wraps the default http.RoundTripper to add metrics.
type StripeTransport struct {
	Base http.RoundTripper
}

// RoundTrip implements the RoundTripper interface.
func (t *StripeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// extract the operation from path
	operationName := "unknown"
	pathParams := strings.Split(req.URL.Path, "/")
	if len(pathParams) >= 3 {
		operationName = pathParams[2]
	}
	if metrics.StripeAPILatency != nil {
		record := metrics.StripeAPILatency(operationName, req.Method)
		defer record()
	}

	// perform the request
	resp, err := t.Base.RoundTrip(req)

	return resp, err
}

func getStripeClient(logger *slog.Logger, cfg *config.Frontier) *client.API {
	stripeLogLevel := stripe.LevelError
	stripeBackends := &stripe.Backends{
		API: stripe.GetBackendWithConfig(stripe.APIBackend, &stripe.BackendConfig{
			HTTPClient: &http.Client{
				Timeout: time.Second * 80,
				// custom transport to wrap calls
				Transport: &StripeTransport{
					Base: http.DefaultTransport,
				},
			},
			LeveledLogger: &stripe.LeveledLogger{
				Level: stripeLogLevel,
			},
		}),
		Connect: stripe.GetBackend(stripe.ConnectBackend),
		Uploads: stripe.GetBackend(stripe.UploadsBackend),
	}
	stripeClient := client.New(cfg.Billing.StripeKey, stripeBackends)
	if cfg.Billing.StripeKey == "" {
		logger.Warn("stripe key is empty, billing services will be non-functional")
	} else {
		logger.Info("stripe client created")
	}
	return stripeClient
}

func setupDB(cfg db.Config, logger *slog.Logger) (dbc *db.Client, err error) {
	// Force every goqu dataset to use prepared statements ($N placeholders +
	// separate args) instead of inlining values into the SQL string.
	goqu.SetDefaultPrepared(true)

	// prefer use pgx instead of lib/pq for postgres to catch pg error
	if cfg.Driver == "postgres" {
		cfg.Driver = "pgx"
	}
	dbc, err = db.New(cfg)
	if err != nil {
		err = fmt.Errorf("failed to setup db: %w", err)
		return
	}

	return
}
