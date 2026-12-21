import { InvoicesView } from "@raystack/frontier/admin";
import { useCallback } from "react";
import type { RQLExportRequest } from "@raystack/proton/frontier";
import { clients } from "~/connect/clients";
import { exportCsvFromStream, toExportFileName } from "~/utils/helper";

const adminClient = clients.admin({ useBinary: true });

export default function InvoicesPage() {
  const onExportCsv = useCallback(async (query: RQLExportRequest) => {
    await exportCsvFromStream(
      adminClient.exportInvoices,
      { query },
      toExportFileName("invoices.csv", query),
    );
  }, []);

  return <InvoicesView onExportCsv={onExportCsv} />;
}
