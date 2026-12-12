package v1beta1connect

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"connectrpc.com/connect"
	"github.com/raystack/frontier/core/prospect"
	"github.com/raystack/frontier/pkg/metadata"
	"github.com/raystack/frontier/pkg/utils"
	frontierv1beta1 "github.com/raystack/frontier/proto/v1beta1"
	"github.com/raystack/salt/rql"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func (h *ConnectHandler) CreateProspectPublic(ctx context.Context, request *connect.Request[frontierv1beta1.CreateProspectPublicRequest]) (*connect.Response[frontierv1beta1.CreateProspectPublicResponse], error) {
	errorLogger := NewErrorLogger()
	email := request.Msg.GetEmail()

	if !isValidEmail(email) {
		return nil, connect.NewError(connect.CodeInvalidArgument, ErrInvalidEmail)
	}
	activity := strings.TrimSpace(request.Msg.GetActivity())
	if activity == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, ErrActivityRequired)
	}
	metaDataMap, err := buildAndValidateMetadata(request.Msg.GetMetadata().AsMap(), h)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, ErrBadBodyMetaSchemaError)
	}

	_, err = h.prospectService.Create(ctx, prospect.Prospect{
		Name:     request.Msg.GetName(),
		Email:    strings.ToLower(email),
		Phone:    request.Msg.GetPhone(),
		Activity: strings.TrimSpace(activity),
		Status:   prospect.Subscribed, // Subscribed by default
		Verified: false,
		Source:   request.Msg.GetSource(),
		Metadata: metaDataMap,
	})
	if err != nil {
		errorLogger.LogServiceError(ctx, request, "CreateProspectPublic", err,
			"email", strings.ToLower(email),
			"activity", activity,
			"source", request.Msg.GetSource())

		switch {
		case errors.Is(err, prospect.ErrEmailActivityAlreadyExists):
			return connect.NewResponse(&frontierv1beta1.CreateProspectPublicResponse{}), nil
		default:
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("CreateProspectPublic: email=%s activity=%s source=%s: %w", strings.ToLower(email), activity, request.Msg.GetSource(), err))
		}
	}
	return connect.NewResponse(&frontierv1beta1.CreateProspectPublicResponse{}), nil
}

func (h *ConnectHandler) CreateCurrentUserProspect(ctx context.Context, request *connect.Request[frontierv1beta1.CreateCurrentUserProspectRequest]) (*connect.Response[frontierv1beta1.CreateCurrentUserProspectResponse], error) {
	errorLogger := NewErrorLogger()

	principal, err := h.getLoggedInUser(ctx)
	if err != nil {
		return nil, err
	}
	activity := strings.TrimSpace(request.Msg.GetActivity())
	if activity == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, ErrActivityRequired)
	}
	metaDataMap, err := buildAndValidateMetadata(request.Msg.GetMetadata().AsMap(), h)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, ErrBadBodyMetaSchemaError)
	}

	_, err = h.prospectService.CreateUnlessRecent(ctx, prospect.Prospect{
		Name:     prospectName(principal.User.Title),
		Email:    principal.User.Email,
		UserID:   principal.User.ID,
		OrgID:    request.Msg.GetOrgId(),
		Activity: activity,
		Source:   request.Msg.GetSource(),
		Status:   prospect.Subscribed,
		Verified: true,
		Metadata: metaDataMap,
	})
	if err != nil && !errors.Is(err, prospect.ErrRecentProspectExists) {
		errorLogger.LogServiceError(ctx, request, "CreateCurrentUserProspect", err,
			"user_id", principal.User.ID,
			"org_id", request.Msg.GetOrgId(),
			"activity", activity,
			"source", request.Msg.GetSource())
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("CreateCurrentUserProspect: user_id=%s org_id=%s activity=%s source=%s: %w", principal.User.ID, request.Msg.GetOrgId(), activity, request.Msg.GetSource(), err))
	}
	return connect.NewResponse(&frontierv1beta1.CreateCurrentUserProspectResponse{}), nil
}

// maxProspectNameLength is the size of the prospects.name column.
const maxProspectNameLength = 255

func prospectName(title string) string {
	runes := []rune(title)
	if len(runes) <= maxProspectNameLength {
		return title
	}
	return string(runes[:maxProspectNameLength])
}

func (h *ConnectHandler) CreateProspect(ctx context.Context, request *connect.Request[frontierv1beta1.CreateProspectRequest]) (*connect.Response[frontierv1beta1.CreateProspectResponse], error) {
	errorLogger := NewErrorLogger()
	email := request.Msg.GetEmail()

	if !isValidEmail(email) {
		return nil, connect.NewError(connect.CodeInvalidArgument, ErrInvalidEmail)
	}
	activity := strings.TrimSpace(request.Msg.GetActivity())
	if activity == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, ErrActivityRequired)
	}
	reqStatus := request.Msg.GetStatus()
	if reqStatus == frontierv1beta1.Prospect_STATUS_UNSPECIFIED {
		return nil, connect.NewError(connect.CodeInvalidArgument, ErrStatusRequired)
	}
	subsStatus := frontierv1beta1.Prospect_Status_name[int32(reqStatus)] // convert using proto methods
	metaDataMap, err := buildAndValidateMetadata(request.Msg.GetMetadata().AsMap(), h)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, ErrBadBodyMetaSchemaError)
	}

	newProspect, err := h.prospectService.Create(ctx, prospect.Prospect{
		Name:     request.Msg.GetName(),
		Email:    strings.ToLower(email),
		Phone:    request.Msg.GetPhone(),
		Activity: strings.TrimSpace(activity),
		Status:   prospect.StringToStatus(strings.ToLower(subsStatus)),
		Verified: request.Msg.GetVerified(),
		Source:   request.Msg.GetSource(),
		Metadata: metaDataMap,
	})
	if err != nil {
		errorLogger.LogServiceError(ctx, request, "CreateProspect", err,
			"email", strings.ToLower(email),
			"activity", activity,
			"status", subsStatus,
			"source", request.Msg.GetSource())

		switch {
		case errors.Is(err, prospect.ErrEmailActivityAlreadyExists):
			return nil, connect.NewError(connect.CodeAlreadyExists, ErrConflictRequest)
		default:
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("CreateProspect: email=%s activity=%s status=%s source=%s: %w", strings.ToLower(email), activity, subsStatus, request.Msg.GetSource(), err))
		}
	}

	transformedProspect, err := transformProspectToPB(newProspect)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("CreateProspect: entity_id=%s: %w", newProspect.ID, err))
	}
	return connect.NewResponse(&frontierv1beta1.CreateProspectResponse{Prospect: transformedProspect}), nil
}

func (h *ConnectHandler) ListProspects(ctx context.Context, request *connect.Request[frontierv1beta1.ListProspectsRequest]) (*connect.Response[frontierv1beta1.ListProspectsResponse], error) {
	errorLogger := NewErrorLogger()

	requestQuery, err := utils.TransformProtoToRQL(request.Msg.GetQuery(), prospect.Prospect{})
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, ErrRQLParse)
	}

	err = rql.ValidateQuery(requestQuery, prospect.Prospect{})
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("datatype or operator not supported in RQL query: %s", err.Error()))
	}

	prospects, err := h.prospectService.List(ctx, requestQuery)
	if err != nil {
		switch {
		case errors.Is(err, prospect.ErrInvalidUUID) || errors.Is(err, prospect.ErrRepositoryBadInput):
			return nil, connect.NewError(connect.CodeInvalidArgument, err)
		case errors.Is(err, prospect.ErrNotExist):
			return nil, connect.NewError(connect.CodeNotFound, err)
		default:
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("ListProspects: %w", err))
		}
	}

	var transformedProspects []*frontierv1beta1.Prospect
	for _, val := range prospects.Prospects {
		transformedProspect, err := transformProspectToPB(val)
		if err != nil {
			errorLogger.LogTransformError(ctx, request, "ListProspects", val.ID, err)
			return nil, connect.NewError(connect.CodeInvalidArgument, ErrInternalServerError)
		}
		transformedProspects = append(transformedProspects, transformedProspect)
	}

	var transformedGroups *frontierv1beta1.RQLQueryGroupResponse

	if len(prospects.Group.Data) > 0 {
		groupResponse := make([]*frontierv1beta1.RQLQueryGroupData, 0)
		for _, groupItem := range prospects.Group.Data {
			groupResponse = append(groupResponse, &frontierv1beta1.RQLQueryGroupData{
				Name:  groupItem.Name,
				Count: uint32(groupItem.Count),
			})
		}
		transformedGroups = &frontierv1beta1.RQLQueryGroupResponse{
			Name: prospects.Group.Name,
			Data: groupResponse,
		}
	} else {
		transformedGroups = nil
	}

	pagination := &frontierv1beta1.RQLQueryPaginationResponse{
		Offset:     uint32(prospects.Page.Offset),
		Limit:      uint32(prospects.Page.Limit),
		TotalCount: uint32(prospects.Page.TotalCount),
	}

	return connect.NewResponse(&frontierv1beta1.ListProspectsResponse{Prospects: transformedProspects, Group: transformedGroups, Pagination: pagination}), nil
}

func (h *ConnectHandler) GetProspect(ctx context.Context, request *connect.Request[frontierv1beta1.GetProspectRequest]) (*connect.Response[frontierv1beta1.GetProspectResponse], error) {
	errorLogger := NewErrorLogger()
	prospectId := request.Msg.GetId()

	if prospectId == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, ErrProspectIdRequired)
	}
	prspct, err := h.prospectService.Get(ctx, prospectId)
	if err != nil {
		errorLogger.LogServiceError(ctx, request, "GetProspect", err,
			"prospect_id", prospectId)

		switch {
		case errors.Is(err, prospect.ErrNotExist):
			return nil, connect.NewError(connect.CodeNotFound, ErrProspectNotFound)
		default:
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("GetProspect: prospect_id=%s: %w", prospectId, err))
		}
	}
	transformedProspect, err := transformProspectToPB(prspct)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("GetProspect: entity_id=%s: %w", prspct.ID, err))
	}
	return connect.NewResponse(&frontierv1beta1.GetProspectResponse{Prospect: transformedProspect}), nil
}

func (h *ConnectHandler) UpdateProspect(ctx context.Context, request *connect.Request[frontierv1beta1.UpdateProspectRequest]) (*connect.Response[frontierv1beta1.UpdateProspectResponse], error) {
	errorLogger := NewErrorLogger()
	prospectId := request.Msg.GetId()

	if prospectId == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, ErrProspectIdRequired)
	}
	email := request.Msg.GetEmail()
	if !isValidEmail(email) {
		return nil, connect.NewError(connect.CodeInvalidArgument, ErrInvalidEmail)
	}
	activity := strings.TrimSpace(request.Msg.GetActivity())
	if activity == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, ErrActivityRequired)
	}
	reqStatus := request.Msg.GetStatus()
	if reqStatus == frontierv1beta1.Prospect_STATUS_UNSPECIFIED {
		return nil, connect.NewError(connect.CodeInvalidArgument, ErrStatusRequired)
	}
	subsStatus := frontierv1beta1.Prospect_Status_name[int32(reqStatus)] // convert using proto methods
	metaDataMap, err := buildAndValidateMetadata(request.Msg.GetMetadata().AsMap(), h)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, ErrBadBodyMetaSchemaError)
	}
	updatedProspect, err := h.prospectService.Update(ctx, prospect.Prospect{
		ID:       prospectId,
		Name:     request.Msg.GetName(),
		Email:    strings.ToLower(email),
		Verified: request.Msg.GetVerified(),
		Phone:    request.Msg.GetPhone(),
		Activity: strings.TrimSpace(activity),
		Status:   prospect.StringToStatus(strings.ToLower(subsStatus)),
		Source:   request.Msg.GetSource(),
		Metadata: metaDataMap,
	})
	if err != nil {
		errorLogger.LogServiceError(ctx, request, "UpdateProspect", err,
			"prospect_id", prospectId,
			"email", strings.ToLower(email),
			"activity", activity,
			"status", subsStatus,
			"source", request.Msg.GetSource())

		switch {
		case errors.Is(err, prospect.ErrNotExist):
			return nil, connect.NewError(connect.CodeNotFound, ErrProspectNotFound)
		case errors.Is(err, prospect.ErrEmailActivityAlreadyExists):
			return nil, connect.NewError(connect.CodeInvalidArgument, ErrConflictRequest)
		default:
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("UpdateProspect: prospect_id=%s email=%s activity=%s status=%s source=%s: %w", prospectId, strings.ToLower(email), activity, subsStatus, request.Msg.GetSource(), err))
		}
	}
	transformedProspect, err := transformProspectToPB(updatedProspect)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("UpdateProspect: entity_id=%s: %w", updatedProspect.ID, err))
	}
	return connect.NewResponse(&frontierv1beta1.UpdateProspectResponse{Prospect: transformedProspect}), nil
}

func (h *ConnectHandler) DeleteProspect(ctx context.Context, request *connect.Request[frontierv1beta1.DeleteProspectRequest]) (*connect.Response[frontierv1beta1.DeleteProspectResponse], error) {
	errorLogger := NewErrorLogger()
	prospectId := request.Msg.GetId()

	if prospectId == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, ErrProspectIdRequired)
	}
	err := h.prospectService.Delete(ctx, prospectId)
	if err != nil {
		errorLogger.LogServiceError(ctx, request, "DeleteProspect", err,
			"prospect_id", prospectId)

		switch {
		case errors.Is(err, prospect.ErrNotExist):
			return nil, connect.NewError(connect.CodeNotFound, ErrProspectNotFound)
		default:
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("DeleteProspect: prospect_id=%s: %w", prospectId, err))
		}
	}
	return connect.NewResponse(&frontierv1beta1.DeleteProspectResponse{}), nil
}

func convertStatusToPBFormat(status prospect.Status) frontierv1beta1.Prospect_Status {
	switch status {
	case prospect.Unsubscribed:
		return frontierv1beta1.Prospect_STATUS_UNSUBSCRIBED
	case prospect.Subscribed:
		return frontierv1beta1.Prospect_STATUS_SUBSCRIBED
	default:
		return frontierv1beta1.Prospect_STATUS_UNSUBSCRIBED
	}
}

func buildAndValidateMetadata(m map[string]any, h *ConnectHandler) (metadata.Metadata, error) {
	metaDataMap := metadata.Build(m)
	if err := h.metaSchemaService.Validate(metaDataMap, prospectMetaSchema); err != nil {
		return nil, ErrBadBodyMetaSchemaError
	}

	return metaDataMap, nil
}

func transformProspectToPB(prospect prospect.Prospect) (*frontierv1beta1.Prospect, error) {
	metaData, err := prospect.Metadata.ToStructPB()
	if err != nil {
		return &frontierv1beta1.Prospect{}, err
	}
	return &frontierv1beta1.Prospect{
		Id:        prospect.ID,
		Name:      prospect.Name,
		Email:     prospect.Email,
		Phone:     prospect.Phone,
		Activity:  prospect.Activity,
		Status:    convertStatusToPBFormat(prospect.Status),
		ChangedAt: timestamppb.New(prospect.ChangedAt),
		Source:    prospect.Source,
		Verified:  prospect.Verified,
		CreatedAt: timestamppb.New(prospect.CreatedAt),
		UpdatedAt: timestamppb.New(prospect.UpdatedAt),
		Metadata:  metaData,
	}, nil
}
