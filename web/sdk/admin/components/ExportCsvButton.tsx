import { IconButton, Spinner, Tooltip, toastManager } from "@raystack/apsara";
import { DownloadIcon } from "@radix-ui/react-icons";
import { useState } from "react";
import type { RQLExportRequest } from "@raystack/proton/frontier";
import { isFilteredExport } from "../utils/export";

interface ExportCsvButtonProps {
  query: RQLExportRequest;
  onExport: (query: RQLExportRequest) => Promise<void>;
  "data-test-id": string;
}

export const ExportCsvButton = ({
  query,
  onExport,
  "data-test-id": testId,
}: ExportCsvButtonProps) => {
  const [isExporting, setIsExporting] = useState(false);
  const label = isFilteredExport(query)
    ? "Export filtered list as CSV"
    : "Export all as CSV";

  async function handleExport() {
    try {
      setIsExporting(true);
      await onExport(query);
    } catch (error) {
      console.error(error);
      toastManager.add({ title: "Failed to export CSV", type: "error" });
    } finally {
      setIsExporting(false);
    }
  }

  return (
    <Tooltip>
      <Tooltip.Trigger
        render={
          <IconButton
            size={3}
            aria-label={label}
            data-test-id={testId}
            onClick={handleExport}
            disabled={isExporting}
          />
        }>
        {isExporting ? <Spinner /> : <DownloadIcon />}
      </Tooltip.Trigger>
      <Tooltip.Content>{label}</Tooltip.Content>
    </Tooltip>
  );
};
