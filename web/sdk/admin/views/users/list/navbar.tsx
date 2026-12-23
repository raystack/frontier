import {
  DataTable,
  Flex,
  Text,
  Separator,
  IconButton,
} from "@raystack/apsara";
import styles from "../../../components/navbar.module.css";
import { MagnifyingGlassIcon } from "@radix-ui/react-icons";
import type { RQLExportRequest } from "@raystack/proton/frontier";
import UserIcon from "../../../assets/icons/UsersIcon";
import React, { useState } from "react";
import { InviteUser } from "./invite-users";
import { ExportCsvButton } from "../../../components/ExportCsvButton";

interface NavbarProps {
  searchQuery?: string;
  exportQuery: RQLExportRequest;
  onExportUsers?: (query: RQLExportRequest) => Promise<void>;
}

const Navbar = ({ searchQuery, exportQuery, onExportUsers }: NavbarProps) => {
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
        <UserIcon />
        <Text size="small" weight="medium">
          Users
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
          <>
            <InviteUser />
            <Separator orientation="vertical" size="small" />
            <IconButton
              size={3}
              aria-label="Search"
              data-test-id="admin-search-users-btn"
              onClick={toggleSearch}
            >
              <MagnifyingGlassIcon />
            </IconButton>
          </>
        )}
        {onExportUsers && (
          <ExportCsvButton
            query={exportQuery}
            onExport={onExportUsers}
            data-test-id="admin-download-users-list-btn"
          />
        )}
      </Flex>
    </nav>
  );
};

export default Navbar;
