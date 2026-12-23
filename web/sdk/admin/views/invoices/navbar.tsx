import { DataTable, Flex, IconButton, Text } from "@raystack/apsara";
import styles from "../../components/navbar.module.css";
import { InvoicesIcon } from "../../assets/icons/InvoicesIcon";
import { FocusEvent, useState } from "react";
import { MagnifyingGlassIcon } from "@radix-ui/react-icons";
import type { RQLExportRequest } from "@raystack/proton/frontier";
import { ExportCsvButton } from "../../components/ExportCsvButton";

interface InvoicesNavabarProps {
  searchQuery: string;
  exportQuery: RQLExportRequest;
  onExportCsv?: (query: RQLExportRequest) => Promise<void>;
}

export const InvoicesNavabar = ({
  searchQuery,
  exportQuery,
  onExportCsv,
}: InvoicesNavabarProps) => {
  const [showSearch, setShowSearch] = useState(searchQuery ? true : false);
  function toggleSearch() {
    setShowSearch(prev => !prev);
  }

  function onSearchBlur(e: FocusEvent<HTMLInputElement>) {
    const value = e.target.value;
    if (!value) {
      setShowSearch(false);
    }
  }

  return (
    <nav className={styles.navbar}>
      <Flex gap={2}>
        <InvoicesIcon />
        <Text size="small" weight="medium">
          Invoices
        </Text>
      </Flex>
      <Flex align="center" gap={4}>
        {showSearch ? (
          <DataTable.Search
            showClearButton={true}
            size="small"
            onBlur={onSearchBlur}
            autoFocus
          />
        ) : (
          <IconButton
            size={3}
            aria-label="Search"
            data-test-id="admin-search-invoices-btn"
            onClick={toggleSearch}>
            <MagnifyingGlassIcon />
          </IconButton>
        )}
        {onExportCsv && (
          <ExportCsvButton
            query={exportQuery}
            onExport={onExportCsv}
            data-test-id="admin-download-invoices-list-btn"
          />
        )}
      </Flex>
    </nav>
  );
};
