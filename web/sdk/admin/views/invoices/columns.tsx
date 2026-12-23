import { Amount, Button, type DataTableColumnDef, Text } from "@raystack/apsara";
import type { SearchInvoicesResponse_Invoice } from "@raystack/proton/frontier";
import { formatTimestamp, TimeStamp } from "~/admin/utils/connect-timestamp";
import {
  InvoiceStatusesMap,
  type InvoiceStatusKey,
} from "~/admin/utils/invoice-statuses";
import { capitalize } from "~/utils";
import { TerminologyEntity } from "../../hooks/useTerminology";
import styles from "./invoices.module.css";

const FIXED_COLUMN_STYLE = { flex: "0 0 180px", maxWidth: 180 };
// One flex basis for Billed On, Status and Organization, so Billed On's 24px side padding doesn't make it wider.
const FLEX_COLUMN_STYLE = { flex: "1 1 48px" };

interface GetColumnsOptions {
  t: {
    organization: TerminologyEntity;
  };
}

export const getColumns = ({ t }: GetColumnsOptions): DataTableColumnDef<
  SearchInvoicesResponse_Invoice,
  unknown
>[] => {
  return [
    {
      accessorKey: "createdAt",
      header: "Billed On",
      classNames: {
        cell: styles["first-column"],
        header: styles["first-column"],
      },
      styles: { cell: FLEX_COLUMN_STYLE, header: FLEX_COLUMN_STYLE },
      filterType: "date",
      enableColumnFilter: true,
      cell: ({ getValue }) => (
        <Text size="regular">{formatTimestamp(getValue() as TimeStamp)}</Text>
      ),
      enableHiding: true,
      enableSorting: true,
    },
    {
      enableColumnFilter: true,
      accessorKey: "state",
      filterOptions: Object.entries(InvoiceStatusesMap).map(
        ([value, label]) => ({ value, label }),
      ),
      filterType: "select",
      header: "Status",
      styles: { cell: FLEX_COLUMN_STYLE, header: FLEX_COLUMN_STYLE },
      cell: ({ getValue }) => {
        const value = getValue() as string;
        return (
          InvoiceStatusesMap[value as InvoiceStatusKey] ?? capitalize(value)
        );
      },
    },
    {
      accessorKey: "orgTitle",
      header: t.organization({ case: "capital" }),
      styles: { cell: FLEX_COLUMN_STYLE, header: FLEX_COLUMN_STYLE },
      cell: ({ row, getValue }) => {
        return getValue() as string;
      },
    },
    {
      header: "Amount",
      accessorKey: "amount",
      styles: { cell: FIXED_COLUMN_STYLE, header: FIXED_COLUMN_STYLE },
      cell: ({ row, getValue }) => {
        const value = Number(getValue());
        return <Amount value={value} currency={row.original.currency} />;
      },
    },
    {
      accessorKey: "invoiceLink",
      header: "",
      styles: { cell: FIXED_COLUMN_STYLE, header: FIXED_COLUMN_STYLE },
      cell: ({ getValue }) => {
        const link = getValue() as string;
        return link ? (
          <Button
            variant="text"
            color="accent"
            size="small"
            render={
              <a
                href={link}
                target="_blank"
                rel="noopener noreferrer"
                role="link"
                data-test-id="frontier-admin-invoice-link"
              />
            }
            data-test-id="frontier-admin-invoice-link">
            View Invoice
          </Button>
        ) : (
          <Text>-</Text>
        );
      },
    },
  ];
};
