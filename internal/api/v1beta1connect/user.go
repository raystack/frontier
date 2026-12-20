package v1beta1connect

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/mail"
	"strings"

	"connectrpc.com/connect"

	"github.com/raystack/frontier/core/audit"
	"github.com/raystack/frontier/core/authenticate"
	"github.com/raystack/frontier/core/deleter"
	"github.com/raystack/frontier/core/group"
	"github.com/raystack/frontier/core/membership"
	"github.com/raystack/frontier/core/organization"
	"github.com/raystack/frontier/core/project"
	"github.com/raystack/frontier/core/user"
	"github.com/raystack/frontier/internal/bootstrap/schema"
	"github.com/raystack/frontier/internal/store/postgres"
	"github.com/raystack/frontier/pkg/metadata"
	"github.com/raystack/frontier/pkg/pagination"
	"github.com/raystack/frontier/pkg/str"
	"github.com/raystack/frontier/pkg/utils"
	frontierv1beta1 "github.com/raystack/frontier/proto/v1beta1"
	"github.com/raystack/salt/rql"
	httpbody "google.golang.org/genproto/googleapis/api/httpbody"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func (h *ConnectHandler) ListAllUsers(ctx context.Context, request *connect.Request[frontierv1beta1.ListAllUsersRequest]) (*connect.Response[frontierv1beta1.ListAllUsersResponse], error) {
	var users []*frontierv1beta1.User

	var usersList []user.User
	var err error
	switch {
	case request.Msg.GetOrgId() != "":
		usersList, err = h.listUsersByResource(ctx, request.Msg.GetOrgId(), schema.OrganizationNamespace)
	case request.Msg.GetGroupId() != "":
		usersList, err = h.listUsersByResource(ctx, request.Msg.GetGroupId(), schema.GroupNamespace)
	default:
		usersList, err = h.userService.List(ctx, user.Filter{
			Limit:   request.Msg.GetPageSize(),
			Page:    request.Msg.GetPageNum(),
			Keyword: request.Msg.GetKeyword(),
			State:   user.State(request.Msg.GetState()),
		})
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("ListAllUsers: org_id=%s group_id=%s: %w", request.Msg.GetOrgId(), request.Msg.GetGroupId(), err))
	}

	for _, user := range usersList {
		userPB, err := transformUserToPB(user)
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("ListAllUsers: entity_id=%s: %w", user.ID, err))
		}
		users = append(users, userPB)
	}

	return connect.NewResponse(&frontierv1beta1.ListAllUsersResponse{
		Count: int32(len(users)),
		Users: users,
	}), nil
}

func (h *ConnectHandler) GetCurrentAdminUser(ctx context.Context, request *connect.Request[frontierv1beta1.GetCurrentAdminUserRequest]) (*connect.Response[frontierv1beta1.GetCurrentAdminUserResponse], error) {
	principal, err := h.GetLoggedInPrincipal(ctx)
	if err != nil {
		return nil, err
	}

	if principal.Type == schema.ServiceUserPrincipal {
		serviceUserPB, err := transformServiceUserToPB(*principal.ServiceUser)
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("GetCurrentAdminUser: entity_id=%s: %w", principal.ServiceUser.ID, err))
		}
		return connect.NewResponse(&frontierv1beta1.GetCurrentAdminUserResponse{
			ServiceUser: serviceUserPB,
		}), nil
	}

	userPB, err := transformUserToPB(*principal.User)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("GetCurrentAdminUser: entity_id=%s: %w", principal.User.ID, err))
	}

	return connect.NewResponse(&frontierv1beta1.GetCurrentAdminUserResponse{
		User: userPB,
	}), nil
}

func (h *ConnectHandler) CreateUser(ctx context.Context, request *connect.Request[frontierv1beta1.CreateUserRequest]) (*connect.Response[frontierv1beta1.CreateUserResponse], error) {
	errorLogger := NewErrorLogger()

	if request.Msg.GetBody() == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, ErrBadRequest)
	}
	email := strings.TrimSpace(request.Msg.GetBody().GetEmail())
	if email == "" {
		currentUserEmail, ok := authenticate.GetEmailFromContext(ctx)
		if !ok {
			return nil, connect.NewError(connect.CodeInvalidArgument, ErrBadRequest)
		}
		currentUserEmail = strings.TrimSpace(currentUserEmail)
		if currentUserEmail == "" {
			slog.ErrorContext(ctx, ErrEmptyEmailID.Error())
			return nil, connect.NewError(connect.CodeInvalidArgument, ErrBadRequest)
		}
		email = currentUserEmail
	}
	title := request.Msg.GetBody().GetTitle()
	name := strings.TrimSpace(request.Msg.GetBody().GetName())
	if name == "" {
		name = str.GenerateUserSlug(email)
	}
	var metaDataMap metadata.Metadata
	if request.Msg.GetBody().GetMetadata() != nil {
		metaDataMap = metadata.Build(request.Msg.GetBody().GetMetadata().AsMap())
		if err := h.metaSchemaService.Validate(metaDataMap, userMetaSchema); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, ErrBadBodyMetaSchemaError)
		}
	}
	// TODO might need to check the valid email form
	newUser, err := h.userService.Create(ctx, user.User{
		Title:    title,
		Email:    email,
		Name:     name,
		Avatar:   request.Msg.GetBody().GetAvatar(),
		Metadata: metaDataMap,
	})
	if err != nil {
		errorLogger.LogServiceError(ctx, request, "CreateUser", err,
			"email", email,
			"name", name)

		switch {
		case errors.Is(err, user.ErrConflict):
			return nil, connect.NewError(connect.CodeAlreadyExists, ErrConflictRequest)
		case errors.Is(errors.Unwrap(err), user.ErrKeyDoesNotExists):
			return nil, connect.NewError(connect.CodeInvalidArgument, ErrBadRequest)
		default:
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("CreateUser: user_email=%s user_name=%s: %w", email, name, err))
		}
	}
	transformedUser, err := transformUserToPB(newUser)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("CreateUser: entity_id=%s: %w", newUser.ID, err))
	}
	if err := audit.GetAuditor(ctx, schema.PlatformOrgID.String()).
		LogWithAttrs(audit.UserCreatedEvent, audit.UserTarget(newUser.ID), map[string]string{
			"email":  newUser.Email,
			"name":   newUser.Name,
			"title":  newUser.Title,
			"avatar": newUser.Avatar,
		}); err != nil {
		errorLogger.LogServiceError(ctx, request, "CreateUser.AuditLog", err,
			"user_id", newUser.ID)
	}
	return connect.NewResponse(&frontierv1beta1.CreateUserResponse{User: transformedUser}), nil
}

func (h *ConnectHandler) GetUser(ctx context.Context, request *connect.Request[frontierv1beta1.GetUserRequest]) (*connect.Response[frontierv1beta1.GetUserResponse], error) {
	errorLogger := NewErrorLogger()
	userID := request.Msg.GetId()

	fetchedUser, err := h.userService.GetByID(ctx, userID)
	if err != nil {
		errorLogger.LogServiceError(ctx, request, "GetUser", err,
			"user_id", userID)

		switch {
		case errors.Is(err, user.ErrNotExist), errors.Is(err, user.ErrInvalidUUID), errors.Is(err, user.ErrInvalidID):
			return nil, connect.NewError(connect.CodeNotFound, ErrUserNotExist)
		default:
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("GetUser: user_id=%s: %w", userID, err))
		}
	}

	userPB, err := transformUserToPB(fetchedUser)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("GetUser: entity_id=%s: %w", fetchedUser.ID, err))
	}

	return connect.NewResponse(&frontierv1beta1.GetUserResponse{
		User: userPB,
	}), nil
}

func (h *ConnectHandler) GetCurrentUser(ctx context.Context, request *connect.Request[frontierv1beta1.GetCurrentUserRequest]) (*connect.Response[frontierv1beta1.GetCurrentUserResponse], error) {
	principal, err := h.GetLoggedInPrincipal(ctx)
	if err != nil {
		return nil, err
	}

	if principal.Type == schema.ServiceUserPrincipal {
		serviceUserPB, err := transformServiceUserToPB(*principal.ServiceUser)
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("GetCurrentUser: entity_id=%s: %w", principal.ServiceUser.ID, err))
		}
		return connect.NewResponse(&frontierv1beta1.GetCurrentUserResponse{
			Serviceuser: serviceUserPB,
		}), nil
	}

	userPB, err := transformUserToPB(*principal.User)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("GetCurrentUser: entity_id=%s: %w", principal.User.ID, err))
	}
	return connect.NewResponse(&frontierv1beta1.GetCurrentUserResponse{
		User: userPB,
	}), nil
}

func (h *ConnectHandler) UpdateUser(ctx context.Context, request *connect.Request[frontierv1beta1.UpdateUserRequest]) (*connect.Response[frontierv1beta1.UpdateUserResponse], error) {
	errorLogger := NewErrorLogger()
	auditor := audit.GetAuditor(ctx, schema.PlatformOrgID.String())
	var updatedUser user.User

	if strings.TrimSpace(request.Msg.GetId()) == "" {
		return nil, connect.NewError(connect.CodeNotFound, ErrUserNotExist)
	}

	if request.Msg.GetBody() == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, ErrBadRequest)
	}

	email := strings.TrimSpace(request.Msg.GetBody().GetEmail())
	if email == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, ErrBadRequest)
	}

	var metaDataMap metadata.Metadata
	if request.Msg.GetBody().GetMetadata() != nil {
		metaDataMap = metadata.BuildFromProto(request.Msg.GetBody().GetMetadata())
		if err := h.metaSchemaService.Validate(metaDataMap, userMetaSchema); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, ErrBadBodyMetaSchemaError)
		}
	}

	var err error
	id := request.Msg.GetId()
	// upsert by email
	if isValidEmail(id) {
		_, err = h.userService.GetByEmail(ctx, id)
		if err != nil {
			if errors.Is(err, user.ErrNotExist) {
				createUserResponse, err := h.CreateUser(ctx, connect.NewRequest(&frontierv1beta1.CreateUserRequest{Body: request.Msg.GetBody()}))
				if err != nil {
					return nil, err
				}
				return connect.NewResponse(&frontierv1beta1.UpdateUserResponse{User: createUserResponse.Msg.GetUser()}), nil
			} else {
				return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("UpdateUser.GetByEmail: lookup_email=%s: %w", id, err))
			}
		}
		// if email in request body is different from that of user getting updated
		if email != id {
			return nil, connect.NewError(connect.CodeInvalidArgument, ErrEmailConflict)
		}
	}

	updatedUser, err = h.userService.Update(ctx, user.User{
		ID:       request.Msg.GetId(),
		Title:    request.Msg.GetBody().GetTitle(),
		Email:    request.Msg.GetBody().GetEmail(),
		Avatar:   request.Msg.GetBody().GetAvatar(),
		Name:     request.Msg.GetBody().GetName(),
		Metadata: metaDataMap,
	})

	if err != nil {
		errorLogger.LogServiceError(ctx, request, "UpdateUser", err,
			"user_id", id,
			"email", email)

		switch {
		case errors.Is(err, user.ErrNotExist), errors.Is(err, user.ErrInvalidID), errors.Is(err, user.ErrInvalidUUID):
			return nil, connect.NewError(connect.CodeNotFound, ErrUserNotExist)
		case errors.Is(err, user.ErrInvalidDetails):
			return nil, connect.NewError(connect.CodeInvalidArgument, ErrBadRequest)
		case errors.Is(err, user.ErrConflict):
			return nil, connect.NewError(connect.CodeAlreadyExists, ErrConflictRequest)
		default:
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("UpdateUser: user_id=%s user_email=%s: %w", id, email, err))
		}
	}

	userPB, err := transformUserToPB(updatedUser)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("UpdateUser: entity_id=%s: %w", updatedUser.ID, err))
	}

	if err := auditor.LogWithAttrs(audit.UserUpdatedEvent, audit.UserTarget(updatedUser.ID), map[string]string{
		"email":  updatedUser.Email,
		"name":   updatedUser.Name,
		"title":  updatedUser.Title,
		"avatar": updatedUser.Avatar,
	}); err != nil {
		errorLogger.LogServiceError(ctx, request, "UpdateUser.AuditLog", err,
			"user_id", updatedUser.ID)
	}
	return connect.NewResponse(&frontierv1beta1.UpdateUserResponse{User: userPB}), nil
}

func (h *ConnectHandler) UpdateCurrentUser(ctx context.Context, request *connect.Request[frontierv1beta1.UpdateCurrentUserRequest]) (*connect.Response[frontierv1beta1.UpdateCurrentUserResponse], error) {
	errorLogger := NewErrorLogger()
	auditor := audit.GetAuditor(ctx, schema.PlatformOrgID.String())

	if request.Msg.GetBody() == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, ErrBadRequest)
	}

	principal, err := h.GetLoggedInPrincipal(ctx)
	if err != nil {
		return nil, err
	}

	// if email in request body is different from the email in the header
	if principal.User != nil && principal.User.Email != request.Msg.GetBody().GetEmail() {
		return nil, connect.NewError(connect.CodeInvalidArgument, ErrBadRequest)
	}

	var metaDataMap metadata.Metadata
	if request.Msg.GetBody().GetMetadata() != nil {
		metaDataMap = metadata.BuildFromProto(request.Msg.GetBody().GetMetadata())
		if err := h.metaSchemaService.Validate(metaDataMap, userMetaSchema); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, ErrBadBodyMetaSchemaError)
		}
	}

	subjectID, _ := principal.ResolveSubject()
	updatedUser, err := h.userService.Update(ctx, user.User{
		ID:       subjectID,
		Title:    request.Msg.GetBody().GetTitle(),
		Avatar:   request.Msg.GetBody().GetAvatar(),
		Name:     request.Msg.GetBody().GetName(),
		Metadata: metaDataMap,
	})
	if err != nil {
		errorLogger.LogServiceError(ctx, request, "UpdateCurrentUser.Update", err,
			"principal_id", principal.ID,
			"principal_type", principal.Type)

		switch {
		case errors.Is(err, user.ErrNotExist):
			return nil, connect.NewError(connect.CodeNotFound, ErrUserNotExist)
		case errors.Is(err, user.ErrInvalidDetails):
			return nil, connect.NewError(connect.CodeInvalidArgument, ErrBadRequest)
		default:
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("UpdateCurrentUser: principal_id=%s principal_type=%s: %w", principal.ID, principal.Type, err))
		}
	}

	userPB, err := transformUserToPB(updatedUser)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("UpdateCurrentUser: entity_id=%s: %w", updatedUser.ID, err))
	}

	if err := auditor.LogWithAttrs(audit.UserUpdatedEvent, audit.UserTarget(updatedUser.ID), map[string]string{
		"email":  updatedUser.Email,
		"name":   updatedUser.Name,
		"title":  updatedUser.Title,
		"avatar": updatedUser.Avatar,
	}); err != nil {
		errorLogger.LogServiceError(ctx, request, "UpdateCurrentUser.AuditLog", err,
			"user_id", updatedUser.ID)
	}
	return connect.NewResponse(&frontierv1beta1.UpdateCurrentUserResponse{User: userPB}), nil
}

func (h *ConnectHandler) EnableUser(ctx context.Context, request *connect.Request[frontierv1beta1.EnableUserRequest]) (*connect.Response[frontierv1beta1.EnableUserResponse], error) {
	errorLogger := NewErrorLogger()
	userID := request.Msg.GetId()

	if err := h.userService.Enable(ctx, userID); err != nil {
		errorLogger.LogServiceError(ctx, request, "EnableUser", err,
			"user_id", userID)

		switch {
		case errors.Is(err, user.ErrNotExist):
			return nil, connect.NewError(connect.CodeNotFound, ErrUserNotExist)
		case errors.Is(err, user.ErrInvalidID):
			return nil, connect.NewError(connect.CodeInvalidArgument, ErrBadRequest)
		default:
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("EnableUser: user_id=%s: %w", userID, err))
		}
	}
	return connect.NewResponse(&frontierv1beta1.EnableUserResponse{}), nil
}

func (h *ConnectHandler) DisableUser(ctx context.Context, request *connect.Request[frontierv1beta1.DisableUserRequest]) (*connect.Response[frontierv1beta1.DisableUserResponse], error) {
	errorLogger := NewErrorLogger()
	userID := request.Msg.GetId()

	if err := h.userService.Disable(ctx, userID); err != nil {
		errorLogger.LogServiceError(ctx, request, "DisableUser.Disable", err,
			"user_id", userID)

		switch {
		case errors.Is(err, user.ErrNotExist):
			return nil, connect.NewError(connect.CodeNotFound, ErrUserNotExist)
		case errors.Is(err, user.ErrInvalidID):
			return nil, connect.NewError(connect.CodeInvalidArgument, ErrBadRequest)
		default:
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("DisableUser: user_id=%s: %w", userID, err))
		}
	}
	return connect.NewResponse(&frontierv1beta1.DisableUserResponse{}), nil
}

func (h *ConnectHandler) DeleteUser(ctx context.Context, request *connect.Request[frontierv1beta1.DeleteUserRequest]) (*connect.Response[frontierv1beta1.DeleteUserResponse], error) {
	if err := h.deleteUser(ctx, request, "DeleteUser", request.Msg.GetId()); err != nil {
		return nil, err
	}
	return connect.NewResponse(&frontierv1beta1.DeleteUserResponse{}), nil
}

func (h *ConnectHandler) CheckCurrentUserDelete(ctx context.Context, request *connect.Request[frontierv1beta1.CheckCurrentUserDeleteRequest]) (*connect.Response[frontierv1beta1.CheckCurrentUserDeleteResponse], error) {
	errorLogger := NewErrorLogger()

	principal, err := h.getLoggedInUser(ctx)
	if err != nil {
		return nil, err
	}
	check, err := h.deleterService.CheckUserDelete(ctx, principal.ID)
	if err != nil {
		errorLogger.LogServiceError(ctx, request, "CheckCurrentUserDelete", err, "user_id", principal.ID)
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("CheckCurrentUserDelete: user_id=%s: %w", principal.ID, err))
	}
	return connect.NewResponse(transformUserDeleteCheckToPB(check)), nil
}

func (h *ConnectHandler) DeleteCurrentUser(ctx context.Context, request *connect.Request[frontierv1beta1.DeleteCurrentUserRequest]) (*connect.Response[frontierv1beta1.DeleteCurrentUserResponse], error) {
	principal, err := h.getLoggedInUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := h.deleteUser(ctx, request, "DeleteCurrentUser", principal.ID); err != nil {
		return nil, err
	}
	resp := connect.NewResponse(&frontierv1beta1.DeleteCurrentUserResponse{})
	clearSessionCookie(resp)
	return resp, nil
}

func (h *ConnectHandler) deleteUser(ctx context.Context, request connect.AnyRequest, operation, userID string) error {
	errorLogger := NewErrorLogger()

	if err := h.deleterService.DeleteUser(ctx, userID); err != nil {
		if blocked, ok := errors.AsType[*deleter.BlockedError](err); ok {
			return deleteBlockedError(ctx, blocked)
		}
		errorLogger.LogServiceError(ctx, request, operation, err,
			"user_id", userID)

		switch {
		case errors.Is(err, user.ErrNotExist):
			return connect.NewError(connect.CodeNotFound, ErrUserNotExist)
		case errors.Is(err, user.ErrInvalidID), errors.Is(err, user.ErrInvalidUUID):
			return connect.NewError(connect.CodeInvalidArgument, ErrBadRequest)
		default:
			return connect.NewError(connect.CodeInternal, fmt.Errorf("%s: user_id=%s: %w", operation, userID, err))
		}
	}

	if err := audit.GetAuditor(ctx, schema.PlatformOrgID.String()).Log(audit.UserDeletedEvent, audit.UserTarget(userID)); err != nil {
		errorLogger.LogServiceError(ctx, request, operation+".AuditLog", err,
			"user_id", userID)
	}
	return nil
}

func transformUserDeleteCheckToPB(check deleter.UserDeleteCheck) *frontierv1beta1.CheckCurrentUserDeleteResponse {
	resp := &frontierv1beta1.CheckCurrentUserDeleteResponse{
		CanDelete: check.CanDelete(),
		Blockers:  transformBlockersToPB(check.Blockers),
		PatCount:  int32(check.PATCount),
	}
	for _, o := range check.OrganizationsToDelete {
		resp.OrganizationsToDelete = append(resp.OrganizationsToDelete, &frontierv1beta1.CheckCurrentUserDeleteResponse_OrganizationToDelete{
			Id:        o.Organization.ID,
			Name:      o.Organization.Name,
			Title:     o.Organization.Title,
			CanDelete: len(o.Blockers) == 0,
			Blockers:  transformBlockersToPB(o.Blockers),
		})
	}
	for _, o := range check.OrganizationsToLeave {
		resp.OrganizationsToLeave = append(resp.OrganizationsToLeave, &frontierv1beta1.CheckCurrentUserDeleteResponse_OrganizationToLeave{
			Id:       o.Organization.ID,
			Name:     o.Organization.Name,
			Title:    o.Organization.Title,
			Role:     o.RoleTitle,
			Blockers: transformBlockersToPB(o.Blockers),
		})
	}
	return resp
}

func (h *ConnectHandler) ListUserGroups(ctx context.Context, request *connect.Request[frontierv1beta1.ListUserGroupsRequest]) (*connect.Response[frontierv1beta1.ListUserGroupsResponse], error) {
	errorLogger := NewErrorLogger()
	var groups []*frontierv1beta1.Group

	principal := authenticate.Principal{ID: request.Msg.GetId(), Type: schema.UserPrincipal}
	groupsList, err := h.groupService.List(ctx, group.Filter{
		Principal:      &principal,
		OrganizationID: request.Msg.GetOrgId(),
	})
	if err != nil {
		errorLogger.LogServiceError(ctx, request, "ListUserGroups.List", err,
			"user_id", request.Msg.GetId(),
			"org_id", request.Msg.GetOrgId())

		switch {
		case errors.Is(err, group.ErrInvalidID), errors.Is(err, group.ErrInvalidUUID):
			return nil, connect.NewError(connect.CodeNotFound, ErrNotFound)
		default:
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("ListUserGroups: user_id=%s org_id=%s: %w", request.Msg.GetId(), request.Msg.GetOrgId(), err))
		}
	}

	for _, group := range groupsList {
		groupPB, err := transformGroupToPB(group)
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("ListUserGroups: entity_id=%s: %w", group.ID, err))
		}

		groups = append(groups, &groupPB)
	}

	return connect.NewResponse(&frontierv1beta1.ListUserGroupsResponse{
		Groups: groups,
	}), nil
}

func (h *ConnectHandler) ListCurrentUserGroups(ctx context.Context, request *connect.Request[frontierv1beta1.ListCurrentUserGroupsRequest]) (*connect.Response[frontierv1beta1.ListCurrentUserGroupsResponse], error) {
	errorLogger := NewErrorLogger()

	principal, err := h.GetLoggedInPrincipal(ctx)
	if err != nil {
		return nil, err
	}
	var groupsPb []*frontierv1beta1.Group
	var accessPairsPb []*frontierv1beta1.ListCurrentUserGroupsResponse_AccessPair

	groupsList, err := h.groupService.List(ctx, group.Filter{
		Principal:       &principal,
		OrganizationID:  request.Msg.GetOrgId(),
		WithMemberCount: request.Msg.GetWithMemberCount(),
	})
	if err != nil {
		errorLogger.LogServiceError(ctx, request, "ListCurrentUserGroups.List", err,
			"principal_id", principal.ID,
			"principal_type", principal.Type,
			"org_id", request.Msg.GetOrgId())

		switch {
		case errors.Is(err, group.ErrInvalidID), errors.Is(err, group.ErrInvalidUUID):
			return nil, connect.NewError(connect.CodeNotFound, ErrNotFound)
		default:
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("ListCurrentUserGroups: principal_id=%s org_id=%s: %w", principal.ID, request.Msg.GetOrgId(), err))
		}
	}

	for _, group := range groupsList {
		groupPB, err := transformGroupToPB(group)
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("ListCurrentUserGroups: entity_id=%s: %w", group.ID, err))
		}

		groupsPb = append(groupsPb, &groupPB)
	}

	if len(request.Msg.GetWithPermissions()) > 0 {
		resourceIds := utils.Map(groupsList, func(res group.Group) string {
			return res.ID
		})
		successCheckPairs, err := h.fetchAccessPairsOnResource(ctx, schema.GroupNamespace, resourceIds, request.Msg.GetWithPermissions())
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("ListCurrentUserGroups: principal_id=%s org_id=%s: %w", principal.ID, request.Msg.GetOrgId(), err))
		}
		permsByGroup := map[string][]string{}
		groupOrder := make([]string, 0, len(groupsList))
		for _, p := range successCheckPairs {
			resID := p.Relation.Object.ID
			if _, seen := permsByGroup[resID]; !seen {
				groupOrder = append(groupOrder, resID)
			}
			permsByGroup[resID] = append(permsByGroup[resID], p.Relation.RelationName)
		}
		for _, resID := range groupOrder {
			accessPairsPb = append(accessPairsPb, &frontierv1beta1.ListCurrentUserGroupsResponse_AccessPair{
				GroupId:     resID,
				Permissions: permsByGroup[resID],
			})
		}
	}
	return connect.NewResponse(&frontierv1beta1.ListCurrentUserGroupsResponse{
		Groups:      groupsPb,
		AccessPairs: accessPairsPb,
	}), nil
}

func (h *ConnectHandler) ListUsers(ctx context.Context, request *connect.Request[frontierv1beta1.ListUsersRequest]) (*connect.Response[frontierv1beta1.ListUsersResponse], error) {
	errorLogger := NewErrorLogger()
	auditor := audit.GetAuditor(ctx, request.Msg.GetOrgId())

	var users []*frontierv1beta1.User
	var usersList []user.User
	var err error
	switch {
	case request.Msg.GetOrgId() != "":
		usersList, err = h.listUsersByResource(ctx, request.Msg.GetOrgId(), schema.OrganizationNamespace)
	case request.Msg.GetGroupId() != "":
		usersList, err = h.listUsersByResource(ctx, request.Msg.GetGroupId(), schema.GroupNamespace)
	default:
		usersList, err = h.userService.List(ctx, user.Filter{
			Limit:   request.Msg.GetPageSize(),
			Page:    request.Msg.GetPageNum(),
			Keyword: request.Msg.GetKeyword(),
			State:   user.State(request.Msg.GetState()),
		})
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("ListUsers: org_id=%s group_id=%s: %w", request.Msg.GetOrgId(), request.Msg.GetGroupId(), err))
	}

	for _, user := range usersList {
		userPB, err := transformUserToPB(user)
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("ListUsers: entity_id=%s: %w", user.ID, err))
		}
		users = append(users, userPB)
	}

	if err := auditor.Log(audit.UserListedEvent, audit.OrgTarget(request.Msg.GetOrgId())); err != nil {
		errorLogger.LogServiceError(ctx, request, "ListUsers.AuditLog", err,
			"org_id", request.Msg.GetOrgId())
	}
	return connect.NewResponse(&frontierv1beta1.ListUsersResponse{
		Count: int32(len(users)),
		Users: users,
	}), nil
}

// listUsersByResource returns users that have at least one policy on the given resource.
func (h *ConnectHandler) listUsersByResource(ctx context.Context, resourceID, resourceType string) ([]user.User, error) {
	members, err := h.membershipService.ListPrincipalsByResource(ctx, resourceID, resourceType, membership.MemberFilter{
		PrincipalType: schema.UserPrincipal,
	})
	if err != nil {
		return nil, err
	}
	userIDs := utils.Map(members, func(m membership.Member) string { return m.PrincipalID })
	return h.userService.GetByIDs(ctx, userIDs)
}

func isValidEmail(str string) bool {
	_, err := mail.ParseAddress(str)
	return err == nil
}

func transformUserToPB(usr user.User) (*frontierv1beta1.User, error) {
	metaData, err := usr.Metadata.ToStructPB()
	if err != nil {
		return nil, err
	}

	return &frontierv1beta1.User{
		Id:        usr.ID,
		Title:     usr.Title,
		Email:     usr.Email,
		Name:      usr.Name,
		Metadata:  metaData,
		Avatar:    usr.Avatar,
		State:     usr.State.String(),
		CreatedAt: timestamppb.New(usr.CreatedAt),
		UpdatedAt: timestamppb.New(usr.UpdatedAt),
	}, nil
}

func (h *ConnectHandler) ExportUsers(ctx context.Context, request *connect.Request[frontierv1beta1.ExportUsersRequest], stream *connect.ServerStream[httpbody.HttpBody]) error {
	errorLogger := NewErrorLogger()

	rqlQuery, err := utils.TransformExportProtoToRQL(request.Msg.GetQuery(), user.SearchFields{})
	if err != nil {
		return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("failed to read rql query: %v", err))
	}

	err = rql.ValidateQuery(rqlQuery, user.SearchFields{})
	if err != nil {
		return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("failed to validate rql query: %v", err))
	}

	userDataBytes, contentType, err := h.userService.Export(ctx, rqlQuery)
	if err != nil {
		if errors.Is(err, postgres.ErrBadInput) {
			errorLogger.LogServiceError(ctx, request, "ExportUsers.Export", err)
			return connect.NewError(connect.CodeInvalidArgument, err)
		}
		return connect.NewError(connect.CodeInternal, fmt.Errorf("ExportUsers: %w", err))
	}

	return streamBytesInChunks(userDataBytes, contentType, stream)
}

func (h *ConnectHandler) SearchUsers(ctx context.Context, request *connect.Request[frontierv1beta1.SearchUsersRequest]) (*connect.Response[frontierv1beta1.SearchUsersResponse], error) {
	errorLogger := NewErrorLogger()
	var users []*frontierv1beta1.User

	rqlQuery, err := utils.TransformProtoToRQL(request.Msg.GetQuery(), user.SearchFields{})
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("failed to read rql query: %v", err))
	}

	err = rql.ValidateQuery(rqlQuery, user.SearchFields{})
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("failed to validate rql query: %v", err))
	}

	userData, err := h.userService.Search(ctx, rqlQuery)
	if err != nil {
		if errors.Is(err, postgres.ErrBadInput) {
			errorLogger.LogServiceError(ctx, request, "SearchUsers.Search", err)
			return nil, connect.NewError(connect.CodeInvalidArgument, err)
		}
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("SearchUsers: %w", err))
	}

	for _, v := range userData.Users {
		transformedUser, err := transformUserToPB(v)
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("SearchUsers: entity_id=%s: %w", v.ID, err))
		}
		users = append(users, transformedUser)
	}

	groupResponse := make([]*frontierv1beta1.RQLQueryGroupData, 0)
	for _, groupItem := range userData.Group.Data {
		groupResponse = append(groupResponse, &frontierv1beta1.RQLQueryGroupData{
			Name:  groupItem.Name,
			Count: uint32(groupItem.Count),
		})
	}

	return connect.NewResponse(&frontierv1beta1.SearchUsersResponse{
		Users: users,
		Pagination: &frontierv1beta1.RQLQueryPaginationResponse{
			Offset: uint32(userData.Pagination.Offset),
			Limit:  uint32(userData.Pagination.Limit),
		},
		Group: &frontierv1beta1.RQLQueryGroupResponse{
			Name: userData.Group.Name,
			Data: groupResponse,
		},
	}), nil
}

func (h *ConnectHandler) ListOrganizationsByUser(ctx context.Context, request *connect.Request[frontierv1beta1.ListOrganizationsByUserRequest]) (*connect.Response[frontierv1beta1.ListOrganizationsByUserResponse], error) {
	errorLogger := NewErrorLogger()
	userID := request.Msg.GetId()

	orgList, err := h.orgService.List(ctx, organization.Filter{
		Principal: &authenticate.Principal{ID: userID, Type: schema.UserPrincipal},
		State:     organization.State(request.Msg.GetState()),
	})
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("ListOrganizationsByUser: user_id=%s: %w", userID, err))
	}

	var orgs []*frontierv1beta1.Organization
	for _, v := range orgList {
		orgPB, err := transformOrgToPB(v)
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("ListOrganizationsByUser: entity_id=%s: %w", v.ID, err))
		}
		orgs = append(orgs, orgPB)
	}

	// Get user details to find joinable organizations by domain
	userData, err := h.userService.GetByID(ctx, userID)
	if err != nil {
		errorLogger.LogServiceError(ctx, request, "ListOrganizationsByUser.GetByID", err,
			"user_id", userID)

		switch {
		case errors.Is(err, user.ErrNotExist), errors.Is(err, user.ErrInvalidUUID):
			return nil, connect.NewError(connect.CodeNotFound, ErrUserNotExist)
		default:
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("ListOrganizationsByUser: user_id=%s: %w", userID, err))
		}
	}

	joinableOrgs, err := h.joinableOrgsForEmail(
		ctx, userData.Email, errorLogger, request, "ListOrganizationsByUser",
		"user_id", userID,
	)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("ListOrganizationsByUser: %w", err))
	}

	return connect.NewResponse(&frontierv1beta1.ListOrganizationsByUserResponse{
		Organizations:     orgs,
		JoinableViaDomain: joinableOrgs,
	}), nil
}

func (h *ConnectHandler) ListOrganizationsByCurrentUser(ctx context.Context, request *connect.Request[frontierv1beta1.ListOrganizationsByCurrentUserRequest]) (*connect.Response[frontierv1beta1.ListOrganizationsByCurrentUserResponse], error) {
	errorLogger := NewErrorLogger()

	principal, err := h.GetLoggedInPrincipal(ctx)
	if err != nil {
		return nil, err
	}

	orgList, err := h.orgService.List(ctx, organization.Filter{
		Principal: &principal,
		State:     organization.State(request.Msg.GetState()),
	})
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("ListOrganizationsByCurrentUser: principal_id=%s principal_type=%s: %w", principal.ID, principal.Type, err))
	}

	var orgs []*frontierv1beta1.Organization
	for _, v := range orgList {
		orgPB, err := transformOrgToPB(v)
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("ListOrganizationsByCurrentUser: entity_id=%s: %w", v.ID, err))
		}
		orgs = append(orgs, orgPB)
	}

	var joinableOrgs []*frontierv1beta1.Organization
	// Only regular users can join organizations by domain, service users cannot
	if principal.Type == schema.UserPrincipal && principal.User != nil {
		joinableOrgs, err = h.joinableOrgsForEmail(
			ctx, principal.User.Email, errorLogger, request, "ListOrganizationsByCurrentUser",
			"principal_id", principal.ID,
			"principal_type", principal.Type,
		)
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("ListOrganizationsByCurrentUser: %w", err))
		}
	}

	return connect.NewResponse(&frontierv1beta1.ListOrganizationsByCurrentUserResponse{
		Organizations:     orgs,
		JoinableViaDomain: joinableOrgs,
	}), nil
}

// joinableOrgsForEmail returns the organizations a user with this email can join via a verified domain.
func (h *ConnectHandler) joinableOrgsForEmail(
	ctx context.Context,
	email string,
	errorLogger *ErrorLogger,
	request connect.AnyRequest,
	operation string,
	extraCtx ...any,
) ([]*frontierv1beta1.Organization, error) {
	joinableOrgIDs, err := h.domainService.ListJoinableOrgsByDomain(ctx, email)
	if err != nil {
		args := append([]any{"user_email", email}, extraCtx...)
		errorLogger.LogUnexpectedError(ctx, request, operation, err, args...)
		return nil, err
	}
	if len(joinableOrgIDs) == 0 {
		return nil, nil
	}

	orgs, err := h.orgService.GetByIDs(ctx, joinableOrgIDs)
	if err != nil {
		args := append([]any{"joinable_org_ids", joinableOrgIDs}, extraCtx...)
		errorLogger.LogUnexpectedError(ctx, request, operation, err, args...)
		return nil, err
	}

	pbOrgs := make([]*frontierv1beta1.Organization, 0, len(orgs))
	for _, org := range orgs {
		orgPB, err := transformOrgToPB(org)
		if err != nil {
			errorLogger.LogTransformError(ctx, request, operation, org.ID, err)
			return nil, err
		}
		pbOrgs = append(pbOrgs, orgPB)
	}
	return pbOrgs, nil
}

func (h *ConnectHandler) ListProjectsByUser(ctx context.Context, request *connect.Request[frontierv1beta1.ListProjectsByUserRequest]) (*connect.Response[frontierv1beta1.ListProjectsByUserResponse], error) {
	errorLogger := NewErrorLogger()
	userID := request.Msg.GetId()
	if userID == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, ErrBadRequest)
	}

	projList, err := h.projectService.List(ctx, project.Filter{
		Principal: &authenticate.Principal{ID: userID, Type: schema.UserPrincipal},
	})
	if err != nil {
		errorLogger.LogServiceError(ctx, request, "ListProjectsByUser.List", err,
			"user_id", userID)

		switch {
		case errors.Is(err, project.ErrInvalidUUID),
			errors.Is(err, project.ErrInvalidPrincipalType):
			return nil, connect.NewError(connect.CodeInvalidArgument, ErrBadRequest)
		case errors.Is(err, user.ErrNotExist):
			return nil, connect.NewError(connect.CodeNotFound, ErrNotFound)
		default:
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("ListProjectsByUser: user_id=%s: %w", userID, err))
		}
	}

	var projects []*frontierv1beta1.Project
	for _, v := range projList {
		projPB, err := transformProjectToPB(v)
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("ListProjectsByUser: entity_id=%s: %w", v.ID, err))
		}
		projects = append(projects, projPB)
	}

	return connect.NewResponse(&frontierv1beta1.ListProjectsByUserResponse{
		Projects: projects,
	}), nil
}

func (h *ConnectHandler) ListProjectsByCurrentUser(ctx context.Context, request *connect.Request[frontierv1beta1.ListProjectsByCurrentUserRequest]) (*connect.Response[frontierv1beta1.ListProjectsByCurrentUserResponse], error) {
	principal, err := h.GetLoggedInPrincipal(ctx)
	if err != nil {
		return nil, err
	}

	paginate := pagination.NewPagination(request.Msg.GetPageNum(), request.Msg.GetPageSize())
	projList, err := h.projectService.List(ctx, project.Filter{
		Principal:       &principal,
		OrgID:           request.Msg.GetOrgId(),
		NonInherited:    request.Msg.GetNonInherited(),
		WithMemberCount: request.Msg.GetWithMemberCount(),
		Pagination:      paginate,
	})
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("ListProjectsByCurrentUser: principal_id=%s principal_type=%s org_id=%s: %w", principal.ID, principal.Type, request.Msg.GetOrgId(), err))
	}

	var projects []*frontierv1beta1.Project
	var accessPairsPb []*frontierv1beta1.ListProjectsByCurrentUserResponse_AccessPair
	for _, v := range projList {
		projPB, err := transformProjectToPB(v)
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("ListProjectsByCurrentUser: entity_id=%s: %w", v.ID, err))
		}
		projects = append(projects, projPB)
	}

	if len(request.Msg.GetWithPermissions()) > 0 {
		resourceIds := utils.Map(projList, func(res project.Project) string {
			return res.ID
		})
		successCheckPairs, err := h.fetchAccessPairsOnResource(ctx, schema.ProjectNamespace, resourceIds, request.Msg.GetWithPermissions())
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("ListProjectsByCurrentUser: principal_id=%s principal_type=%s org_id=%s: %w", principal.ID, principal.Type, request.Msg.GetOrgId(), err))
		}
		// Group permissions by project id, emit one access pair per project in
		// first-seen order. successCheckPairs is unique by (resID, permName) so
		// no per-permission dedup is needed here.
		permsByProject := map[string][]string{}
		projectOrder := make([]string, 0, len(projList))
		for _, p := range successCheckPairs {
			resID := p.Relation.Object.ID
			if _, seen := permsByProject[resID]; !seen {
				projectOrder = append(projectOrder, resID)
			}
			permsByProject[resID] = append(permsByProject[resID], p.Relation.RelationName)
		}
		for _, resID := range projectOrder {
			accessPairsPb = append(accessPairsPb, &frontierv1beta1.ListProjectsByCurrentUserResponse_AccessPair{
				ProjectId:   resID,
				Permissions: permsByProject[resID],
			})
		}
	}

	return connect.NewResponse(&frontierv1beta1.ListProjectsByCurrentUserResponse{
		Projects:    projects,
		AccessPairs: accessPairsPb,
		Count:       paginate.Count,
	}), nil
}
