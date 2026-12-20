package v1beta1connect

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect"
	frontierv1beta1 "github.com/raystack/frontier/proto/v1beta1"
	"github.com/raystack/frontier/proto/v1beta1/frontierv1beta1connect"
	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/api/httpbody"
)

func newExportTestClient(t *testing.T, handler *ConnectHandler) frontierv1beta1connect.AdminServiceClient {
	t.Helper()
	mux := http.NewServeMux()
	mux.Handle(frontierv1beta1connect.NewAdminServiceHandler(handler))
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return frontierv1beta1connect.NewAdminServiceClient(server.Client(), server.URL)
}

func readExport(t *testing.T, stream *connect.ServerStreamForClient[httpbody.HttpBody], err error) string {
	t.Helper()
	require.NoError(t, err)
	var out strings.Builder
	for stream.Receive() {
		out.Write(stream.Msg().GetData())
	}
	require.NoError(t, stream.Err())
	return out.String()
}

func stringFilter(name, operator, value string) *frontierv1beta1.RQLFilter {
	return &frontierv1beta1.RQLFilter{
		Name:     name,
		Operator: operator,
		Value:    &frontierv1beta1.RQLFilter_StringValue{StringValue: value},
	}
}
