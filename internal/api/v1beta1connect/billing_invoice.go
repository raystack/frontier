package v1beta1connect

import (
	"context"
	"errors"
	"fmt"

	"connectrpc.com/connect"
	"github.com/raystack/frontier/billing/customer"
	"github.com/raystack/frontier/billing/invoice"
	"github.com/raystack/frontier/pkg/pagination"
	"github.com/raystack/frontier/pkg/utils"
	frontierv1beta1 "github.com/raystack/frontier/proto/v1beta1"
	"github.com/raystack/salt/rql"
	"google.golang.org/genproto/googleapis/api/httpbody"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func (h *ConnectHandler) ListAllInvoices(ctx context.Context, request *connect.Request[frontierv1beta1.ListAllInvoicesRequest]) (*connect.Response[frontierv1beta1.ListAllInvoicesResponse], error) {
	paginate := pagination.NewPagination(request.Msg.GetPageNum(), request.Msg.GetPageSize())

	invoices, err := h.invoiceService.ListAll(ctx, invoice.Filter{
		Pagination: paginate,
	})
	if err != nil {
		return nil, mapBillingError(ctx, fmt.Errorf("ListAllInvoices.ListAll: page_num=%d page_size=%d: %w", request.Msg.GetPageNum(), request.Msg.GetPageSize(), err))
	}
	var invoicePBs []*frontierv1beta1.Invoice
	for _, v := range invoices {
		invoicePB, err := transformInvoiceToPB(v)
		if err != nil {
			return nil, mapBillingError(ctx, fmt.Errorf("ListAllInvoices: invoice_id=%s: %w", v.ID, err))
		}
		invoicePBs = append(invoicePBs, invoicePB)
	}

	return connect.NewResponse(&frontierv1beta1.ListAllInvoicesResponse{
		Invoices: invoicePBs,
		Count:    paginate.Count,
	}), nil
}

func (h *ConnectHandler) ListInvoices(ctx context.Context, request *connect.Request[frontierv1beta1.ListInvoicesRequest]) (*connect.Response[frontierv1beta1.ListInvoicesResponse], error) {
	// Always infer billing_id from org_id
	cust, err := h.customerService.GetByOrgID(ctx, request.Msg.GetOrgId())
	if err != nil {
		// Return empty list if billing account doesn't exist
		if errors.Is(err, customer.ErrNotFound) {
			return connect.NewResponse(&frontierv1beta1.ListInvoicesResponse{
				Invoices: []*frontierv1beta1.Invoice{},
			}), nil
		}
		// Return bad request for invalid org_id
		if errors.Is(err, customer.ErrInvalidUUID) || errors.Is(err, customer.ErrInvalidID) {
			return nil, connect.NewError(connect.CodeInvalidArgument, ErrBadRequest)
		}
		return nil, mapBillingError(ctx, fmt.Errorf("ListInvoices.GetByOrgID: org_id=%s: %w", request.Msg.GetOrgId(), err))
	}
	billingID := cust.ID

	invoices, err := h.invoiceService.List(ctx, invoice.Filter{
		CustomerID:  billingID,
		NonZeroOnly: request.Msg.GetNonzeroAmountOnly(),
	})
	if err != nil {
		return nil, mapBillingError(ctx, fmt.Errorf("ListInvoices.List: org_id=%s billing_id=%s nonzero_amount_only=%v: %w", request.Msg.GetOrgId(), billingID, request.Msg.GetNonzeroAmountOnly(), err))
	}
	var invoicePBs []*frontierv1beta1.Invoice
	for _, v := range invoices {
		invoicePB, err := transformInvoiceToPB(v)
		if err != nil {
			return nil, mapBillingError(ctx, fmt.Errorf("ListInvoices: invoice_id=%s: %w", v.ID, err))
		}
		invoicePBs = append(invoicePBs, invoicePB)
	}

	response := &frontierv1beta1.ListInvoicesResponse{
		Invoices: invoicePBs,
	}

	// Handle response enrichment based on expand field
	response = h.enrichListInvoicesResponse(ctx, request.Msg, response)

	return connect.NewResponse(response), nil
}

func (h *ConnectHandler) GetUpcomingInvoice(ctx context.Context, request *connect.Request[frontierv1beta1.GetUpcomingInvoiceRequest]) (*connect.Response[frontierv1beta1.GetUpcomingInvoiceResponse], error) {
	// Always infer billing_id from org_id
	cust, err := h.customerService.GetByOrgID(ctx, request.Msg.GetOrgId())
	if err != nil {
		// Return empty invoice if billing account doesn't exist
		if errors.Is(err, customer.ErrNotFound) {
			return connect.NewResponse(&frontierv1beta1.GetUpcomingInvoiceResponse{
				Invoice: nil,
			}), nil
		}
		// Return bad request for invalid org_id
		if errors.Is(err, customer.ErrInvalidUUID) || errors.Is(err, customer.ErrInvalidID) {
			return nil, connect.NewError(connect.CodeInvalidArgument, ErrBadRequest)
		}
		return nil, mapBillingError(ctx, fmt.Errorf("GetUpcomingInvoice.GetByOrgID: org_id=%s: %w", request.Msg.GetOrgId(), err))
	}
	billingID := cust.ID

	invoice, err := h.invoiceService.GetUpcoming(ctx, billingID)
	if err != nil {
		return nil, mapBillingError(ctx, fmt.Errorf("GetUpcomingInvoice.GetUpcoming: org_id=%s billing_id=%s: %w", request.Msg.GetOrgId(), billingID, err))
	}
	invoicePB, err := transformInvoiceToPB(invoice)
	if err != nil {
		return nil, mapBillingError(ctx, fmt.Errorf("GetUpcomingInvoice: invoice_id=%s: %w", invoice.ID, err))
	}

	return connect.NewResponse(&frontierv1beta1.GetUpcomingInvoiceResponse{
		Invoice: invoicePB,
	}), nil
}

func transformInvoiceToPB(i invoice.Invoice) (*frontierv1beta1.Invoice, error) {
	metaData, err := i.Metadata.ToStructPB()
	if err != nil {
		return &frontierv1beta1.Invoice{}, err
	}

	pb := &frontierv1beta1.Invoice{
		Id:         i.ID,
		CustomerId: i.CustomerID,
		ProviderId: i.ProviderID,
		State:      i.State.String(),
		Currency:   i.Currency,
		Amount:     i.Amount,
		HostedUrl:  i.HostedURL,
		Metadata:   metaData,
	}
	if !i.DueAt.IsZero() {
		pb.DueDate = timestamppb.New(i.DueAt)
	}
	if !i.EffectiveAt.IsZero() {
		pb.EffectiveAt = timestamppb.New(i.EffectiveAt)
	}
	if !i.CreatedAt.IsZero() {
		pb.CreatedAt = timestamppb.New(i.CreatedAt)
	}
	if !i.PeriodStartAt.IsZero() {
		pb.PeriodStartAt = timestamppb.New(i.PeriodStartAt)
	}
	if !i.PeriodEndAt.IsZero() {
		pb.PeriodEndAt = timestamppb.New(i.PeriodEndAt)
	}
	return pb, nil
}

func (h *ConnectHandler) GenerateInvoices(ctx context.Context, request *connect.Request[frontierv1beta1.GenerateInvoicesRequest]) (*connect.Response[frontierv1beta1.GenerateInvoicesResponse], error) {
	err := h.invoiceService.TriggerCreditOverdraftInvoices(ctx)
	if err != nil {
		return nil, mapBillingError(ctx, fmt.Errorf("GenerateInvoices.TriggerCreditOverdraftInvoices: %w", err))
	}
	return connect.NewResponse(&frontierv1beta1.GenerateInvoicesResponse{}), nil
}

func (h *ConnectHandler) SearchInvoices(ctx context.Context, request *connect.Request[frontierv1beta1.SearchInvoicesRequest]) (*connect.Response[frontierv1beta1.SearchInvoicesResponse], error) {
	var invoices []*frontierv1beta1.SearchInvoicesResponse_Invoice

	rqlQuery, err := utils.TransformProtoToRQL(request.Msg.GetQuery(), invoice.InvoiceWithOrganization{})
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("failed to read rql query: %v", err))
	}

	err = rql.ValidateQuery(rqlQuery, invoice.InvoiceWithOrganization{})
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("failed to validate rql query: %v", err))
	}

	invoicesData, err := h.invoiceService.SearchInvoices(ctx, rqlQuery)
	if err != nil {
		if errors.Is(err, invoice.ErrBadInput) {
			return nil, connect.NewError(connect.CodeInvalidArgument, err)
		}
		return nil, mapBillingError(ctx, fmt.Errorf("SearchInvoices.SearchInvoices: query_offset=%d query_limit=%d: %w", rqlQuery.Offset, rqlQuery.Limit, err))
	}

	for _, v := range invoicesData {
		invoices = append(invoices, transformInvoiceToSearchPB(v))
	}

	return connect.NewResponse(&frontierv1beta1.SearchInvoicesResponse{
		Invoices: invoices,
		Pagination: &frontierv1beta1.RQLQueryPaginationResponse{
			Offset: uint32(rqlQuery.Offset),
			Limit:  uint32(rqlQuery.Limit),
		},
	}), nil
}

func (h *ConnectHandler) ExportInvoices(ctx context.Context, request *connect.Request[frontierv1beta1.ExportInvoicesRequest], stream *connect.ServerStream[httpbody.HttpBody]) error {
	rqlQuery, err := utils.TransformExportProtoToRQL(request.Msg.GetQuery(), invoice.InvoiceWithOrganization{})
	if err != nil {
		return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("failed to read rql query: %v", err))
	}

	err = rql.ValidateQuery(rqlQuery, invoice.InvoiceWithOrganization{})
	if err != nil {
		return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("failed to validate rql query: %v", err))
	}

	invoicesData, contentType, err := h.invoiceService.ExportInvoices(ctx, rqlQuery)
	if err != nil {
		if errors.Is(err, invoice.ErrBadInput) {
			return connect.NewError(connect.CodeInvalidArgument, err)
		}
		return mapBillingError(ctx, fmt.Errorf("ExportInvoices.ExportInvoices: %w", err))
	}

	return streamBytesInChunks(invoicesData, contentType, stream)
}

func transformInvoiceToSearchPB(v invoice.InvoiceWithOrganization) *frontierv1beta1.SearchInvoicesResponse_Invoice {
	return &frontierv1beta1.SearchInvoicesResponse_Invoice{
		Id:          v.ID,
		Amount:      v.Amount,
		Currency:    v.Currency,
		State:       v.State.String(),
		InvoiceLink: v.InvoiceLink,
		CreatedAt:   timestamppb.New(v.CreatedAt),
		OrgId:       v.OrgID,
		OrgName:     v.OrgName,
		OrgTitle:    v.OrgTitle,
	}
}

// enrichListInvoicesResponse enriches the response with expanded fields
func (h *ConnectHandler) enrichListInvoicesResponse(ctx context.Context, req *frontierv1beta1.ListInvoicesRequest, resp *frontierv1beta1.ListInvoicesResponse) *frontierv1beta1.ListInvoicesResponse {
	expandModels := parseExpandModels(req)
	if len(expandModels) == 0 {
		// no need to enrich the response
		return resp
	}

	if len(resp.GetInvoices()) > 0 {
		for iIdx, i := range resp.GetInvoices() {
			if expandModels["customer"] {
				ba, _ := h.GetBillingAccount(ctx, connect.NewRequest(&frontierv1beta1.GetBillingAccountRequest{
					Id: i.GetCustomerId(),
				}))
				if ba != nil && ba.Msg != nil {
					resp.Invoices[iIdx].Customer = ba.Msg.GetBillingAccount()
				}
			}
		}
	}

	return resp
}
