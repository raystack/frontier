import { DataTable, Flex, Text, IconButton } from "@raystack/apsara";
import { CpuChipIcon } from "../../assets/icons/CpuChipIcon";
import styles from "../../components/navbar.module.css";
import { MagnifyingGlassIcon } from "@radix-ui/react-icons";
import React, { useCallback, useState } from "react";
import type { RQLExportRequest } from "@raystack/proton/frontier";
import { ExportCsvButton } from "../../components/ExportCsvButton";

interface NavbarProps {
  searchQuery?: string;
  exportQuery: RQLExportRequest;
  onExportCsv?: (query: RQLExportRequest) => Promise<void>;
}

const Navbar = ({ searchQuery, exportQuery, onExportCsv }: NavbarProps) => {
  const [showSearch, setShowSearch] = useState(searchQuery ? true : false);

  const toggleSearch = useCallback(() => {
    setShowSearch(prev => !prev);
  }, []);

  const onSearchBlur = useCallback((e: React.FocusEvent<HTMLInputElement>) => {
    const value = e.target.value;
    if (!value) {
      setShowSearch(false);
    }
  }, []);

  return (
    <nav className={styles.navbar}>
      <Flex gap={2}>
        <CpuChipIcon />
        <Text size="small" weight="medium">
          Audit Logs
        </Text>
      </Flex>
      <Flex align="center" gap={4}>
        {showSearch ? (
          <DataTable.Search
            autoFocus
            showClearButton={true}
            size="small"
            onBlur={onSearchBlur}
          />
        ) : (
          <IconButton
            size={3}
            aria-label="Search"
            data-test-id="admin-search-audit-logs-btn"
            onClick={toggleSearch}>
            <MagnifyingGlassIcon />
          </IconButton>
        )}
        {onExportCsv && (
          <ExportCsvButton
            query={exportQuery}
            onExport={onExportCsv}
            data-test-id="admin-download-audit-logs-list-btn"
          />
        )}
      </Flex>
    </nav>
  );
};

export default Navbar;
