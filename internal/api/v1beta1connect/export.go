package v1beta1connect

import (
	"github.com/raystack/salt/rql"
)

const filteredExportHeading = "Filtered export: this file contains only the rows that match the applied filters."

func exportHeading(query *rql.Query) []byte {
	if len(query.Filters) == 0 && query.Search == "" {
		return nil
	}
	return []byte(filteredExportHeading + "\n")
}

func withExportHeading(query *rql.Query, data []byte) []byte {
	heading := exportHeading(query)
	if heading == nil {
		return data
	}
	return append(heading, data...)
}
