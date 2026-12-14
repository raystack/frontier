package e2e_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/raystack/frontier/pkg/server/consts"

	"github.com/raystack/frontier/core/authenticate"
	testusers "github.com/raystack/frontier/core/authenticate/test_users"
	"github.com/raystack/frontier/core/deleter"
	"github.com/raystack/frontier/core/prospect"
	"github.com/raystack/frontier/pkg/webhook"
	"google.golang.org/genproto/googleapis/rpc/errdetails"

	"github.com/raystack/frontier/core/organization"

	"github.com/raystack/frontier/pkg/utils"

	"slices"

	"github.com/raystack/frontier/pkg/server"

	"github.com/raystack/frontier/internal/bootstrap/schema"

	"github.com/raystack/frontier/core/preference"

	"connectrpc.com/connect"

	"github.com/raystack/frontier/config"
	"github.com/raystack/frontier/pkg/db"
	"github.com/raystack/frontier/pkg/logger"
	frontierv1beta1 "github.com/raystack/frontier/proto/v1beta1"
	"github.com/raystack/frontier/proto/v1beta1/frontierv1beta1connect"
	"github.com/raystack/frontier/test/e2e/testbench"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"
	"google.golang.org/protobuf/types/known/structpb"
)

const (
	fixturesDir            = "testdata"
	computeOrderNamespace  = "compute/order"
	computeDiskNamespace   = "compute/disk"
	computeVolumeNamespace = "compute/volume"
	computeViewerRoleName  = "compute_order_viewer"
	computeManagerRoleName = "compute_order_manager"
)

func requireAddOrgMembersSuccess(t require.TestingT, resp *connect.Response[frontierv1beta1.AddOrganizationMembersResponse], err error) {
	require.NoError(t, err)
	require.NotNil(t, resp)
	for _, result := range resp.Msg.GetResults() {
		require.Truef(t, result.GetSuccess(),
			"failed to add org member user_id=%s role_id=%s: %s",
			result.GetUserId(), result.GetRoleId(), result.GetError())
	}
}

func livePoliciesMatching(t require.TestingT, ctx context.Context, cl frontierv1beta1connect.FrontierServiceClient, req *frontierv1beta1.ListPoliciesRequest) []*frontierv1beta1.Policy {
	resp, err := cl.ListPolicies(ctx, connect.NewRequest(req))
	require.NoError(t, err)
	return resp.Msg.GetPolicies()
}

func signUpUser(t require.TestingT, cl frontierv1beta1connect.FrontierServiceClient, email string) (string, context.Context) {
	cookie, err := testbench.AuthenticateUser(context.Background(), cl, email)
	require.NoError(t, err)
	ctx := testbench.ContextWithAuth(context.Background(), cookie)
	resp, err := cl.GetCurrentUser(ctx, connect.NewRequest(&frontierv1beta1.GetCurrentUserRequest{}))
	require.NoError(t, err)
	return resp.Msg.GetUser().GetId(), ctx
}

func requireDeleteRefused(t require.TestingT, err error) (string, []*errdetails.PreconditionFailure_Violation) {
	var connectErr *connect.Error
	require.ErrorAs(t, err, &connectErr)
	require.Equal(t, connect.CodeFailedPrecondition, connectErr.Code())
	require.Len(t, connectErr.Details(), 1)
	detail, err := connectErr.Details()[0].Value()
	require.NoError(t, err)
	failure, ok := detail.(*errdetails.PreconditionFailure)
	require.True(t, ok)
	return connectErr.Message(), failure.GetViolations()
}

type APIRegressionTestSuite struct {
	suite.Suite
	testBench       *testbench.TestBench
	adminCookie     string
	orgViewerRole   string
	orgOwnerRole    string
	groupMemberRole string
	dbc             *db.Client
}

func (s *APIRegressionTestSuite) SetupSuite() {
	connectPort, err := testbench.GetFreePort()
	s.Require().NoError(err)

	appConfig := &config.Frontier{
		Log: logger.Config{
			Level:       "error",
			AuditEvents: "db",
		},
		App: server.Config{
			Host:    "localhost",
			Connect: server.ConnectConfig{Port: connectPort},
			Authentication: authenticate.Config{
				Session: authenticate.SessionConfig{
					HashSecretKey:  "hash-secret-should-be-32-chars--",
					BlockSecretKey: "hash-secret-should-be-32-chars--",
					Validity:       time.Hour,
				},
				MailOTP: authenticate.MailOTPConfig{
					Subject:  "{{.Otp}}",
					Body:     "{{.Otp}}",
					Validity: 10 * time.Minute,
				},
				TestUsers: testusers.Config{Enabled: true, Domain: "raystack.org", OTP: testbench.TestOTP},
			},
			Deletion: deleter.Config{
				Enabled: true,
				Resources: map[string]deleter.Rules{
					computeOrderNamespace:  {deleter.ParentProject: deleter.RuleBlock, deleter.ParentOrganization: deleter.RuleAllow},
					computeDiskNamespace:   {deleter.ParentProject: deleter.RuleBlock, deleter.ParentOrganization: deleter.RuleBlockUnlessDeletable},
					computeVolumeNamespace: {deleter.ParentProject: deleter.RuleAllow, deleter.ParentOrganization: deleter.RuleAllow},
				},
			},
			Prospect: prospect.Config{RepeatWindow: time.Hour},
		},
	}

	s.testBench, err = testbench.Init(appConfig)
	s.Require().NoError(err)

	s.dbc, err = db.New(appConfig.DB)
	s.Require().NoError(err)

	ctx := context.Background()

	// Seed the custom "compute" permissions and roles the tests below rely on,
	// via the admin API. This replaces the removed boot-time resources_config
	// loader. Tests now seed custom resources the same way operators do.
	s.Require().NoError(testbench.SeedComputeResources(ctx, s.testBench.AdminClient))

	adminCookie, err := testbench.AuthenticateUser(ctx, s.testBench.Client, testbench.OrgAdminEmail)
	s.Require().NoError(err)
	s.adminCookie = adminCookie

	_, err = s.testBench.AdminClient.CreatePermission(testbench.ContextWithAuth(ctx, adminCookie), connect.NewRequest(&frontierv1beta1.CreatePermissionRequest{
		Bodies: []*frontierv1beta1.PermissionRequestBody{{Key: "compute.volume.get"}},
	}))
	s.Require().NoError(err)

	s.Require().NoError(testbench.BootstrapUsers(ctx, s.testBench.Client, adminCookie))
	s.Require().NoError(testbench.BootstrapOrganizations(ctx, s.testBench.Client, adminCookie))
	s.Require().NoError(testbench.BootstrapProject(ctx, s.testBench.Client, adminCookie))
	s.Require().NoError(testbench.BootstrapGroup(ctx, s.testBench.Client, adminCookie))

	// look up org viewer role UUID for AddOrganizationMembers calls
	ctxAdmin := testbench.ContextWithAuth(ctx, adminCookie)
	rolesResp, err := s.testBench.Client.ListRoles(ctxAdmin, connect.NewRequest(&frontierv1beta1.ListRolesRequest{
		State:  "enabled",
		Scopes: []string{"app/organization"},
	}))
	s.Require().NoError(err)
	for _, r := range rolesResp.Msg.GetRoles() {
		switch r.GetName() {
		case schema.RoleOrganizationViewer:
			s.orgViewerRole = r.GetId()
		case schema.RoleOrganizationOwner:
			s.orgOwnerRole = r.GetId()
		}
	}
	s.Require().NotEmpty(s.orgViewerRole, "org viewer role not found")
	s.Require().NotEmpty(s.orgOwnerRole, "org owner role not found")

	// look up group member role UUID for SetGroupMemberRole calls
	groupRolesResp, err := s.testBench.Client.ListRoles(ctxAdmin, connect.NewRequest(&frontierv1beta1.ListRolesRequest{
		State:  "enabled",
		Scopes: []string{schema.GroupNamespace},
	}))
	s.Require().NoError(err)
	for _, r := range groupRolesResp.Msg.GetRoles() {
		if r.GetName() == schema.GroupMemberRole {
			s.groupMemberRole = r.GetId()
			break
		}
	}
	s.Require().NotEmpty(s.groupMemberRole, "group member role not found")
}

func (s *APIRegressionTestSuite) TearDownSuite() {
	s.Require().NoError(s.dbc.Close())
	err := s.testBench.Close()
	s.Require().NoError(err)
}

func (s *APIRegressionTestSuite) TestOrganizationAPI() {
	ctxOrgAdminAuth := testbench.ContextWithAuth(context.Background(), s.adminCookie)

	s.Run("1. a user should successfully create a new org and become its admin", func() {
		createOrgResp, err := s.testBench.Client.CreateOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationRequest{
			Body: &frontierv1beta1.OrganizationRequestBody{
				Title: "org acme 1",
				Name:  "org-acme-1",
				Metadata: &structpb.Struct{
					Fields: map[string]*structpb.Value{
						"description": structpb.NewStringValue("Description"),
					},
				},
			},
		}))
		s.Assert().NoError(err)

		orgUsersResp, err := s.testBench.Client.ListOrganizationUsers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListOrganizationUsersRequest{
			Id: createOrgResp.Msg.GetOrganization().GetId(),
		}))
		s.Assert().NoError(err)
		s.Assert().Equal(1, len(orgUsersResp.Msg.GetUsers()))
		s.Assert().Equal(testbench.OrgAdminEmail, orgUsersResp.Msg.GetUsers()[0].GetEmail())

		orgCreatedPolicies, err := s.testBench.Client.ListPolicies(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListPoliciesRequest{
			OrgId: createOrgResp.Msg.GetOrganization().GetId(),
		}))
		s.Assert().NoError(err)
		s.Assert().Equal(1, len(orgCreatedPolicies.Msg.GetPolicies()))
		s.Assert().True(!orgCreatedPolicies.Msg.GetPolicies()[0].GetCreatedAt().AsTime().IsZero())
	})
	s.Run("2. user attached to an org as member should have no basic permission other than membership", func() {
		createOrgResp, err := s.testBench.Client.CreateOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationRequest{
			Body: &frontierv1beta1.OrganizationRequestBody{
				Title: "org acme 2",
				Name:  "org-acme-2",
				Metadata: &structpb.Struct{
					Fields: map[string]*structpb.Value{
						"description": structpb.NewStringValue("Description"),
					},
				},
			},
		}))
		s.Assert().NoError(err)

		userResp, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{Body: &frontierv1beta1.UserRequestBody{
			Title: "acme 2 member",
			Email: "acme-member@raystack.org",
			Name:  "acme_2_member",
		}}))
		s.Assert().NoError(err)

		addMembersResp, err := s.testBench.AdminClient.AddOrganizationMembers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.AddOrganizationMembersRequest{
			OrgId: createOrgResp.Msg.GetOrganization().GetId(),
			Members: []*frontierv1beta1.OrgMemberEntry{{
				UserId: userResp.Msg.GetUser().GetId(),
				RoleId: s.orgViewerRole,
			}},
		}))
		requireAddOrgMembersSuccess(s.T(), addMembersResp, err)

		orgUsersResp, err := s.testBench.Client.ListOrganizationUsers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListOrganizationUsersRequest{
			Id: createOrgResp.Msg.GetOrganization().GetId(),
		}))
		s.Assert().NoError(err)
		s.Assert().Contains(utils.Map(orgUsersResp.Msg.GetUsers(), func(u *frontierv1beta1.User) string {
			return u.GetId()
		}), userResp.Msg.GetUser().GetId())
	})
	s.Run("3. deleting an org should delete all of its internal relations/projects/groups/resources", func() {
		createOrgResp, err := s.testBench.Client.CreateOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationRequest{
			Body: &frontierv1beta1.OrganizationRequestBody{
				Title: "org acme 3",
				Name:  "org-acme-3",
			},
		}))
		s.Require().NoError(err)

		createUserResponse, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{Body: &frontierv1beta1.UserRequestBody{
			Title: "acme 3 member 1",
			Email: "acme-member-1@raystack.org",
			Name:  "acme_3_member_1",
		}}))
		s.Require().NoError(err)

		// attach user to org
		addMembersResp, err := s.testBench.AdminClient.AddOrganizationMembers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.AddOrganizationMembersRequest{
			OrgId: createOrgResp.Msg.GetOrganization().GetId(),
			Members: []*frontierv1beta1.OrgMemberEntry{{
				UserId: createUserResponse.Msg.GetUser().GetId(),
				RoleId: s.orgViewerRole,
			}},
		}))
		requireAddOrgMembersSuccess(s.T(), addMembersResp, err)

		createProjResp, err := s.testBench.Client.CreateProject(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateProjectRequest{
			Body: &frontierv1beta1.ProjectRequestBody{
				Name:  "org-3-proj-1",
				OrgId: createOrgResp.Msg.GetOrganization().GetId(),
			},
		}))
		s.Require().NoError(err)

		createResourceResp, err := s.testBench.Client.CreateProjectResource(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateProjectResourceRequest{
			ProjectId: createProjResp.Msg.GetProject().GetId(),
			Body: &frontierv1beta1.ResourceRequestBody{
				Name:      "res-1",
				Namespace: computeOrderNamespace,
			},
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(createResourceResp)

		// check users
		listUsersBeforeDelete, err := s.testBench.Client.ListUsers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListUsersRequest{
			OrgId: createOrgResp.Msg.GetOrganization().GetId(),
		}))
		s.Assert().NoError(err)
		s.Assert().Contains(utils.Map(listUsersBeforeDelete.Msg.GetUsers(), func(u *frontierv1beta1.User) string {
			return u.GetId()
		}), createUserResponse.Msg.GetUser().GetId())

		deletedOrgID := createOrgResp.Msg.GetOrganization().GetId()
		deletedProjectID := createProjResp.Msg.GetProject().GetId()
		orgMemberID := createUserResponse.Msg.GetUser().GetId()
		policiesOnOrgBeforeDelete := livePoliciesMatching(s.T(), ctxOrgAdminAuth, s.testBench.Client, &frontierv1beta1.ListPoliciesRequest{OrgId: deletedOrgID})
		policiesOnProjectBeforeDelete := livePoliciesMatching(s.T(), ctxOrgAdminAuth, s.testBench.Client, &frontierv1beta1.ListPoliciesRequest{ProjectId: deletedProjectID})
		s.Require().NotEmpty(policiesOnOrgBeforeDelete)
		s.Require().NotEmpty(policiesOnProjectBeforeDelete)
		s.Require().NotEmpty(livePoliciesMatching(s.T(), ctxOrgAdminAuth, s.testBench.Client, &frontierv1beta1.ListPoliciesRequest{UserId: orgMemberID}))

		// delete org and all its items
		_, err = s.testBench.Client.DeleteOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DeleteOrganizationRequest{
			Id: createOrgResp.Msg.GetOrganization().GetId(),
		}))
		s.Assert().NoError(err)
		s.Assert().Empty(livePoliciesMatching(s.T(), ctxOrgAdminAuth, s.testBench.Client, &frontierv1beta1.ListPoliciesRequest{UserId: orgMemberID}))
		for _, policyBeforeDelete := range append(policiesOnOrgBeforeDelete, policiesOnProjectBeforeDelete...) {
			_, err = s.testBench.Client.GetPolicy(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetPolicyRequest{Id: policyBeforeDelete.GetId()}))
			s.Require().Error(err)
			s.Assert().Equal(connect.CodeNotFound, connect.CodeOf(err))
		}

		// check org
		_, err = s.testBench.Client.GetOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetOrganizationRequest{
			Id: createOrgResp.Msg.GetOrganization().GetId(),
		}))
		s.Assert().NotNil(err)

		// check project
		_, err = s.testBench.Client.GetProject(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetProjectRequest{
			Id: createProjResp.Msg.GetProject().GetId(),
		}))
		s.Assert().NotNil(err)

		// check resource
		_, err = s.testBench.Client.GetProjectResource(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetProjectResourceRequest{
			Id: createResourceResp.Msg.GetResource().GetId(),
		}))
		s.Assert().NotNil(err)

		// check user relations
		_, err = s.testBench.Client.ListUsers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListUsersRequest{
			OrgId: createOrgResp.Msg.GetOrganization().GetId(),
		}))
		s.Assert().NotNil(err)
	})
	s.Run("4. removing a user from org should remove its access to all org resources", func() {
		createOrgResp, err := s.testBench.Client.CreateOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationRequest{
			Body: &frontierv1beta1.OrganizationRequestBody{
				Title: "org acme 4",
				Name:  "org-acme-4",
			},
		}))
		s.Assert().NoError(err)

		createUserResponse, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{Body: &frontierv1beta1.UserRequestBody{
			Title: "acme 4 member 1",
			Email: "acme-4-member-1@raystack.org",
			Name:  "acme_4_member_1",
		}}))
		s.Assert().NoError(err)

		// attach user to org
		addMembersResp, err := s.testBench.AdminClient.AddOrganizationMembers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.AddOrganizationMembersRequest{
			OrgId: createOrgResp.Msg.GetOrganization().GetId(),
			Members: []*frontierv1beta1.OrgMemberEntry{{
				UserId: createUserResponse.Msg.GetUser().GetId(),
				RoleId: s.orgViewerRole,
			}},
		}))
		requireAddOrgMembersSuccess(s.T(), addMembersResp, err)

		// check users
		listUsersBeforeDelete, err := s.testBench.Client.ListUsers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListUsersRequest{
			OrgId: createOrgResp.Msg.GetOrganization().GetId(),
		}))
		s.Assert().NoError(err)
		s.Assert().Contains(utils.Map(listUsersBeforeDelete.Msg.GetUsers(), func(u *frontierv1beta1.User) string {
			return u.GetId()
		}), createUserResponse.Msg.GetUser().GetId())

		createResourceResp, err := s.testBench.Client.CreateOrganizationResource(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationResourceRequest{
			OrgId: createOrgResp.Msg.GetOrganization().GetId(),
			Body:  &frontierv1beta1.ResourceRequestBody{Name: "store-1", Namespace: computeOrderNamespace},
		}))
		s.Require().NoError(err)
		orgResource := schema.JoinNamespaceAndResourceID(computeOrderNamespace, createResourceResp.Msg.GetResource().GetId())
		createPolicyResp, err := s.testBench.Client.CreatePolicy(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreatePolicyRequest{
			Body: &frontierv1beta1.PolicyRequestBody{
				RoleId:    computeManagerRoleName,
				Resource:  orgResource,
				Principal: schema.JoinNamespaceAndResourceID(schema.UserPrincipal, createUserResponse.Msg.GetUser().GetId()),
			},
		}))
		s.Require().NoError(err)
		memberCanDeleteResource := func() bool {
			resp, err := s.testBench.AdminClient.CheckFederatedResourcePermission(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CheckFederatedResourcePermissionRequest{
				Resource:   orgResource,
				Permission: schema.DeletePermission,
				Subject:    schema.JoinNamespaceAndResourceID(schema.UserPrincipal, createUserResponse.Msg.GetUser().GetId()),
			}))
			s.Require().NoError(err)
			return resp.Msg.GetStatus()
		}
		s.Require().True(memberCanDeleteResource())

		// remove user from org
		_, err = s.testBench.Client.RemoveOrganizationMember(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.RemoveOrganizationMemberRequest{
			OrgId:         createOrgResp.Msg.GetOrganization().GetId(),
			PrincipalId:   createUserResponse.Msg.GetUser().GetId(),
			PrincipalType: schema.UserPrincipal,
		}))
		s.Assert().NoError(err)

		// check users
		listUsersAfterDelete, err := s.testBench.Client.ListUsers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListUsersRequest{
			OrgId: createOrgResp.Msg.GetOrganization().GetId(),
		}))
		s.Assert().NoError(err)
		s.Assert().NotContains(utils.Map(listUsersAfterDelete.Msg.GetUsers(), func(u *frontierv1beta1.User) string {
			return u.GetId()
		}), createUserResponse.Msg.GetUser().GetId())

		_, err = s.testBench.Client.GetPolicy(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetPolicyRequest{Id: createPolicyResp.Msg.GetPolicy().GetId()}))
		s.Assert().Equal(connect.CodeNotFound, connect.CodeOf(err))
		s.Assert().False(memberCanDeleteResource())
	})
	s.Run("5. creating an org when PlatformDisableOrgsOnCreate is true should succeed but org is disabled", func() {
		// enable disable_org_on_create preference
		disabledOrgs, err := s.testBench.AdminClient.CreatePreferences(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreatePreferencesRequest{
			Preferences: []*frontierv1beta1.PreferenceRequestBody{
				{
					Name:  preference.PlatformDisableOrgsOnCreate,
					Value: "true",
				},
			},
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(disabledOrgs)

		normalUserCookie, err := testbench.AuthenticateUser(context.Background(), s.testBench.Client, "normaluser@raystack.org")
		s.Require().NoError(err)
		ctxOrgUserAuth := testbench.ContextWithAuth(context.Background(), normalUserCookie)
		// org creation succeeds — org is created enabled, membership setup completes, then disabled
		createOrgResp, err := s.testBench.Client.CreateOrganization(ctxOrgUserAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationRequest{
			Body: &frontierv1beta1.OrganizationRequestBody{
				Title: "org acme 5",
				Name:  "org-acme-5",
			},
		}))
		s.Assert().NoError(err)
		s.Assert().Equal(organization.Disabled.String(), createOrgResp.Msg.GetOrganization().GetState())

		// reset disable_org_on_create preference
		_, err = s.testBench.AdminClient.CreatePreferences(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreatePreferencesRequest{
			Preferences: []*frontierv1beta1.PreferenceRequestBody{
				{
					Name:  preference.PlatformDisableOrgsOnCreate,
					Value: "false",
				},
			},
		}))
		s.Assert().NoError(err)
	})
	s.Run("6. a user should successfully list organization users via it's filter", func() {
		createOrgResp, err := s.testBench.Client.CreateOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationRequest{
			Body: &frontierv1beta1.OrganizationRequestBody{
				Title: "org acme 1-6",
				Name:  "org-acme-1-6",
			},
		}))
		s.Assert().NoError(err)

		createUser1Resp, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{
			Body: &frontierv1beta1.UserRequestBody{
				Email: "user-for-org-1-6-p1@raystack.org",
				Name:  "user-for-org-1-6-p1",
			},
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(createUser1Resp)

		// add user to org
		addMembersResp, err := s.testBench.AdminClient.AddOrganizationMembers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.AddOrganizationMembersRequest{
			OrgId: createOrgResp.Msg.GetOrganization().GetId(),
			Members: []*frontierv1beta1.OrgMemberEntry{{
				UserId: createUser1Resp.Msg.GetUser().GetId(),
				RoleId: s.orgViewerRole,
			}},
		}))
		requireAddOrgMembersSuccess(s.T(), addMembersResp, err)

		orgUsersResp, err := s.testBench.Client.ListOrganizationUsers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListOrganizationUsersRequest{
			Id: createOrgResp.Msg.GetOrganization().GetId(),
		}))
		s.Assert().NoError(err)
		s.Assert().Equal(2, len(orgUsersResp.Msg.GetUsers()))
		emails := utils.Map(orgUsersResp.Msg.GetUsers(), func(u *frontierv1beta1.User) string {
			return u.GetEmail()
		})
		s.Assert().Contains(emails, createUser1Resp.Msg.GetUser().GetEmail())
		s.Assert().Contains(emails, testbench.OrgAdminEmail)

		// list only owner
		orgUsersRespOwner, err := s.testBench.Client.ListOrganizationUsers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListOrganizationUsersRequest{
			Id:      createOrgResp.Msg.GetOrganization().GetId(),
			RoleIds: []string{s.orgOwnerRole},
		}))
		s.Assert().NoError(err)
		s.Assert().Equal(1, len(orgUsersRespOwner.Msg.GetUsers()))
		s.Assert().Equal(testbench.OrgAdminEmail, orgUsersRespOwner.Msg.GetUsers()[0].GetEmail())
	})
}

func (s *APIRegressionTestSuite) TestProjectAPI() {
	var newProject *frontierv1beta1.Project

	ctxOrgAdminAuth := testbench.ContextWithAuth(context.Background(), s.adminCookie)

	// get my org
	res, err := s.testBench.Client.ListOrganizations(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListOrganizationsRequest{}))
	s.Require().NoError(err)
	s.Require().Greater(len(res.Msg.GetOrganizations()), 0)
	myOrg := res.Msg.GetOrganizations()[0]

	s.Run("1. org admin create a new project successfully", func() {
		_, err := s.testBench.Client.CreateProject(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateProjectRequest{
			Body: &frontierv1beta1.ProjectRequestBody{
				Name:  "new-project",
				OrgId: myOrg.GetId(),
				Metadata: &structpb.Struct{
					Fields: map[string]*structpb.Value{
						"description": structpb.NewStringValue("Description"),
					},
				},
			},
		}))
		s.Assert().NoError(err)
	})

	s.Run("2. org admin create a new project with empty name should return invalid argument", func() {
		_, err := s.testBench.Client.CreateProject(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateProjectRequest{
			Body: &frontierv1beta1.ProjectRequestBody{
				Name:  "",
				OrgId: myOrg.GetId(),
			},
		}))
		s.Assert().Equal(connect.CodeInvalidArgument, connect.CodeOf(err))
	})

	s.Run("3. org admin create a new project with wrong org id should return not found", func() {
		_, err := s.testBench.Client.CreateProject(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateProjectRequest{
			Body: &frontierv1beta1.ProjectRequestBody{
				Name:  "new-project",
				OrgId: "not-uuid",
			},
		}))
		s.Assert().Equal(connect.CodeNotFound, connect.CodeOf(err))
	})

	s.Run("4. org admin create a new project with same name and org-id should conflict", func() {
		res, err := s.testBench.Client.CreateProject(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateProjectRequest{
			Body: &frontierv1beta1.ProjectRequestBody{
				Name:  "new-project-duplicate",
				OrgId: myOrg.GetId(),
			},
		}))
		s.Assert().NoError(err)
		newProject = res.Msg.GetProject()
		s.Assert().NotNil(newProject)

		_, err = s.testBench.Client.CreateProject(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateProjectRequest{
			Body: &frontierv1beta1.ProjectRequestBody{
				Name:  "new-project-duplicate",
				OrgId: myOrg.GetId(),
			},
		}))
		s.Assert().Equal(connect.CodeAlreadyExists, connect.CodeOf(err))
	})

	s.Run("5. org admin update a new project with empty body should return invalid argument", func() {
		_, err := s.testBench.Client.UpdateProject(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.UpdateProjectRequest{
			Id:   newProject.GetId(),
			Body: nil,
		}))
		s.Assert().Equal(connect.CodeInvalidArgument, connect.CodeOf(err))
	})

	s.Run("6. org admin update a new project with using project name instead of id should work", func() {
		_, err := s.testBench.Client.UpdateProject(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.UpdateProjectRequest{
			Id: "new-project",
			Body: &frontierv1beta1.UpdateProjectRequestBody{
				Name: "new-project",
			},
		}))
		s.Assert().NoError(err)
	})
	s.Run("7. list all projects attached/filtered to an org", func() {
		existingOrg, err := s.testBench.Client.GetOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetOrganizationRequest{
			Id: "org-project-1",
		}))
		s.Assert().NoError(err)

		_, err = s.testBench.Client.CreateProject(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateProjectRequest{
			Body: &frontierv1beta1.ProjectRequestBody{
				Name:  "org-project-1-p1",
				OrgId: existingOrg.Msg.GetOrganization().GetId(),
			},
		}))
		s.Assert().NoError(err)

		_, err = s.testBench.Client.CreateProject(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateProjectRequest{
			Body: &frontierv1beta1.ProjectRequestBody{
				Name:  "org-project-1-p2",
				OrgId: existingOrg.Msg.GetOrganization().GetId(),
			},
		}))
		s.Assert().NoError(err)

		listResp, err := s.testBench.Client.ListOrganizationProjects(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListOrganizationProjectsRequest{
			Id:              existingOrg.Msg.GetOrganization().GetId(),
			WithMemberCount: true,
		}))
		s.Assert().NoError(err)
		s.Assert().Equal(2, len(listResp.Msg.GetProjects()))
		// should not list members in inherited roles
		s.Assert().Equal(int32(1), listResp.Msg.GetProjects()[0].GetMembersCount())
	})
	s.Run("8. list all users who have access to a project", func() {
		existingOrg, err := s.testBench.Client.GetOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetOrganizationRequest{
			Id: "org-project-1",
		}))
		s.Assert().NoError(err)

		createProjectP1Response, err := s.testBench.Client.CreateProject(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateProjectRequest{
			Body: &frontierv1beta1.ProjectRequestBody{
				Name:  "org-project-2-p1",
				OrgId: existingOrg.Msg.GetOrganization().GetId(),
			},
		}))
		s.Assert().NoError(err)

		createProjectP2Response, err := s.testBench.Client.CreateProject(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateProjectRequest{
			Body: &frontierv1beta1.ProjectRequestBody{
				Name:  "org-project-2-p2",
				OrgId: existingOrg.Msg.GetOrganization().GetId(),
			},
		}))
		s.Assert().NoError(err)

		// default
		listProjUsersRespBeforeAccess, err := s.testBench.Client.ListProjectUsers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListProjectUsersRequest{
			Id: "org-project-2-p1",
		}))
		s.Assert().NoError(err)
		s.Assert().Equal(1, len(listProjUsersRespBeforeAccess.Msg.GetUsers())) // only who created it

		createUserResp, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{
			Body: &frontierv1beta1.UserRequestBody{
				Email: "user-for-org-project-2-p1@raystack.org",
				Name:  "user-for-org-project-2-p1",
			},
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(createUserResp)
		createdUserCookie, err := testbench.AuthenticateUser(context.Background(), s.testBench.Client, createUserResp.Msg.GetUser().GetEmail())
		s.Require().NoError(err)
		createUserRespAuth := testbench.ContextWithAuth(context.Background(), createdUserCookie)

		// add user to project
		_, err = s.testBench.Client.CreatePolicyForProject(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreatePolicyForProjectRequest{
			ProjectId: createProjectP1Response.Msg.GetProject().GetId(),
			Body: &frontierv1beta1.CreatePolicyForProjectBody{
				RoleId:    schema.RoleProjectViewer,
				Principal: schema.JoinNamespaceAndResourceID(schema.UserPrincipal, createUserResp.Msg.GetUser().GetId()),
			},
		}))
		s.Assert().NoError(err)

		listProjUsersResp, err := s.testBench.Client.ListProjectUsers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListProjectUsersRequest{
			Id: "org-project-2-p1",
		}))
		s.Assert().NoError(err)
		s.Assert().Equal(2, len(listProjUsersResp.Msg.GetUsers()))

		listProjCurrentUsersResp, err := s.testBench.Client.ListProjectsByCurrentUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListProjectsByCurrentUserRequest{}))
		s.Assert().NoError(err)
		s.Assert().True(slices.ContainsFunc[[]*frontierv1beta1.Project](listProjCurrentUsersResp.Msg.GetProjects(), func(p *frontierv1beta1.Project) bool {
			return p.GetName() == "org-project-2-p1"
		}))
		s.Assert().True(slices.ContainsFunc[[]*frontierv1beta1.Project](listProjCurrentUsersResp.Msg.GetProjects(), func(p *frontierv1beta1.Project) bool {
			return p.GetName() == "org-project-2-p2"
		}))

		// viewer should only have get permission
		listProjCurrentUsersResp, err = s.testBench.Client.ListProjectsByCurrentUser(createUserRespAuth, connect.NewRequest(&frontierv1beta1.ListProjectsByCurrentUserRequest{
			WithPermissions: []string{
				"update",
				"get",
				"delete",
			},
		}))
		s.Assert().NoError(err)
		s.Assert().True(slices.ContainsFunc[[]*frontierv1beta1.Project](listProjCurrentUsersResp.Msg.GetProjects(), func(p *frontierv1beta1.Project) bool {
			return p.GetName() == "org-project-2-p1"
		}))
		s.Assert().Len(listProjCurrentUsersResp.Msg.GetAccessPairs(), 1)

		// check permission for viewer
		checkResourcePermissionResp, err := s.testBench.Client.CheckResourcePermission(createUserRespAuth, connect.NewRequest(&frontierv1beta1.CheckResourcePermissionRequest{
			Resource:   schema.JoinNamespaceAndResourceID(schema.ProjectNamespace, createProjectP1Response.Msg.GetProject().GetId()),
			Permission: schema.GetPermission,
		}))
		s.Assert().NoError(err)
		s.Assert().True(checkResourcePermissionResp.Msg.GetStatus())
		checkResourcePermissionResp, err = s.testBench.Client.CheckResourcePermission(createUserRespAuth, connect.NewRequest(&frontierv1beta1.CheckResourcePermissionRequest{
			Resource:   schema.JoinNamespaceAndResourceID(schema.ProjectNamespace, createProjectP1Response.Msg.GetProject().GetId()),
			Permission: schema.UpdatePermission,
		}))
		s.Assert().NoError(err)
		s.Assert().False(checkResourcePermissionResp.Msg.GetStatus())

		// create a group and add user to it
		createGroupResp, err := s.testBench.Client.CreateGroup(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateGroupRequest{
			OrgId: existingOrg.Msg.GetOrganization().GetId(),
			Body: &frontierv1beta1.GroupRequestBody{
				Name: "org-project-2-group",
			},
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(createGroupResp)

		// create another user
		createUser2Resp, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{
			Body: &frontierv1beta1.UserRequestBody{
				Email: "user-for-org-project-2-p2@raystack.org",
				Name:  "user-for-org-project-2-p2",
			},
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(createUser2Resp)

		user2Cookie, err := testbench.AuthenticateUser(context.Background(), s.testBench.Client, createUser2Resp.Msg.GetUser().GetEmail())
		s.Require().NoError(err)
		ctxForUser2 := testbench.ContextWithAuth(context.Background(), user2Cookie)

		// add user2 to org before adding to group
		addOrgMembersResp, err := s.testBench.AdminClient.AddOrganizationMembers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.AddOrganizationMembersRequest{
			OrgId: existingOrg.Msg.GetOrganization().GetId(),
			Members: []*frontierv1beta1.OrgMemberEntry{{
				UserId: createUser2Resp.Msg.GetUser().GetId(),
				RoleId: s.orgViewerRole,
			}},
		}))
		requireAddOrgMembersSuccess(s.T(), addOrgMembersResp, err)

		// add user to group
		_, err = s.testBench.Client.SetGroupMemberRole(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.SetGroupMemberRoleRequest{
			GroupId:       createGroupResp.Msg.GetGroup().GetId(),
			PrincipalId:   createUser2Resp.Msg.GetUser().GetId(),
			PrincipalType: schema.UserPrincipal,
			RoleId:        s.groupMemberRole,
		}))
		s.Assert().NoError(err)

		// list group users
		listUser2GroupUsersResp, err := s.testBench.Client.ListCurrentUserGroups(ctxForUser2, connect.NewRequest(&frontierv1beta1.ListCurrentUserGroupsRequest{
			WithMemberCount: true,
		}))
		s.Assert().NoError(err)
		s.Assert().Equal(1, len(listUser2GroupUsersResp.Msg.GetGroups()))
		s.Assert().Equal(int32(2), listUser2GroupUsersResp.Msg.GetGroups()[0].GetMembersCount())

		// add group to project by creating a policy
		_, err = s.testBench.Client.CreatePolicy(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreatePolicyRequest{
			Body: &frontierv1beta1.PolicyRequestBody{
				RoleId:    schema.RoleProjectViewer,
				Resource:  schema.JoinNamespaceAndResourceID(schema.ProjectNamespace, createProjectP2Response.Msg.GetProject().GetId()),
				Principal: schema.JoinNamespaceAndResourceID(schema.GroupPrincipal, createGroupResp.Msg.GetGroup().GetId()),
			},
		}))
		s.Assert().NoError(err)

		// check if the user 2 has access to view project 2
		checkStatus, err := s.testBench.Client.CheckResourcePermission(ctxForUser2, connect.NewRequest(&frontierv1beta1.CheckResourcePermissionRequest{
			Resource:   schema.JoinNamespaceAndResourceID(schema.ProjectNamespace, createProjectP2Response.Msg.GetProject().GetId()),
			Permission: schema.GetPermission,
		}))
		s.Assert().NoError(err)
		s.Assert().True(checkStatus.Msg.GetStatus())

		// listing users of the project will not list the group members
		listProjUsersResp2, err := s.testBench.Client.ListProjectUsers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListProjectUsersRequest{
			Id: "org-project-2-p2",
		}))
		s.Assert().NoError(err)
		s.Assert().Equal(1, len(listProjUsersResp2.Msg.GetUsers()))

		// listing project groups
		listProjectGroupsResp, err := s.testBench.Client.ListProjectGroups(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListProjectGroupsRequest{
			Id: "org-project-2-p2",
		}))
		s.Assert().NoError(err)
		s.Assert().Equal(1, len(listProjectGroupsResp.Msg.GetGroups()))

		// check how many of these projects user is explicitly added
		listCurrentUserProjectsNonInheritedResp, err := s.testBench.Client.ListProjectsByCurrentUser(ctxForUser2, connect.NewRequest(&frontierv1beta1.ListProjectsByCurrentUserRequest{
			NonInherited:    true,
			WithMemberCount: true,
		}))
		s.Assert().NoError(err)
		s.Assert().Equal(1, len(listCurrentUserProjectsNonInheritedResp.Msg.GetProjects()))
		s.Assert().Equal(int32(1), listCurrentUserProjectsNonInheritedResp.Msg.GetProjects()[0].GetMembersCount())
	})
}

func (s *APIRegressionTestSuite) TestProjectAPI_StaleRelationRegression() {
	ctxOrgAdminAuth := testbench.ContextWithAuth(context.Background(), s.adminCookie)

	s.Run("org owner demoted to viewer no longer sees inherited projects", func() {
		createOrgResp, err := s.testBench.Client.CreateOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationRequest{
			Body: &frontierv1beta1.OrganizationRequestBody{
				Title: "stale relation regression org",
				Name:  "stale-rel-org",
			},
		}))
		s.Require().NoError(err)
		orgID := createOrgResp.Msg.GetOrganization().GetId()

		createProjResp, err := s.testBench.Client.CreateProject(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateProjectRequest{
			Body: &frontierv1beta1.ProjectRequestBody{
				Name:  "stale-rel-proj",
				Title: "stale relation regression project",
				OrgId: orgID,
			},
		}))
		s.Require().NoError(err)
		projectID := createProjResp.Msg.GetProject().GetId()

		createUserResp, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{
			Body: &frontierv1beta1.UserRequestBody{
				Title: "stale rel user",
				Email: "stale-rel-user@raystack.org",
				Name:  "stale_rel_user",
			},
		}))
		s.Require().NoError(err)
		userID := createUserResp.Msg.GetUser().GetId()

		addMembersResp, err := s.testBench.AdminClient.AddOrganizationMembers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.AddOrganizationMembersRequest{
			OrgId: orgID,
			Members: []*frontierv1beta1.OrgMemberEntry{{
				UserId: userID,
				RoleId: s.orgOwnerRole,
			}},
		}))
		requireAddOrgMembersSuccess(s.T(), addMembersResp, err)

		userCookie, err := testbench.AuthenticateUser(context.Background(), s.testBench.Client, createUserResp.Msg.GetUser().GetEmail())
		s.Require().NoError(err)
		ctxUserAuth := testbench.ContextWithAuth(context.Background(), userCookie)

		listAsOwnerResp, err := s.testBench.Client.ListProjectsByCurrentUser(ctxUserAuth, connect.NewRequest(&frontierv1beta1.ListProjectsByCurrentUserRequest{
			OrgId: orgID,
		}))
		s.Require().NoError(err)
		s.Assert().True(slices.ContainsFunc(listAsOwnerResp.Msg.GetProjects(), func(p *frontierv1beta1.Project) bool {
			return p.GetId() == projectID
		}), "org owner should see inherited project before demotion")

		_, err = s.testBench.Client.SetOrganizationMemberRole(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.SetOrganizationMemberRoleRequest{
			OrgId:  orgID,
			UserId: userID,
			RoleId: s.orgViewerRole,
		}))
		s.Require().NoError(err)

		listAsViewerResp, err := s.testBench.Client.ListProjectsByCurrentUser(ctxUserAuth, connect.NewRequest(&frontierv1beta1.ListProjectsByCurrentUserRequest{
			OrgId: orgID,
		}))
		s.Require().NoError(err)
		s.Assert().False(slices.ContainsFunc(listAsViewerResp.Msg.GetProjects(), func(p *frontierv1beta1.Project) bool {
			return p.GetId() == projectID
		}), "demoted viewer must not inherit project visibility")
	})
}

func (s *APIRegressionTestSuite) TestGroupAPI() {
	var newGroup *frontierv1beta1.Group
	ctxOrgAdminAuth := testbench.ContextWithAuth(context.Background(), s.adminCookie)

	// get my org
	res, err := s.testBench.Client.ListOrganizations(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListOrganizationsRequest{}))
	s.Require().NoError(err)
	s.Require().Greater(len(res.Msg.GetOrganizations()), 0)
	myOrg := res.Msg.GetOrganizations()[0]

	s.Run("1. org admin create a new team with empty auth email should return unauthenticated error", func() {
		_, err := s.testBench.Client.CreateGroup(context.Background(), connect.NewRequest(&frontierv1beta1.CreateGroupRequest{
			OrgId: myOrg.GetId(),
			Body: &frontierv1beta1.GroupRequestBody{
				Name: "group-basic-1",
			},
		}))
		s.Assert().Equal(connect.CodeUnauthenticated, connect.CodeOf(err))
	})
	s.Run("2. org admin create a new team with empty name should return invalid argument", func() {
		_, err := s.testBench.Client.CreateGroup(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateGroupRequest{
			OrgId: myOrg.GetId(),
			Body: &frontierv1beta1.GroupRequestBody{
				Name: "",
			},
		}))
		s.Assert().Equal(connect.CodeInvalidArgument, connect.CodeOf(err))
	})
	s.Run("3. org admin create a new team with wrong org id should return not found", func() {
		_, err := s.testBench.Client.CreateGroup(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateGroupRequest{
			OrgId: "not-uuid",
			Body: &frontierv1beta1.GroupRequestBody{
				Name: "new-group",
			},
		}))
		s.Assert().Equal(connect.CodeNotFound, connect.CodeOf(err))
	})
	s.Run("4. org admin create a new team with same name and org-id should conflict", func() {
		res, err := s.testBench.Client.CreateGroup(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateGroupRequest{
			OrgId: myOrg.GetId(),
			Body: &frontierv1beta1.GroupRequestBody{
				Name: "new-group",
			},
		}))
		s.Assert().NoError(err)
		newGroup = res.Msg.GetGroup()
		s.Assert().NotNil(newGroup)

		_, err = s.testBench.Client.CreateGroup(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateGroupRequest{
			OrgId: myOrg.GetId(),
			Body: &frontierv1beta1.GroupRequestBody{
				Name: "new-group",
			},
		}))
		s.Assert().Equal(connect.CodeAlreadyExists, connect.CodeOf(err))
	})
	s.Run("5. group admin update a new team with empty body should return invalid argument", func() {
		_, err := s.testBench.Client.UpdateGroup(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.UpdateGroupRequest{
			Id:   newGroup.GetId(),
			Body: nil,
		}))
		s.Assert().Equal(connect.CodeInvalidArgument, connect.CodeOf(err))
	})
	s.Run("6. group admin update a new team with empty group id should return invalid arg", func() {
		_, err := s.testBench.Client.UpdateGroup(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.UpdateGroupRequest{
			Id:   "",
			Body: &frontierv1beta1.GroupRequestBody{},
		}))
		s.Assert().Equal(connect.CodeInvalidArgument, connect.CodeOf(err))
	})
	s.Run("7. group admin update a new team without group id should fail", func() {
		_, err := s.testBench.Client.UpdateGroup(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.UpdateGroupRequest{
			Body: &frontierv1beta1.GroupRequestBody{
				Name: "org1-group1",
				Metadata: &structpb.Struct{
					Fields: map[string]*structpb.Value{
						"description": structpb.NewStringValue("Description"),
					},
				},
			},
		}))
		s.Assert().Error(err)
		s.Assert().Equal(connect.CodeInvalidArgument, connect.CodeOf(err))
	})
	s.Run("8. create a group and add new member to it successfully", func() {
		createGroupResp, err := s.testBench.Client.CreateGroup(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateGroupRequest{
			OrgId: myOrg.GetId(),
			Body: &frontierv1beta1.GroupRequestBody{
				Name: "group-8",
			},
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(createGroupResp.Msg.GetGroup())

		listGroupUsers, err := s.testBench.Client.ListGroupUsers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListGroupUsersRequest{
			Id: createGroupResp.Msg.GetGroup().GetId(),
		}))
		s.Assert().NoError(err)
		// only admin as member
		s.Assert().Len(listGroupUsers.Msg.GetUsers(), 1)

		// add a user
		createUserResp, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{
			Body: &frontierv1beta1.UserRequestBody{
				Email: "user-for-group@raystack.org",
				Name:  "user-for-group",
			},
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(createUserResp)

		// add user to org before adding to group
		addOrgMembersResp, err := s.testBench.AdminClient.AddOrganizationMembers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.AddOrganizationMembersRequest{
			OrgId: myOrg.GetId(),
			Members: []*frontierv1beta1.OrgMemberEntry{{
				UserId: createUserResp.Msg.GetUser().GetId(),
				RoleId: s.orgViewerRole,
			}},
		}))
		requireAddOrgMembersSuccess(s.T(), addOrgMembersResp, err)

		addMemberResp, err := s.testBench.Client.SetGroupMemberRole(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.SetGroupMemberRoleRequest{
			GroupId:       createGroupResp.Msg.GetGroup().GetId(),
			PrincipalId:   createUserResp.Msg.GetUser().GetId(),
			PrincipalType: schema.UserPrincipal,
			RoleId:        s.groupMemberRole,
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(addMemberResp)

		listGroupUsersAfterUser, err := s.testBench.Client.ListGroupUsers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListGroupUsersRequest{
			Id: createGroupResp.Msg.GetGroup().GetId(),
		}))
		s.Assert().NoError(err)
		s.Assert().Len(listGroupUsersAfterUser.Msg.GetUsers(), 2)

		listOrganizationGroupResp, err := s.testBench.Client.ListOrganizationGroups(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListOrganizationGroupsRequest{
			OrgId:       createGroupResp.Msg.GetGroup().GetOrgId(),
			WithMembers: true,
			GroupIds:    []string{createGroupResp.Msg.GetGroup().GetId()},
		}))
		s.Assert().NoError(err)
		s.Assert().Equal(listOrganizationGroupResp.Msg.GetGroups()[0].GetId(), createGroupResp.Msg.GetGroup().GetId())
		s.Assert().Len(listOrganizationGroupResp.Msg.GetGroups()[0].GetUsers(), 2)
	})
	s.Run("9. listing group members shouldn't list users who inherited the access of that group", func() {
		// add a basic user
		createUserResp, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{
			Body: &frontierv1beta1.UserRequestBody{
				Email: "user-for-group-9@raystack.org",
				Name:  "user-for-group-9",
			},
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(createUserResp)

		// add basic user to org
		addMembersResp, err := s.testBench.AdminClient.AddOrganizationMembers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.AddOrganizationMembersRequest{
			OrgId: myOrg.GetId(),
			Members: []*frontierv1beta1.OrgMemberEntry{{
				UserId: createUserResp.Msg.GetUser().GetId(),
				RoleId: s.orgViewerRole,
			}},
		}))
		requireAddOrgMembersSuccess(s.T(), addMembersResp, err)

		// give it access to create group
		_, err = s.testBench.Client.CreatePolicy(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreatePolicyRequest{
			Body: &frontierv1beta1.PolicyRequestBody{
				RoleId:    schema.RoleOrganizationManager,
				Resource:  schema.JoinNamespaceAndResourceID(schema.OrganizationNamespace, myOrg.GetId()),
				Principal: schema.JoinNamespaceAndResourceID(schema.UserPrincipal, createUserResp.Msg.GetUser().GetId()),
			},
		}))
		s.Assert().NoError(err)

		// add an owner user
		createOwnerUserResp, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{
			Body: &frontierv1beta1.UserRequestBody{
				Email: "user-for-group-9-owner@raystack.org",
				Name:  "user-for-group-9-owner",
			},
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(createOwnerUserResp)

		// add owner user to org
		addMembersResp, err = s.testBench.AdminClient.AddOrganizationMembers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.AddOrganizationMembersRequest{
			OrgId: myOrg.GetId(),
			Members: []*frontierv1beta1.OrgMemberEntry{{
				UserId: createOwnerUserResp.Msg.GetUser().GetId(),
				RoleId: s.orgViewerRole,
			}},
		}))
		requireAddOrgMembersSuccess(s.T(), addMembersResp, err)

		// give it access to create everything
		_, err = s.testBench.Client.CreatePolicy(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreatePolicyRequest{
			Body: &frontierv1beta1.PolicyRequestBody{
				RoleId:    schema.RoleOrganizationOwner,
				Resource:  schema.JoinNamespaceAndResourceID(schema.OrganizationNamespace, myOrg.GetId()),
				Principal: schema.JoinNamespaceAndResourceID(schema.UserPrincipal, createOwnerUserResp.Msg.GetUser().GetId()),
			},
		}))
		s.Assert().NoError(err)

		orgUserCookie, err := testbench.AuthenticateUser(context.Background(), s.testBench.Client, createUserResp.Msg.GetUser().GetEmail())
		s.Require().NoError(err)
		ctxOrgUserAuth := testbench.ContextWithAuth(context.Background(), orgUserCookie)

		createGroupResp, err := s.testBench.Client.CreateGroup(ctxOrgUserAuth, connect.NewRequest(&frontierv1beta1.CreateGroupRequest{
			OrgId: myOrg.GetId(),
			Body: &frontierv1beta1.GroupRequestBody{
				Name: "group-9",
			},
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(createGroupResp.Msg.GetGroup())

		listGroupUsers, err := s.testBench.Client.ListGroupUsers(ctxOrgUserAuth, connect.NewRequest(&frontierv1beta1.ListGroupUsersRequest{
			Id: createGroupResp.Msg.GetGroup().GetId(),
		}))
		s.Assert().NoError(err)
		// only basic user as member
		s.Assert().Len(listGroupUsers.Msg.GetUsers(), 1)
	})
	s.Run("10. add and remove users from group to it successfully", func() {
		createGroupResp, err := s.testBench.Client.CreateGroup(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateGroupRequest{
			OrgId: myOrg.GetId(),
			Body: &frontierv1beta1.GroupRequestBody{
				Name: "group-10",
			},
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(createGroupResp.Msg.GetGroup())

		listGroupUsers, err := s.testBench.Client.ListGroupUsers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListGroupUsersRequest{
			Id: createGroupResp.Msg.GetGroup().GetId(),
		}))
		s.Assert().NoError(err)
		// only admin as member
		s.Assert().Len(listGroupUsers.Msg.GetUsers(), 1)

		// add a user
		createUserResp, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{
			Body: &frontierv1beta1.UserRequestBody{
				Email: "user-for-group-10@raystack.org",
				Name:  "user-for-group-10",
			},
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(createUserResp)

		// add user to org before adding to group
		addOrgMembersResp, err := s.testBench.AdminClient.AddOrganizationMembers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.AddOrganizationMembersRequest{
			OrgId: myOrg.GetId(),
			Members: []*frontierv1beta1.OrgMemberEntry{{
				UserId: createUserResp.Msg.GetUser().GetId(),
				RoleId: s.orgViewerRole,
			}},
		}))
		requireAddOrgMembersSuccess(s.T(), addOrgMembersResp, err)

		addMemberResp, err := s.testBench.Client.SetGroupMemberRole(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.SetGroupMemberRoleRequest{
			GroupId:       createGroupResp.Msg.GetGroup().GetId(),
			PrincipalId:   createUserResp.Msg.GetUser().GetId(),
			PrincipalType: schema.UserPrincipal,
			RoleId:        s.groupMemberRole,
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(addMemberResp)

		listGroupUsersAfterUser, err := s.testBench.Client.ListGroupUsers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListGroupUsersRequest{
			Id: createGroupResp.Msg.GetGroup().GetId(),
		}))
		s.Assert().NoError(err)
		s.Assert().Len(listGroupUsersAfterUser.Msg.GetUsers(), 2)

		// remove user from group
		removeMemberResp, err := s.testBench.Client.RemoveGroupUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.RemoveGroupUserRequest{
			Id:     createGroupResp.Msg.GetGroup().GetId(),
			UserId: createUserResp.Msg.GetUser().GetId(),
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(removeMemberResp)

		// check if the user is still part of group
		listGroupUsersAfterRemove, err := s.testBench.Client.ListGroupUsers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListGroupUsersRequest{
			Id: createGroupResp.Msg.GetGroup().GetId(),
		}))
		s.Assert().NoError(err)
		s.Assert().Len(listGroupUsersAfterRemove.Msg.GetUsers(), 1)
	})
	s.Run("11. deleting group should remove access to it for users", func() {
		createGroupResp, err := s.testBench.Client.CreateGroup(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateGroupRequest{
			OrgId: myOrg.GetId(),
			Body: &frontierv1beta1.GroupRequestBody{
				Name: "group-11",
			},
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(createGroupResp.Msg.GetGroup())

		// add a user
		createUserResp, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{
			Body: &frontierv1beta1.UserRequestBody{
				Email: "user-for-group-11@raystack.org",
				Name:  "user-for-group-11",
			},
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(createUserResp)

		// add user to org before adding to group
		addOrgMembersResp, err := s.testBench.AdminClient.AddOrganizationMembers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.AddOrganizationMembersRequest{
			OrgId: myOrg.GetId(),
			Members: []*frontierv1beta1.OrgMemberEntry{{
				UserId: createUserResp.Msg.GetUser().GetId(),
				RoleId: s.orgViewerRole,
			}},
		}))
		requireAddOrgMembersSuccess(s.T(), addOrgMembersResp, err)

		addMemberResp, err := s.testBench.Client.SetGroupMemberRole(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.SetGroupMemberRoleRequest{
			GroupId:       createGroupResp.Msg.GetGroup().GetId(),
			PrincipalId:   createUserResp.Msg.GetUser().GetId(),
			PrincipalType: schema.UserPrincipal,
			RoleId:        s.groupMemberRole,
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(addMemberResp)

		// check if the new user has access to group
		checkUserStatus, err := s.testBench.AdminClient.CheckFederatedResourcePermission(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CheckFederatedResourcePermissionRequest{
			Resource:   schema.JoinNamespaceAndResourceID(schema.GroupNamespace, createGroupResp.Msg.GetGroup().GetId()),
			Permission: schema.GetPermission,
			Subject:    schema.JoinNamespaceAndResourceID(schema.UserPrincipal, createUserResp.Msg.GetUser().GetId()),
		}))
		s.Assert().NoError(err)
		s.Assert().True(checkUserStatus.Msg.GetStatus())

		deletedGroupID := createGroupResp.Msg.GetGroup().GetId()
		groupPolicyProjResp, err := s.testBench.Client.CreateProject(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateProjectRequest{
			Body: &frontierv1beta1.ProjectRequestBody{
				Name:  "group-delete-probe-proj",
				Title: "group delete probe project",
				OrgId: myOrg.GetId(),
			},
		}))
		s.Require().NoError(err)
		groupPolicyResp, err := s.testBench.Client.CreatePolicy(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreatePolicyRequest{
			Body: &frontierv1beta1.PolicyRequestBody{
				RoleId:    schema.RoleProjectViewer,
				Resource:  schema.JoinNamespaceAndResourceID(schema.ProjectNamespace, groupPolicyProjResp.Msg.GetProject().GetId()),
				Principal: schema.JoinNamespaceAndResourceID(schema.GroupPrincipal, deletedGroupID),
			},
		}))
		s.Require().NoError(err)
		s.Require().NotEmpty(livePoliciesMatching(s.T(), ctxOrgAdminAuth, s.testBench.Client, &frontierv1beta1.ListPoliciesRequest{UserId: deletedGroupID}))
		policiesOnGroupBeforeDelete := livePoliciesMatching(s.T(), ctxOrgAdminAuth, s.testBench.Client, &frontierv1beta1.ListPoliciesRequest{GroupId: deletedGroupID})
		s.Require().NotEmpty(policiesOnGroupBeforeDelete)

		// delete group
		_, err = s.testBench.Client.DeleteGroup(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DeleteGroupRequest{
			Id: createGroupResp.Msg.GetGroup().GetId(),
		}))
		s.Assert().NoError(err)
		s.Assert().Empty(livePoliciesMatching(s.T(), ctxOrgAdminAuth, s.testBench.Client, &frontierv1beta1.ListPoliciesRequest{UserId: deletedGroupID}))
		policyIDsBeforeDelete := []string{groupPolicyResp.Msg.GetPolicy().GetId()}
		for _, policyOnGroup := range policiesOnGroupBeforeDelete {
			policyIDsBeforeDelete = append(policyIDsBeforeDelete, policyOnGroup.GetId())
		}
		for _, policyID := range policyIDsBeforeDelete {
			_, err = s.testBench.Client.GetPolicy(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetPolicyRequest{Id: policyID}))
			s.Require().Error(err)
			s.Assert().Equal(connect.CodeNotFound, connect.CodeOf(err))
		}

		// check if the new user still has access to group
		checkUserStatus, err = s.testBench.AdminClient.CheckFederatedResourcePermission(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CheckFederatedResourcePermissionRequest{
			Resource:   schema.JoinNamespaceAndResourceID(schema.GroupNamespace, createGroupResp.Msg.GetGroup().GetId()),
			Permission: schema.GetPermission,
			Subject:    schema.JoinNamespaceAndResourceID(schema.UserPrincipal, createUserResp.Msg.GetUser().GetId()),
		}))
		s.Assert().NoError(err)
		s.Assert().False(checkUserStatus.Msg.GetStatus())

		var deletedRows int
		s.Require().NoError(s.dbc.GetContext(context.Background(), &deletedRows,
			"SELECT count(*) FROM groups WHERE id = $1 AND deleted_at IS NOT NULL", deletedGroupID))
		s.Assert().Equal(1, deletedRows)

		_, err = s.testBench.Client.GetGroup(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetGroupRequest{Id: deletedGroupID}))
		s.Require().Error(err)
		s.Assert().Equal(connect.CodePermissionDenied, connect.CodeOf(err))
		_, err = s.testBench.Client.DeleteGroup(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DeleteGroupRequest{Id: deletedGroupID}))
		s.Require().Error(err)
		s.Assert().Equal(connect.CodePermissionDenied, connect.CodeOf(err))

		recreateResp, err := s.testBench.Client.CreateGroup(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateGroupRequest{
			OrgId: myOrg.GetId(),
			Body:  &frontierv1beta1.GroupRequestBody{Name: "group-11"},
		}))
		s.Require().NoError(err)
		listResp, err := s.testBench.Client.ListOrganizationGroups(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListOrganizationGroupsRequest{OrgId: myOrg.GetId()}))
		s.Require().NoError(err)
		listedIDs := []string{}
		for _, g := range listResp.Msg.GetGroups() {
			listedIDs = append(listedIDs, g.GetId())
		}
		s.Assert().Contains(listedIDs, recreateResp.Msg.GetGroup().GetId())
		s.Assert().NotContains(listedIDs, deletedGroupID)

		_, err = s.testBench.Client.DeleteProject(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DeleteProjectRequest{
			Id: groupPolicyProjResp.Msg.GetProject().GetId(),
		}))
		s.Require().NoError(err)
	})
	s.Run("12. a disabled group is hidden from reads but can still be enabled", func() {
		createGroupResp, err := s.testBench.Client.CreateGroup(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateGroupRequest{
			OrgId: myOrg.GetId(),
			Body: &frontierv1beta1.GroupRequestBody{
				Name: "group-12",
			},
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(createGroupResp.Msg.GetGroup())
		groupID := createGroupResp.Msg.GetGroup().GetId()

		_, err = s.testBench.Client.DisableGroup(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DisableGroupRequest{
			Id: groupID,
		}))
		s.Assert().NoError(err)

		_, err = s.testBench.Client.GetGroup(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetGroupRequest{
			Id: groupID,
		}))
		s.Assert().Equal(connect.CodeNotFound, connect.CodeOf(err))

		_, err = s.testBench.Client.EnableGroup(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.EnableGroupRequest{
			Id: groupID,
		}))
		s.Assert().NoError(err)

		getResp, err := s.testBench.Client.GetGroup(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetGroupRequest{
			Id: groupID,
		}))
		s.Assert().NoError(err)
		s.Assert().Equal(groupID, getResp.Msg.GetGroup().GetId())
	})
}

func (s *APIRegressionTestSuite) TestMemberRemovalFromDisabledProjectAndGroup() {
	ctxOrgAdminAuth := testbench.ContextWithAuth(context.Background(), s.adminCookie)
	_, ownerCtx := signUpUser(s.T(), s.testBench.Client, "disabled-removal-owner@raystack.org")

	orgResp, err := s.testBench.Client.CreateOrganization(ownerCtx, connect.NewRequest(&frontierv1beta1.CreateOrganizationRequest{
		Body: &frontierv1beta1.OrganizationRequestBody{Title: "disabled-removal-org", Name: "disabled-removal-org"},
	}))
	s.Require().NoError(err)
	orgID := orgResp.Msg.GetOrganization().GetId()
	createProject := func(name string) string {
		resp, err := s.testBench.Client.CreateProject(ownerCtx, connect.NewRequest(&frontierv1beta1.CreateProjectRequest{
			Body: &frontierv1beta1.ProjectRequestBody{Name: name, OrgId: orgID},
		}))
		s.Require().NoError(err)
		return resp.Msg.GetProject().GetId()
	}
	projectID := createProject("disabled-removal-project")
	groupProjectID := createProject("disabled-removal-group-project")
	deletedProjectID := createProject("disabled-removal-deleted-project")

	createGroup := func(name string) string {
		resp, err := s.testBench.Client.CreateGroup(ownerCtx, connect.NewRequest(&frontierv1beta1.CreateGroupRequest{
			OrgId: orgID,
			Body:  &frontierv1beta1.GroupRequestBody{Name: name},
		}))
		s.Require().NoError(err)
		return resp.Msg.GetGroup().GetId()
	}
	groupID := createGroup("disabled-removal-group")
	deletedGroupID := createGroup("disabled-removal-deleted-group")

	userID, userCtx := signUpUser(s.T(), s.testBench.Client, "disabled-removal-member@raystack.org")
	userSubject := schema.JoinNamespaceAndResourceID(schema.UserPrincipal, userID)

	addMembersResp, err := s.testBench.AdminClient.AddOrganizationMembers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.AddOrganizationMembersRequest{
		OrgId:   orgID,
		Members: []*frontierv1beta1.OrgMemberEntry{{UserId: userID, RoleId: s.orgViewerRole}},
	}))
	requireAddOrgMembersSuccess(s.T(), addMembersResp, err)
	for _, id := range []string{groupID, deletedGroupID} {
		_, err := s.testBench.Client.SetGroupMemberRole(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.SetGroupMemberRoleRequest{
			GroupId:       id,
			PrincipalId:   userID,
			PrincipalType: schema.UserPrincipal,
			RoleId:        s.groupMemberRole,
		}))
		s.Require().NoError(err)
	}

	project := schema.JoinNamespaceAndResourceID(schema.ProjectNamespace, projectID)
	group := schema.JoinNamespaceAndResourceID(schema.GroupNamespace, groupID)
	groupProject := schema.JoinNamespaceAndResourceID(schema.ProjectNamespace, groupProjectID)
	for _, grant := range []struct{ resource, principal string }{
		{project, userSubject},
		{groupProject, schema.JoinNamespaceAndResourceID(schema.GroupPrincipal, groupID)},
		{schema.JoinNamespaceAndResourceID(schema.ProjectNamespace, deletedProjectID), userSubject},
	} {
		_, err := s.testBench.Client.CreatePolicy(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreatePolicyRequest{
			Body: &frontierv1beta1.PolicyRequestBody{RoleId: schema.RoleProjectViewer, Resource: grant.resource, Principal: grant.principal},
		}))
		s.Require().NoError(err)
	}

	livePolicies := func(resourceID string) int {
		var count int
		s.Require().NoError(s.dbc.GetContext(context.Background(), &count,
			"SELECT count(*) FROM policies WHERE principal_id = $1 AND resource_id = $2 AND deleted_at IS NULL", userID, resourceID))
		return count
	}
	canGet := func(resource string) bool {
		resp, err := s.testBench.AdminClient.CheckFederatedResourcePermission(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CheckFederatedResourcePermissionRequest{
			Resource:   resource,
			Permission: schema.GetPermission,
			Subject:    userSubject,
		}))
		s.Require().NoError(err)
		return resp.Msg.GetStatus()
	}
	roleID := func(scope, name string) string {
		resp, err := s.testBench.Client.ListRoles(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListRolesRequest{
			State:  "enabled",
			Scopes: []string{scope},
		}))
		s.Require().NoError(err)
		for _, r := range resp.Msg.GetRoles() {
			if r.GetName() == name {
				return r.GetId()
			}
		}
		s.Require().Failf("role not found", "%s in %s", name, scope)
		return ""
	}
	s.Require().Equal(1, livePolicies(projectID), "live policy on the project before the removal")
	s.Require().Equal(1, livePolicies(groupID), "live policy on the group before the removal")
	s.Require().True(canGet(project), "access to the project before the removal")
	s.Require().True(canGet(group), "access to the group before the removal")
	s.Require().True(canGet(groupProject), "access to a project through the group before the removal")

	_, err = s.testBench.Client.DisableProject(ownerCtx, connect.NewRequest(&frontierv1beta1.DisableProjectRequest{Id: projectID}))
	s.Require().NoError(err)
	_, err = s.testBench.Client.DisableGroup(ownerCtx, connect.NewRequest(&frontierv1beta1.DisableGroupRequest{Id: groupID}))
	s.Require().NoError(err)

	s.Run("a member without update permission cannot remove anyone from them", func() {
		_, err := s.testBench.Client.RemoveProjectMember(userCtx, connect.NewRequest(&frontierv1beta1.RemoveProjectMemberRequest{
			ProjectId:     projectID,
			PrincipalId:   userID,
			PrincipalType: schema.UserPrincipal,
		}))
		s.Assert().Equal(connect.CodePermissionDenied, connect.CodeOf(err))

		_, err = s.testBench.Client.RemoveGroupUser(userCtx, connect.NewRequest(&frontierv1beta1.RemoveGroupUserRequest{
			Id:     groupID,
			UserId: userID,
		}))
		s.Assert().Equal(connect.CodePermissionDenied, connect.CodeOf(err))
	})

	s.Run("role changes on them are still refused", func() {
		_, err := s.testBench.Client.SetProjectMemberRole(ownerCtx, connect.NewRequest(&frontierv1beta1.SetProjectMemberRoleRequest{
			ProjectId:     projectID,
			PrincipalId:   userID,
			PrincipalType: schema.UserPrincipal,
			RoleId:        roleID(schema.ProjectNamespace, schema.RoleProjectOwner),
		}))
		s.Assert().Equal(connect.CodeNotFound, connect.CodeOf(err))

		_, err = s.testBench.Client.SetGroupMemberRole(ownerCtx, connect.NewRequest(&frontierv1beta1.SetGroupMemberRoleRequest{
			GroupId:       groupID,
			PrincipalId:   userID,
			PrincipalType: schema.UserPrincipal,
			RoleId:        roleID(schema.GroupNamespace, schema.GroupOwnerRole),
		}))
		s.Assert().Equal(connect.CodeNotFound, connect.CodeOf(err))
	})

	s.Run("the owner can remove the member from the disabled project", func() {
		_, err := s.testBench.Client.RemoveProjectMember(ownerCtx, connect.NewRequest(&frontierv1beta1.RemoveProjectMemberRequest{
			ProjectId:     projectID,
			PrincipalId:   userID,
			PrincipalType: schema.UserPrincipal,
		}))
		s.Assert().NoError(err)
	})

	s.Run("the owner can remove the member from the disabled group", func() {
		_, err := s.testBench.Client.RemoveGroupUser(ownerCtx, connect.NewRequest(&frontierv1beta1.RemoveGroupUserRequest{
			Id:     groupID,
			UserId: userID,
		}))
		s.Assert().NoError(err)
	})

	_, err = s.testBench.Client.EnableProject(ownerCtx, connect.NewRequest(&frontierv1beta1.EnableProjectRequest{Id: projectID}))
	s.Require().NoError(err)
	_, err = s.testBench.Client.EnableGroup(ownerCtx, connect.NewRequest(&frontierv1beta1.EnableGroupRequest{Id: groupID}))
	s.Require().NoError(err)

	s.Run("no live policy is left on them", func() {
		s.Assert().Zero(livePolicies(projectID), "live policy on the project")
		s.Assert().Zero(livePolicies(groupID), "live policy on the group")
	})

	s.Run("enabling them again gives no access back", func() {
		s.Assert().False(canGet(project), "access to the project")
		s.Assert().False(canGet(group), "access to the group")
	})

	s.Run("the group no longer gives access", func() {
		s.Assert().False(canGet(groupProject))
	})

	s.Run("a deleted project or group cannot be reached", func() {
		_, err := s.testBench.Client.DeleteProject(ownerCtx, connect.NewRequest(&frontierv1beta1.DeleteProjectRequest{Id: deletedProjectID}))
		s.Require().NoError(err)
		_, err = s.testBench.Client.DeleteGroup(ownerCtx, connect.NewRequest(&frontierv1beta1.DeleteGroupRequest{Id: deletedGroupID}))
		s.Require().NoError(err)

		_, err = s.testBench.Client.RemoveProjectMember(ownerCtx, connect.NewRequest(&frontierv1beta1.RemoveProjectMemberRequest{
			ProjectId:     deletedProjectID,
			PrincipalId:   userID,
			PrincipalType: schema.UserPrincipal,
		}))
		s.Assert().Equal(connect.CodePermissionDenied, connect.CodeOf(err))

		_, err = s.testBench.Client.RemoveGroupUser(ownerCtx, connect.NewRequest(&frontierv1beta1.RemoveGroupUserRequest{
			Id:     deletedGroupID,
			UserId: userID,
		}))
		s.Assert().Equal(connect.CodePermissionDenied, connect.CodeOf(err))
	})
}

func (s *APIRegressionTestSuite) TestUserAPI() {
	var newUser *frontierv1beta1.User

	ctxOrgAdminAuth := testbench.ContextWithAuth(context.Background(), s.adminCookie)

	s.Run("1. org admin create a new user with empty auth email should return unauthenticated error", func() {
		_, err := s.testBench.Client.CreateUser(context.Background(), connect.NewRequest(&frontierv1beta1.CreateUserRequest{
			Body: &frontierv1beta1.UserRequestBody{
				Title: "new user a",
				Email: "new-user-a@raystack.org",
				Name:  "new_user_123456",
				Metadata: &structpb.Struct{
					Fields: map[string]*structpb.Value{
						"description": structpb.NewStringValue("Description"),
					},
				},
			},
		}))
		s.Assert().Equal(connect.CodeUnauthenticated, connect.CodeOf(err))
	})

	s.Run("2. org admin create a new user with unparsable metadata should return invalid argument error", func() {
		_, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{
			Body: &frontierv1beta1.UserRequestBody{
				Title: "new user a",
				Email: "new-user-a@raystack.org",
				Name:  "new_user_123456",
				Metadata: &structpb.Struct{
					Fields: map[string]*structpb.Value{
						"label": structpb.NewNullValue(),
					},
				},
			},
		}))
		s.Assert().Equal(connect.CodeInvalidArgument, connect.CodeOf(err))
	})

	s.Run("3. org admin create a new user with empty email should return invalid argument error", func() {
		_, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{
			Body: &frontierv1beta1.UserRequestBody{
				Title: "new user a",
				Email: "",
				Name:  "new_user_123456",
				Metadata: &structpb.Struct{
					Fields: map[string]*structpb.Value{
						"description": structpb.NewStringValue("Description"),
					},
				},
			},
		}))
		s.Assert().Equal(connect.CodeInvalidArgument, connect.CodeOf(err))
	})

	s.Run("4. org admin create a new user with same email should return conflict error", func() {
		res, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{
			Body: &frontierv1beta1.UserRequestBody{
				Title: "new user a",
				Email: "new-user-a@raystack.org",
				Name:  "new-user-123456",
				Metadata: &structpb.Struct{
					Fields: map[string]*structpb.Value{
						"description": structpb.NewStringValue("Description"),
					},
				},
			},
		}))
		s.Assert().NoError(err)
		newUser = res.Msg.GetUser()

		_, err = s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{
			Body: &frontierv1beta1.UserRequestBody{
				Title: "new user a",
				Email: "new-user-a@raystack.org",
				Name:  "new_user_123456",
				Metadata: &structpb.Struct{
					Fields: map[string]*structpb.Value{
						"description": structpb.NewStringValue("Description"),
					},
				},
			},
		}))
		s.Assert().Equal(connect.CodeAlreadyExists, connect.CodeOf(err))
	})

	s.Run("5. org admin update user with conflicted detail should not update the email and return nil error", func() {
		ExpectedEmail := "new-user-a@raystack.org"
		res, err := s.testBench.Client.UpdateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.UpdateUserRequest{
			Id: newUser.GetId(),
			Body: &frontierv1beta1.UserRequestBody{
				Title: "new user a",
				Email: "admin1-group2-org1@raystack.org",
				Name:  "new_user_123456",
				Metadata: &structpb.Struct{
					Fields: map[string]*structpb.Value{
						"description": structpb.NewStringValue("Description"),
					},
				},
			},
		}))
		s.Assert().Equal(ExpectedEmail, res.Msg.GetUser().GetEmail())
		s.Assert().NoError(err)
	})

	currentUserCookie, err := testbench.AuthenticateUser(context.Background(), s.testBench.Client, newUser.GetEmail())
	s.Require().NoError(err)
	ctxCurrentUser := testbench.ContextWithAuth(context.Background(), currentUserCookie)

	s.Run("6. update current user with empty email should return invalid argument error", func() {
		_, err := s.testBench.Client.UpdateCurrentUser(ctxCurrentUser, connect.NewRequest(&frontierv1beta1.UpdateCurrentUserRequest{
			Body: &frontierv1beta1.UserRequestBody{
				Title: "new user a",
				Email: "",
				Name:  "new_user_123456",
				Metadata: &structpb.Struct{
					Fields: map[string]*structpb.Value{
						"description": structpb.NewStringValue("Description"),
					},
				},
			},
		}))
		s.Assert().Equal(connect.CodeInvalidArgument, connect.CodeOf(err))
	})
	s.Run("7. update current user with different email in header and body should return invalid argument error", func() {
		_, err := s.testBench.Client.UpdateCurrentUser(ctxCurrentUser, connect.NewRequest(&frontierv1beta1.UpdateCurrentUserRequest{
			Body: &frontierv1beta1.UserRequestBody{
				Title: "new user a",
				Email: "admin1-group1-org1@raystack.org",
				Name:  "new_user_123456",
				Metadata: &structpb.Struct{
					Fields: map[string]*structpb.Value{
						"description": structpb.NewStringValue("Description"),
					},
				},
			},
		}))
		s.Assert().Equal(connect.CodeInvalidArgument, connect.CodeOf(err))
	})
	s.Run("8. deleting a user should detach it from its respective relations", func() {
		existingOrg, err := s.testBench.Client.GetOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetOrganizationRequest{
			Id: "org-2",
		}))
		s.Assert().NoError(err)
		createOrgGroupRequest, err := s.testBench.Client.CreateGroup(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateGroupRequest{
			OrgId: existingOrg.Msg.GetOrganization().GetId(),
			Body: &frontierv1beta1.GroupRequestBody{
				Name: "org-2-group-1",
			},
		}))
		s.Assert().NoError(err)
		existingGroup := createOrgGroupRequest.Msg.GetGroup()

		createUserResp, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{
			Body: &frontierv1beta1.UserRequestBody{
				Title: "new user for org 1",
				Email: "user-1-for-org-1@raystack.org",
				Name:  "user_1_for_org_1_raystack_io",
			},
		}))
		s.Assert().NoError(err)

		addMembersResp, err := s.testBench.AdminClient.AddOrganizationMembers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.AddOrganizationMembersRequest{
			OrgId: existingOrg.Msg.GetOrganization().GetId(),
			Members: []*frontierv1beta1.OrgMemberEntry{{
				UserId: createUserResp.Msg.GetUser().GetId(),
				RoleId: s.orgViewerRole,
			}},
		}))
		requireAddOrgMembersSuccess(s.T(), addMembersResp, err)
		_, err = s.testBench.Client.SetGroupMemberRole(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.SetGroupMemberRoleRequest{
			GroupId:       existingGroup.GetId(),
			PrincipalId:   createUserResp.Msg.GetUser().GetId(),
			PrincipalType: schema.UserPrincipal,
			RoleId:        s.groupMemberRole,
		}))
		s.Assert().NoError(err)

		orgUsersRespAfterRelation, err := s.testBench.Client.ListOrganizationUsers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListOrganizationUsersRequest{
			Id:      existingOrg.Msg.GetOrganization().GetId(),
			RoleIds: []string{s.orgViewerRole},
		}))
		s.Assert().NoError(err)
		s.Assert().Equal(1, len(orgUsersRespAfterRelation.Msg.GetUsers())) // one self one admin
		groupUsersResp, err := s.testBench.Client.ListGroupUsers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListGroupUsersRequest{
			Id: existingGroup.GetId(),
		}))
		s.Assert().NoError(err)
		var userPartOfGroup bool
		for _, rel := range groupUsersResp.Msg.GetUsers() {
			if createUserResp.Msg.GetUser().GetId() == rel.GetId() {
				userPartOfGroup = true
				break
			}
		}
		s.Assert().True(userPartOfGroup)

		listUserGroups, err := s.testBench.Client.ListUserGroups(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListUserGroupsRequest{
			Id:    createUserResp.Msg.GetUser().GetId(),
			OrgId: existingOrg.Msg.GetOrganization().GetId(),
		}))
		s.Assert().NoError(err)
		s.Assert().Equal(1, len(listUserGroups.Msg.GetGroups()))

		deletedUserID := createUserResp.Msg.GetUser().GetId()
		s.Require().NotEmpty(livePoliciesMatching(s.T(), ctxOrgAdminAuth, s.testBench.Client, &frontierv1beta1.ListPoliciesRequest{UserId: deletedUserID}))

		// delete user
		_, err = s.testBench.Client.DeleteUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DeleteUserRequest{
			Id: createUserResp.Msg.GetUser().GetId(),
		}))
		s.Assert().NoError(err)
		s.Assert().Empty(livePoliciesMatching(s.T(), ctxOrgAdminAuth, s.testBench.Client, &frontierv1beta1.ListPoliciesRequest{UserId: deletedUserID}))

		// check its existence
		getUserResp, err := s.testBench.Client.GetUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetUserRequest{
			Id: createUserResp.Msg.GetUser().GetId(),
		}))
		s.Assert().NotNil(err)
		s.Assert().Nil(getUserResp)

		// check its relations with org
		orgUsersRespAfterDeletion, err := s.testBench.Client.ListOrganizationUsers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListOrganizationUsersRequest{
			Id: existingOrg.Msg.GetOrganization().GetId(),
		}))
		s.Assert().NoError(err)
		s.Assert().Equal(1, len(orgUsersRespAfterDeletion.Msg.GetUsers())) // only admin

		// check its relations with group
		groupUsersRespAfterDeletion, err := s.testBench.Client.ListGroupUsers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListGroupUsersRequest{
			Id: existingGroup.GetId(),
		}))
		s.Assert().NoError(err)
		for _, rel := range groupUsersRespAfterDeletion.Msg.GetUsers() {
			s.Assert().NotEqual(createUserResp.Msg.GetUser().GetId(), rel.GetId())
		}
	})
	s.Run("9. disabling a user should return not found in list/get api", func() {
		existingOrg, err := s.testBench.Client.GetOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetOrganizationRequest{
			Id: "org-user-1",
		}))
		s.Assert().NoError(err)
		createUserResp, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{
			Body: &frontierv1beta1.UserRequestBody{
				Title: "new user for org 1",
				Email: "user-2-for-org-1@raystack.org",
				Name:  "user_2_for_org_1_raystack_io",
			},
		}))
		s.Assert().NoError(err)

		addMembersResp, err := s.testBench.AdminClient.AddOrganizationMembers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.AddOrganizationMembersRequest{
			OrgId: existingOrg.Msg.GetOrganization().GetId(),
			Members: []*frontierv1beta1.OrgMemberEntry{{
				UserId: createUserResp.Msg.GetUser().GetId(),
				RoleId: s.orgViewerRole,
			}},
		}))
		requireAddOrgMembersSuccess(s.T(), addMembersResp, err)
		orgUsersRespAfterRelation, err := s.testBench.Client.ListOrganizationUsers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListOrganizationUsersRequest{
			Id:      existingOrg.Msg.GetOrganization().GetId(),
			RoleIds: []string{s.orgViewerRole},
		}))
		s.Assert().NoError(err)
		s.Assert().Equal(1, len(orgUsersRespAfterRelation.Msg.GetUsers()))

		// disable user
		_, err = s.testBench.Client.DisableUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DisableUserRequest{
			Id: createUserResp.Msg.GetUser().GetId(),
		}))
		s.Assert().NoError(err)

		// check its existence
		getUserResp, err := s.testBench.Client.GetUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetUserRequest{
			Id: createUserResp.Msg.GetUser().GetId(),
		}))
		s.Assert().NotNil(err)
		s.Assert().Nil(getUserResp)

		// check its relations with org
		orgUsersRespAfterDisable, err := s.testBench.Client.ListOrganizationUsers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListOrganizationUsersRequest{
			Id: existingOrg.Msg.GetOrganization().GetId(),
		}))
		s.Assert().NoError(err)
		s.Assert().Equal(1, len(orgUsersRespAfterDisable.Msg.GetUsers()))

		// enable user
		_, err = s.testBench.Client.EnableUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.EnableUserRequest{
			Id: createUserResp.Msg.GetUser().GetId(),
		}))
		s.Assert().NoError(err)

		// check its existence
		getUserAfterEnableResp, err := s.testBench.Client.GetUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetUserRequest{
			Id: createUserResp.Msg.GetUser().GetId(),
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(getUserAfterEnableResp)

		// check its relations with org
		orgUsersRespAfterEnable, err := s.testBench.Client.ListOrganizationUsers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListOrganizationUsersRequest{
			Id: existingOrg.Msg.GetOrganization().GetId(),
		}))
		s.Assert().NoError(err)
		s.Assert().Equal(2, len(orgUsersRespAfterEnable.Msg.GetUsers()))
	})
	s.Run("10. correctly filter users using list api in an org", func() {
		existingOrg, err := s.testBench.Client.GetOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetOrganizationRequest{
			Id: "org-user-2",
		}))
		s.Assert().NoError(err)
		createUserResp, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{
			Body: &frontierv1beta1.UserRequestBody{
				Title: "new user for org 2",
				Email: "user-1-for-org-2@raystack.org",
				Name:  "user_1_for_org_2_raystack_io",
			},
		}))
		s.Assert().NoError(err)

		listExistingUsers, err := s.testBench.Client.ListUsers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListUsersRequest{
			OrgId: existingOrg.Msg.GetOrganization().GetId(),
		}))
		s.Assert().NoError(err)
		s.Assert().Equal(1, len(listExistingUsers.Msg.GetUsers()))

		addMembersResp, err := s.testBench.AdminClient.AddOrganizationMembers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.AddOrganizationMembersRequest{
			OrgId: existingOrg.Msg.GetOrganization().GetId(),
			Members: []*frontierv1beta1.OrgMemberEntry{{
				UserId: createUserResp.Msg.GetUser().GetId(),
				RoleId: s.orgViewerRole,
			}},
		}))
		requireAddOrgMembersSuccess(s.T(), addMembersResp, err)

		listNewUsers, err := s.testBench.Client.ListUsers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListUsersRequest{
			OrgId: existingOrg.Msg.GetOrganization().GetId(),
		}))
		s.Assert().NoError(err)
		s.Assert().Equal(2, len(listNewUsers.Msg.GetUsers()))
	})
	s.Run("11. correctly filter users using list api with user keyword", func() {
		createUserResp, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{
			Body: &frontierv1beta1.UserRequestBody{
				Title: "new user",
				Email: "user-1-random-1@raystack.org",
				Name:  "user_1_random_1_raystack_io",
			},
		}))
		s.Assert().NoError(err)

		listExistingUsers, err := s.testBench.Client.ListUsers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListUsersRequest{
			Keyword: createUserResp.Msg.GetUser().GetEmail(),
		}))
		s.Assert().NoError(err)
		s.Assert().Equal(1, len(listExistingUsers.Msg.GetUsers()))
	})
	s.Run("12. session is rejected on the next request after the user is disabled", func() {
		const targetEmail = "disable-session-target@raystack.org"

		createResp, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{
			Body: &frontierv1beta1.UserRequestBody{
				Title: "disable session target",
				Email: targetEmail,
				Name:  "disable_session_target",
			},
		}))
		s.Require().NoError(err)
		targetID := createResp.Msg.GetUser().GetId()

		targetCookie, err := testbench.AuthenticateUser(context.Background(), s.testBench.Client, targetEmail)
		s.Require().NoError(err)
		ctxTarget := testbench.ContextWithAuth(context.Background(), targetCookie)

		meResp, err := s.testBench.Client.GetCurrentUser(ctxTarget, connect.NewRequest(&frontierv1beta1.GetCurrentUserRequest{}))
		s.Require().NoError(err)
		s.Assert().Equal(targetEmail, meResp.Msg.GetUser().GetEmail())

		_, err = s.testBench.Client.DisableUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DisableUserRequest{
			Id: targetID,
		}))
		s.Require().NoError(err)

		_, err = s.testBench.Client.GetCurrentUser(ctxTarget, connect.NewRequest(&frontierv1beta1.GetCurrentUserRequest{}))
		s.Require().Error(err)
		s.Assert().Equal(connect.CodeUnauthenticated, connect.CodeOf(err))
	})
	s.Run("13. session is rejected on the next request after the user is deleted", func() {
		const targetEmail = "delete-session-target@raystack.org"

		createResp, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{
			Body: &frontierv1beta1.UserRequestBody{
				Title: "delete session target",
				Email: targetEmail,
				Name:  "delete_session_target",
			},
		}))
		s.Require().NoError(err)
		targetID := createResp.Msg.GetUser().GetId()

		targetCookie, err := testbench.AuthenticateUser(context.Background(), s.testBench.Client, targetEmail)
		s.Require().NoError(err)
		ctxTarget := testbench.ContextWithAuth(context.Background(), targetCookie)

		meResp, err := s.testBench.Client.GetCurrentUser(ctxTarget, connect.NewRequest(&frontierv1beta1.GetCurrentUserRequest{}))
		s.Require().NoError(err)
		s.Assert().Equal(targetEmail, meResp.Msg.GetUser().GetEmail())

		_, err = s.testBench.Client.DeleteUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DeleteUserRequest{
			Id: targetID,
		}))
		s.Require().NoError(err)

		_, err = s.testBench.Client.GetCurrentUser(ctxTarget, connect.NewRequest(&frontierv1beta1.GetCurrentUserRequest{}))
		s.Require().Error(err)
		s.Assert().Equal(connect.CodeUnauthenticated, connect.CodeOf(err))
	})
}

func (s *APIRegressionTestSuite) TestUserDeleteLeavesNoAccessAndNoLivePolicy() {
	ctxOrgAdminAuth := testbench.ContextWithAuth(context.Background(), s.adminCookie)

	createOrg := func(name string) string {
		resp, err := s.testBench.Client.CreateOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationRequest{
			Body: &frontierv1beta1.OrganizationRequestBody{Title: name, Name: name},
		}))
		s.Require().NoError(err)
		return resp.Msg.GetOrganization().GetId()
	}
	createProject := func(orgID, name string) string {
		resp, err := s.testBench.Client.CreateProject(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateProjectRequest{
			Body: &frontierv1beta1.ProjectRequestBody{Name: name, OrgId: orgID},
		}))
		s.Require().NoError(err)
		return resp.Msg.GetProject().GetId()
	}

	memberOrgID := createOrg("user-delete-member-org")
	otherOrgID := createOrg("user-delete-other-org")
	disabledProjectID := createProject(memberOrgID, "user-delete-disabled-project")
	otherOrgProjectID := createProject(otherOrgID, "user-delete-other-org-project")

	orderResp, err := s.testBench.Client.CreateProjectResource(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateProjectResourceRequest{
		ProjectId: disabledProjectID,
		Body:      &frontierv1beta1.ResourceRequestBody{Name: "user-delete-order", Namespace: computeOrderNamespace},
	}))
	s.Require().NoError(err)
	orderID := orderResp.Msg.GetResource().GetId()

	groupResp, err := s.testBench.Client.CreateGroup(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateGroupRequest{
		OrgId: memberOrgID,
		Body:  &frontierv1beta1.GroupRequestBody{Name: "user-delete-disabled-group"},
	}))
	s.Require().NoError(err)
	disabledGroupID := groupResp.Msg.GetGroup().GetId()

	userResp, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{
		Body: &frontierv1beta1.UserRequestBody{Email: "user-delete-target@raystack.org", Name: "user-delete-target"},
	}))
	s.Require().NoError(err)
	userID := userResp.Msg.GetUser().GetId()
	userSubject := schema.JoinNamespaceAndResourceID(schema.UserPrincipal, userID)

	addMembersResp, err := s.testBench.AdminClient.AddOrganizationMembers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.AddOrganizationMembersRequest{
		OrgId:   memberOrgID,
		Members: []*frontierv1beta1.OrgMemberEntry{{UserId: userID, RoleId: s.orgViewerRole}},
	}))
	requireAddOrgMembersSuccess(s.T(), addMembersResp, err)
	_, err = s.testBench.Client.SetGroupMemberRole(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.SetGroupMemberRoleRequest{
		GroupId:       disabledGroupID,
		PrincipalId:   userID,
		PrincipalType: schema.UserPrincipal,
		RoleId:        s.groupMemberRole,
	}))
	s.Require().NoError(err)

	disabledProject := schema.JoinNamespaceAndResourceID(schema.ProjectNamespace, disabledProjectID)
	otherOrgProject := schema.JoinNamespaceAndResourceID(schema.ProjectNamespace, otherOrgProjectID)
	order := schema.JoinNamespaceAndResourceID(computeOrderNamespace, orderID)
	for _, grant := range []struct{ role, resource string }{
		{schema.RoleProjectViewer, disabledProject},
		{schema.RoleProjectViewer, otherOrgProject},
		{computeViewerRoleName, order},
	} {
		_, err := s.testBench.Client.CreatePolicy(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreatePolicyRequest{
			Body: &frontierv1beta1.PolicyRequestBody{RoleId: grant.role, Resource: grant.resource, Principal: userSubject},
		}))
		s.Require().NoError(err)
	}

	_, err = s.testBench.Client.DisableProject(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DisableProjectRequest{Id: disabledProjectID}))
	s.Require().NoError(err)
	_, err = s.testBench.Client.DisableGroup(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DisableGroupRequest{Id: disabledGroupID}))
	s.Require().NoError(err)

	resources := []struct {
		name     string
		id       string
		resource string
	}{
		{"the org it is a member of", memberOrgID, schema.JoinNamespaceAndResourceID(schema.OrganizationNamespace, memberOrgID)},
		{"a disabled project", disabledProjectID, disabledProject},
		{"a disabled group", disabledGroupID, schema.JoinNamespaceAndResourceID(schema.GroupNamespace, disabledGroupID)},
		{"a project in an org it is not a member of", otherOrgProjectID, otherOrgProject},
		{"an order in a disabled project", orderID, order},
	}
	livePolicies := func(resourceID string) int {
		var count int
		s.Require().NoError(s.dbc.GetContext(context.Background(), &count,
			"SELECT count(*) FROM policies WHERE principal_id = $1 AND resource_id = $2 AND deleted_at IS NULL", userID, resourceID))
		return count
	}
	canGet := func(resource string) bool {
		resp, err := s.testBench.AdminClient.CheckFederatedResourcePermission(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CheckFederatedResourcePermissionRequest{
			Resource:   resource,
			Permission: schema.GetPermission,
			Subject:    userSubject,
		}))
		s.Require().NoError(err)
		return resp.Msg.GetStatus()
	}
	for _, r := range resources {
		s.Require().Equalf(1, livePolicies(r.id), "live policy on %s before the delete", r.name)
		s.Require().Truef(canGet(r.resource), "access to %s before the delete", r.name)
	}

	_, err = s.testBench.Client.DeleteUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DeleteUserRequest{Id: userID}))
	s.Require().NoError(err)

	s.Run("no live policy names the deleted user", func() {
		for _, r := range resources {
			s.Assert().Zerof(livePolicies(r.id), "live policy on %s", r.name)
		}
		s.Assert().Empty(livePoliciesMatching(s.T(), ctxOrgAdminAuth, s.testBench.Client, &frontierv1beta1.ListPoliciesRequest{UserId: userID}))
	})

	s.Run("the deleted user can no longer get anything it had access to", func() {
		for _, r := range resources {
			s.Assert().Falsef(canGet(r.resource), "access to %s", r.name)
		}
	})

	s.Run("org users names the deleted user in neither users nor role pairs", func() {
		resp, err := s.testBench.Client.ListOrganizationUsers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListOrganizationUsersRequest{Id: memberOrgID}))
		s.Require().NoError(err)
		for _, u := range resp.Msg.GetUsers() {
			s.Assert().NotEqual(userID, u.GetId())
		}
		for _, pair := range resp.Msg.GetRolePairs() {
			s.Assert().NotEqual(userID, pair.GetUserId())
		}
	})
}

func (s *APIRegressionTestSuite) TestOrgMemberRemovalLeavesNoAccessOnDisabledProjectsAndGroups() {
	ctxOrgAdminAuth := testbench.ContextWithAuth(context.Background(), s.adminCookie)

	orgResp, err := s.testBench.Client.CreateOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationRequest{
		Body: &frontierv1beta1.OrganizationRequestBody{Title: "member-removal-disabled-org", Name: "member-removal-disabled-org"},
	}))
	s.Require().NoError(err)
	orgID := orgResp.Msg.GetOrganization().GetId()
	createProject := func(name string) string {
		resp, err := s.testBench.Client.CreateProject(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateProjectRequest{
			Body: &frontierv1beta1.ProjectRequestBody{Name: name, OrgId: orgID},
		}))
		s.Require().NoError(err)
		return resp.Msg.GetProject().GetId()
	}
	disabledProjectID := createProject("member-removal-disabled-project")
	groupProjectID := createProject("member-removal-group-project")

	orderResp, err := s.testBench.Client.CreateProjectResource(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateProjectResourceRequest{
		ProjectId: disabledProjectID,
		Body:      &frontierv1beta1.ResourceRequestBody{Name: "member-removal-order", Namespace: computeOrderNamespace},
	}))
	s.Require().NoError(err)
	orderID := orderResp.Msg.GetResource().GetId()

	groupResp, err := s.testBench.Client.CreateGroup(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateGroupRequest{
		OrgId: orgID,
		Body:  &frontierv1beta1.GroupRequestBody{Name: "member-removal-disabled-group"},
	}))
	s.Require().NoError(err)
	disabledGroupID := groupResp.Msg.GetGroup().GetId()

	userResp, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{
		Body: &frontierv1beta1.UserRequestBody{Email: "member-removal-disabled@raystack.org", Name: "member-removal-disabled"},
	}))
	s.Require().NoError(err)
	userID := userResp.Msg.GetUser().GetId()
	userSubject := schema.JoinNamespaceAndResourceID(schema.UserPrincipal, userID)

	addMembersResp, err := s.testBench.AdminClient.AddOrganizationMembers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.AddOrganizationMembersRequest{
		OrgId:   orgID,
		Members: []*frontierv1beta1.OrgMemberEntry{{UserId: userID, RoleId: s.orgViewerRole}},
	}))
	requireAddOrgMembersSuccess(s.T(), addMembersResp, err)
	_, err = s.testBench.Client.SetGroupMemberRole(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.SetGroupMemberRoleRequest{
		GroupId:       disabledGroupID,
		PrincipalId:   userID,
		PrincipalType: schema.UserPrincipal,
		RoleId:        s.groupMemberRole,
	}))
	s.Require().NoError(err)

	disabledProject := schema.JoinNamespaceAndResourceID(schema.ProjectNamespace, disabledProjectID)
	groupProject := schema.JoinNamespaceAndResourceID(schema.ProjectNamespace, groupProjectID)
	order := schema.JoinNamespaceAndResourceID(computeOrderNamespace, orderID)
	for _, grant := range []struct{ role, resource, principal string }{
		{schema.RoleProjectViewer, disabledProject, userSubject},
		{computeViewerRoleName, order, userSubject},
		{schema.RoleProjectViewer, groupProject, schema.JoinNamespaceAndResourceID(schema.GroupPrincipal, disabledGroupID)},
	} {
		_, err := s.testBench.Client.CreatePolicy(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreatePolicyRequest{
			Body: &frontierv1beta1.PolicyRequestBody{RoleId: grant.role, Resource: grant.resource, Principal: grant.principal},
		}))
		s.Require().NoError(err)
	}

	resources := []struct {
		name     string
		id       string
		resource string
	}{
		{"the disabled project", disabledProjectID, disabledProject},
		{"the disabled group", disabledGroupID, schema.JoinNamespaceAndResourceID(schema.GroupNamespace, disabledGroupID)},
		{"an order in the disabled project", orderID, order},
	}
	livePolicies := func(resourceID string) int {
		var count int
		s.Require().NoError(s.dbc.GetContext(context.Background(), &count,
			"SELECT count(*) FROM policies WHERE principal_id = $1 AND resource_id = $2 AND deleted_at IS NULL", userID, resourceID))
		return count
	}
	canGet := func(resource string) bool {
		resp, err := s.testBench.AdminClient.CheckFederatedResourcePermission(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CheckFederatedResourcePermissionRequest{
			Resource:   resource,
			Permission: schema.GetPermission,
			Subject:    userSubject,
		}))
		s.Require().NoError(err)
		return resp.Msg.GetStatus()
	}
	for _, r := range resources {
		s.Require().Equalf(1, livePolicies(r.id), "live policy on %s before the removal", r.name)
		s.Require().Truef(canGet(r.resource), "access to %s before the removal", r.name)
	}
	s.Require().True(canGet(groupProject), "access to a project through the group before the removal")

	_, err = s.testBench.Client.DisableProject(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DisableProjectRequest{Id: disabledProjectID}))
	s.Require().NoError(err)
	_, err = s.testBench.Client.DisableGroup(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DisableGroupRequest{Id: disabledGroupID}))
	s.Require().NoError(err)

	_, err = s.testBench.Client.RemoveOrganizationMember(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.RemoveOrganizationMemberRequest{
		OrgId:         orgID,
		PrincipalId:   userID,
		PrincipalType: schema.UserPrincipal,
	}))
	s.Require().NoError(err)

	_, err = s.testBench.Client.EnableProject(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.EnableProjectRequest{Id: disabledProjectID}))
	s.Require().NoError(err)
	_, err = s.testBench.Client.EnableGroup(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.EnableGroupRequest{Id: disabledGroupID}))
	s.Require().NoError(err)

	s.Run("no live policy is left on them", func() {
		for _, r := range resources {
			s.Assert().Zerof(livePolicies(r.id), "live policy on %s", r.name)
		}
	})

	s.Run("enabling them again gives no access back", func() {
		for _, r := range resources {
			s.Assert().Falsef(canGet(r.resource), "access to %s", r.name)
		}
	})

	s.Run("the group no longer gives access", func() {
		s.Assert().False(canGet(groupProject))
	})
}

func (s *APIRegressionTestSuite) TestUserDeleteWithOrgs() {
	ctxOrgAdminAuth := testbench.ContextWithAuth(context.Background(), s.adminCookie)

	createUser := func(name string) string {
		resp, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{
			Body: &frontierv1beta1.UserRequestBody{Email: name + "@raystack.org", Name: name},
		}))
		s.Require().NoError(err)
		return resp.Msg.GetUser().GetId()
	}
	createOrg := func(ctx context.Context, name string) string {
		resp, err := s.testBench.Client.CreateOrganization(ctx, connect.NewRequest(&frontierv1beta1.CreateOrganizationRequest{
			Body: &frontierv1beta1.OrganizationRequestBody{Title: name, Name: name},
		}))
		s.Require().NoError(err)
		return resp.Msg.GetOrganization().GetId()
	}
	addMember := func(orgID, userID, roleID string) {
		resp, err := s.testBench.AdminClient.AddOrganizationMembers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.AddOrganizationMembersRequest{
			OrgId:   orgID,
			Members: []*frontierv1beta1.OrgMemberEntry{{UserId: userID, RoleId: roleID}},
		}))
		requireAddOrgMembersSuccess(s.T(), resp, err)
	}
	deleteUser := func(id string) error {
		_, err := s.testBench.Client.DeleteUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DeleteUserRequest{Id: id}))
		return err
	}
	userExists := func(id string) bool {
		_, err := s.testBench.Client.GetUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetUserRequest{Id: id}))
		if err != nil {
			s.Require().Equal(connect.CodeNotFound, connect.CodeOf(err))
		}
		return err == nil
	}
	orgIsLive := func(id string) bool {
		var count int
		s.Require().NoError(s.dbc.GetContext(context.Background(), &count,
			"SELECT count(*) FROM organizations WHERE id = $1 AND deleted_at IS NULL", id))
		return count == 1
	}
	orgHasUser := func(orgID, userID string) bool {
		resp, err := s.testBench.Client.ListOrganizationUsers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListOrganizationUsersRequest{Id: orgID}))
		s.Require().NoError(err)
		return slices.ContainsFunc(resp.Msg.GetUsers(), func(u *frontierv1beta1.User) bool { return u.GetId() == userID }) ||
			slices.ContainsFunc(resp.Msg.GetRolePairs(), func(p *frontierv1beta1.ListOrganizationUsersResponse_RolePair) bool { return p.GetUserId() == userID })
	}

	s.Run("an only owner and an org in debt refuse the delete together, and no org is touched until both are cleared", func() {
		userID, userCtx := signUpUser(s.T(), s.testBench.Client, "user-delete-check-owner@raystack.org")
		aloneOrgID := createOrg(userCtx, "user-delete-check-alone")
		sharedOrgID := createOrg(userCtx, "user-delete-check-shared")
		debtOrgID := createOrg(userCtx, "user-delete-check-debt")
		addMember(sharedOrgID, createUser("user-delete-check-member"), s.orgViewerRole)

		accountResp, err := s.testBench.Client.CreateBillingAccount(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateBillingAccountRequest{
			OrgId:   debtOrgID,
			Offline: true,
			Body:    &frontierv1beta1.BillingAccountRequestBody{Name: "user-delete-check-debt", Email: "user-delete-check-debt@raystack.org", Currency: "usd"},
		}))
		s.Require().NoError(err)
		accountID := accountResp.Msg.GetBillingAccount().GetId()
		_, err = s.testBench.AdminClient.UpdateBillingAccountDetails(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.UpdateBillingAccountDetailsRequest{
			OrgId:     debtOrgID,
			Id:        accountID,
			CreditMin: -100,
		}))
		s.Require().NoError(err)
		usageID := uuid.New().String()
		_, err = s.testBench.Client.CreateBillingUsage(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateBillingUsageRequest{
			OrgId:  debtOrgID,
			Usages: []*frontierv1beta1.Usage{{Id: usageID, Source: "user-delete-check", Amount: 30, UserId: userID}},
		}))
		s.Require().NoError(err)
		balance := func() int64 {
			resp, err := s.testBench.Client.GetBillingBalance(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetBillingBalanceRequest{Id: accountID}))
			s.Require().NoError(err)
			return resp.Msg.GetBalance().GetAmount()
		}
		s.Require().Equal(int64(-30), balance())

		_, violations := requireDeleteRefused(s.T(), deleteUser(userID))
		subjectByType := map[string]string{}
		for _, v := range violations {
			subjectByType[v.GetType()] = v.GetSubject()
		}
		s.Assert().Len(violations, 2)
		s.Assert().Equal(map[string]string{
			deleter.BlockerSoleOwnerWithMembers: sharedOrgID,
			deleter.BlockerNegativeTokenBalance: accountID,
		}, subjectByType)
		s.Assert().True(userExists(userID))
		s.Assert().True(orgIsLive(aloneOrgID))
		s.Assert().True(orgIsLive(debtOrgID))
		s.Assert().Equal(int64(-30), balance())
		s.Assert().True(orgHasUser(sharedOrgID, userID))

		addMember(sharedOrgID, createUser("user-delete-check-second-owner"), s.orgOwnerRole)
		_, err = s.testBench.AdminClient.RevertBillingUsage(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.RevertBillingUsageRequest{
			OrgId:     debtOrgID,
			BillingId: accountID,
			UsageId:   usageID,
			Amount:    30,
		}))
		s.Require().NoError(err)

		s.Require().NoError(deleteUser(userID))
		s.Assert().False(userExists(userID))
		s.Assert().False(orgIsLive(aloneOrgID))
		s.Assert().True(orgIsLive(sharedOrgID))
		s.Assert().False(orgHasUser(sharedOrgID, userID))
		s.Assert().False(orgIsLive(debtOrgID))
	})

	s.Run("a disabled member keeps the only owner from leaving", func() {
		ownerID, ownerCtx := signUpUser(s.T(), s.testBench.Client, "user-delete-check-disabled-member-owner@raystack.org")
		orgID := createOrg(ownerCtx, "user-delete-check-disabled-member-org")
		memberID := createUser("user-delete-check-disabled-member")
		addMember(orgID, memberID, s.orgViewerRole)
		_, err := s.testBench.Client.DisableUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DisableUserRequest{Id: memberID}))
		s.Require().NoError(err)

		_, violations := requireDeleteRefused(s.T(), deleteUser(ownerID))
		s.Require().Len(violations, 1)
		s.Assert().Equal(deleter.BlockerSoleOwnerWithMembers, violations[0].GetType())
		s.Assert().Equal(orgID, violations[0].GetSubject())
		s.Assert().True(userExists(ownerID))
		s.Assert().True(orgIsLive(orgID))
	})

	s.Run("every org where the user is the only member is deleted with the user", func() {
		userID, userCtx := signUpUser(s.T(), s.testBench.Client, "user-delete-check-solo@raystack.org")
		enabledOrgID := createOrg(userCtx, "user-delete-check-solo")
		disabledOrgID := createOrg(userCtx, "user-delete-check-solo-disabled")
		serviceUserOrgID := createOrg(userCtx, "user-delete-check-solo-service-user")
		_, err := s.testBench.Client.DisableOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DisableOrganizationRequest{Id: disabledOrgID}))
		s.Require().NoError(err)
		_, err = s.testBench.Client.CreateServiceUser(userCtx, connect.NewRequest(&frontierv1beta1.CreateServiceUserRequest{OrgId: serviceUserOrgID}))
		s.Require().NoError(err)

		s.Require().NoError(deleteUser(userID))
		s.Assert().False(userExists(userID))
		s.Assert().False(orgIsLive(enabledOrgID))
		s.Assert().False(orgIsLive(disabledOrgID))
		s.Assert().False(orgIsLive(serviceUserOrgID))
	})

	s.Run("a member of a disabled org leaves it, and the org stays", func() {
		userID := createUser("user-delete-check-disabled-org-member")
		orgID := createOrg(ctxOrgAdminAuth, "user-delete-check-disabled-org")
		addMember(orgID, userID, s.orgViewerRole)
		_, err := s.testBench.Client.DisableOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DisableOrganizationRequest{Id: orgID}))
		s.Require().NoError(err)
		userPolicies := func() int {
			var count int
			s.Require().NoError(s.dbc.GetContext(context.Background(), &count,
				"SELECT count(*) FROM policies WHERE resource_id = $1 AND principal_id = $2 AND deleted_at IS NULL", orgID, userID))
			return count
		}
		s.Require().Equal(1, userPolicies())

		s.Require().NoError(deleteUser(userID))
		s.Assert().False(userExists(userID))
		s.Assert().True(orgIsLive(orgID))
		s.Assert().Zero(userPolicies())
	})

	s.Run("a disk in an org where the user is the only member refuses the delete, and no org is deleted until the disk is gone", func() {
		userID, userCtx := signUpUser(s.T(), s.testBench.Client, "user-delete-check-disk@raystack.org")
		emptyOrgID := createOrg(userCtx, "user-delete-check-empty")
		diskOrgID := createOrg(userCtx, "user-delete-check-disk")
		projectResp, err := s.testBench.Client.CreateProject(userCtx, connect.NewRequest(&frontierv1beta1.CreateProjectRequest{
			Body: &frontierv1beta1.ProjectRequestBody{Name: "user-delete-check-disk-project", OrgId: diskOrgID},
		}))
		s.Require().NoError(err)
		projectID := projectResp.Msg.GetProject().GetId()
		diskResp, err := s.testBench.Client.CreateProjectResource(userCtx, connect.NewRequest(&frontierv1beta1.CreateProjectResourceRequest{
			ProjectId: projectID,
			Body:      &frontierv1beta1.ResourceRequestBody{Name: "user-delete-check-disk", Namespace: computeDiskNamespace},
		}))
		s.Require().NoError(err)

		message, violations := requireDeleteRefused(s.T(), deleteUser(userID))
		s.Assert().Equal("user cannot be deleted yet: organization[user-delete-check-disk]: RESOURCES_EXIST", message)
		s.Require().Len(violations, 1)
		s.Assert().Equal(deleter.BlockerResourcesExist, violations[0].GetType())
		s.Assert().Equal(computeDiskNamespace, violations[0].GetSubject())
		s.Assert().True(userExists(userID))
		s.Assert().True(orgIsLive(emptyOrgID))
		s.Assert().True(orgIsLive(diskOrgID))

		_, err = s.testBench.Client.DeleteProjectResource(userCtx, connect.NewRequest(&frontierv1beta1.DeleteProjectResourceRequest{
			ProjectId: projectID,
			Id:        diskResp.Msg.GetResource().GetId(),
		}))
		s.Require().NoError(err)
		s.Require().NoError(deleteUser(userID))
		s.Assert().False(userExists(userID))
		s.Assert().False(orgIsLive(emptyOrgID))
		s.Assert().False(orgIsLive(diskOrgID))
	})

	s.Run("a failed step stops the delete, and the next try continues from where it stopped", func() {
		userID, userCtx := signUpUser(s.T(), s.testBench.Client, "user-delete-retry@raystack.org")
		aloneOrgID := createOrg(userCtx, "user-delete-retry-alone")
		sharedOrgID := createOrg(userCtx, "user-delete-retry-shared")
		addMember(sharedOrgID, createUser("user-delete-retry-other-owner"), s.orgOwnerRole)
		projectResp, err := s.testBench.Client.CreateProject(userCtx, connect.NewRequest(&frontierv1beta1.CreateProjectRequest{
			Body: &frontierv1beta1.ProjectRequestBody{Name: "user-delete-retry-project", OrgId: aloneOrgID},
		}))
		s.Require().NoError(err)
		projectID := projectResp.Msg.GetProject().GetId()
		projectPolicies := func() int {
			var count int
			s.Require().NoError(s.dbc.GetContext(context.Background(), &count,
				"SELECT count(*) FROM policies WHERE resource_id = $1 AND deleted_at IS NULL", projectID))
			return count
		}
		s.Require().Equal(1, projectPolicies())

		exec := func(query string) {
			_, err := s.dbc.ExecContext(context.Background(), query)
			s.Require().NoError(err)
		}
		exec(`
CREATE OR REPLACE FUNCTION e2e_fail_user_delete_retry_project() RETURNS TRIGGER AS $$
BEGIN
    IF OLD.name = 'user-delete-retry-project' THEN
        RAISE EXCEPTION 'e2e injected project delete failure';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE OR REPLACE FUNCTION e2e_fail_user_delete_retry_leave() RETURNS TRIGGER AS $$
BEGIN
    IF OLD.principal_id = (SELECT id FROM users WHERE email = 'user-delete-retry@raystack.org')
        AND OLD.resource_id = (SELECT id FROM organizations WHERE name = 'user-delete-retry-shared') THEN
        RAISE EXCEPTION 'e2e injected policy delete failure';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE OR REPLACE FUNCTION e2e_fail_user_delete_retry_user() RETURNS TRIGGER AS $$
BEGIN
    IF OLD.email = 'user-delete-retry@raystack.org' THEN
        RAISE EXCEPTION 'e2e injected user delete failure';
    END IF;
    IF TG_OP = 'DELETE' THEN
        RETURN OLD;
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;`)
		defer func() {
			_, err := s.dbc.ExecContext(context.Background(), `
DROP TRIGGER IF EXISTS trg_e2e_fail_user_delete_retry ON projects;
DROP TRIGGER IF EXISTS trg_e2e_fail_user_delete_retry ON policies;
DROP TRIGGER IF EXISTS trg_e2e_fail_user_delete_retry ON users;
DROP FUNCTION IF EXISTS e2e_fail_user_delete_retry_project();
DROP FUNCTION IF EXISTS e2e_fail_user_delete_retry_leave();
DROP FUNCTION IF EXISTS e2e_fail_user_delete_retry_user();`)
			s.Assert().NoError(err)
		}()
		requireFailedDelete := func() {
			s.Require().Equal(connect.CodeInternal, connect.CodeOf(deleteUser(userID)))
		}

		exec(`CREATE TRIGGER trg_e2e_fail_user_delete_retry BEFORE UPDATE OF deleted_at ON projects
    FOR EACH ROW EXECUTE FUNCTION e2e_fail_user_delete_retry_project();`)
		requireFailedDelete()
		s.Assert().True(userExists(userID))
		s.Assert().True(orgIsLive(aloneOrgID))
		var liveProjects int
		s.Require().NoError(s.dbc.GetContext(context.Background(), &liveProjects,
			"SELECT count(*) FROM projects WHERE id = $1 AND deleted_at IS NULL", projectID))
		s.Assert().Equal(1, liveProjects)
		s.Assert().Zero(projectPolicies())
		s.Assert().True(orgHasUser(sharedOrgID, userID))

		exec(`DROP TRIGGER trg_e2e_fail_user_delete_retry ON projects;
CREATE TRIGGER trg_e2e_fail_user_delete_retry BEFORE UPDATE OF deleted_at ON policies
    FOR EACH ROW EXECUTE FUNCTION e2e_fail_user_delete_retry_leave();`)
		requireFailedDelete()
		s.Assert().True(userExists(userID))
		s.Assert().False(orgIsLive(aloneOrgID))
		s.Assert().True(orgHasUser(sharedOrgID, userID))
		_, err = s.testBench.Client.GetCurrentUser(userCtx, connect.NewRequest(&frontierv1beta1.GetCurrentUserRequest{}))
		s.Assert().NoError(err)

		exec(`DROP TRIGGER trg_e2e_fail_user_delete_retry ON policies;
CREATE TRIGGER trg_e2e_fail_user_delete_retry BEFORE DELETE OR UPDATE OF deleted_at ON users
    FOR EACH ROW EXECUTE FUNCTION e2e_fail_user_delete_retry_user();`)
		requireFailedDelete()
		s.Assert().True(userExists(userID))
		s.Assert().False(orgHasUser(sharedOrgID, userID))
		s.Assert().Empty(livePoliciesMatching(s.T(), ctxOrgAdminAuth, s.testBench.Client, &frontierv1beta1.ListPoliciesRequest{UserId: userID}))
		_, err = s.testBench.Client.GetCurrentUser(userCtx, connect.NewRequest(&frontierv1beta1.GetCurrentUserRequest{}))
		s.Assert().Equal(connect.CodeUnauthenticated, connect.CodeOf(err))

		exec(`DROP TRIGGER trg_e2e_fail_user_delete_retry ON users;`)
		s.Require().NoError(deleteUser(userID))
		s.Assert().False(userExists(userID))
		s.Assert().True(orgIsLive(sharedOrgID))
	})
}

func (s *APIRegressionTestSuite) TestDeleteCurrentUser() {
	ctxOrgAdminAuth := testbench.ContextWithAuth(context.Background(), s.adminCookie)

	createOrg := func(ctx context.Context, name string) string {
		resp, err := s.testBench.Client.CreateOrganization(ctx, connect.NewRequest(&frontierv1beta1.CreateOrganizationRequest{
			Body: &frontierv1beta1.OrganizationRequestBody{Title: name, Name: name},
		}))
		s.Require().NoError(err)
		return resp.Msg.GetOrganization().GetId()
	}
	createProject := func(ctx context.Context, orgID, name string) string {
		resp, err := s.testBench.Client.CreateProject(ctx, connect.NewRequest(&frontierv1beta1.CreateProjectRequest{
			Body: &frontierv1beta1.ProjectRequestBody{Name: name, OrgId: orgID},
		}))
		s.Require().NoError(err)
		return resp.Msg.GetProject().GetId()
	}
	addMember := func(orgID, userID, roleID string) {
		resp, err := s.testBench.AdminClient.AddOrganizationMembers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.AddOrganizationMembersRequest{
			OrgId:   orgID,
			Members: []*frontierv1beta1.OrgMemberEntry{{UserId: userID, RoleId: roleID}},
		}))
		requireAddOrgMembersSuccess(s.T(), resp, err)
	}
	canGet := func(subject, resource string) bool {
		resp, err := s.testBench.AdminClient.CheckFederatedResourcePermission(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CheckFederatedResourcePermissionRequest{
			Resource:   resource,
			Permission: schema.GetPermission,
			Subject:    subject,
		}))
		s.Require().NoError(err)
		return resp.Msg.GetStatus()
	}
	orgIsLive := func(id string) bool {
		var count int
		s.Require().NoError(s.dbc.GetContext(context.Background(), &count,
			"SELECT count(*) FROM organizations WHERE id = $1 AND deleted_at IS NULL", id))
		return count == 1
	}
	listedInOrgUsers := func(orgID, userID string) (bool, bool) {
		resp, err := s.testBench.Client.ListOrganizationUsers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListOrganizationUsersRequest{Id: orgID}))
		s.Require().NoError(err)
		inUsers := slices.ContainsFunc(resp.Msg.GetUsers(), func(u *frontierv1beta1.User) bool { return u.GetId() == userID })
		inRolePairs := slices.ContainsFunc(resp.Msg.GetRolePairs(), func(p *frontierv1beta1.ListOrganizationUsersResponse_RolePair) bool {
			return p.GetUserId() == userID
		})
		return inUsers, inRolePairs
	}

	userID, userCtx := signUpUser(s.T(), s.testBench.Client, "delete-current-user@raystack.org")
	userSubject := schema.JoinNamespaceAndResourceID(schema.UserPrincipal, userID)
	otherResp, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{
		Body: &frontierv1beta1.UserRequestBody{Email: "delete-current-user-other@raystack.org", Name: "delete-current-user-other"},
	}))
	s.Require().NoError(err)
	otherID := otherResp.Msg.GetUser().GetId()

	aloneOrgID := createOrg(userCtx, "delete-current-user-alone")
	aloneProjectID := createProject(userCtx, aloneOrgID, "delete-current-user-alone-project")
	sharedOrgID := createOrg(userCtx, "delete-current-user-shared")
	sharedProjectID := createProject(userCtx, sharedOrgID, "delete-current-user-shared-project")
	addMember(sharedOrgID, otherID, s.orgViewerRole)
	memberOrgID := createOrg(ctxOrgAdminAuth, "delete-current-user-member")
	memberProjectID := createProject(ctxOrgAdminAuth, memberOrgID, "delete-current-user-member-project")
	addMember(memberOrgID, userID, s.orgViewerRole)
	_, err = s.testBench.Client.CreatePolicy(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreatePolicyRequest{
		Body: &frontierv1beta1.PolicyRequestBody{
			RoleId:    schema.RoleProjectViewer,
			Resource:  schema.JoinNamespaceAndResourceID(schema.ProjectNamespace, memberProjectID),
			Principal: userSubject,
		},
	}))
	s.Require().NoError(err)

	resources := []struct{ name, resource string }{
		{"the org that goes with the user", schema.JoinNamespaceAndResourceID(schema.OrganizationNamespace, aloneOrgID)},
		{"a project in the org that goes with the user", schema.JoinNamespaceAndResourceID(schema.ProjectNamespace, aloneProjectID)},
		{"the org it owns with another member", schema.JoinNamespaceAndResourceID(schema.OrganizationNamespace, sharedOrgID)},
		{"a project in the org it owns with another member", schema.JoinNamespaceAndResourceID(schema.ProjectNamespace, sharedProjectID)},
		{"the org it is a member of", schema.JoinNamespaceAndResourceID(schema.OrganizationNamespace, memberOrgID)},
		{"a project it was given in that org", schema.JoinNamespaceAndResourceID(schema.ProjectNamespace, memberProjectID)},
	}
	for _, r := range resources {
		s.Require().Truef(canGet(userSubject, r.resource), "access to %s before the delete", r.name)
	}
	for _, orgID := range []string{sharedOrgID, memberOrgID} {
		inUsers, inRolePairs := listedInOrgUsers(orgID, userID)
		s.Require().Truef(inUsers && inRolePairs, "listed in the users and role pairs of org %s before the delete", orgID)
	}

	s.Run("the check lists the org that goes with the user and the orgs it leaves, and the only owner blocks the delete", func() {
		resp, err := s.testBench.Client.CheckCurrentUserDelete(userCtx, connect.NewRequest(&frontierv1beta1.CheckCurrentUserDeleteRequest{}))
		s.Require().NoError(err)
		s.Assert().False(resp.Msg.GetCanDelete())
		s.Assert().Empty(resp.Msg.GetBlockers())
		s.Assert().Zero(resp.Msg.GetPatCount())

		s.Require().Len(resp.Msg.GetOrganizationsToDelete(), 1)
		toDelete := resp.Msg.GetOrganizationsToDelete()[0]
		s.Assert().Equal(aloneOrgID, toDelete.GetId())
		s.Assert().Equal("delete-current-user-alone", toDelete.GetName())
		s.Assert().Equal("delete-current-user-alone", toDelete.GetTitle())
		s.Assert().True(toDelete.GetCanDelete())

		toLeave := map[string]*frontierv1beta1.CheckCurrentUserDeleteResponse_OrganizationToLeave{}
		for _, o := range resp.Msg.GetOrganizationsToLeave() {
			toLeave[o.GetId()] = o
		}
		s.Require().Len(toLeave, 2)
		s.Assert().Equal("Owner", toLeave[sharedOrgID].GetRole())
		s.Require().Len(toLeave[sharedOrgID].GetBlockers(), 1)
		s.Assert().Equal(deleter.BlockerSoleOwnerWithMembers, toLeave[sharedOrgID].GetBlockers()[0].GetType())
		s.Assert().Equal(sharedOrgID, toLeave[sharedOrgID].GetBlockers()[0].GetSubject())
		s.Assert().Equal("Member", toLeave[memberOrgID].GetRole())
		s.Assert().Empty(toLeave[memberOrgID].GetBlockers())
	})

	s.Run("a blocked delete fails with the blocker and changes nothing", func() {
		_, err := s.testBench.Client.DeleteCurrentUser(userCtx, connect.NewRequest(&frontierv1beta1.DeleteCurrentUserRequest{}))
		message, violations := requireDeleteRefused(s.T(), err)
		s.Assert().True(strings.HasPrefix(message, "user cannot be deleted yet"), message)
		s.Require().Len(violations, 1)
		s.Assert().Equal(deleter.BlockerSoleOwnerWithMembers, violations[0].GetType())
		s.Assert().Equal(sharedOrgID, violations[0].GetSubject())

		_, err = s.testBench.Client.GetCurrentUser(userCtx, connect.NewRequest(&frontierv1beta1.GetCurrentUserRequest{}))
		s.Require().NoError(err)
		s.Assert().True(orgIsLive(aloneOrgID))
		for _, r := range resources {
			s.Assert().Truef(canGet(userSubject, r.resource), "access to %s", r.name)
		}
	})

	s.Run("making the other member an owner clears the blocker", func() {
		_, err := s.testBench.Client.SetOrganizationMemberRole(userCtx, connect.NewRequest(&frontierv1beta1.SetOrganizationMemberRoleRequest{
			OrgId:  sharedOrgID,
			UserId: otherID,
			RoleId: s.orgOwnerRole,
		}))
		s.Require().NoError(err)

		resp, err := s.testBench.Client.CheckCurrentUserDelete(userCtx, connect.NewRequest(&frontierv1beta1.CheckCurrentUserDeleteRequest{}))
		s.Require().NoError(err)
		s.Assert().True(resp.Msg.GetCanDelete())
	})

	s.Run("the delete goes through and clears the session cookie", func() {
		resp, err := s.testBench.Client.DeleteCurrentUser(userCtx, connect.NewRequest(&frontierv1beta1.DeleteCurrentUserRequest{}))
		s.Require().NoError(err)
		setCookie := resp.Header().Get("Set-Cookie")
		s.Assert().True(strings.HasPrefix(setCookie, consts.SessionRequestKey+"=;"), setCookie)
		s.Assert().Contains(setCookie, "Max-Age=0")
	})

	s.Run("the old session cookie is rejected as unauthenticated", func() {
		_, err := s.testBench.Client.GetCurrentUser(userCtx, connect.NewRequest(&frontierv1beta1.GetCurrentUserRequest{}))
		s.Require().Error(err)
		s.Assert().Equal(connect.CodeUnauthenticated, connect.CodeOf(err))
	})

	s.Run("the deleted user has no access left in any org or project it belonged to", func() {
		for _, r := range resources {
			s.Assert().Falsef(canGet(userSubject, r.resource), "access to %s", r.name)
		}
	})

	s.Run("no live policy names the deleted user", func() {
		s.Assert().Empty(livePoliciesMatching(s.T(), ctxOrgAdminAuth, s.testBench.Client, &frontierv1beta1.ListPoliciesRequest{UserId: userID}))
		var count int
		s.Require().NoError(s.dbc.GetContext(context.Background(), &count,
			"SELECT count(*) FROM policies WHERE principal_id = $1 AND deleted_at IS NULL", userID))
		s.Assert().Zero(count)
	})

	s.Run("org users names the deleted user in neither users nor role pairs", func() {
		for _, orgID := range []string{sharedOrgID, memberOrgID} {
			inUsers, inRolePairs := listedInOrgUsers(orgID, userID)
			s.Assert().Falsef(inUsers, "listed in the users of org %s", orgID)
			s.Assert().Falsef(inRolePairs, "listed in the role pairs of org %s", orgID)
		}
	})

	s.Run("the org that went with the user is deleted, and the orgs it left stay", func() {
		s.Assert().False(orgIsLive(aloneOrgID))
		s.Assert().True(orgIsLive(sharedOrgID))
		s.Assert().True(orgIsLive(memberOrgID))
		_, err := s.testBench.Client.GetUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetUserRequest{Id: userID}))
		s.Assert().Equal(connect.CodeNotFound, connect.CodeOf(err))
	})

	s.Run("the delete writes one app.user.deleted log and one user.deleted record", func() {
		var logs, records int
		s.Require().NoError(s.dbc.GetContext(context.Background(), &logs,
			"SELECT count(*) FROM auditlogs WHERE action = $1 AND org_id = $2 AND target->>'ID' = $3",
			"app.user.deleted", schema.PlatformOrgID.String(), userID))
		s.Require().NoError(s.dbc.GetContext(context.Background(), &records,
			"SELECT count(*) FROM audit_records WHERE event = $1 AND target_id = $2", "user.deleted", userID))
		s.Assert().Equal(1, logs)
		s.Assert().Equal(1, records)
	})

	s.Run("the same email signs up again as a new user", func() {
		newID, newCtx := signUpUser(s.T(), s.testBench.Client, "delete-current-user@raystack.org")
		s.Assert().NotEqual(userID, newID)
		_, err := s.testBench.Client.GetUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetUserRequest{Id: userID}))
		s.Assert().Equal(connect.CodeNotFound, connect.CodeOf(err))

		resp, err := s.testBench.Client.CheckCurrentUserDelete(newCtx, connect.NewRequest(&frontierv1beta1.CheckCurrentUserDeleteRequest{}))
		s.Require().NoError(err)
		s.Assert().Empty(resp.Msg.GetOrganizationsToDelete())
		s.Assert().Empty(resp.Msg.GetOrganizationsToLeave())
	})

	s.Run("a service user can neither check nor delete an account", func() {
		serviceUserResp, err := s.testBench.Client.CreateServiceUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateServiceUserRequest{OrgId: memberOrgID}))
		s.Require().NoError(err)
		credentialResp, err := s.testBench.Client.CreateServiceUserCredential(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateServiceUserCredentialRequest{
			Id:    serviceUserResp.Msg.GetServiceuser().GetId(),
			OrgId: memberOrgID,
		}))
		s.Require().NoError(err)
		secret := credentialResp.Msg.GetSecret()
		serviceUserCtx := testbench.ContextWithHeaders(context.Background(), map[string]string{
			"Authorization": "Basic " + base64.StdEncoding.EncodeToString([]byte(secret.GetId()+":"+secret.GetSecret())),
		})

		_, err = s.testBench.Client.CheckCurrentUserDelete(serviceUserCtx, connect.NewRequest(&frontierv1beta1.CheckCurrentUserDeleteRequest{}))
		s.Assert().Equal(connect.CodePermissionDenied, connect.CodeOf(err))
		_, err = s.testBench.Client.DeleteCurrentUser(serviceUserCtx, connect.NewRequest(&frontierv1beta1.DeleteCurrentUserRequest{}))
		s.Assert().Equal(connect.CodePermissionDenied, connect.CodeOf(err))
		_, err = s.testBench.Client.GetCurrentUser(serviceUserCtx, connect.NewRequest(&frontierv1beta1.GetCurrentUserRequest{}))
		s.Assert().NoError(err)
	})
}

func (s *APIRegressionTestSuite) TestRelationAPI() {
	ctxOrgAdminAuth := testbench.ContextWithAuth(context.Background(), s.adminCookie)

	s.Run("1. an owner relation cannot be created; an owner role policy grants access", func() {
		existingOrg, err := s.testBench.Client.GetOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetOrganizationRequest{
			Id: "org-relation-1",
		}))
		s.Assert().NoError(err)

		createUserResp, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{
			Body: &frontierv1beta1.UserRequestBody{
				Title: "new user 1",
				Email: "new-user-for-rel-1@raystack.org",
				Name:  "new_user_for_rel_1_raystack_io",
			},
		}))
		s.Assert().NoError(err)

		orgUsersResp, err := s.testBench.Client.ListOrganizationUsers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListOrganizationUsersRequest{
			Id: existingOrg.Msg.GetOrganization().GetId(),
		}))
		s.Assert().NoError(err)
		s.Assert().Equal(1, len(orgUsersResp.Msg.GetUsers()))

		// the org has no owner relation in the schema anymore — writing one must fail
		_, err = s.testBench.Client.CreateRelation(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateRelationRequest{Body: &frontierv1beta1.RelationRequestBody{
			Object:   schema.JoinNamespaceAndResourceID(schema.OrganizationNamespace, existingOrg.Msg.GetOrganization().GetId()),
			Subject:  schema.JoinNamespaceAndResourceID(schema.UserPrincipal, createUserResp.Msg.GetUser().GetId()),
			Relation: "owner",
		}}))
		s.Assert().Error(err)

		relUserCookie, err := testbench.AuthenticateUser(context.Background(), s.testBench.Client, createUserResp.Msg.GetUser().GetEmail())
		s.Require().NoError(err)
		ctxOrgUserAuth := testbench.ContextWithAuth(context.Background(), relUserCookie)

		// the owner role policy is what grants access
		_, err = s.testBench.Client.CreatePolicy(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreatePolicyRequest{
			Body: &frontierv1beta1.PolicyRequestBody{
				RoleId:    schema.RoleOrganizationOwner,
				Resource:  schema.JoinNamespaceAndResourceID(schema.OrganizationNamespace, existingOrg.Msg.GetOrganization().GetId()),
				Principal: schema.JoinNamespaceAndResourceID(schema.UserPrincipal, createUserResp.Msg.GetUser().GetId()),
			},
		}))
		s.Assert().NoError(err)

		checkPermission, err := s.testBench.Client.CheckResourcePermission(ctxOrgUserAuth, connect.NewRequest(&frontierv1beta1.CheckResourcePermissionRequest{
			Resource:   schema.JoinNamespaceAndResourceID(schema.OrganizationNamespace, existingOrg.Msg.GetOrganization().GetId()),
			Permission: schema.DeletePermission,
		}))
		s.Assert().NoError(err)
		s.Assert().Equal(true, checkPermission.Msg.GetStatus())
	})
	s.Run("2. a policy with the manager role should provide view & edit permission in that org", func() {
		existingOrg, err := s.testBench.Client.GetOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetOrganizationRequest{
			Id: "org-relation-2",
		}))
		s.Assert().NoError(err)

		createUserResp, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{
			Body: &frontierv1beta1.UserRequestBody{
				Title: "new user 2",
				Email: "new-user-for-rel-2@raystack.org",
				Name:  "new_user_for_rel_2_raystack_io",
			},
		}))
		s.Assert().NoError(err)

		_, err = s.testBench.Client.CreatePolicy(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreatePolicyRequest{
			Body: &frontierv1beta1.PolicyRequestBody{
				RoleId:    schema.RoleOrganizationManager,
				Resource:  schema.JoinNamespaceAndResourceID(schema.OrganizationNamespace, existingOrg.Msg.GetOrganization().GetId()),
				Principal: schema.JoinNamespaceAndResourceID(schema.UserPrincipal, createUserResp.Msg.GetUser().GetId()),
			},
		}))
		s.Assert().NoError(err)

		relUser2Cookie, err := testbench.AuthenticateUser(context.Background(), s.testBench.Client, createUserResp.Msg.GetUser().GetEmail())
		s.Require().NoError(err)
		ctxOrgUserAuth := testbench.ContextWithAuth(context.Background(), relUser2Cookie)
		checkViewPermResp, err := s.testBench.Client.CheckResourcePermission(ctxOrgUserAuth, connect.NewRequest(&frontierv1beta1.CheckResourcePermissionRequest{
			Resource:   schema.JoinNamespaceAndResourceID(schema.OrganizationNamespace, existingOrg.Msg.GetOrganization().GetId()),
			Permission: schema.GetPermission,
		}))
		s.Assert().NoError(err)
		s.Assert().Equal(true, checkViewPermResp.Msg.GetStatus())

		checkEditPermResp, err := s.testBench.Client.CheckResourcePermission(ctxOrgUserAuth, connect.NewRequest(&frontierv1beta1.CheckResourcePermissionRequest{
			Resource:   schema.JoinNamespaceAndResourceID(schema.OrganizationNamespace, existingOrg.Msg.GetOrganization().GetId()),
			Permission: schema.UpdatePermission,
		}))
		s.Assert().NoError(err)
		s.Assert().Equal(true, checkEditPermResp.Msg.GetStatus())
	})
	s.Run("3. deleting a policy should remove user access from that org", func() {
		existingOrg, err := s.testBench.Client.GetOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetOrganizationRequest{
			Id: "org-relation-3",
		}))
		s.Assert().NoError(err)

		createUserResp, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{
			Body: &frontierv1beta1.UserRequestBody{
				Title: "new user 3",
				Email: "new-user-for-rel-3@raystack.org",
				Name:  "new_user_for_rel_3_raystack_io",
			},
		}))
		s.Assert().NoError(err)

		createPolicyResp, err := s.testBench.Client.CreatePolicy(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreatePolicyRequest{
			Body: &frontierv1beta1.PolicyRequestBody{
				RoleId:    schema.RoleOrganizationOwner,
				Resource:  schema.JoinNamespaceAndResourceID(schema.OrganizationNamespace, existingOrg.Msg.GetOrganization().GetId()),
				Principal: schema.JoinNamespaceAndResourceID(schema.UserPrincipal, createUserResp.Msg.GetUser().GetId()),
			},
		}))
		s.Assert().NoError(err)

		relUser3Cookie, err := testbench.AuthenticateUser(context.Background(), s.testBench.Client, createUserResp.Msg.GetUser().GetEmail())
		s.Require().NoError(err)
		ctxOrgUserAuth := testbench.ContextWithAuth(context.Background(), relUser3Cookie)
		checkBeforeDeletePermission, err := s.testBench.Client.CheckResourcePermission(ctxOrgUserAuth, connect.NewRequest(&frontierv1beta1.CheckResourcePermissionRequest{
			Resource:   schema.JoinNamespaceAndResourceID(schema.OrganizationNamespace, existingOrg.Msg.GetOrganization().GetId()),
			Permission: schema.DeletePermission,
		}))
		s.Assert().NoError(err)
		s.Assert().Equal(true, checkBeforeDeletePermission.Msg.GetStatus())

		_, err = s.testBench.Client.DeletePolicy(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DeletePolicyRequest{
			Id: createPolicyResp.Msg.GetPolicy().GetId(),
		}))
		s.Assert().NoError(err)

		checkAfterDeletePermission, err := s.testBench.Client.CheckResourcePermission(ctxOrgUserAuth, connect.NewRequest(&frontierv1beta1.CheckResourcePermissionRequest{
			Resource:   schema.JoinNamespaceAndResourceID(schema.OrganizationNamespace, existingOrg.Msg.GetOrganization().GetId()),
			Permission: schema.DeletePermission,
		}))
		s.Assert().NoError(err)
		s.Assert().Equal(false, checkAfterDeletePermission.Msg.GetStatus())

		// the deleted policy cannot be deleted twice
		_, err = s.testBench.Client.DeletePolicy(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DeletePolicyRequest{
			Id: createPolicyResp.Msg.GetPolicy().GetId(),
		}))
		s.Require().Error(err)
		s.Assert().Equal(connect.CodeNotFound, connect.CodeOf(err))

		// the same grant can be made again and lands on a new policy
		recreatePolicyResp, err := s.testBench.Client.CreatePolicy(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreatePolicyRequest{
			Body: &frontierv1beta1.PolicyRequestBody{
				RoleId:    schema.RoleOrganizationOwner,
				Resource:  schema.JoinNamespaceAndResourceID(schema.OrganizationNamespace, existingOrg.Msg.GetOrganization().GetId()),
				Principal: schema.JoinNamespaceAndResourceID(schema.UserPrincipal, createUserResp.Msg.GetUser().GetId()),
			},
		}))
		s.Require().NoError(err)
		s.Assert().NotEqual(createPolicyResp.Msg.GetPolicy().GetId(), recreatePolicyResp.Msg.GetPolicy().GetId())

		checkAfterRecreatePermission, err := s.testBench.Client.CheckResourcePermission(ctxOrgUserAuth, connect.NewRequest(&frontierv1beta1.CheckResourcePermissionRequest{
			Resource:   schema.JoinNamespaceAndResourceID(schema.OrganizationNamespace, existingOrg.Msg.GetOrganization().GetId()),
			Permission: schema.DeletePermission,
		}))
		s.Assert().NoError(err)
		s.Assert().Equal(true, checkAfterRecreatePermission.Msg.GetStatus())
	})
}

func (s *APIRegressionTestSuite) TestResourceAPI() {
	ctxOrgAdminAuth := testbench.ContextWithAuth(context.Background(), s.adminCookie)

	s.Run("1. creating a resource under a project/org successfully", func() {
		createOrgResp, err := s.testBench.Client.CreateOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationRequest{
			Body: &frontierv1beta1.OrganizationRequestBody{
				Title: "org 1",
				Name:  "org-resource-1",
			},
		}))
		s.Assert().NoError(err)

		userResp, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{Body: &frontierv1beta1.UserRequestBody{
			Title: "member 1",
			Email: "user-org-1-resource-1@raystack.org",
			Name:  "user_org_1_resource_1",
		}}))
		s.Assert().NoError(err)

		// attach user to org
		addMembersResp, err := s.testBench.AdminClient.AddOrganizationMembers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.AddOrganizationMembersRequest{
			OrgId: createOrgResp.Msg.GetOrganization().GetId(),
			Members: []*frontierv1beta1.OrgMemberEntry{{
				UserId: userResp.Msg.GetUser().GetId(),
				RoleId: s.orgViewerRole,
			}},
		}))
		requireAddOrgMembersSuccess(s.T(), addMembersResp, err)

		createProjResp, err := s.testBench.Client.CreateProject(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateProjectRequest{
			Body: &frontierv1beta1.ProjectRequestBody{
				Name:  "org-1-proj-1",
				OrgId: createOrgResp.Msg.GetOrganization().GetId(),
			},
		}))
		s.Assert().NoError(err)

		createResourceResp, err := s.testBench.Client.CreateProjectResource(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateProjectResourceRequest{
			ProjectId: createProjResp.Msg.GetProject().GetId(),
			Body: &frontierv1beta1.ResourceRequestBody{
				Name:      "res-1",
				Namespace: computeOrderNamespace,
				Principal: userResp.Msg.GetUser().GetId(),
				Metadata:  &structpb.Struct{},
			},
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(createResourceResp)
		createResourceResp2, err := s.testBench.Client.CreateProjectResource(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateProjectResourceRequest{
			ProjectId: createProjResp.Msg.GetProject().GetId(),
			Body: &frontierv1beta1.ResourceRequestBody{
				Name:      "res-2",
				Namespace: computeDiskNamespace,
				Principal: userResp.Msg.GetUser().GetId(),
				Metadata:  &structpb.Struct{},
			},
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(createResourceResp2)

		listResourcesResp, err := s.testBench.Client.ListProjectResources(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListProjectResourcesRequest{
			ProjectId: createProjResp.Msg.GetProject().GetId(),
		}))
		s.Assert().NoError(err)
		s.Assert().Equal("res-1", listResourcesResp.Msg.GetResources()[0].GetName())

		// filter user by namespace
		listAllResourcesResp, err := s.testBench.AdminClient.ListResources(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListResourcesRequest{
			ProjectId: createProjResp.Msg.GetProject().GetId(),
			Namespace: computeDiskNamespace,
		}))
		s.Assert().NoError(err)
		s.Assert().Len(listAllResourcesResp.Msg.GetResources(), 1)
		s.Assert().Equal("res-2", listAllResourcesResp.Msg.GetResources()[0].GetName())
	})
	s.Run("2. permissions assigned over resources should enforce correctly", func() {
		createOrgResp, err := s.testBench.Client.CreateOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationRequest{
			Body: &frontierv1beta1.OrganizationRequestBody{
				Title: "org 2",
				Name:  "org-resource-2",
			},
		}))
		s.Assert().NoError(err)

		user1Resp, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{Body: &frontierv1beta1.UserRequestBody{
			Title: "member 1",
			Email: "user-org-2-resource-1@raystack.org",
			Name:  "user_org_2_resource_1",
		}}))
		s.Assert().NoError(err)

		user2Resp, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{Body: &frontierv1beta1.UserRequestBody{
			Title: "member 2",
			Email: "user-org-2-resource-2@raystack.org",
			Name:  "user_org_2_resource_2",
		}}))
		s.Assert().NoError(err)

		// attach users to org
		addMembersResp, err := s.testBench.AdminClient.AddOrganizationMembers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.AddOrganizationMembersRequest{
			OrgId: createOrgResp.Msg.GetOrganization().GetId(),
			Members: []*frontierv1beta1.OrgMemberEntry{
				{UserId: user1Resp.Msg.GetUser().GetId(), RoleId: s.orgViewerRole},
				{UserId: user2Resp.Msg.GetUser().GetId(), RoleId: s.orgViewerRole},
			},
		}))
		requireAddOrgMembersSuccess(s.T(), addMembersResp, err)

		createProjResp, err := s.testBench.Client.CreateProject(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateProjectRequest{
			Body: &frontierv1beta1.ProjectRequestBody{
				Name:  "org-2-proj-1",
				OrgId: createOrgResp.Msg.GetOrganization().GetId(),
			},
		}))
		s.Assert().NoError(err)

		createResource1Resp, err := s.testBench.Client.CreateProjectResource(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateProjectResourceRequest{
			ProjectId: createProjResp.Msg.GetProject().GetId(),
			Body: &frontierv1beta1.ResourceRequestBody{
				Name:      "res-1",
				Namespace: computeOrderNamespace,
			},
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(createResource1Resp)

		createResource2Resp, err := s.testBench.Client.CreateProjectResource(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateProjectResourceRequest{
			ProjectId: createProjResp.Msg.GetProject().GetId(),
			Body: &frontierv1beta1.ResourceRequestBody{
				Name:      "res-2",
				Namespace: computeOrderNamespace,
			},
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(createResource2Resp)

		// assign user 1 resource manager and user 2 viewer
		_, err = s.testBench.Client.CreatePolicy(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreatePolicyRequest{
			Body: &frontierv1beta1.PolicyRequestBody{
				RoleId:    computeManagerRoleName,
				Resource:  schema.JoinNamespaceAndResourceID(computeOrderNamespace, createResource1Resp.Msg.GetResource().GetId()),
				Principal: schema.JoinNamespaceAndResourceID(schema.UserPrincipal, user1Resp.Msg.GetUser().GetId()),
			},
		}))
		s.Assert().NoError(err)
		_, err = s.testBench.Client.CreatePolicy(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreatePolicyRequest{
			Body: &frontierv1beta1.PolicyRequestBody{
				RoleId:    computeViewerRoleName,
				Resource:  schema.JoinNamespaceAndResourceID(computeOrderNamespace, createResource1Resp.Msg.GetResource().GetId()),
				Principal: schema.JoinNamespaceAndResourceID(schema.UserPrincipal, user2Resp.Msg.GetUser().GetId()),
			},
		}))
		s.Assert().NoError(err)

		// user 1 should have access to delete resource 1
		deletePermResp, err := s.testBench.AdminClient.CheckFederatedResourcePermission(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CheckFederatedResourcePermissionRequest{
			Resource:   schema.JoinNamespaceAndResourceID(computeOrderNamespace, createResource1Resp.Msg.GetResource().GetId()),
			Permission: schema.DeletePermission,
			Subject:    schema.JoinNamespaceAndResourceID(schema.UserPrincipal, user1Resp.Msg.GetUser().GetId()),
		}))
		s.Assert().NoError(err)
		s.Assert().True(deletePermResp.Msg.GetStatus())

		// user 2 shouldn't have access to delete resource 1
		deletePermResp, err = s.testBench.AdminClient.CheckFederatedResourcePermission(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CheckFederatedResourcePermissionRequest{
			Resource:   schema.JoinNamespaceAndResourceID(computeOrderNamespace, createResource1Resp.Msg.GetResource().GetId()),
			Permission: schema.DeletePermission,
			Subject:    schema.JoinNamespaceAndResourceID(schema.UserPrincipal, user2Resp.Msg.GetUser().GetId()),
		}))
		s.Assert().NoError(err)
		s.Assert().False(deletePermResp.Msg.GetStatus())

		// none of the users should have access to delete resource 2
		deletePermResp, err = s.testBench.AdminClient.CheckFederatedResourcePermission(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CheckFederatedResourcePermissionRequest{
			Resource:   schema.JoinNamespaceAndResourceID(computeOrderNamespace, createResource2Resp.Msg.GetResource().GetId()),
			Permission: schema.DeletePermission,
			Subject:    schema.JoinNamespaceAndResourceID(schema.UserPrincipal, user1Resp.Msg.GetUser().GetId()),
		}))
		s.Assert().NoError(err)
		s.Assert().False(deletePermResp.Msg.GetStatus())
		deletePermResp, err = s.testBench.AdminClient.CheckFederatedResourcePermission(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CheckFederatedResourcePermissionRequest{
			Resource:   schema.JoinNamespaceAndResourceID(computeOrderNamespace, createResource2Resp.Msg.GetResource().GetId()),
			Permission: schema.DeletePermission,
			Subject:    schema.JoinNamespaceAndResourceID(schema.UserPrincipal, user1Resp.Msg.GetUser().GetId()),
		}))
		s.Assert().NoError(err)
		s.Assert().False(deletePermResp.Msg.GetStatus())

		// same thing should happen if the role is assigned at project level
		_, err = s.testBench.Client.CreatePolicy(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreatePolicyRequest{
			Body: &frontierv1beta1.PolicyRequestBody{
				RoleId:    computeManagerRoleName,
				Resource:  schema.JoinNamespaceAndResourceID(schema.ProjectNamespace, createProjResp.Msg.GetProject().GetId()),
				Principal: schema.JoinNamespaceAndResourceID(schema.UserPrincipal, user1Resp.Msg.GetUser().GetId()),
			},
		}))
		s.Assert().NoError(err)
		_, err = s.testBench.Client.CreatePolicy(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreatePolicyRequest{
			Body: &frontierv1beta1.PolicyRequestBody{
				RoleId:    computeViewerRoleName,
				Resource:  schema.JoinNamespaceAndResourceID(schema.ProjectNamespace, createProjResp.Msg.GetProject().GetId()),
				Principal: schema.JoinNamespaceAndResourceID(schema.UserPrincipal, user2Resp.Msg.GetUser().GetId()),
			},
		}))
		s.Assert().NoError(err)

		// user 1 should have access to delete resource 2
		deletePermResp, err = s.testBench.AdminClient.CheckFederatedResourcePermission(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CheckFederatedResourcePermissionRequest{
			Resource:   schema.JoinNamespaceAndResourceID(computeOrderNamespace, createResource2Resp.Msg.GetResource().GetId()),
			Permission: schema.DeletePermission,
			Subject:    schema.JoinNamespaceAndResourceID(schema.UserPrincipal, user1Resp.Msg.GetUser().GetId()),
		}))
		s.Assert().NoError(err)
		s.Assert().True(deletePermResp.Msg.GetStatus())

		// user 2 shouldn't have access to delete resource 2
		deletePermResp, err = s.testBench.AdminClient.CheckFederatedResourcePermission(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CheckFederatedResourcePermissionRequest{
			Resource:   schema.JoinNamespaceAndResourceID(computeOrderNamespace, createResource2Resp.Msg.GetResource().GetId()),
			Permission: schema.DeletePermission,
			Subject:    schema.JoinNamespaceAndResourceID(schema.UserPrincipal, user2Resp.Msg.GetUser().GetId()),
		}))
		s.Assert().NoError(err)
		s.Assert().False(deletePermResp.Msg.GetStatus())
	})
	s.Run("3. run time permissions and roles assigned over resources should enforce correctly", func() {
		// create org
		createOrgResp, err := s.testBench.Client.CreateOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationRequest{
			Body: &frontierv1beta1.OrganizationRequestBody{
				Title: "org 3",
				Name:  "org-resource-3",
			},
		}))
		s.Assert().NoError(err)

		// create users
		user1Resp, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{Body: &frontierv1beta1.UserRequestBody{
			Title: "member 1",
			Email: "user-org-3-resource-1@raystack.org",
			Name:  "user_org_3_resource_1",
		}}))
		s.Assert().NoError(err)
		user2Resp, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{Body: &frontierv1beta1.UserRequestBody{
			Title: "member 2",
			Email: "user-org-3-resource-2@raystack.org",
			Name:  "user_org_3_resource_2",
		}}))
		s.Assert().NoError(err)

		// create a project within org
		createProjResp, err := s.testBench.Client.CreateProject(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateProjectRequest{
			Body: &frontierv1beta1.ProjectRequestBody{
				Name:  "org-3-proj-1",
				OrgId: createOrgResp.Msg.GetOrganization().GetId(),
			},
		}))
		s.Assert().NoError(err)

		// create permission for a resource type
		resourceNamespace := "compute/network"
		createdPermissions, err := s.testBench.AdminClient.CreatePermission(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreatePermissionRequest{
			Bodies: []*frontierv1beta1.PermissionRequestBody{
				{
					Key: "compute.network.create",
				},
				{
					Key: "compute.network.delete",
				},
			},
		}))
		s.Assert().NoError(err)
		s.Assert().Len(createdPermissions.Msg.GetPermissions(), 2)

		// create a role at project level without resource access
		projectViewerRoleResp, err := s.testBench.AdminClient.CreateRole(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateRoleRequest{
			Body: &frontierv1beta1.RoleRequestBody{
				Name: "project_viewer_custom",
				Permissions: []string{
					"app_project_get",
					"app_project_resourcelist",
				},
			},
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(projectViewerRoleResp)

		// create a role at project level with resource create access
		projectManagerRoleResp, err := s.testBench.AdminClient.CreateRole(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateRoleRequest{
			Body: &frontierv1beta1.RoleRequestBody{
				Name: "project_manager_custom",
				Permissions: []string{
					"app_project_get",
					"app_project_resourcelist",
					"compute.network.create",
				},
			},
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(projectManagerRoleResp)

		// create a role at project level with resource delete access
		projectOwnerRoleResp, err := s.testBench.AdminClient.CreateRole(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateRoleRequest{
			Body: &frontierv1beta1.RoleRequestBody{
				Name: "project_owner_custom",
				Permissions: []string{
					"app_project_get",
					"app_project_resourcelist",
					"compute.network.create",
					"compute.network.delete",
				},
			},
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(projectOwnerRoleResp)

		// create a resource under the project
		createResource1Resp, err := s.testBench.Client.CreateProjectResource(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateProjectResourceRequest{
			ProjectId: createProjResp.Msg.GetProject().GetId(),
			Body: &frontierv1beta1.ResourceRequestBody{
				Name:      "res-1",
				Namespace: resourceNamespace,
			},
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(createResource1Resp)

		// assign project viewer role to user
		_, err = s.testBench.Client.CreatePolicy(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreatePolicyRequest{
			Body: &frontierv1beta1.PolicyRequestBody{
				RoleId:    projectViewerRoleResp.Msg.GetRole().GetId(),
				Resource:  schema.JoinNamespaceAndResourceID(schema.ProjectNamespace, createProjResp.Msg.GetProject().GetId()),
				Principal: schema.JoinNamespaceAndResourceID(schema.UserPrincipal, user1Resp.Msg.GetUser().GetId()),
			},
		}))
		s.Assert().NoError(err)

		// by default no user should have access to it
		checkCreatePermResp, err := s.testBench.AdminClient.CheckFederatedResourcePermission(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CheckFederatedResourcePermissionRequest{
			Resource:   schema.JoinNamespaceAndResourceID(resourceNamespace, createResource1Resp.Msg.GetResource().GetId()),
			Permission: "compute.network.create",
			Subject:    schema.JoinNamespaceAndResourceID(schema.UserPrincipal, user1Resp.Msg.GetUser().GetId()),
		}))
		s.Assert().NoError(err)
		s.Assert().False(checkCreatePermResp.Msg.GetStatus())
		checkCreatePermOnProjectResp, err := s.testBench.AdminClient.CheckFederatedResourcePermission(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CheckFederatedResourcePermissionRequest{
			Resource:   schema.JoinNamespaceAndResourceID(schema.ProjectNamespace, createProjResp.Msg.GetProject().GetId()),
			Permission: "compute.network.create",
			Subject:    schema.JoinNamespaceAndResourceID(schema.UserPrincipal, user1Resp.Msg.GetUser().GetId()),
		}))
		s.Assert().NoError(err)
		s.Assert().False(checkCreatePermOnProjectResp.Msg.GetStatus())

		// assign project manager to the user
		_, err = s.testBench.Client.CreatePolicy(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreatePolicyRequest{
			Body: &frontierv1beta1.PolicyRequestBody{
				RoleId:    projectManagerRoleResp.Msg.GetRole().GetId(),
				Resource:  schema.JoinNamespaceAndResourceID(schema.ProjectNamespace, createProjResp.Msg.GetProject().GetId()),
				Principal: schema.JoinNamespaceAndResourceID(schema.UserPrincipal, user1Resp.Msg.GetUser().GetId()),
			},
		}))
		s.Assert().NoError(err)

		// user now should have access to create but not delete
		checkCreatePermResp, err = s.testBench.AdminClient.CheckFederatedResourcePermission(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CheckFederatedResourcePermissionRequest{
			Resource:   schema.JoinNamespaceAndResourceID(schema.ProjectNamespace, createProjResp.Msg.GetProject().GetId()),
			Permission: "compute.network.create",
			Subject:    schema.JoinNamespaceAndResourceID(schema.UserPrincipal, user1Resp.Msg.GetUser().GetId()),
		}))
		s.Assert().NoError(err)
		s.Assert().True(checkCreatePermResp.Msg.GetStatus())
		checkDeletePermResp, err := s.testBench.AdminClient.CheckFederatedResourcePermission(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CheckFederatedResourcePermissionRequest{
			Resource:   schema.JoinNamespaceAndResourceID(resourceNamespace, createResource1Resp.Msg.GetResource().GetId()),
			Permission: "compute.network.delete",
			Subject:    schema.JoinNamespaceAndResourceID(schema.UserPrincipal, user1Resp.Msg.GetUser().GetId()),
		}))
		s.Assert().NoError(err)
		s.Assert().False(checkDeletePermResp.Msg.GetStatus())

		// make user project owner
		_, err = s.testBench.Client.CreatePolicy(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreatePolicyRequest{
			Body: &frontierv1beta1.PolicyRequestBody{
				RoleId:    projectOwnerRoleResp.Msg.GetRole().GetId(),
				Resource:  schema.JoinNamespaceAndResourceID(schema.ProjectNamespace, createProjResp.Msg.GetProject().GetId()),
				Principal: schema.JoinNamespaceAndResourceID(schema.UserPrincipal, user1Resp.Msg.GetUser().GetId()),
			},
		}))
		s.Assert().NoError(err)

		// should have access to delete as well
		checkDeletePermResp, err = s.testBench.AdminClient.CheckFederatedResourcePermission(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CheckFederatedResourcePermissionRequest{
			Resource:   schema.JoinNamespaceAndResourceID(resourceNamespace, createResource1Resp.Msg.GetResource().GetId()),
			Permission: "compute.network.delete",
			Subject:    schema.JoinNamespaceAndResourceID(schema.UserPrincipal, user1Resp.Msg.GetUser().GetId()),
		}))
		s.Assert().NoError(err)
		s.Assert().True(checkDeletePermResp.Msg.GetStatus())

		// any other user shouldn't have access to it
		checkCreatePermResp, err = s.testBench.AdminClient.CheckFederatedResourcePermission(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CheckFederatedResourcePermissionRequest{
			Resource:   schema.JoinNamespaceAndResourceID(resourceNamespace, createResource1Resp.Msg.GetResource().GetId()),
			Permission: "compute.network.create",
			Subject:    schema.JoinNamespaceAndResourceID(schema.UserPrincipal, user2Resp.Msg.GetUser().GetId()),
		}))
		s.Assert().NoError(err)
		s.Assert().False(checkCreatePermResp.Msg.GetStatus())

		// remove permissions from owner role
		projectOwnerUpdatedRoleResp, err := s.testBench.AdminClient.UpdateRole(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.UpdateRoleRequest{
			Id: projectOwnerRoleResp.Msg.GetRole().GetId(),
			Body: &frontierv1beta1.RoleRequestBody{
				Name: projectOwnerRoleResp.Msg.GetRole().GetName(),
				Permissions: []string{
					"app_project_get",
					"app_project_resourcelist",
				},
				Metadata: projectOwnerRoleResp.Msg.GetRole().GetMetadata(),
				Title:    projectOwnerRoleResp.Msg.GetRole().GetTitle(),
				Scopes:   projectOwnerRoleResp.Msg.GetRole().GetScopes(),
			},
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(projectOwnerUpdatedRoleResp)

		// user should not have access to delete anymore
		checkDeletePermResp, err = s.testBench.AdminClient.CheckFederatedResourcePermission(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CheckFederatedResourcePermissionRequest{
			Resource:   schema.JoinNamespaceAndResourceID(resourceNamespace, createResource1Resp.Msg.GetResource().GetId()),
			Permission: "compute.network.delete",
			Subject:    schema.JoinNamespaceAndResourceID(schema.UserPrincipal, user1Resp.Msg.GetUser().GetId()),
		}))
		s.Assert().NoError(err)
		s.Assert().False(checkDeletePermResp.Msg.GetStatus())

		// assigning updated owner role to user 2 should not give access to delete
		_, err = s.testBench.Client.CreatePolicy(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreatePolicyRequest{
			Body: &frontierv1beta1.PolicyRequestBody{
				RoleId:    projectOwnerUpdatedRoleResp.Msg.GetRole().GetId(),
				Resource:  schema.JoinNamespaceAndResourceID(schema.ProjectNamespace, createProjResp.Msg.GetProject().GetId()),
				Principal: schema.JoinNamespaceAndResourceID(schema.UserPrincipal, user2Resp.Msg.GetUser().GetId()),
			},
		}))
		s.Assert().NoError(err)

		checkCreatePermResp, err = s.testBench.AdminClient.CheckFederatedResourcePermission(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CheckFederatedResourcePermissionRequest{
			Resource:   schema.JoinNamespaceAndResourceID(resourceNamespace, createResource1Resp.Msg.GetResource().GetId()),
			Permission: "compute.network.create",
			Subject:    schema.JoinNamespaceAndResourceID(schema.UserPrincipal, user2Resp.Msg.GetUser().GetId()),
		}))
		s.Assert().NoError(err)
		s.Assert().False(checkCreatePermResp.Msg.GetStatus())

		// if a user is owner of an org doesn't mean it will get access to other resources
		user2AuthCookie, err := testbench.AuthenticateUser(context.Background(), s.testBench.Client, user2Resp.Msg.GetUser().GetEmail())
		s.Require().NoError(err)
		ctxOrgUser2Auth := testbench.ContextWithAuth(context.Background(), user2AuthCookie)
		createUser2OrgResp, err := s.testBench.Client.CreateOrganization(ctxOrgUser2Auth, connect.NewRequest(&frontierv1beta1.CreateOrganizationRequest{
			Body: &frontierv1beta1.OrganizationRequestBody{
				Title: "org 3",
				Name:  "org-user-2-resource-3",
			},
		}))
		s.Assert().NoError(err)
		s.Assert().NotEmpty(createUser2OrgResp.Msg.GetOrganization())

		// should not have access to create
		checkCreatePermResp, err = s.testBench.AdminClient.CheckFederatedResourcePermission(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CheckFederatedResourcePermissionRequest{
			Resource:   schema.JoinNamespaceAndResourceID(resourceNamespace, createResource1Resp.Msg.GetResource().GetId()),
			Permission: "compute.network.create",
			Subject:    schema.JoinNamespaceAndResourceID(schema.UserPrincipal, user2Resp.Msg.GetUser().GetId()),
		}))
		s.Assert().NoError(err)
		s.Assert().False(checkCreatePermResp.Msg.GetStatus())
	})
	s.Run("4. deleting a resource hides it and frees its urn", func() {
		createOrgResp, err := s.testBench.Client.CreateOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationRequest{
			Body: &frontierv1beta1.OrganizationRequestBody{
				Title: "org 4",
				Name:  "org-resource-4",
			},
		}))
		s.Require().NoError(err)

		createProjResp, err := s.testBench.Client.CreateProject(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateProjectRequest{
			Body: &frontierv1beta1.ProjectRequestBody{
				Name:  "org-4-proj-1",
				OrgId: createOrgResp.Msg.GetOrganization().GetId(),
			},
		}))
		s.Require().NoError(err)
		projectID := createProjResp.Msg.GetProject().GetId()

		createResourceResp, err := s.testBench.Client.CreateProjectResource(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateProjectResourceRequest{
			ProjectId: projectID,
			Body: &frontierv1beta1.ResourceRequestBody{
				Name:      "res-1",
				Namespace: computeOrderNamespace,
			},
		}))
		s.Require().NoError(err)
		resourceID := createResourceResp.Msg.GetResource().GetId()

		userResp, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{Body: &frontierv1beta1.UserRequestBody{
			Title: "user_proj_resource_4", Email: "user-proj-resource-4@raystack.org", Name: "user_proj_resource_4",
		}}))
		s.Require().NoError(err)
		userID := userResp.Msg.GetUser().GetId()
		createPolicyResp, err := s.testBench.Client.CreatePolicy(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreatePolicyRequest{
			Body: &frontierv1beta1.PolicyRequestBody{
				RoleId:    computeManagerRoleName,
				Resource:  schema.JoinNamespaceAndResourceID(computeOrderNamespace, resourceID),
				Principal: schema.JoinNamespaceAndResourceID(schema.UserPrincipal, userID),
			},
		}))
		s.Require().NoError(err)
		policyID := createPolicyResp.Msg.GetPolicy().GetId()
		userCanUpdateResource := func() bool {
			resp, err := s.testBench.AdminClient.CheckFederatedResourcePermission(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CheckFederatedResourcePermissionRequest{
				Resource:   schema.JoinNamespaceAndResourceID(computeOrderNamespace, resourceID),
				Permission: schema.UpdatePermission,
				Subject:    schema.JoinNamespaceAndResourceID(schema.UserPrincipal, userID),
			}))
			s.Require().NoError(err)
			return resp.Msg.GetStatus()
		}
		liveRoleBindingRows := func() int {
			var rows int
			s.Require().NoError(s.dbc.GetContext(context.Background(), &rows,
				"SELECT count(*) FROM relations WHERE object_namespace_name = $1 AND object_id = $2 AND deleted_at IS NULL",
				schema.RoleBindingNamespace, policyID))
			return rows
		}
		s.Require().Len(livePoliciesMatching(s.T(), ctxOrgAdminAuth, s.testBench.Client, &frontierv1beta1.ListPoliciesRequest{UserId: userID}), 1)
		s.Require().True(userCanUpdateResource())
		s.Require().Equal(2, liveRoleBindingRows())

		_, err = s.testBench.Client.DeleteProjectResource(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DeleteProjectResourceRequest{
			ProjectId: projectID,
			Id:        resourceID,
		}))
		s.Require().NoError(err)

		_, err = s.testBench.Client.GetProjectResource(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetProjectResourceRequest{
			ProjectId: projectID,
			Id:        resourceID,
		}))
		s.Assert().Equal(connect.CodeNotFound, connect.CodeOf(err))

		listResp, err := s.testBench.Client.ListProjectResources(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListProjectResourcesRequest{
			ProjectId: projectID,
		}))
		s.Require().NoError(err)
		s.Assert().Empty(listResp.Msg.GetResources())

		s.Assert().Empty(livePoliciesMatching(s.T(), ctxOrgAdminAuth, s.testBench.Client, &frontierv1beta1.ListPoliciesRequest{UserId: userID}))
		_, err = s.testBench.Client.GetPolicy(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetPolicyRequest{Id: policyID}))
		s.Assert().Equal(connect.CodeNotFound, connect.CodeOf(err))
		s.Assert().False(userCanUpdateResource())
		s.Assert().Zero(liveRoleBindingRows())

		_, err = s.testBench.Client.DeleteProjectResource(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DeleteProjectResourceRequest{
			ProjectId: projectID,
			Id:        resourceID,
		}))
		s.Assert().Equal(connect.CodeNotFound, connect.CodeOf(err))

		recreateResp, err := s.testBench.Client.CreateProjectResource(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateProjectResourceRequest{
			ProjectId: projectID,
			Body: &frontierv1beta1.ResourceRequestBody{
				Name:      "res-1",
				Namespace: computeOrderNamespace,
			},
		}))
		s.Require().NoError(err)
		s.Assert().NotEqual(resourceID, recreateResp.Msg.GetResource().GetId())

		// the org now holds a live resource and a deleted one; both go with it
		_, err = s.testBench.Client.DeleteOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DeleteOrganizationRequest{
			Id: createOrgResp.Msg.GetOrganization().GetId(),
		}))
		s.Require().NoError(err)
	})
	s.Run("5. an org resource belongs to the org and its creator owns it", func() {
		createOrgResp, err := s.testBench.Client.CreateOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationRequest{
			Body: &frontierv1beta1.OrganizationRequestBody{
				Title: "org 5",
				Name:  "org-resource-5",
			},
		}))
		s.Require().NoError(err)
		orgID := createOrgResp.Msg.GetOrganization().GetId()

		creatorEmail := "user-org-resource-5-creator@raystack.org"
		creatorResp, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{Body: &frontierv1beta1.UserRequestBody{
			Title: "creator",
			Email: creatorEmail,
			Name:  "user_org_resource_5_creator",
		}}))
		s.Require().NoError(err)
		memberResp, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{Body: &frontierv1beta1.UserRequestBody{
			Title: "member",
			Email: "user-org-resource-5-member@raystack.org",
			Name:  "user_org_resource_5_member",
		}}))
		s.Require().NoError(err)
		addMembersResp, err := s.testBench.AdminClient.AddOrganizationMembers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.AddOrganizationMembersRequest{
			OrgId: orgID,
			Members: []*frontierv1beta1.OrgMemberEntry{
				{UserId: creatorResp.Msg.GetUser().GetId(), RoleId: s.orgViewerRole},
				{UserId: memberResp.Msg.GetUser().GetId(), RoleId: s.orgViewerRole},
			},
		}))
		requireAddOrgMembersSuccess(s.T(), addMembersResp, err)

		creatorCookie, err := testbench.AuthenticateUser(context.Background(), s.testBench.Client, creatorEmail)
		s.Require().NoError(err)
		ctxCreator := testbench.ContextWithAuth(context.Background(), creatorCookie)
		createRequest := func(name string) *connect.Request[frontierv1beta1.CreateOrganizationResourceRequest] {
			return connect.NewRequest(&frontierv1beta1.CreateOrganizationResourceRequest{
				OrgId: orgID,
				Body: &frontierv1beta1.ResourceRequestBody{
					Name:      name,
					Namespace: computeOrderNamespace,
				},
			})
		}

		createResp, err := s.testBench.Client.CreateOrganizationResource(ctxCreator, createRequest("store-1"))
		s.Require().NoError(err)
		created := createResp.Msg.GetResource()
		s.Assert().Equal(orgID, created.GetOrgId())
		s.Assert().Empty(created.GetProjectId())
		s.Assert().Equal("frn:"+orgID+":"+computeOrderNamespace+":store-1", created.GetUrn())
		s.Assert().Equal(schema.JoinNamespaceAndResourceID(schema.UserPrincipal, creatorResp.Msg.GetUser().GetId()), created.GetPrincipal())

		canUpdate := func(userID string) bool {
			resp, err := s.testBench.AdminClient.CheckFederatedResourcePermission(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CheckFederatedResourcePermissionRequest{
				Resource:   schema.JoinNamespaceAndResourceID(computeOrderNamespace, created.GetId()),
				Permission: schema.UpdatePermission,
				Subject:    schema.JoinNamespaceAndResourceID(schema.UserPrincipal, userID),
			}))
			s.Require().NoError(err)
			return resp.Msg.GetStatus()
		}
		s.Assert().True(canUpdate(creatorResp.Msg.GetUser().GetId()))
		s.Assert().False(canUpdate(memberResp.Msg.GetUser().GetId()))

		recreateResp, err := s.testBench.Client.CreateOrganizationResource(ctxCreator, createRequest("store-1"))
		s.Require().NoError(err)
		s.Assert().Equal(created.GetId(), recreateResp.Msg.GetResource().GetId())

		_, err = s.testBench.Client.DisableOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DisableOrganizationRequest{Id: orgID}))
		s.Require().NoError(err)
		_, err = s.testBench.Client.CreateOrganizationResource(ctxCreator, createRequest("store-2"))
		s.Assert().Equal(connect.CodeFailedPrecondition, connect.CodeOf(err))
		_, err = s.testBench.Client.CreateOrganizationResource(ctxOrgAdminAuth, createRequest("store-2"))
		s.Assert().NoError(err)
	})
	s.Run("6. updating an org resource checks its org and the caller's permission", func() {
		createOrg := func(name string) string {
			resp, err := s.testBench.Client.CreateOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationRequest{
				Body: &frontierv1beta1.OrganizationRequestBody{Title: name, Name: name},
			}))
			s.Require().NoError(err)
			return resp.Msg.GetOrganization().GetId()
		}
		orgID := createOrg("org-resource-6")
		otherOrgID := createOrg("org-resource-6-other")

		creatorEmail := "user-org-resource-6-creator@raystack.org"
		memberEmail := "user-org-resource-6-member@raystack.org"
		var memberIDs []string
		for _, u := range []struct{ email, name string }{
			{creatorEmail, "user_org_resource_6_creator"},
			{memberEmail, "user_org_resource_6_member"},
		} {
			userResp, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{Body: &frontierv1beta1.UserRequestBody{
				Title: u.name, Email: u.email, Name: u.name,
			}}))
			s.Require().NoError(err)
			memberIDs = append(memberIDs, userResp.Msg.GetUser().GetId())
		}
		addMembersResp, err := s.testBench.AdminClient.AddOrganizationMembers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.AddOrganizationMembersRequest{
			OrgId: orgID,
			Members: []*frontierv1beta1.OrgMemberEntry{
				{UserId: memberIDs[0], RoleId: s.orgViewerRole},
				{UserId: memberIDs[1], RoleId: s.orgViewerRole},
			},
		}))
		requireAddOrgMembersSuccess(s.T(), addMembersResp, err)

		creatorCookie, err := testbench.AuthenticateUser(context.Background(), s.testBench.Client, creatorEmail)
		s.Require().NoError(err)
		ctxCreator := testbench.ContextWithAuth(context.Background(), creatorCookie)
		memberCookie, err := testbench.AuthenticateUser(context.Background(), s.testBench.Client, memberEmail)
		s.Require().NoError(err)
		ctxMember := testbench.ContextWithAuth(context.Background(), memberCookie)

		createResp, err := s.testBench.Client.CreateOrganizationResource(ctxCreator, connect.NewRequest(&frontierv1beta1.CreateOrganizationResourceRequest{
			OrgId: orgID,
			Body:  &frontierv1beta1.ResourceRequestBody{Name: "store-1", Namespace: computeOrderNamespace},
		}))
		s.Require().NoError(err)
		resourceID := createResp.Msg.GetResource().GetId()

		updateRequest := func(id, org, title string) *connect.Request[frontierv1beta1.UpdateOrganizationResourceRequest] {
			return connect.NewRequest(&frontierv1beta1.UpdateOrganizationResourceRequest{
				Id:    id,
				OrgId: org,
				Body: &frontierv1beta1.ResourceRequestBody{
					Name:      "store-1",
					Title:     title,
					Namespace: computeOrderNamespace,
					Metadata: &structpb.Struct{Fields: map[string]*structpb.Value{
						"status": structpb.NewStringValue("SUCCESS"),
					}},
				},
			})
		}

		updateResp, err := s.testBench.Client.UpdateOrganizationResource(ctxCreator, updateRequest(resourceID, orgID, "Store One"))
		s.Require().NoError(err)
		s.Assert().Equal("Store One", updateResp.Msg.GetResource().GetTitle())
		s.Assert().Equal("SUCCESS", updateResp.Msg.GetResource().GetMetadata().AsMap()["status"])
		s.Assert().Equal(orgID, updateResp.Msg.GetResource().GetOrgId())

		_, err = s.testBench.Client.UpdateOrganizationResource(ctxMember, updateRequest(resourceID, orgID, "Taken"))
		s.Assert().Equal(connect.CodePermissionDenied, connect.CodeOf(err))

		_, err = s.testBench.Client.UpdateOrganizationResource(ctxCreator, updateRequest(resourceID, otherOrgID, "Moved"))
		s.Assert().Equal(connect.CodePermissionDenied, connect.CodeOf(err))

		createProjResp, err := s.testBench.Client.CreateProject(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateProjectRequest{
			Body: &frontierv1beta1.ProjectRequestBody{Name: "org-6-proj-1", OrgId: orgID},
		}))
		s.Require().NoError(err)
		projectResResp, err := s.testBench.Client.CreateProjectResource(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateProjectResourceRequest{
			ProjectId: createProjResp.Msg.GetProject().GetId(),
			Body:      &frontierv1beta1.ResourceRequestBody{Name: "res-1", Namespace: computeOrderNamespace},
		}))
		s.Require().NoError(err)
		_, err = s.testBench.Client.UpdateOrganizationResource(ctxOrgAdminAuth, updateRequest(projectResResp.Msg.GetResource().GetId(), orgID, "Not An Org Resource"))
		s.Assert().Equal(connect.CodePermissionDenied, connect.CodeOf(err))

		_, err = s.testBench.Client.UpdateOrganizationResource(ctxCreator, updateRequest(utils.NewString(), orgID, "Missing"))
		s.Assert().Equal(connect.CodeNotFound, connect.CodeOf(err))

		_, err = s.testBench.Client.DisableOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DisableOrganizationRequest{Id: orgID}))
		s.Require().NoError(err)
		_, err = s.testBench.Client.UpdateOrganizationResource(ctxCreator, updateRequest(resourceID, orgID, "Frozen"))
		s.Assert().Equal(connect.CodeFailedPrecondition, connect.CodeOf(err))
		_, err = s.testBench.Client.UpdateOrganizationResource(ctxOrgAdminAuth, updateRequest(resourceID, orgID, "Frozen"))
		s.Assert().NoError(err)
	})
	s.Run("7. deleting an org resource removes access and frees its name", func() {
		createOrgResp, err := s.testBench.Client.CreateOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationRequest{
			Body: &frontierv1beta1.OrganizationRequestBody{Title: "org 7", Name: "org-resource-7"},
		}))
		s.Require().NoError(err)
		orgID := createOrgResp.Msg.GetOrganization().GetId()

		creatorEmail := "user-org-resource-7-creator@raystack.org"
		memberEmail := "user-org-resource-7-member@raystack.org"
		var memberIDs []string
		for _, u := range []struct{ email, name string }{
			{creatorEmail, "user_org_resource_7_creator"},
			{memberEmail, "user_org_resource_7_member"},
		} {
			userResp, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{Body: &frontierv1beta1.UserRequestBody{
				Title: u.name, Email: u.email, Name: u.name,
			}}))
			s.Require().NoError(err)
			memberIDs = append(memberIDs, userResp.Msg.GetUser().GetId())
		}
		addMembersResp, err := s.testBench.AdminClient.AddOrganizationMembers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.AddOrganizationMembersRequest{
			OrgId: orgID,
			Members: []*frontierv1beta1.OrgMemberEntry{
				{UserId: memberIDs[0], RoleId: s.orgViewerRole},
				{UserId: memberIDs[1], RoleId: s.orgViewerRole},
			},
		}))
		requireAddOrgMembersSuccess(s.T(), addMembersResp, err)

		creatorCookie, err := testbench.AuthenticateUser(context.Background(), s.testBench.Client, creatorEmail)
		s.Require().NoError(err)
		ctxCreator := testbench.ContextWithAuth(context.Background(), creatorCookie)
		memberCookie, err := testbench.AuthenticateUser(context.Background(), s.testBench.Client, memberEmail)
		s.Require().NoError(err)
		ctxMember := testbench.ContextWithAuth(context.Background(), memberCookie)

		createRequest := func() *connect.Request[frontierv1beta1.CreateOrganizationResourceRequest] {
			return connect.NewRequest(&frontierv1beta1.CreateOrganizationResourceRequest{
				OrgId: orgID,
				Body:  &frontierv1beta1.ResourceRequestBody{Name: "store-1", Namespace: computeOrderNamespace},
			})
		}
		createResp, err := s.testBench.Client.CreateOrganizationResource(ctxCreator, createRequest())
		s.Require().NoError(err)
		resourceID := createResp.Msg.GetResource().GetId()

		deleteRequest := func(id string) *connect.Request[frontierv1beta1.DeleteOrganizationResourceRequest] {
			return connect.NewRequest(&frontierv1beta1.DeleteOrganizationResourceRequest{Id: id, OrgId: orgID})
		}

		_, err = s.testBench.Client.DeleteOrganizationResource(ctxMember, deleteRequest(resourceID))
		s.Assert().Equal(connect.CodePermissionDenied, connect.CodeOf(err))

		createPolicyResp, err := s.testBench.Client.CreatePolicy(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreatePolicyRequest{
			Body: &frontierv1beta1.PolicyRequestBody{
				RoleId:    computeManagerRoleName,
				Resource:  schema.JoinNamespaceAndResourceID(computeOrderNamespace, resourceID),
				Principal: schema.JoinNamespaceAndResourceID(schema.UserPrincipal, memberIDs[1]),
			},
		}))
		s.Require().NoError(err)

		_, err = s.testBench.Client.DeleteOrganizationResource(ctxCreator, deleteRequest(resourceID))
		s.Require().NoError(err)

		_, err = s.testBench.Client.DeleteOrganizationResource(ctxCreator, deleteRequest(resourceID))
		s.Assert().Equal(connect.CodeNotFound, connect.CodeOf(err))

		checkResp, err := s.testBench.AdminClient.CheckFederatedResourcePermission(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CheckFederatedResourcePermissionRequest{
			Resource:   schema.JoinNamespaceAndResourceID(computeOrderNamespace, resourceID),
			Permission: schema.UpdatePermission,
			Subject:    schema.JoinNamespaceAndResourceID(schema.UserPrincipal, memberIDs[0]),
		}))
		s.Require().NoError(err)
		s.Assert().False(checkResp.Msg.GetStatus())

		_, err = s.testBench.Client.GetPolicy(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetPolicyRequest{Id: createPolicyResp.Msg.GetPolicy().GetId()}))
		s.Assert().Equal(connect.CodeNotFound, connect.CodeOf(err))

		recreateResp, err := s.testBench.Client.CreateOrganizationResource(ctxCreator, createRequest())
		s.Require().NoError(err)
		recreatedID := recreateResp.Msg.GetResource().GetId()
		s.Assert().NotEqual(resourceID, recreatedID)

		_, err = s.testBench.Client.DisableOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DisableOrganizationRequest{Id: orgID}))
		s.Require().NoError(err)
		_, err = s.testBench.Client.DeleteOrganizationResource(ctxCreator, deleteRequest(recreatedID))
		s.Assert().Equal(connect.CodeFailedPrecondition, connect.CodeOf(err))
		_, err = s.testBench.Client.DeleteOrganizationResource(ctxOrgAdminAuth, deleteRequest(recreatedID))
		s.Assert().NoError(err)
	})
}

func (s *APIRegressionTestSuite) TestPolicyAPI() {
	ctxOrgAdminAuth := testbench.ContextWithAuth(context.Background(), s.adminCookie)

	s.Run("1. adding an org member via policy should work successfully", func() {
		createOrgResp, err := s.testBench.Client.CreateOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationRequest{
			Body: &frontierv1beta1.OrganizationRequestBody{
				Title: "org 1",
				Name:  "org-policy-1",
			},
		}))
		s.Assert().NoError(err)

		userResp, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{Body: &frontierv1beta1.UserRequestBody{
			Title: "member 1",
			Email: "user-org-policy-1@raystack.org",
			Name:  "user_org_policy_1",
		}}))
		s.Assert().NoError(err)

		// attach user to org
		_, err = s.testBench.Client.CreatePolicy(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreatePolicyRequest{
			Body: &frontierv1beta1.PolicyRequestBody{
				RoleId:    schema.RoleOrganizationViewer,
				Resource:  schema.JoinNamespaceAndResourceID(schema.OrganizationNamespace, createOrgResp.Msg.GetOrganization().GetId()),
				Principal: schema.JoinNamespaceAndResourceID(schema.UserPrincipal, userResp.Msg.GetUser().GetId()),
			},
		}))
		s.Assert().NoError(err)

		listOrgUsersResp, err := s.testBench.Client.ListOrganizationUsers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListOrganizationUsersRequest{
			Id: createOrgResp.Msg.GetOrganization().GetId(),
		}))
		s.Assert().NoError(err)
		s.Assert().Contains(utils.Map(listOrgUsersResp.Msg.GetUsers(), func(u *frontierv1beta1.User) string {
			return u.GetEmail()
		}), userResp.Msg.GetUser().GetEmail())
	})
}

func (s *APIRegressionTestSuite) TestInvitationAPI() {
	ctxOrgAdminAuth := testbench.ContextWithAuth(context.Background(), s.adminCookie)
	// enable invite user with roles
	_, err := s.testBench.AdminClient.CreatePreferences(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreatePreferencesRequest{
		Preferences: []*frontierv1beta1.PreferenceRequestBody{
			{
				Name:  preference.PlatformInviteWithRoles,
				Value: "true",
			},
		},
	}))
	s.Assert().NoError(err)

	s.Run("1. a user should successfully create a new invitation in org and accept it", func() {
		existingOrg, err := s.testBench.Client.GetOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetOrganizationRequest{
			Id: "org-invitation-1",
		}))
		s.Assert().NoError(err)
		createGroupResp, err := s.testBench.Client.CreateGroup(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateGroupRequest{
			OrgId: existingOrg.Msg.GetOrganization().GetId(),
			Body: &frontierv1beta1.GroupRequestBody{
				Name: "new-group",
			},
		}))
		s.Assert().NoError(err)

		createRoleResp, err := s.testBench.Client.CreateOrganizationRole(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationRoleRequest{
			OrgId: existingOrg.Msg.GetOrganization().GetId(),
			Body: &frontierv1beta1.RoleRequestBody{
				Title:  "invitation role 1",
				Name:   "invitation_role_1",
				Scopes: []string{"app/organization"},
				Permissions: []string{
					"app.organization.groupcreate",
					"app.organization.grouplist",
				},
			},
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(createRoleResp)
		s.Assert().Equal("invitation role 1", createRoleResp.Msg.GetRole().GetTitle())

		createUserResp, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{
			Body: &frontierv1beta1.UserRequestBody{
				Title: "new user 1",
				Email: "new-user-for-invite-1@raystack.org",
				Name:  "new_user_for_invite_1_raystack_io",
			},
		}))
		s.Assert().NoError(err)

		// check if the user already has permission in group
		inviteUserCookie, err := testbench.AuthenticateUser(context.Background(), s.testBench.Client, "new-user-for-invite-1@raystack.org")
		s.Require().NoError(err)
		ctxCurrentUserAuth := testbench.ContextWithAuth(context.Background(), inviteUserCookie)
		checkResp, err := s.testBench.Client.CheckResourcePermission(ctxCurrentUserAuth, connect.NewRequest(&frontierv1beta1.CheckResourcePermissionRequest{
			Resource:   schema.JoinNamespaceAndResourceID(schema.OrganizationNamespace, existingOrg.Msg.GetOrganization().GetId()),
			Permission: schema.GroupCreatePermission,
		}))
		s.Assert().NoError(err)
		s.Assert().False(checkResp.Msg.GetStatus())

		createInviteResp, err := s.testBench.Client.CreateOrganizationInvitation(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationInvitationRequest{
			OrgId:    existingOrg.Msg.GetOrganization().GetId(),
			UserIds:  []string{createUserResp.Msg.GetUser().GetEmail()},
			GroupIds: []string{createGroupResp.Msg.GetGroup().GetId()},
			RoleIds:  []string{createRoleResp.Msg.GetRole().GetId()},
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(createInviteResp)

		createdInvite := createInviteResp.Msg.GetInvitations()[0]
		getInviteResp, err := s.testBench.Client.GetOrganizationInvitation(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetOrganizationInvitationRequest{
			Id:    createdInvite.GetId(),
			OrgId: existingOrg.Msg.GetOrganization().GetId(),
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(getInviteResp)
		s.Assert().False(createdInvite.GetExpiresAt().AsTime().IsZero())
		s.Assert().Equal(createdInvite.GetId(), getInviteResp.Msg.GetInvitation().GetId())

		listInviteByOrgResp, err := s.testBench.Client.ListOrganizationInvitations(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListOrganizationInvitationsRequest{
			OrgId: existingOrg.Msg.GetOrganization().GetId(),
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(getInviteResp)
		s.Assert().Equal(createdInvite.GetId(), listInviteByOrgResp.Msg.GetInvitations()[0].GetId())

		listInviteByUserResp, err := s.testBench.Client.ListOrganizationInvitations(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListOrganizationInvitationsRequest{
			UserId: createUserResp.Msg.GetUser().GetEmail(),
			OrgId:  existingOrg.Msg.GetOrganization().GetId(),
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(getInviteResp)
		s.Assert().Equal(createdInvite.GetId(), listInviteByUserResp.Msg.GetInvitations()[0].GetId())

		// user should not be part of the org before accept
		userOrgsBeforeAcceptResp, err := s.testBench.Client.ListOrganizationsByUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListOrganizationsByUserRequest{
			Id: createUserResp.Msg.GetUser().GetId(),
		}))
		s.Assert().NoError(err)
		s.Assert().Equal(0, len(userOrgsBeforeAcceptResp.Msg.GetOrganizations()))
		listGroupUsersBeforeAccept, err := s.testBench.Client.ListGroupUsers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListGroupUsersRequest{
			Id: createGroupResp.Msg.GetGroup().GetId(),
		}))
		s.Assert().NoError(err)
		s.Assert().Len(listGroupUsersBeforeAccept.Msg.GetUsers(), 1)

		// accept invite should add user to org and delete it
		invitedUserCookie, err := testbench.AuthenticateUser(context.Background(), s.testBench.Client, createUserResp.Msg.GetUser().GetEmail())
		s.Require().NoError(err)
		ctxOrgUserAuth := testbench.ContextWithAuth(context.Background(), invitedUserCookie)
		_, err = s.testBench.Client.AcceptOrganizationInvitation(ctxOrgUserAuth, connect.NewRequest(&frontierv1beta1.AcceptOrganizationInvitationRequest{
			Id:    createdInvite.GetId(),
			OrgId: existingOrg.Msg.GetOrganization().GetId(),
		}))
		s.Assert().NoError(err)

		// user should be part of the org
		userOrgsAfterAcceptResp, err := s.testBench.Client.ListOrganizationsByUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListOrganizationsByUserRequest{
			Id: createUserResp.Msg.GetUser().GetId(),
		}))
		s.Assert().NoError(err)
		s.Assert().Equal(1, len(userOrgsAfterAcceptResp.Msg.GetOrganizations()))

		// invitation should be deleted
		_, err = s.testBench.Client.GetOrganizationInvitation(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetOrganizationInvitationRequest{
			Id:    createdInvite.GetId(),
			OrgId: existingOrg.Msg.GetOrganization().GetId(),
		}))
		s.Assert().Error(err)

		// no SpiceDB relation should linger on the invitation object after accept:
		// both the #user and #org tuples must be gone, not just #org (gap #1661.3)
		leftoverInviteRelations, err := s.testBench.AdminClient.ListRelations(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListRelationsRequest{
			Object: schema.JoinNamespaceAndResourceID(schema.InvitationNamespace, createdInvite.GetId()),
		}))
		s.Assert().NoError(err)
		s.Assert().Empty(leftoverInviteRelations.Msg.GetRelations())

		// should be part of group
		listGroupUsersAfterAccept, err := s.testBench.Client.ListGroupUsers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListGroupUsersRequest{
			Id: createGroupResp.Msg.GetGroup().GetId(),
		}))
		s.Assert().NoError(err)
		s.Assert().Len(listGroupUsersAfterAccept.Msg.GetUsers(), 2)

		// user should have role permissions
		checkAfterAcceptResp, err := s.testBench.Client.CheckResourcePermission(ctxCurrentUserAuth, connect.NewRequest(&frontierv1beta1.CheckResourcePermissionRequest{
			Resource:   schema.JoinNamespaceAndResourceID(schema.OrganizationNamespace, existingOrg.Msg.GetOrganization().GetId()),
			Permission: schema.GroupCreatePermission,
		}))
		s.Assert().NoError(err)
		s.Assert().True(checkAfterAcceptResp.Msg.GetStatus())
	})
	s.Run("2. users already part of an org shouldn't be invited again", func() {
		existingOrg, err := s.testBench.Client.GetOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetOrganizationRequest{
			Id: "org-invitation-2",
		}))
		s.Assert().NoError(err)

		createUserResp, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{
			Body: &frontierv1beta1.UserRequestBody{
				Title: "new user 1",
				Email: "new-user-for-invite-2@raystack.org",
				Name:  "new_user_for_invite_2_raystack_io",
			},
		}))
		s.Assert().NoError(err)

		// attach user to org
		addMembersResp, err := s.testBench.AdminClient.AddOrganizationMembers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.AddOrganizationMembersRequest{
			OrgId: existingOrg.Msg.GetOrganization().GetId(),
			Members: []*frontierv1beta1.OrgMemberEntry{{
				UserId: createUserResp.Msg.GetUser().GetId(),
				RoleId: s.orgViewerRole,
			}},
		}))
		requireAddOrgMembersSuccess(s.T(), addMembersResp, err)

		_, err = s.testBench.Client.CreateOrganizationInvitation(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationInvitationRequest{
			OrgId:   existingOrg.Msg.GetOrganization().GetId(),
			UserIds: []string{createUserResp.Msg.GetUser().GetEmail()},
		}))
		s.Assert().Error(err)
		s.Assert().Equal(connect.CodeAlreadyExists, connect.CodeOf(err))
	})
	s.Run("3. org owner should have access to invite users", func() {
		_, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{Body: &frontierv1beta1.UserRequestBody{
			Title: "owner 1",
			Email: "user-org-invitation-3@raystack.org",
			Name:  "user_org_invitation_3",
		}}))
		s.Assert().NoError(err)

		orgOwnerCookie, err := testbench.AuthenticateUser(context.Background(), s.testBench.Client, "user-org-invitation-3@raystack.org")
		s.Require().NoError(err)
		ctxOrgUserAuth := testbench.ContextWithAuth(context.Background(), orgOwnerCookie)
		createOrgResp, err := s.testBench.Client.CreateOrganization(ctxOrgUserAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationRequest{
			Body: &frontierv1beta1.OrganizationRequestBody{
				Title: "org 3",
				Name:  "org-invitation-3",
			},
		}))
		s.Assert().NoError(err)

		randomUserResp, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{Body: &frontierv1beta1.UserRequestBody{
			Title: "member 1",
			Email: "user-org-invitation-3_1@raystack.org",
			Name:  "user_org_invitation_3_1",
		}}))
		s.Assert().NoError(err)

		createInviteResp, err := s.testBench.Client.CreateOrganizationInvitation(ctxOrgUserAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationInvitationRequest{
			OrgId:   createOrgResp.Msg.GetOrganization().GetId(),
			UserIds: []string{randomUserResp.Msg.GetUser().GetEmail()},
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(createInviteResp)
	})
	s.Run("4. org admin should have access to invite users", func() {
		userResp, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{Body: &frontierv1beta1.UserRequestBody{
			Title: "owner 1",
			Email: "user-org-invitation-4@raystack.org",
			Name:  "user_org_invitation_4",
		}}))
		s.Assert().NoError(err)

		createOrgResp, err := s.testBench.Client.CreateOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationRequest{
			Body: &frontierv1beta1.OrganizationRequestBody{
				Title: "org 4",
				Name:  "org-invitation-4",
			},
		}))
		s.Assert().NoError(err)

		randomUserResp, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{Body: &frontierv1beta1.UserRequestBody{
			Title: "member 1",
			Email: "user-org-invitation-4_1@raystack.org",
			Name:  "user_org_invitation_4_1",
		}}))
		s.Assert().NoError(err)

		// make user owner
		_, err = s.testBench.Client.CreatePolicy(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreatePolicyRequest{
			Body: &frontierv1beta1.PolicyRequestBody{
				RoleId:    schema.RoleOrganizationOwner,
				Resource:  schema.JoinNamespaceAndResourceID(schema.OrganizationNamespace, createOrgResp.Msg.GetOrganization().GetId()),
				Principal: schema.JoinNamespaceAndResourceID(schema.UserPrincipal, userResp.Msg.GetUser().GetId()),
			},
		}))
		s.Assert().NoError(err)

		inviterCookie, err := testbench.AuthenticateUser(context.Background(), s.testBench.Client, userResp.Msg.GetUser().GetEmail())
		s.Require().NoError(err)
		ctxOrgUserAuth := testbench.ContextWithAuth(context.Background(), inviterCookie)
		createInviteResp, err := s.testBench.Client.CreateOrganizationInvitation(ctxOrgUserAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationInvitationRequest{
			OrgId:   createOrgResp.Msg.GetOrganization().GetId(),
			UserIds: []string{randomUserResp.Msg.GetUser().GetEmail()},
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(createInviteResp)
	})
	s.Run("5. inviting same user again shouldn't create multiple invitations", func() {
		createOrgResp, err := s.testBench.Client.CreateOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationRequest{
			Body: &frontierv1beta1.OrganizationRequestBody{
				Title: "org 5",
				Name:  "org-invitation-5",
			},
		}))
		s.Assert().NoError(err)

		createUserResp, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{
			Body: &frontierv1beta1.UserRequestBody{
				Title: "new user 5",
				Email: "new-user-for-invite-5@raystack.org",
				Name:  "new_user_for_invite_5_raystack_io",
			},
		}))
		s.Assert().NoError(err)

		createInviteResp, err := s.testBench.Client.CreateOrganizationInvitation(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationInvitationRequest{
			OrgId:   createOrgResp.Msg.GetOrganization().GetId(),
			UserIds: []string{createUserResp.Msg.GetUser().GetEmail()},
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(createInviteResp)

		// invite same user again
		createInviteRespAgain, err := s.testBench.Client.CreateOrganizationInvitation(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationInvitationRequest{
			OrgId:   createOrgResp.Msg.GetOrganization().GetId(),
			UserIds: []string{createUserResp.Msg.GetUser().GetEmail()},
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(createInviteRespAgain)
		s.Assert().Equal(createInviteResp.Msg.GetInvitations()[0].GetId(), createInviteRespAgain.Msg.GetInvitations()[0].GetId())

		// should be only one invitation
		listInviteByOrgResp, err := s.testBench.Client.ListOrganizationInvitations(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListOrganizationInvitationsRequest{
			OrgId: createOrgResp.Msg.GetOrganization().GetId(),
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(listInviteByOrgResp)
		s.Assert().Equal(1, len(listInviteByOrgResp.Msg.GetInvitations()))
	})

	// disable invite user with roles back
	_, err = s.testBench.AdminClient.CreatePreferences(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreatePreferencesRequest{
		Preferences: []*frontierv1beta1.PreferenceRequestBody{
			{
				Name:  preference.PlatformInviteWithRoles,
				Value: "false",
			},
		},
	}))
	s.Assert().NoError(err)
}

func (s *APIRegressionTestSuite) TestRolesAPI() {
	ctxOrgAdminAuth := testbench.ContextWithAuth(context.Background(), s.adminCookie)
	s.Run("1. list all platform roles successfully", func() {
		platformRoles, err := s.testBench.Client.ListRoles(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListRolesRequest{}))
		s.Assert().NoError(err)
		s.Assert().NotNil(platformRoles)
		s.Assert().True(len(platformRoles.Msg.GetRoles()) > 0)
	})
	s.Run("1. creating/updating platform role successfully", func() {
		createRole, err := s.testBench.AdminClient.CreateRole(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateRoleRequest{
			Body: &frontierv1beta1.RoleRequestBody{
				Title: "new role 1",
				Name:  "new_role_1",
				Permissions: []string{
					"app.organization.groupcreate",
				},
			},
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(createRole)
		s.Assert().Equal("new role 1", createRole.Msg.GetRole().GetTitle())

		// try updating it with different title
		updateRole, err := s.testBench.AdminClient.UpdateRole(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.UpdateRoleRequest{
			Id: createRole.Msg.GetRole().GetId(),
			Body: &frontierv1beta1.RoleRequestBody{
				Title: "new role 1 updated",
				Name:  "new_role_1",
				Scopes: []string{
					schema.OrganizationNamespace,
				},
				Permissions: []string{
					"app.organization.groupcreate",
				},
			},
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(updateRole)
		s.Assert().Equal("new role 1 updated", updateRole.Msg.GetRole().GetTitle())
	})
}

func (s *APIRegressionTestSuite) TestPreferencesAPI() {
	ctxOrgAdminAuth := testbench.ContextWithAuth(context.Background(), s.adminCookie)
	s.Run("1. list all preference traits successfully", func() {
		prefTraitResp, err := s.testBench.Client.DescribePreferences(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DescribePreferencesRequest{}))
		s.Assert().NoError(err)
		s.Assert().NotNil(prefTraitResp)
		s.Assert().True(len(prefTraitResp.Msg.GetTraits()) > 0)
	})
	s.Run("2. create and fetch organization preference successfully", func() {
		existingOrg, err := s.testBench.Client.GetOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetOrganizationRequest{
			Id: "org-preferences-1",
		}))
		s.Assert().NoError(err)
		createPrefResp, err := s.testBench.Client.CreateOrganizationPreferences(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationPreferencesRequest{
			Id: existingOrg.Msg.GetOrganization().GetId(),
			Bodies: []*frontierv1beta1.PreferenceRequestBody{
				{
					Name:  preference.OrganizationSocialLogin,
					Value: "true",
				},
			},
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(createPrefResp)
		s.Assert().True(len(createPrefResp.Msg.GetPreferences()) > 0)

		getPrefResp, err := s.testBench.Client.ListOrganizationPreferences(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListOrganizationPreferencesRequest{
			Id: existingOrg.Msg.GetOrganization().GetId(),
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(getPrefResp)
		s.Assert().Equal("true", getPrefResp.Msg.GetPreferences()[0].GetValue())

		// try updating it with different value
		createPref2Resp, err := s.testBench.Client.CreateOrganizationPreferences(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationPreferencesRequest{
			Id: existingOrg.Msg.GetOrganization().GetId(),
			Bodies: []*frontierv1beta1.PreferenceRequestBody{
				{
					Name:  preference.OrganizationSocialLogin,
					Value: "false",
				},
			},
		}))
		s.Assert().NoError(err)
		s.Assert().True(len(createPref2Resp.Msg.GetPreferences()) > 0)

		getPref2Resp, err := s.testBench.Client.ListOrganizationPreferences(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListOrganizationPreferencesRequest{
			Id: existingOrg.Msg.GetOrganization().GetId(),
		}))
		s.Assert().NoError(err)
		s.Assert().Equal("false", getPref2Resp.Msg.GetPreferences()[0].GetValue())
	})
	s.Run("3. create and fetch platform preference successfully", func() {
		createPrefResp, err := s.testBench.AdminClient.CreatePreferences(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreatePreferencesRequest{
			Preferences: []*frontierv1beta1.PreferenceRequestBody{
				{
					Name:  preference.PlatformDisableOrgsOnCreate,
					Value: "false",
				},
			},
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(createPrefResp)
		s.Assert().True(len(createPrefResp.Msg.GetPreference()) > 0)

		// try updating it with different value
		createPref2Resp, err := s.testBench.AdminClient.CreatePreferences(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreatePreferencesRequest{
			Preferences: []*frontierv1beta1.PreferenceRequestBody{
				{
					Name:  preference.PlatformDisableOrgsOnCreate,
					Value: "true",
				},
			},
		}))
		s.Assert().NoError(err)
		s.Assert().True(len(createPref2Resp.Msg.GetPreference()) > 0)

		getPref2Resp, err := s.testBench.AdminClient.ListPreferences(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListPreferencesRequest{}))
		s.Assert().NoError(err)
		//nolint:protogetter
		s.Assert().Equal("true", utils.Filter(getPref2Resp.Msg.GetPreferences(), func(p *frontierv1beta1.Preference) bool {
			return p.GetName() == preference.PlatformDisableOrgsOnCreate
		})[0].GetValue())
	})
	s.Run("4. PlatformDisableOrgsOnCreate if set to true should create org in disabled state", func() {
		createPrefResp, err := s.testBench.AdminClient.CreatePreferences(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreatePreferencesRequest{
			Preferences: []*frontierv1beta1.PreferenceRequestBody{
				{
					Name:  preference.PlatformDisableOrgsOnCreate,
					Value: "true",
				},
			},
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(createPrefResp)
		s.Assert().True(len(createPrefResp.Msg.GetPreference()) > 0)

		// org creation succeeds — org is created enabled, membership setup completes, then disabled
		createOrgResp, err := s.testBench.Client.CreateOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationRequest{
			Body: &frontierv1beta1.OrganizationRequestBody{
				Title: "org 2",
				Name:  "org-preferences-2",
			},
		}))
		s.Assert().NoError(err)
		s.Assert().Equal(organization.Disabled.String(), createOrgResp.Msg.GetOrganization().GetState())

		// reset it back to false
		updatePrefResp, err := s.testBench.AdminClient.CreatePreferences(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreatePreferencesRequest{
			Preferences: []*frontierv1beta1.PreferenceRequestBody{
				{
					Name:  preference.PlatformDisableOrgsOnCreate,
					Value: "false",
				},
			},
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(updatePrefResp)
	})
}

func (s *APIRegressionTestSuite) TestOrganizationDomainsAPI() {
	ctxOrgAdminAuth := testbench.ContextWithAuth(context.Background(), s.adminCookie)
	s.Run("1. create and fetch organization domains successfully", func() {
		createOrgResp, err := s.testBench.Client.CreateOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationRequest{
			Body: &frontierv1beta1.OrganizationRequestBody{
				Title: "org 1",
				Name:  "org-domains-1",
			},
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(createOrgResp)

		createDomainResp, err := s.testBench.Client.CreateOrganizationDomain(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationDomainRequest{
			OrgId:  createOrgResp.Msg.GetOrganization().GetId(),
			Domain: "org-domains-1.raystack.io",
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(createDomainResp)

		listDomainResp, err := s.testBench.Client.ListOrganizationDomains(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListOrganizationDomainsRequest{
			OrgId: createOrgResp.Msg.GetOrganization().GetId(),
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(listDomainResp)
		s.Assert().Equal("org-domains-1.raystack.io", listDomainResp.Msg.GetDomains()[0].GetName())

		getDomainResp, err := s.testBench.Client.GetOrganizationDomain(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetOrganizationDomainRequest{
			Id:    createDomainResp.Msg.GetDomain().GetId(),
			OrgId: createOrgResp.Msg.GetOrganization().GetId(),
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(getDomainResp)
	})
	s.Run("2. deleting a domain hides it, frees its name and writes an audit record", func() {
		createOrgResp, err := s.testBench.Client.CreateOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationRequest{
			Body: &frontierv1beta1.OrganizationRequestBody{
				Title: "org 2",
				Name:  "org-domains-2",
			},
		}))
		s.Require().NoError(err)
		orgID := createOrgResp.Msg.GetOrganization().GetId()

		createDomainResp, err := s.testBench.Client.CreateOrganizationDomain(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationDomainRequest{
			OrgId:  orgID,
			Domain: "org-domains-2.raystack.io",
		}))
		s.Require().NoError(err)
		domainID := createDomainResp.Msg.GetDomain().GetId()

		_, err = s.testBench.Client.DeleteOrganizationDomain(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DeleteOrganizationDomainRequest{
			OrgId: orgID,
			Id:    domainID,
		}))
		s.Require().NoError(err)

		_, err = s.testBench.Client.GetOrganizationDomain(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetOrganizationDomainRequest{
			OrgId: orgID,
			Id:    domainID,
		}))
		s.Assert().Equal(connect.CodeNotFound, connect.CodeOf(err))

		listDomainResp, err := s.testBench.Client.ListOrganizationDomains(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListOrganizationDomainsRequest{
			OrgId: orgID,
		}))
		s.Require().NoError(err)
		s.Assert().Empty(listDomainResp.Msg.GetDomains())

		_, err = s.testBench.Client.DeleteOrganizationDomain(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DeleteOrganizationDomainRequest{
			OrgId: orgID,
			Id:    domainID,
		}))
		s.Assert().Equal(connect.CodeNotFound, connect.CodeOf(err))

		recreateDomainResp, err := s.testBench.Client.CreateOrganizationDomain(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationDomainRequest{
			OrgId:  orgID,
			Domain: "org-domains-2.raystack.io",
		}))
		s.Require().NoError(err)
		s.Assert().NotEqual(domainID, recreateDomainResp.Msg.GetDomain().GetId())

		currentUserResp, err := s.testBench.Client.GetCurrentUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetCurrentUserRequest{}))
		s.Require().NoError(err)

		recordsResp, err := s.testBench.AdminClient.ListAuditRecords(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListAuditRecordsRequest{
			Query: &frontierv1beta1.RQLRequest{
				Filters: []*frontierv1beta1.RQLFilter{{
					Name:     "target_id",
					Operator: "eq",
					Value:    &frontierv1beta1.RQLFilter_StringValue{StringValue: domainID},
				}},
			},
		}))
		s.Require().NoError(err)
		s.Require().Len(recordsResp.Msg.GetAuditRecords(), 1)
		record := recordsResp.Msg.GetAuditRecords()[0]
		s.Assert().Equal("domain.deleted", record.GetEvent())
		s.Assert().Equal(currentUserResp.Msg.GetUser().GetId(), record.GetActor().GetId())
		s.Assert().Equal(orgID, record.GetResource().GetId())
		s.Assert().Equal("organization", record.GetResource().GetType())
		s.Assert().Equal("domain", record.GetTarget().GetType())
		s.Assert().Equal("org-domains-2.raystack.io", record.GetTarget().GetName())
		s.Assert().Equal(orgID, record.GetOrgId())
		s.Assert().Equal("org 2", record.GetOrgName())

		// the org now holds a live domain and a deleted one; both go with it
		_, err = s.testBench.Client.DeleteOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DeleteOrganizationRequest{
			Id: orgID,
		}))
		s.Require().NoError(err)
	})
}

func (s *APIRegressionTestSuite) TestWebhookAPI() {
	ctxOrgAdminAuth := testbench.ContextWithHeaders(context.Background(), map[string]string{
		"Cookie":               s.adminCookie,
		consts.RequestIDHeader: "test-request-id",
	})
	s.Run("1. create and list webhooks successfully", func() {
		createWebhookResp, err := s.testBench.AdminClient.CreateWebhook(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateWebhookRequest{
			Body: &frontierv1beta1.WebhookRequestBody{
				Description:      "webhook 1",
				Url:              "https://webhook-1.raystack.io",
				SubscribedEvents: []string{},
				Headers: map[string]string{
					"Authorization": "Bearer token",
				},
			},
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(createWebhookResp)
		s.Assert().NotNil(createWebhookResp.Msg.GetWebhook().GetSecrets())

		listWebhookResp, err := s.testBench.AdminClient.ListWebhooks(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListWebhooksRequest{}))
		s.Assert().NoError(err)
		s.Assert().NotNil(listWebhookResp)
		s.Assert().Equal("webhook 1", listWebhookResp.Msg.GetWebhooks()[0].GetDescription())
		s.Assert().Equal("https://webhook-1.raystack.io", listWebhookResp.Msg.GetWebhooks()[0].GetUrl())
		s.Assert().Nil(listWebhookResp.Msg.GetWebhooks()[0].GetSecrets())
	})
	s.Run("2. registering a webhook should start receiving events", func() {
		var rawBody []byte
		var body frontierv1beta1.WebhookEvent
		var authHeader string
		var signatureHeader string

		// create a test http server and use the generated endpoint to pass as webhook url
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost {
				var err error
				rawBody, err = io.ReadAll(r.Body)
				s.Assert().NoError(err)

				authHeader = r.Header.Get("Authorization")
				signatureHeader = r.Header.Get("X-Signature")

				w.WriteHeader(http.StatusOK)
				return
			}
			w.WriteHeader(http.StatusMethodNotAllowed)
		}))
		defer server.Close()

		createWebhookResp, err := s.testBench.AdminClient.CreateWebhook(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateWebhookRequest{
			Body: &frontierv1beta1.WebhookRequestBody{
				Description:      "webhook 2",
				Url:              server.URL,
				SubscribedEvents: []string{"app.organization.created"},
				Headers: map[string]string{
					"Authorization": "Bearer test",
				},
			},
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(createWebhookResp)

		// create a new org
		createOrgResp, err := s.testBench.Client.CreateOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationRequest{
			Body: &frontierv1beta1.OrganizationRequestBody{
				Title: "org webhook 1",
				Name:  "org-webhook-1",
			},
		}))
		s.Assert().NoError(err)
		s.Assert().NotNil(createOrgResp)

		// wait for webhook to receive the event
		s.Assert().Eventually(func() bool {
			return rawBody != nil
		}, 5*time.Second, time.Millisecond*10)

		err = json.Unmarshal(rawBody, &body)
		s.Assert().NoError(err)
		s.Assert().Equal("app.organization.created", body.GetAction())
		s.Assert().Equal("Bearer test", authHeader)

		signatureHash := strings.Split(signatureHeader, "=")
		s.Assert().Len(signatureHash, 2)

		parsedEvent, err := webhook.ParseAndValidateEvent(rawBody, createWebhookResp.Msg.GetWebhook().GetSecrets()[0].GetValue(), signatureHash[1])
		s.Assert().NoError(err)
		s.Assert().NotNil(parsedEvent)
	})
}

// TestOrganizationRoleDeleteInUse asserts that a role still referenced by a
// policy cannot be deleted (FailedPrecondition), nothing is torn down while it's
// in use, and once the policy is removed the role deletes cleanly with no
// leftover permission tuples (gap #1661.1).
func (s *APIRegressionTestSuite) TestOrganizationRoleDeleteInUse() {
	ctxOrgAdminAuth := testbench.ContextWithAuth(context.Background(), s.adminCookie)

	createOrgResp, err := s.testBench.Client.CreateOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationRequest{
		Body: &frontierv1beta1.OrganizationRequestBody{
			Name: "org-role-delete-in-use",
		},
	}))
	s.Require().NoError(err)
	orgID := createOrgResp.Msg.GetOrganization().GetId()

	createRoleResp, err := s.testBench.Client.CreateOrganizationRole(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationRoleRequest{
		OrgId: orgID,
		Body: &frontierv1beta1.RoleRequestBody{
			Title:       "in use role",
			Name:        "in_use_role",
			Scopes:      []string{"app/organization"},
			Permissions: []string{"app.organization.grouplist"},
		},
	}))
	s.Require().NoError(err)
	roleID := createRoleResp.Msg.GetRole().GetId()

	createUserResp, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{
		Body: &frontierv1beta1.UserRequestBody{
			Title: "in use role user",
			Email: "user-role-delete-in-use@raystack.org",
			Name:  "user_role_delete_in_use",
		},
	}))
	s.Require().NoError(err)

	createPolicyResp, err := s.testBench.Client.CreatePolicy(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreatePolicyRequest{
		Body: &frontierv1beta1.PolicyRequestBody{
			RoleId:    roleID,
			Resource:  schema.JoinNamespaceAndResourceID(schema.OrganizationNamespace, orgID),
			Principal: schema.JoinNamespaceAndResourceID(schema.UserPrincipal, createUserResp.Msg.GetUser().GetId()),
		},
	}))
	s.Require().NoError(err)
	policyID := createPolicyResp.Msg.GetPolicy().GetId()

	roleHasPermTuples := func() bool {
		resp, err := s.testBench.AdminClient.ListRelations(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListRelationsRequest{
			Object: schema.JoinNamespaceAndResourceID(schema.RoleNamespace, roleID),
		}))
		s.Require().NoError(err)
		return len(resp.Msg.GetRelations()) > 0
	}
	rolebindingHasTuples := func() bool {
		resp, err := s.testBench.AdminClient.ListRelations(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListRelationsRequest{
			Object: schema.JoinNamespaceAndResourceID(schema.RoleBindingNamespace, policyID),
		}))
		s.Require().NoError(err)
		return len(resp.Msg.GetRelations()) > 0
	}

	// the policy wrote rolebinding tuples (incl. the #role link to this role)
	s.Assert().True(rolebindingHasTuples())

	// deleting a role that is still referenced by a policy must be rejected
	_, err = s.testBench.Client.DeleteOrganizationRole(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DeleteOrganizationRoleRequest{
		OrgId: orgID,
		Id:    roleID,
	}))
	s.Require().Error(err)
	s.Assert().Equal(connect.CodeFailedPrecondition, connect.CodeOf(err))

	// nothing should have been torn down: role still exists and its perm tuples remain
	_, err = s.testBench.Client.GetOrganizationRole(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetOrganizationRoleRequest{
		OrgId: orgID,
		Id:    roleID,
	}))
	s.Assert().NoError(err)
	s.Assert().True(roleHasPermTuples())

	// remove the policy: this clears its rolebinding tuples (incl. the #role link)
	_, err = s.testBench.Client.DeletePolicy(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DeletePolicyRequest{
		Id: policyID,
	}))
	s.Require().NoError(err)
	s.Assert().False(rolebindingHasTuples())

	// with no policy referencing it, the role now deletes cleanly
	_, err = s.testBench.Client.DeleteOrganizationRole(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DeleteOrganizationRoleRequest{
		OrgId: orgID,
		Id:    roleID,
	}))
	s.Require().NoError(err)

	// after a successful delete, no role->permission tuples should linger
	s.Assert().False(roleHasPermTuples())

	// the deleted role is hidden from reads and cannot be deleted twice
	_, err = s.testBench.Client.GetOrganizationRole(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetOrganizationRoleRequest{
		OrgId: orgID,
		Id:    roleID,
	}))
	s.Require().Error(err)
	s.Assert().Equal(connect.CodeNotFound, connect.CodeOf(err))
	_, err = s.testBench.Client.DeleteOrganizationRole(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DeleteOrganizationRoleRequest{
		OrgId: orgID,
		Id:    roleID,
	}))
	s.Require().Error(err)
	s.Assert().Equal(connect.CodeNotFound, connect.CodeOf(err))

	// the name is free again and lands on a new row
	recreateResp, err := s.testBench.Client.CreateOrganizationRole(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationRoleRequest{
		OrgId: orgID,
		Body: &frontierv1beta1.RoleRequestBody{
			Title:       "in use role",
			Name:        "in_use_role",
			Scopes:      []string{"app/organization"},
			Permissions: []string{"app.organization.grouplist"},
		},
	}))
	s.Require().NoError(err)
	s.Assert().NotEqual(roleID, recreateResp.Msg.GetRole().GetId())

	// the org now holds a live role and a deleted one; the delete still goes through
	_, err = s.testBench.Client.DeleteOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DeleteOrganizationRequest{
		Id: orgID,
	}))
	s.Require().NoError(err)
}

func (s *APIRegressionTestSuite) TestOrganizationDeleteHidesTheOrgAndRemovesWhatItOwned() {
	ctxOrgAdminAuth := testbench.ContextWithAuth(context.Background(), s.adminCookie)

	createOrgResp, err := s.testBench.Client.CreateOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationRequest{
		Body: &frontierv1beta1.OrganizationRequestBody{
			Title: "org soft delete",
			Name:  "org-soft-delete",
		},
	}))
	s.Require().NoError(err)
	orgID := createOrgResp.Msg.GetOrganization().GetId()

	createDomainResp, err := s.testBench.Client.CreateOrganizationDomain(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationDomainRequest{
		OrgId:  orgID,
		Domain: "org-soft-delete.raystack.io",
	}))
	s.Require().NoError(err)
	domainID := createDomainResp.Msg.GetDomain().GetId()

	createResourceResp, err := s.testBench.Client.CreateOrganizationResource(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationResourceRequest{
		OrgId: orgID,
		Body:  &frontierv1beta1.ResourceRequestBody{Name: "store-1", Namespace: computeOrderNamespace},
	}))
	s.Require().NoError(err)
	creatorCanUpdateResource := func() bool {
		resp, err := s.testBench.AdminClient.CheckFederatedResourcePermission(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CheckFederatedResourcePermissionRequest{
			Resource:   schema.JoinNamespaceAndResourceID(computeOrderNamespace, createResourceResp.Msg.GetResource().GetId()),
			Permission: schema.UpdatePermission,
			Subject:    createResourceResp.Msg.GetResource().GetPrincipal(),
		}))
		s.Require().NoError(err)
		return resp.Msg.GetStatus()
	}
	s.Require().True(creatorCanUpdateResource())

	policiesResp, err := s.testBench.Client.ListPolicies(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListPoliciesRequest{OrgId: orgID}))
	s.Require().NoError(err)
	policiesOnOrgBeforeDelete := policiesResp.Msg.GetPolicies()
	s.Require().NotEmpty(policiesOnOrgBeforeDelete)

	_, err = s.testBench.Client.DeleteOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DeleteOrganizationRequest{Id: orgID}))
	s.Require().NoError(err)

	s.Run("no live policy names the org as its resource", func() {
		for _, policyBeforeDelete := range policiesOnOrgBeforeDelete {
			_, err := s.testBench.Client.GetPolicy(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetPolicyRequest{Id: policyBeforeDelete.GetId()}))
			s.Require().Error(err)
			s.Assert().Equal(connect.CodeNotFound, connect.CodeOf(err))
		}
	})

	s.Run("the org is hidden from the superuser listing", func() {
		listResp, err := s.testBench.AdminClient.ListAllOrganizations(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListAllOrganizationsRequest{}))
		s.Require().NoError(err)
		for _, org := range listResp.Msg.GetOrganizations() {
			s.Assert().NotEqual(orgID, org.GetId())
		}
	})

	s.Run("the org's domain is gone with it", func() {
		_, err := s.testBench.Client.GetOrganizationDomain(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetOrganizationDomainRequest{
			OrgId: orgID,
			Id:    domainID,
		}))
		s.Require().Error(err)
		s.Assert().Equal(connect.CodeNotFound, connect.CodeOf(err))
	})

	s.Run("the org's own resource is gone with it", func() {
		s.Assert().False(creatorCanUpdateResource())
	})

	s.Run("a second delete is refused", func() {
		_, err := s.testBench.Client.DeleteOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DeleteOrganizationRequest{Id: orgID}))
		s.Require().Error(err)
		s.Assert().Contains([]connect.Code{connect.CodeNotFound, connect.CodePermissionDenied}, connect.CodeOf(err))
	})

	s.Run("a new org can take the name", func() {
		recreateResp, err := s.testBench.Client.CreateOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationRequest{
			Body: &frontierv1beta1.OrganizationRequestBody{
				Title: "org soft delete again",
				Name:  "org-soft-delete",
			},
		}))
		s.Require().NoError(err)
		s.Assert().NotEqual(orgID, recreateResp.Msg.GetOrganization().GetId())
	})
}

func (s *APIRegressionTestSuite) TestOrganizationDeleteHidesItsKyc() {
	ctxOrgAdminAuth := testbench.ContextWithAuth(context.Background(), s.adminCookie)

	createOrgResp, err := s.testBench.Client.CreateOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationRequest{
		Body: &frontierv1beta1.OrganizationRequestBody{
			Title: "org kyc soft delete",
			Name:  "org-kyc-soft-delete",
		},
	}))
	s.Require().NoError(err)
	orgID := createOrgResp.Msg.GetOrganization().GetId()

	kycLink := "https://kyc.example/org-kyc-soft-delete"
	_, err = s.testBench.AdminClient.SetOrganizationKyc(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.SetOrganizationKycRequest{
		OrgId:  orgID,
		Status: true,
		Link:   kycLink,
	}))
	s.Require().NoError(err)

	getBeforeDeleteResp, err := s.testBench.Client.GetOrganizationKyc(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetOrganizationKycRequest{OrgId: orgID}))
	s.Require().NoError(err)
	s.Require().True(getBeforeDeleteResp.Msg.GetOrganizationKyc().GetStatus())
	s.Require().Equal(kycLink, getBeforeDeleteResp.Msg.GetOrganizationKyc().GetLink())

	listBeforeDeleteResp, err := s.testBench.AdminClient.ListOrganizationsKyc(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListOrganizationsKycRequest{}))
	s.Require().NoError(err)
	listedBeforeDelete := false
	for _, orgKyc := range listBeforeDeleteResp.Msg.GetOrganizationsKyc() {
		if orgKyc.GetOrgId() == orgID {
			listedBeforeDelete = true
			s.Require().True(orgKyc.GetStatus())
		}
	}
	s.Require().True(listedBeforeDelete)

	_, err = s.testBench.Client.DeleteOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DeleteOrganizationRequest{Id: orgID}))
	s.Require().NoError(err)

	s.Run("the deleted org is absent from the kyc list", func() {
		listResp, err := s.testBench.AdminClient.ListOrganizationsKyc(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListOrganizationsKycRequest{}))
		s.Require().NoError(err)
		for _, orgKyc := range listResp.Msg.GetOrganizationsKyc() {
			s.Assert().NotEqual(orgID, orgKyc.GetOrgId())
		}
	})

	s.Run("the kyc of the deleted org is no longer readable", func() {
		getResp, err := s.testBench.Client.GetOrganizationKyc(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetOrganizationKycRequest{OrgId: orgID}))
		if err != nil {
			s.Assert().Contains([]connect.Code{connect.CodeNotFound, connect.CodePermissionDenied}, connect.CodeOf(err))
			return
		}
		s.Assert().False(getResp.Msg.GetOrganizationKyc().GetStatus())
		s.Assert().Empty(getResp.Msg.GetOrganizationKyc().GetLink())
	})

	s.Run("the kyc row stays in the database marked deleted", func() {
		var liveRows, deletedRows int
		s.Require().NoError(s.dbc.GetContext(context.Background(), &liveRows,
			"SELECT count(*) FROM organizations_kyc WHERE org_id = $1 AND deleted_at IS NULL", orgID))
		s.Require().NoError(s.dbc.GetContext(context.Background(), &deletedRows,
			"SELECT count(*) FROM organizations_kyc WHERE org_id = $1 AND deleted_at IS NOT NULL", orgID))
		s.Assert().Equal(0, liveRows)
		s.Assert().Equal(1, deletedRows)
	})

	s.Run("kyc cannot be set on the deleted org", func() {
		_, err := s.testBench.AdminClient.SetOrganizationKyc(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.SetOrganizationKycRequest{
			OrgId:  orgID,
			Status: false,
		}))
		s.Require().Error(err)
		s.Assert().Equal(connect.CodeInvalidArgument, connect.CodeOf(err))
	})

	s.Run("a new org with the same name starts without kyc", func() {
		recreateResp, err := s.testBench.Client.CreateOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationRequest{
			Body: &frontierv1beta1.OrganizationRequestBody{
				Title: "org kyc soft delete again",
				Name:  "org-kyc-soft-delete",
			},
		}))
		s.Require().NoError(err)
		getResp, err := s.testBench.Client.GetOrganizationKyc(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetOrganizationKycRequest{
			OrgId: recreateResp.Msg.GetOrganization().GetId(),
		}))
		s.Require().NoError(err)
		s.Assert().False(getResp.Msg.GetOrganizationKyc().GetStatus())
		s.Assert().Empty(getResp.Msg.GetOrganizationKyc().GetLink())
	})
}

func (s *APIRegressionTestSuite) TestOrganizationDeleteAlsoDeletesDisabledProjectsAndGroups() {
	ctxOrgAdminAuth := testbench.ContextWithAuth(context.Background(), s.adminCookie)

	orgResp, err := s.testBench.Client.CreateOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationRequest{
		Body: &frontierv1beta1.OrganizationRequestBody{Title: "org-disabled-children", Name: "org-disabled-children"},
	}))
	s.Require().NoError(err)
	orgID := orgResp.Msg.GetOrganization().GetId()

	createProject := func(name string) string {
		resp, err := s.testBench.Client.CreateProject(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateProjectRequest{
			Body: &frontierv1beta1.ProjectRequestBody{Name: name, OrgId: orgID},
		}))
		s.Require().NoError(err)
		return resp.Msg.GetProject().GetId()
	}
	createGroup := func(name string) string {
		resp, err := s.testBench.Client.CreateGroup(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateGroupRequest{
			OrgId: orgID,
			Body:  &frontierv1beta1.GroupRequestBody{Name: name},
		}))
		s.Require().NoError(err)
		return resp.Msg.GetGroup().GetId()
	}

	enabledProjectID := createProject("enabled-project")
	disabledProjectID := createProject("disabled-project")
	enabledGroupID := createGroup("enabled-group")
	disabledGroupID := createGroup("disabled-group")

	resourceResp, err := s.testBench.Client.CreateProjectResource(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateProjectResourceRequest{
		ProjectId: disabledProjectID,
		Body:      &frontierv1beta1.ResourceRequestBody{Name: "disabled-project-order", Namespace: computeOrderNamespace},
	}))
	s.Require().NoError(err)
	disabledProjectResourceID := resourceResp.Msg.GetResource().GetId()

	_, err = s.testBench.Client.DisableProject(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DisableProjectRequest{Id: disabledProjectID}))
	s.Require().NoError(err)
	_, err = s.testBench.Client.DisableGroup(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DisableGroupRequest{Id: disabledGroupID}))
	s.Require().NoError(err)

	policyIDs := func(req *frontierv1beta1.ListPoliciesRequest) []string {
		resp, err := s.testBench.Client.ListPolicies(ctxOrgAdminAuth, connect.NewRequest(req))
		s.Require().NoError(err)
		ids := []string{}
		for _, p := range resp.Msg.GetPolicies() {
			ids = append(ids, p.GetId())
		}
		return ids
	}
	disabledProjectPolicyIDs := policyIDs(&frontierv1beta1.ListPoliciesRequest{ProjectId: disabledProjectID})
	disabledGroupPolicyIDs := policyIDs(&frontierv1beta1.ListPoliciesRequest{GroupId: disabledGroupID})
	s.Require().NotEmpty(disabledProjectPolicyIDs)
	s.Require().NotEmpty(disabledGroupPolicyIDs)

	_, err = s.testBench.Client.CreatePolicy(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreatePolicyRequest{
		Body: &frontierv1beta1.PolicyRequestBody{
			RoleId:    schema.RoleOrganizationViewer,
			Resource:  schema.JoinNamespaceAndResourceID(schema.OrganizationNamespace, orgID),
			Principal: schema.JoinNamespaceAndResourceID(schema.GroupPrincipal, disabledGroupID),
		},
	}))
	s.Require().NoError(err)

	enabledProjects, err := s.testBench.AdminClient.ListProjects(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListProjectsRequest{OrgId: orgID}))
	s.Require().NoError(err)
	s.Require().Len(enabledProjects.Msg.GetProjects(), 1)
	s.Require().Equal(enabledProjectID, enabledProjects.Msg.GetProjects()[0].GetId())
	enabledGroups, err := s.testBench.AdminClient.ListGroups(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListGroupsRequest{OrgId: orgID}))
	s.Require().NoError(err)
	s.Require().Len(enabledGroups.Msg.GetGroups(), 1)
	s.Require().Equal(enabledGroupID, enabledGroups.Msg.GetGroups()[0].GetId())
	disabledProjects, err := s.testBench.AdminClient.ListProjects(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListProjectsRequest{OrgId: orgID, State: "disabled"}))
	s.Require().NoError(err)
	s.Require().Len(disabledProjects.Msg.GetProjects(), 1)
	s.Require().Equal(disabledProjectID, disabledProjects.Msg.GetProjects()[0].GetId())
	disabledGroups, err := s.testBench.AdminClient.ListGroups(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListGroupsRequest{OrgId: orgID, State: "disabled"}))
	s.Require().NoError(err)
	s.Require().Len(disabledGroups.Msg.GetGroups(), 1)
	s.Require().Equal(disabledGroupID, disabledGroups.Msg.GetGroups()[0].GetId())

	_, err = s.testBench.Client.DeleteOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DeleteOrganizationRequest{Id: orgID}))
	s.Require().NoError(err)

	s.Run("no project row of the org is left, disabled ones included", func() {
		for _, state := range []string{"", "disabled"} {
			resp, err := s.testBench.AdminClient.ListProjects(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListProjectsRequest{OrgId: orgID, State: state}))
			s.Require().NoError(err)
			s.Assert().Empty(resp.Msg.GetProjects(), "state %q", state)
		}
	})

	s.Run("no group of the org is listed, disabled ones included", func() {
		for _, state := range []string{"", "disabled"} {
			resp, err := s.testBench.AdminClient.ListGroups(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListGroupsRequest{OrgId: orgID, State: state}))
			s.Require().NoError(err)
			s.Assert().Empty(resp.Msg.GetGroups(), "state %q", state)
		}
	})

	s.Run("both groups stay in the database marked deleted, with no live policy on or naming them", func() {
		for _, id := range []string{enabledGroupID, disabledGroupID} {
			var deletedRows, livePolicies int
			s.Require().NoError(s.dbc.GetContext(context.Background(), &deletedRows,
				"SELECT count(*) FROM groups WHERE id = $1 AND deleted_at IS NOT NULL", id))
			s.Require().NoError(s.dbc.GetContext(context.Background(), &livePolicies,
				"SELECT count(*) FROM policies WHERE (resource_id = $1 OR principal_id = $1) AND deleted_at IS NULL", id))
			s.Assert().Equal(1, deletedRows, "group %s", id)
			s.Assert().Equal(0, livePolicies, "group %s", id)
		}
	})

	s.Run("no policy of the disabled project or group is left", func() {
		for _, id := range append(disabledProjectPolicyIDs, disabledGroupPolicyIDs...) {
			_, err := s.testBench.Client.GetPolicy(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetPolicyRequest{Id: id}))
			s.Require().Error(err)
			s.Assert().Equal(connect.CodeNotFound, connect.CodeOf(err))
		}
	})

	s.Run("the disabled project and its resource stay in the database marked deleted", func() {
		var deletedProjects, deletedResources int
		s.Require().NoError(s.dbc.GetContext(context.Background(), &deletedProjects,
			"SELECT count(*) FROM projects WHERE id = $1 AND deleted_at IS NOT NULL", disabledProjectID))
		s.Require().NoError(s.dbc.GetContext(context.Background(), &deletedResources,
			"SELECT count(*) FROM resources WHERE id = $1 AND deleted_at IS NOT NULL", disabledProjectResourceID))
		s.Assert().Equal(1, deletedProjects)
		s.Assert().Equal(1, deletedResources)
	})

	s.Run("each project of the org is published as an app.project.deleted event", func() {
		for _, id := range []string{enabledProjectID, disabledProjectID} {
			var events int
			s.Require().NoError(s.dbc.GetContext(context.Background(), &events,
				"SELECT count(*) FROM auditlogs WHERE action = $1 AND org_id = $2 AND target->>'ID' = $3",
				"app.project.deleted", orgID, id))
			s.Assert().Equal(1, events, id)
		}
	})

	s.Run("the org is gone, a second delete is refused", func() {
		_, err := s.testBench.Client.DeleteOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DeleteOrganizationRequest{Id: orgID}))
		s.Require().Error(err)
		s.Assert().Contains([]connect.Code{connect.CodeNotFound, connect.CodePermissionDenied}, connect.CodeOf(err))
	})
}

func (s *APIRegressionTestSuite) TestOrganizationDeleteLeavesNoAccessAndNoLivePolicy() {
	ctxOrgAdminAuth := testbench.ContextWithAuth(context.Background(), s.adminCookie)

	createOrgResp, err := s.testBench.Client.CreateOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationRequest{
		Body: &frontierv1beta1.OrganizationRequestBody{Title: "org delete access", Name: "org-delete-access"},
	}))
	s.Require().NoError(err)
	orgID := createOrgResp.Msg.GetOrganization().GetId()

	createProject := func(name string) string {
		resp, err := s.testBench.Client.CreateProject(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateProjectRequest{
			Body: &frontierv1beta1.ProjectRequestBody{Name: name, OrgId: orgID},
		}))
		s.Require().NoError(err)
		return resp.Msg.GetProject().GetId()
	}
	projectID := createProject("org-delete-access-project")
	disabledProjectID := createProject("org-delete-access-disabled-project")

	createOrderResp, err := s.testBench.Client.CreateProjectResource(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateProjectResourceRequest{
		ProjectId: projectID,
		Body:      &frontierv1beta1.ResourceRequestBody{Name: "org-delete-access-order", Namespace: computeOrderNamespace},
	}))
	s.Require().NoError(err)
	orderID := createOrderResp.Msg.GetResource().GetId()

	createUser := func(name string) string {
		resp, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{
			Body: &frontierv1beta1.UserRequestBody{Email: name + "@raystack.org", Name: name},
		}))
		s.Require().NoError(err)
		return resp.Msg.GetUser().GetId()
	}
	ownerID := createUser("org-delete-access-owner")
	memberID := createUser("org-delete-access-member")
	projectUserID := createUser("org-delete-access-project-user")
	groupMemberID := createUser("org-delete-access-group-member")
	orderViewerID := createUser("org-delete-access-order-viewer")

	addOrgMembersResp, err := s.testBench.AdminClient.AddOrganizationMembers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.AddOrganizationMembersRequest{
		OrgId: orgID,
		Members: []*frontierv1beta1.OrgMemberEntry{
			{UserId: ownerID, RoleId: s.orgOwnerRole},
			{UserId: memberID, RoleId: s.orgViewerRole},
			{UserId: groupMemberID, RoleId: s.orgViewerRole},
		},
	}))
	requireAddOrgMembersSuccess(s.T(), addOrgMembersResp, err)

	createGroupResp, err := s.testBench.Client.CreateGroup(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateGroupRequest{
		OrgId: orgID,
		Body:  &frontierv1beta1.GroupRequestBody{Name: "org-delete-access-group"},
	}))
	s.Require().NoError(err)
	groupID := createGroupResp.Msg.GetGroup().GetId()
	_, err = s.testBench.Client.SetGroupMemberRole(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.SetGroupMemberRoleRequest{
		GroupId:       groupID,
		PrincipalId:   groupMemberID,
		PrincipalType: schema.UserPrincipal,
		RoleId:        s.groupMemberRole,
	}))
	s.Require().NoError(err)

	createServiceUserResp, err := s.testBench.Client.CreateServiceUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateServiceUserRequest{
		OrgId: orgID,
	}))
	s.Require().NoError(err)
	serviceUserID := createServiceUserResp.Msg.GetServiceuser().GetId()

	projectResource := schema.JoinNamespaceAndResourceID(schema.ProjectNamespace, projectID)
	orderResource := schema.JoinNamespaceAndResourceID(computeOrderNamespace, orderID)
	for _, p := range []struct{ role, resource, principal string }{
		{schema.RoleProjectViewer, projectResource, schema.JoinNamespaceAndResourceID(schema.UserPrincipal, projectUserID)},
		{schema.RoleProjectViewer, projectResource, schema.JoinNamespaceAndResourceID(schema.GroupPrincipal, groupID)},
		{schema.RoleProjectViewer, projectResource, schema.JoinNamespaceAndResourceID(schema.ServiceUserPrincipal, serviceUserID)},
		{computeViewerRoleName, orderResource, schema.JoinNamespaceAndResourceID(schema.UserPrincipal, orderViewerID)},
	} {
		_, err := s.testBench.Client.CreatePolicy(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreatePolicyRequest{
			Body: &frontierv1beta1.PolicyRequestBody{RoleId: p.role, Resource: p.resource, Principal: p.principal},
		}))
		s.Require().NoError(err)
	}

	_, err = s.testBench.Client.DisableProject(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DisableProjectRequest{Id: disabledProjectID}))
	s.Require().NoError(err)

	objects := map[string]string{
		"org":              schema.JoinNamespaceAndResourceID(schema.OrganizationNamespace, orgID),
		"project":          projectResource,
		"disabled project": schema.JoinNamespaceAndResourceID(schema.ProjectNamespace, disabledProjectID),
		"group":            schema.JoinNamespaceAndResourceID(schema.GroupNamespace, groupID),
		"order":            orderResource,
	}
	subjects := map[string]string{
		"org owner":    schema.JoinNamespaceAndResourceID(schema.UserPrincipal, ownerID),
		"org member":   schema.JoinNamespaceAndResourceID(schema.UserPrincipal, memberID),
		"project user": schema.JoinNamespaceAndResourceID(schema.UserPrincipal, projectUserID),
		"group member": schema.JoinNamespaceAndResourceID(schema.UserPrincipal, groupMemberID),
		"service user": schema.JoinNamespaceAndResourceID(schema.ServiceUserPrincipal, serviceUserID),
		"order viewer": schema.JoinNamespaceAndResourceID(schema.UserPrincipal, orderViewerID),
	}
	canGet := func(subject, object string) bool {
		resp, err := s.testBench.AdminClient.CheckFederatedResourcePermission(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CheckFederatedResourcePermissionRequest{
			Resource:   object,
			Permission: schema.GetPermission,
			Subject:    subject,
		}))
		s.Require().NoError(err)
		return resp.Msg.GetStatus()
	}
	for subject, objectNames := range map[string][]string{
		"org owner":    {"org", "project", "disabled project", "group", "order"},
		"org member":   {"org"},
		"project user": {"project"},
		"group member": {"org", "project", "group"},
		"service user": {"project"},
		"order viewer": {"order"},
	} {
		for _, object := range objectNames {
			s.Require().Truef(canGet(subjects[subject], objects[object]), "%s on the %s before the delete", subject, object)
		}
	}

	groupRelations := func() []*frontierv1beta1.Relation {
		resp, err := s.testBench.AdminClient.ListRelations(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.ListRelationsRequest{Object: objects["group"]}))
		s.Require().NoError(err)
		return resp.Msg.GetRelations()
	}
	s.Require().Truef(slices.ContainsFunc(groupRelations(), func(r *frontierv1beta1.Relation) bool {
		return r.GetRelation() == schema.MemberRelationName && r.GetSubject() == subjects["group member"]
	}), "the group member's %s relation on the group before the delete", schema.MemberRelationName)

	livePoliciesOn := func(id string) int {
		var n int
		s.Require().NoError(s.dbc.GetContext(context.Background(), &n,
			"SELECT count(*) FROM policies WHERE resource_id = $1 AND deleted_at IS NULL", id))
		return n
	}
	livePoliciesNaming := func(id string) int {
		var n int
		s.Require().NoError(s.dbc.GetContext(context.Background(), &n,
			"SELECT count(*) FROM policies WHERE principal_id = $1 AND deleted_at IS NULL", id))
		return n
	}
	policyResources := map[string]string{
		"org": orgID, "project": projectID, "disabled project": disabledProjectID, "group": groupID, "order": orderID,
	}
	policyPrincipals := map[string]string{"group": groupID, "service user": serviceUserID}
	for name, id := range policyResources {
		s.Require().Positivef(livePoliciesOn(id), "live policies on the %s before the delete", name)
	}
	for name, id := range policyPrincipals {
		s.Require().Positivef(livePoliciesNaming(id), "live policies naming the %s before the delete", name)
	}

	_, err = s.testBench.Client.DeleteOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DeleteOrganizationRequest{Id: orgID}))
	s.Require().NoError(err)

	s.Run("nobody who had access can get the org, its projects, its group or the order", func() {
		for subject, subjectID := range subjects {
			for object, objectID := range objects {
				s.Assert().Falsef(canGet(subjectID, objectID), "%s on the %s after the delete", subject, object)
			}
		}
	})

	s.Run("no live policy is left on the org, its projects, its group or the order", func() {
		for name, id := range policyResources {
			s.Assert().Zerof(livePoliciesOn(id), "live policies on the %s after the delete", name)
		}
	})

	s.Run("no live policy names the deleted group or service user", func() {
		for name, id := range policyPrincipals {
			s.Assert().Zerof(livePoliciesNaming(id), "live policies naming the %s after the delete", name)
		}
	})

	s.Run("no relation is left on the deleted group", func() {
		s.Assert().Empty(groupRelations())
	})

	s.Run("the org and everything removed with it stay in the database marked deleted", func() {
		for _, row := range []struct{ name, query, id string }{
			{"org", "SELECT count(*) FROM organizations WHERE id = $1 AND deleted_at IS NOT NULL", orgID},
			{"project", "SELECT count(*) FROM projects WHERE id = $1 AND deleted_at IS NOT NULL", projectID},
			{"disabled project", "SELECT count(*) FROM projects WHERE id = $1 AND deleted_at IS NOT NULL", disabledProjectID},
			{"group", "SELECT count(*) FROM groups WHERE id = $1 AND deleted_at IS NOT NULL", groupID},
			{"service user", "SELECT count(*) FROM serviceusers WHERE id = $1 AND deleted_at IS NOT NULL", serviceUserID},
			{"order", "SELECT count(*) FROM resources WHERE id = $1 AND deleted_at IS NOT NULL", orderID},
		} {
			var n int
			s.Require().NoError(s.dbc.GetContext(context.Background(), &n, row.query, row.id))
			s.Assert().Equalf(1, n, "the %s row is kept and marked deleted", row.name)
		}
	})
}

func (s *APIRegressionTestSuite) TestProjectDeleteKeepsTheRowAndRemovesAccess() {
	ctxOrgAdminAuth := testbench.ContextWithAuth(context.Background(), s.adminCookie)

	createOrgResp, err := s.testBench.Client.CreateOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationRequest{
		Body: &frontierv1beta1.OrganizationRequestBody{
			Title: "org project soft delete",
			Name:  "org-project-soft-delete",
		},
	}))
	s.Require().NoError(err)
	orgID := createOrgResp.Msg.GetOrganization().GetId()

	createProjectResp, err := s.testBench.Client.CreateProject(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateProjectRequest{
		Body: &frontierv1beta1.ProjectRequestBody{
			Name:  "project-soft-delete",
			Title: "project soft delete",
			OrgId: orgID,
		},
	}))
	s.Require().NoError(err)
	projectID := createProjectResp.Msg.GetProject().GetId()
	projectResource := schema.JoinNamespaceAndResourceID(schema.ProjectNamespace, projectID)

	createResourceResp, err := s.testBench.Client.CreateProjectResource(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateProjectResourceRequest{
		ProjectId: projectID,
		Body:      &frontierv1beta1.ResourceRequestBody{Name: "project-soft-delete-volume", Namespace: computeVolumeNamespace},
	}))
	s.Require().NoError(err)
	resourceID := createResourceResp.Msg.GetResource().GetId()

	createUser := func(name string) string {
		resp, err := s.testBench.Client.CreateUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateUserRequest{
			Body: &frontierv1beta1.UserRequestBody{
				Email: name + "@raystack.org",
				Name:  name,
			},
		}))
		s.Require().NoError(err)
		return resp.Msg.GetUser().GetId()
	}
	ownerID := createUser("project-soft-delete-owner")
	viewerID := createUser("project-soft-delete-viewer")
	groupMemberID := createUser("project-soft-delete-group-member")

	addOrgMembersResp, err := s.testBench.AdminClient.AddOrganizationMembers(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.AddOrganizationMembersRequest{
		OrgId: orgID,
		Members: []*frontierv1beta1.OrgMemberEntry{
			{UserId: ownerID, RoleId: s.orgOwnerRole},
			{UserId: groupMemberID, RoleId: s.orgViewerRole},
		},
	}))
	requireAddOrgMembersSuccess(s.T(), addOrgMembersResp, err)

	createGroupResp, err := s.testBench.Client.CreateGroup(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateGroupRequest{
		OrgId: orgID,
		Body:  &frontierv1beta1.GroupRequestBody{Name: "project-soft-delete-group"},
	}))
	s.Require().NoError(err)
	groupID := createGroupResp.Msg.GetGroup().GetId()
	_, err = s.testBench.Client.SetGroupMemberRole(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.SetGroupMemberRoleRequest{
		GroupId:       groupID,
		PrincipalId:   groupMemberID,
		PrincipalType: schema.UserPrincipal,
		RoleId:        s.groupMemberRole,
	}))
	s.Require().NoError(err)

	createServiceUserResp, err := s.testBench.Client.CreateServiceUser(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateServiceUserRequest{
		OrgId: orgID,
	}))
	s.Require().NoError(err)
	serviceUserID := createServiceUserResp.Msg.GetServiceuser().GetId()

	var createdPolicyIDs []string
	for _, principal := range []string{
		schema.JoinNamespaceAndResourceID(schema.UserPrincipal, viewerID),
		schema.JoinNamespaceAndResourceID(schema.GroupPrincipal, groupID),
		schema.JoinNamespaceAndResourceID(schema.ServiceUserPrincipal, serviceUserID),
	} {
		resp, err := s.testBench.Client.CreatePolicy(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreatePolicyRequest{
			Body: &frontierv1beta1.PolicyRequestBody{
				RoleId:    schema.RoleProjectViewer,
				Resource:  projectResource,
				Principal: principal,
			},
		}))
		s.Require().NoError(err)
		createdPolicyIDs = append(createdPolicyIDs, resp.Msg.GetPolicy().GetId())
	}

	subjects := map[string]string{
		"org owner":    schema.JoinNamespaceAndResourceID(schema.UserPrincipal, ownerID),
		"user":         schema.JoinNamespaceAndResourceID(schema.UserPrincipal, viewerID),
		"group member": schema.JoinNamespaceAndResourceID(schema.UserPrincipal, groupMemberID),
		"service user": schema.JoinNamespaceAndResourceID(schema.ServiceUserPrincipal, serviceUserID),
	}
	canGetProject := func(subject string) bool {
		resp, err := s.testBench.AdminClient.CheckFederatedResourcePermission(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CheckFederatedResourcePermissionRequest{
			Resource:   projectResource,
			Permission: schema.GetPermission,
			Subject:    subject,
		}))
		s.Require().NoError(err)
		return resp.Msg.GetStatus()
	}
	for name, subject := range subjects {
		s.Require().Truef(canGetProject(subject), "%s before the delete", name)
	}

	var policyIDs []string
	for _, p := range livePoliciesMatching(s.T(), ctxOrgAdminAuth, s.testBench.Client, &frontierv1beta1.ListPoliciesRequest{ProjectId: projectID}) {
		policyIDs = append(policyIDs, p.GetId())
	}
	s.Require().Subset(policyIDs, createdPolicyIDs)

	_, err = s.testBench.Client.DeleteProject(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DeleteProjectRequest{Id: projectID}))
	s.Require().NoError(err)

	s.Run("nobody who had access can get the project", func() {
		for name, subject := range subjects {
			s.Assert().Falsef(canGetProject(subject), "%s after the delete", name)
		}
	})

	s.Run("every policy on the project is marked deleted", func() {
		for _, id := range policyIDs {
			_, err := s.testBench.Client.GetPolicy(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetPolicyRequest{Id: id}))
			s.Require().Error(err)
			s.Assert().Equal(connect.CodeNotFound, connect.CodeOf(err))

			var deletedRows int
			s.Require().NoError(s.dbc.GetContext(context.Background(), &deletedRows,
				"SELECT count(*) FROM policies WHERE id = $1 AND deleted_at IS NOT NULL", id))
			s.Assert().Equal(1, deletedRows)
		}

		var liveRows int
		s.Require().NoError(s.dbc.GetContext(context.Background(), &liveRows,
			"SELECT count(*) FROM policies WHERE resource_type = $1 AND resource_id = $2 AND deleted_at IS NULL",
			schema.ProjectNamespace, projectID))
		s.Assert().Equal(0, liveRows)
	})

	s.Run("the project row stays in the database marked deleted", func() {
		var deletedRows int
		s.Require().NoError(s.dbc.GetContext(context.Background(), &deletedRows,
			"SELECT count(*) FROM projects WHERE id = $1 AND deleted_at IS NOT NULL", projectID))
		s.Assert().Equal(1, deletedRows)
	})

	s.Run("the project's resource stays in the database marked deleted", func() {
		var deletedRows int
		s.Require().NoError(s.dbc.GetContext(context.Background(), &deletedRows,
			"SELECT count(*) FROM resources WHERE id = $1 AND deleted_at IS NOT NULL", resourceID))
		s.Assert().Equal(1, deletedRows)
	})

	s.Run("the delete is published as an app.project.deleted event", func() {
		var events int
		s.Require().NoError(s.dbc.GetContext(context.Background(), &events,
			"SELECT count(*) FROM auditlogs WHERE action = $1 AND org_id = $2 AND target->>'ID' = $3",
			"app.project.deleted", orgID, projectID))
		s.Assert().Equal(1, events)
	})

	s.Run("a second delete is refused", func() {
		_, err := s.testBench.Client.DeleteProject(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DeleteProjectRequest{Id: projectID}))
		s.Require().Error(err)
		s.Assert().Contains([]connect.Code{connect.CodeNotFound, connect.CodePermissionDenied}, connect.CodeOf(err))
	})

	s.Run("a new project can take the name", func() {
		recreateResp, err := s.testBench.Client.CreateProject(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateProjectRequest{
			Body: &frontierv1beta1.ProjectRequestBody{
				Name:  "project-soft-delete",
				Title: "project soft delete again",
				OrgId: orgID,
			},
		}))
		s.Require().NoError(err)
		s.Assert().NotEqual(projectID, recreateResp.Msg.GetProject().GetId())
	})
}

func (s *APIRegressionTestSuite) TestProjectDeleteRefusedWhileResourcesBlock() {
	ctxOrgAdminAuth := testbench.ContextWithAuth(context.Background(), s.adminCookie)

	createOrgResp, err := s.testBench.Client.CreateOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationRequest{
		Body: &frontierv1beta1.OrganizationRequestBody{
			Title: "org project delete blockers",
			Name:  "org-project-delete-blockers",
		},
	}))
	s.Require().NoError(err)
	orgID := createOrgResp.Msg.GetOrganization().GetId()

	createProjectWithOrder := func(name string) (string, string) {
		projectResp, err := s.testBench.Client.CreateProject(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateProjectRequest{
			Body: &frontierv1beta1.ProjectRequestBody{Name: name, OrgId: orgID},
		}))
		s.Require().NoError(err)
		projectID := projectResp.Msg.GetProject().GetId()
		resourceResp, err := s.testBench.Client.CreateProjectResource(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateProjectResourceRequest{
			ProjectId: projectID,
			Body:      &frontierv1beta1.ResourceRequestBody{Name: name + "-order", Namespace: computeOrderNamespace},
		}))
		s.Require().NoError(err)
		return projectID, resourceResp.Msg.GetResource().GetId()
	}
	deleteProject := func(id string) error {
		_, err := s.testBench.Client.DeleteProject(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DeleteProjectRequest{Id: id}))
		return err
	}
	checkProject := func(id string) *frontierv1beta1.CheckProjectDeleteResponse {
		resp, err := s.testBench.Client.CheckProjectDelete(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CheckProjectDeleteRequest{Id: id}))
		s.Require().NoError(err)
		return resp.Msg
	}
	emptiedID, orderID := createProjectWithOrder("project-blockers-emptied")
	keptID, _ := createProjectWithOrder("project-blockers-kept")

	s.Run("the check reports the blocker with its count", func() {
		resp := checkProject(emptiedID)
		s.Assert().False(resp.GetCanDelete())
		s.Require().Len(resp.GetBlockers(), 1)
		s.Assert().Equal(deleter.BlockerResourcesExist, resp.GetBlockers()[0].GetType())
		s.Assert().Equal(computeOrderNamespace, resp.GetBlockers()[0].GetSubject())
		s.Assert().Equal(deleter.SubjectResourceNamespace, resp.GetBlockers()[0].GetSubjectType())
		s.Assert().Equal(int32(1), resp.GetBlockers()[0].GetCount())
	})

	s.Run("a project with a blocking resource is refused with the blocker", func() {
		err := deleteProject(emptiedID)
		var connectErr *connect.Error
		s.Require().ErrorAs(err, &connectErr)
		s.Assert().Equal(connect.CodeFailedPrecondition, connectErr.Code())
		s.Assert().Equal("project cannot be deleted yet", connectErr.Message())

		s.Require().Len(connectErr.Details(), 1)
		detail, err := connectErr.Details()[0].Value()
		s.Require().NoError(err)
		failure, ok := detail.(*errdetails.PreconditionFailure)
		s.Require().True(ok)
		s.Require().Len(failure.GetViolations(), 1)
		s.Assert().Equal(deleter.BlockerResourcesExist, failure.GetViolations()[0].GetType())
		s.Assert().Equal(computeOrderNamespace, failure.GetViolations()[0].GetSubject())

		_, err = s.testBench.Client.GetProject(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetProjectRequest{Id: emptiedID}))
		s.Assert().NoError(err)
	})

	s.Run("the project can be deleted once the resource is gone", func() {
		_, err := s.testBench.Client.DeleteProjectResource(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DeleteProjectResourceRequest{
			ProjectId: emptiedID,
			Id:        orderID,
		}))
		s.Require().NoError(err)
		s.Assert().True(checkProject(emptiedID).GetCanDelete())
		s.Assert().NoError(deleteProject(emptiedID))
	})

	s.Run("the org can be deleted while its project still holds the resource", func() {
		s.Require().Error(deleteProject(keptID))
		_, err := s.testBench.Client.DeleteOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DeleteOrganizationRequest{Id: orgID}))
		s.Assert().NoError(err)
	})
}

func (s *APIRegressionTestSuite) TestOrganizationDeleteRefusedWhileResourcesBlock() {
	ctxOrgAdminAuth := testbench.ContextWithAuth(context.Background(), s.adminCookie)

	createOrgResp, err := s.testBench.Client.CreateOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationRequest{
		Body: &frontierv1beta1.OrganizationRequestBody{
			Title: "org delete blockers",
			Name:  "org-delete-blockers",
		},
	}))
	s.Require().NoError(err)
	orgID := createOrgResp.Msg.GetOrganization().GetId()

	projectResp, err := s.testBench.Client.CreateProject(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateProjectRequest{
		Body: &frontierv1beta1.ProjectRequestBody{Name: "org-delete-blockers-project", OrgId: orgID},
	}))
	s.Require().NoError(err)
	projectID := projectResp.Msg.GetProject().GetId()

	createDisk := func(name string, metadata *structpb.Struct) string {
		resp, err := s.testBench.Client.CreateProjectResource(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateProjectResourceRequest{
			ProjectId: projectID,
			Body:      &frontierv1beta1.ResourceRequestBody{Name: name, Namespace: computeDiskNamespace, Metadata: metadata},
		}))
		s.Require().NoError(err)
		return resp.Msg.GetResource().GetId()
	}
	blockingDiskID := createDisk("disk-in-use", nil)
	createDisk("disk-deletable", &structpb.Struct{Fields: map[string]*structpb.Value{
		"deletable": structpb.NewBoolValue(true),
	}})

	orgDiskResp, err := s.testBench.Client.CreateOrganizationResource(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CreateOrganizationResourceRequest{
		OrgId: orgID,
		Body:  &frontierv1beta1.ResourceRequestBody{Name: "org-disk-in-use", Namespace: computeDiskNamespace},
	}))
	s.Require().NoError(err)
	orgDiskID := orgDiskResp.Msg.GetResource().GetId()

	deleteOrg := func() error {
		_, err := s.testBench.Client.DeleteOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DeleteOrganizationRequest{Id: orgID}))
		return err
	}
	checkOrg := func() *frontierv1beta1.CheckOrganizationDeleteResponse {
		resp, err := s.testBench.Client.CheckOrganizationDelete(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.CheckOrganizationDeleteRequest{Id: orgID}))
		s.Require().NoError(err)
		return resp.Msg
	}

	s.Run("the check counts the project's and the org's own resources not marked deletable", func() {
		resp := checkOrg()
		s.Assert().False(resp.GetCanDelete())
		s.Require().Len(resp.GetBlockers(), 1)
		s.Assert().Equal(deleter.BlockerResourcesExist, resp.GetBlockers()[0].GetType())
		s.Assert().Equal(computeDiskNamespace, resp.GetBlockers()[0].GetSubject())
		s.Assert().Equal(deleter.SubjectResourceNamespace, resp.GetBlockers()[0].GetSubjectType())
		s.Assert().Equal(int32(2), resp.GetBlockers()[0].GetCount())
	})

	s.Run("the org delete is refused with the blocker and nothing is removed", func() {
		err := deleteOrg()
		var connectErr *connect.Error
		s.Require().ErrorAs(err, &connectErr)
		s.Assert().Equal(connect.CodeFailedPrecondition, connectErr.Code())
		s.Assert().Equal("organization cannot be deleted yet", connectErr.Message())

		s.Require().Len(connectErr.Details(), 1)
		detail, err := connectErr.Details()[0].Value()
		s.Require().NoError(err)
		failure, ok := detail.(*errdetails.PreconditionFailure)
		s.Require().True(ok)
		s.Require().Len(failure.GetViolations(), 1)
		s.Assert().Equal(deleter.BlockerResourcesExist, failure.GetViolations()[0].GetType())
		s.Assert().Equal(computeDiskNamespace, failure.GetViolations()[0].GetSubject())

		_, err = s.testBench.Client.GetOrganization(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetOrganizationRequest{Id: orgID}))
		s.Assert().NoError(err)
		_, err = s.testBench.Client.GetProject(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetProjectRequest{Id: projectID}))
		s.Assert().NoError(err)
		_, err = s.testBench.Client.GetProjectResource(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.GetProjectResourceRequest{
			ProjectId: projectID,
			Id:        blockingDiskID,
		}))
		s.Assert().NoError(err)

		var liveOrgDisks int
		s.Require().NoError(s.dbc.GetContext(context.Background(), &liveOrgDisks,
			"SELECT count(*) FROM resources WHERE id = $1 AND deleted_at IS NULL", orgDiskID))
		s.Assert().Equal(1, liveOrgDisks)
	})

	s.Run("the org's own resource still blocks once the project's blocking resource is gone", func() {
		_, err := s.testBench.Client.DeleteProjectResource(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DeleteProjectResourceRequest{
			ProjectId: projectID,
			Id:        blockingDiskID,
		}))
		s.Require().NoError(err)

		resp := checkOrg()
		s.Assert().False(resp.GetCanDelete())
		s.Require().Len(resp.GetBlockers(), 1)
		s.Assert().Equal(computeDiskNamespace, resp.GetBlockers()[0].GetSubject())
		s.Assert().Equal(int32(1), resp.GetBlockers()[0].GetCount())
		s.Assert().Equal(connect.CodeFailedPrecondition, connect.CodeOf(deleteOrg()))
	})

	s.Run("the org can be deleted once no blocking resource is left, while the project rule still refuses", func() {
		_, err := s.testBench.Client.DeleteOrganizationResource(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DeleteOrganizationResourceRequest{
			Id:    orgDiskID,
			OrgId: orgID,
		}))
		s.Require().NoError(err)

		_, err = s.testBench.Client.DeleteProject(ctxOrgAdminAuth, connect.NewRequest(&frontierv1beta1.DeleteProjectRequest{Id: projectID}))
		s.Assert().Equal(connect.CodeFailedPrecondition, connect.CodeOf(err))

		s.Assert().True(checkOrg().GetCanDelete())
		s.Assert().NoError(deleteOrg())
	})
}

func (s *APIRegressionTestSuite) TestCreateCurrentUserProspect() {
	ctxOrgAdminAuth := testbench.ContextWithAuth(context.Background(), s.adminCookie)
	userID, userCtx := signUpUser(s.T(), s.testBench.Client, "current-user-prospect@raystack.org")
	me, err := s.testBench.Client.GetCurrentUser(userCtx, connect.NewRequest(&frontierv1beta1.GetCurrentUserRequest{}))
	s.Require().NoError(err)

	createOrg := func(ctx context.Context, name string) string {
		resp, err := s.testBench.Client.CreateOrganization(ctx, connect.NewRequest(&frontierv1beta1.CreateOrganizationRequest{
			Body: &frontierv1beta1.OrganizationRequestBody{Title: name, Name: name},
		}))
		s.Require().NoError(err)
		return resp.Msg.GetOrganization().GetId()
	}
	ownOrgID := createOrg(userCtx, "current-user-prospect-own")
	otherOrgID := createOrg(ctxOrgAdminAuth, "current-user-prospect-other")

	create := func(activity, orgID string) error {
		_, err := s.testBench.Client.CreateCurrentUserProspect(userCtx, connect.NewRequest(&frontierv1beta1.CreateCurrentUserProspectRequest{
			Activity: activity,
			Source:   "e2e",
			OrgId:    orgID,
		}))
		return err
	}
	savedOrgIDs := func(activity string) []string {
		var orgIDs []string
		s.Require().NoError(s.dbc.SelectContext(context.Background(), &orgIDs,
			"SELECT COALESCE(org_id::text, '') FROM prospects WHERE user_id = $1 AND activity = $2", userID, activity))
		return orgIDs
	}

	s.Run("saves a prospect with the user's name and email, and no org", func() {
		s.Require().NoError(create("no-org", ""))
		var saved struct {
			Name     string `db:"name"`
			Email    string `db:"email"`
			Verified bool   `db:"verified"`
			OrgID    string `db:"org_id"`
		}
		s.Require().NoError(s.dbc.GetContext(context.Background(), &saved,
			"SELECT name, email, verified, COALESCE(org_id::text, '') AS org_id FROM prospects WHERE user_id = $1 AND activity = $2", userID, "no-org"))
		s.Assert().Equal(me.Msg.GetUser().GetTitle(), saved.Name)
		s.Assert().Equal(me.Msg.GetUser().GetEmail(), saved.Email)
		s.Assert().True(saved.Verified)
		s.Assert().Empty(saved.OrgID)
	})

	s.Run("saves nothing for a repeat inside the window, even with an org", func() {
		s.Require().NoError(create("no-org", ownOrgID))
		s.Assert().Equal([]string{""}, savedOrgIDs("no-org"))
	})

	s.Run("saves a prospect for an org the user belongs to", func() {
		s.Require().NoError(create("own-org", ownOrgID))
		s.Assert().Equal([]string{ownOrgID}, savedOrgIDs("own-org"))
	})

	s.Run("refuses an org the user does not belong to", func() {
		s.Assert().Equal(connect.CodePermissionDenied, connect.CodeOf(create("other-org", otherOrgID)))
		s.Assert().Empty(savedOrgIDs("other-org"))
	})
}

func TestEndToEndAPIRegressionTestSuite(t *testing.T) {
	suite.Run(t, new(APIRegressionTestSuite))
}
