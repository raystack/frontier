import { Avatar, DataTableColumnDef, Flex, Text } from "@raystack/apsara";
import type { SearchUserOrganizationsResponse_UserOrganization } from "@raystack/proton/frontier";
import { formatTimestamp, TimeStamp } from "~/admin/utils/connect-timestamp";
import { OrganizationActions } from "./organization-actions";
import styles from "./organizations.module.css";

export const getColumns = ({
  onReset,
}: {
  onReset: () => void;
}): DataTableColumnDef<
  SearchUserOrganizationsResponse_UserOrganization,
  unknown
>[] => [
  {
    accessorKey: "orgTitle",
    header: "Name",
    classNames: {
      cell: styles["name-column"],
      header: styles["name-column"],
    },
    cell: ({ row }) => {
      const name = row.original.orgTitle || row.original.orgName;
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
    enableSorting: true,
  },
  {
    accessorKey: "roleTitles",
    header: "Role",
    cell: ({ getValue }) => (
      <Text>{(getValue() as string[] | undefined)?.join(", ") || "-"}</Text>
    ),
  },
  {
    accessorKey: "orgJoinedOn",
    header: "Joined On",
    cell: ({ getValue }) => (
      <Text>{formatTimestamp(getValue() as TimeStamp)}</Text>
    ),
    enableSorting: true,
  },
  {
    accessorKey: "projectCount",
    header: "Projects",
    cell: ({ getValue }) => <Text>{Number(getValue() ?? 0) || "-"}</Text>,
    enableSorting: true,
  },
  {
    accessorKey: "orgId",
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
