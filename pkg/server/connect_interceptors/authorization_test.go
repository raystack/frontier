package connectinterceptors

import (
	"testing"

	"github.com/raystack/frontier/proto/v1beta1/frontierv1beta1connect"
	"github.com/stretchr/testify/assert"
)

func TestAuthorizationValidationMapHasAdminExports(t *testing.T) {
	for _, procedure := range []string{
		frontierv1beta1connect.AdminServiceExportOrganizationsProcedure,
		frontierv1beta1connect.AdminServiceExportUsersProcedure,
		frontierv1beta1connect.AdminServiceExportAuditRecordsProcedure,
		frontierv1beta1connect.AdminServiceExportInvoicesProcedure,
	} {
		_, ok := authorizationValidationMap[procedure]
		assert.True(t, ok, procedure)
	}
}
