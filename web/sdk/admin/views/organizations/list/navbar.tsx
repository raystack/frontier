import {
  Button,
  DataTable,
  Flex,
  Text,
  Separator,
  IconButton,
} from "@raystack/apsara";
import { OrganizationIcon } from "@raystack/apsara/icons";
import styles from "../../../components/navbar.module.css";
import { MagnifyingGlassIcon, PlusIcon } from "@radix-ui/react-icons";
import React, { useState } from "react";
import type { RQLExportRequest } from "@raystack/proton/frontier";
import { useTerminology } from "../../../hooks/useTerminology";
import { ExportCsvButton } from "../../../components/ExportCsvButton";

interface OrganizationsNavabarProps {
  searchQuery?: string;
  openCreatePanel: () => void;
  exportQuery: RQLExportRequest;
  onExportCsv?: (query: RQLExportRequest) => Promise<void>;
}

export const OrganizationsNavabar = ({
  searchQuery,
  openCreatePanel,
  exportQuery,
  onExportCsv,
}: OrganizationsNavabarProps) => {
  const t = useTerminology();
  const [showSearch, setShowSearch] = useState(searchQuery ? true : false);

  function toggleSearch() {
    setShowSearch((prev) => !prev);
  }

  function onSearchBlur(e: React.FocusEvent<HTMLInputElement>) {
    const value = e.target.value;
    if (!value) {
      setShowSearch(false);
    }
  }

  return (
    <nav className={styles.navbar}>
      <Flex gap={2}>
        <OrganizationIcon />
        <Text size="small" weight="medium">
          {t.organization({ plural: true, case: "capital" })}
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
          <>
            <Button
              variant="text"
              color="neutral"
              leadingIcon={<PlusIcon />}
              data-test-id="admin-create-organization-btn"
              onClick={openCreatePanel}
            >
              New {t.organization({ case: "capital" })}
            </Button>
            <Separator orientation="vertical" size="small" />
            <IconButton
              size={3}
              aria-label="Search"
              data-test-id="admin-search-organization-btn"
              onClick={toggleSearch}
            >
              <MagnifyingGlassIcon />
            </IconButton>
          </>
        )}
        {onExportCsv ? (
          <ExportCsvButton
            query={exportQuery}
            onExport={onExportCsv}
            data-test-id="admin-download-organization-list-btn"
          />
        ) : null}
      </Flex>
    </nav>
  );
};
