package v1beta1connect

import (
	"context"
	"encoding/csv"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/raystack/frontier/internal/api/v1beta1connect/mocks"
	frontierv1beta1 "github.com/raystack/frontier/proto/v1beta1"
	"github.com/raystack/frontier/proto/v1beta1/frontierv1beta1connect"
	"github.com/raystack/salt/rql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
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

func TestExportHeading(t *testing.T) {
	tests := []struct {
		name  string
		query *rql.Query
		want  string
	}{
		{
			name:  "no filters and no search",
			query: &rql.Query{},
		},
		{
			name:  "sort alone does not narrow the rows",
			query: &rql.Query{Sort: []rql.Sort{{Name: "created_at", Order: "desc"}}},
		},
		{
			name:  "a filter",
			query: &rql.Query{Filters: []rql.Filter{{Name: "state", Operator: "eq", Value: "enabled"}}},
			want:  filteredExportHeading + "\n",
		},
		{
			name:  "a search",
			query: &rql.Query{Search: "acme"},
			want:  filteredExportHeading + "\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, string(exportHeading(tt.query)))
		})
	}
}

func TestWithExportHeading(t *testing.T) {
	data := []byte("Name\nacme\n")

	t.Run("an unfiltered query returns the data as is", func(t *testing.T) {
		got := withExportHeading(&rql.Query{}, data)
		assert.Equal(t, data, got)
		assert.Same(t, &data[0], &got[0])
	})

	t.Run("a filtered query puts the heading first", func(t *testing.T) {
		got := withExportHeading(&rql.Query{Search: "acme"}, data)
		assert.Equal(t, filteredExportHeading+"\nName\nacme\n", string(got))
		assert.Equal(t, "Name\nacme\n", string(data))
	})
}

func TestExportHeadingIsOneCSVField(t *testing.T) {
	reader := csv.NewReader(strings.NewReader(string(exportHeading(&rql.Query{Search: "x"}))))
	record, err := reader.Read()
	require.NoError(t, err)
	assert.Equal(t, []string{filteredExportHeading}, record)
}

func TestExportAuditRecordsHeading(t *testing.T) {
	const rows = "Record ID,Event\nr1,app.user.created\n"

	tests := []struct {
		name  string
		query *frontierv1beta1.RQLExportRequest
		want  string
	}{
		{
			name:  "no query",
			query: nil,
			want:  rows,
		},
		{
			name:  "sort only",
			query: &frontierv1beta1.RQLExportRequest{Sort: []*frontierv1beta1.RQLSort{{Name: "occurred_at", Order: "desc"}}},
			want:  rows,
		},
		{
			name:  "filtered",
			query: &frontierv1beta1.RQLExportRequest{Filters: []*frontierv1beta1.RQLFilter{stringFilter("event", "eq", "app.user.created")}},
			want:  filteredExportHeading + "\n" + rows,
		},
		{
			name:  "searched",
			query: &frontierv1beta1.RQLExportRequest{Search: "user"},
			want:  filteredExportHeading + "\n" + rows,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := mocks.NewAuditRecordService(t)
			svc.EXPECT().Export(mock.Anything, mock.Anything).Return(strings.NewReader(rows), "text/csv", nil)
			client := newExportTestClient(t, &ConnectHandler{auditRecordService: svc})

			stream, err := client.ExportAuditRecords(context.Background(),
				connect.NewRequest(&frontierv1beta1.ExportAuditRecordsRequest{Query: tt.query}))

			assert.Equal(t, tt.want, readExport(t, stream, err))
		})
	}
}
