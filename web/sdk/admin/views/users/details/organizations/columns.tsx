import { Avatar, DataTableColumnDef, Flex, Text } from "@raystack/apsara";
import type { SearchUserOrganizationsResponse_UserOrganization } from "@raystack/proton/frontier";
import { formatTimestamp, timestampToDate } from "~/admin/utils/connect-timestamp";
import { OrganizationActions } from "./organization-actions";
import styles from "./organizations.module.css";

type UserOrganization = SearchUserOrganizationsResponse_UserOrganization;

export const getNameLabel = (row: UserOrganization) =>
  row.orgTitle || row.orgName || "";

export const getRoleLabel = (row: UserOrganization) =>
  row.roleTitles?.join(", ") || "-";

export const getColumns = ({
  onReset,
}: {
  onReset: () => void;
}): DataTableColumnDef<UserOrganization, unknown>[] => [
  {
    // Plain-value accessors below so client-side search, filter and sort see
    // strings and dates instead of proto objects.
    accessorKey: "name",
    accessorFn: getNameLabel,
    header: "Name",
    classNames: {
      cell: styles["name-column"],
      header: styles["name-column"],
    },
    cell: ({ row, getValue }) => {
      const name = getValue() as string;
      return (
        <Flex gap={4} align="center">
          <Avatar
            src={row.original.orgAvatar}
            fallback={name?.[0]?.toUpperCase()}
            radius="full"
          />
          <Text>{name || "-"}</Text>
        </Flex>
      );
    },
    filterType: "string",
    enableColumnFilter: true,
    enableSorting: true,
  },
  {
    accessorKey: "role",
    accessorFn: getRoleLabel,
    header: "Role",
    cell: ({ getValue }) => <Text>{getValue() as string}</Text>,
    // Text filter: a multi-role cell reads "Admin, Viewer", and Apsara's
    // select filters match the whole cell, so they would miss it.
    filterType: "string",
    enableColumnFilter: true,
    enableSorting: true,
  },
  {
    accessorKey: "joinedOn",
    accessorFn: row => timestampToDate(row.orgJoinedOn),
    header: "Joined On",
    cell: ({ row }) => (
      <Text>{formatTimestamp(row.original.orgJoinedOn)}</Text>
    ),
    filterType: "date",
    enableColumnFilter: true,
    enableSorting: true,
  },
  {
    accessorKey: "actions",
    header: "",
    classNames: {
      header: styles["table-action-column"],
      cell: styles["table-action-column"],
    },
    // Menu lives in the row; don't let its clicks open the org.
    cell: ({ row }) => (
      <div
        onClick={e => e.stopPropagation()}
        data-test-id="admin-user-organization-actions">
        <OrganizationActions data={row.original} onReset={onReset} />
      </div>
    ),
  },
];
