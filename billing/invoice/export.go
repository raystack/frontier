package invoice

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/raystack/salt/rql"
	"golang.org/x/text/currency"
)

const CSVContentType = "text/csv"

var csvHeaders = []string{
	"Invoice ID",
	"Organization ID",
	"Organization Name",
	"Organization Title",
	"Amount",
	"Currency",
	"State",
	"Invoice Link",
	"Created At",
}

func (s *Service) ExportInvoices(ctx context.Context, rqlQuery *rql.Query) ([]byte, string, error) {
	invoices, err := s.repository.Search(ctx, rqlQuery)
	if err != nil {
		return nil, "", err
	}

	var buf bytes.Buffer
	writer := csv.NewWriter(&buf)
	if err := writer.Write(csvHeaders); err != nil {
		return nil, "", err
	}
	for _, inv := range invoices {
		if err := writer.Write([]string{
			inv.ID,
			inv.OrgID,
			inv.OrgName,
			inv.OrgTitle,
			majorUnitAmount(inv.Amount, inv.Currency),
			inv.Currency,
			inv.State.String(),
			inv.InvoiceLink,
			inv.CreatedAt.Format(time.RFC3339),
		}); err != nil {
			return nil, "", err
		}
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), CSVContentType, nil
}

func majorUnitAmount(minor int64, cur string) string {
	unit, err := currency.ParseISO(strings.ToUpper(cur))
	if err != nil {
		return strconv.FormatInt(minor, 10)
	}
	scale, _ := currency.Standard.Rounding(unit)
	return fmt.Sprintf("%.*f", scale, float64(minor)/math.Pow10(scale))
}
