import { Avatar, DataTableColumnDef, Flex, Text } from "@raystack/apsara";
import dayjs from "dayjs";
import { DATE_FORMAT } from "~/admin/utils/connect-timestamp";
import { OrganizationActions } from "./organization-actions";
import type { OrganizationRow, OrganizationRowStatus } from "./use-organization-rows";
import styles from "./organizations.module.css";

const STATUSES: OrganizationRowStatus[] = ["Joined", "Pending", "Expired"];

export const getColumns = ({
  onReset,
  orgsLabel,
}: {
  onReset: () => void;
  orgsLabel: string;
}): DataTableColumnDef<OrganizationRow, unknown>[] => [
  {
    accessorKey: "name",
    header: "Name",
    classNames: {
      cell: styles["name-column"],
      header: styles["name-column"],
    },
    cell: ({ row }) => (
      <Flex gap={4} align="center">
        <Avatar
          src={row.original.avatar}
          fallback={row.original.name?.[0]?.toUpperCase()}
          radius="full"
        />
        <Text>{row.original.name || "-"}</Text>
      </Flex>
    ),
    filterType: "string",
    enableColumnFilter: true,
    enableSorting: true,
  },
  {
    accessorKey: "role",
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
    header: "Joined On",
    cell: ({ getValue }) => {
      const date = getValue() as Date | null;
      return <Text>{date ? dayjs(date).format(DATE_FORMAT) : "-"}</Text>;
    },
    filterType: "date",
    enableColumnFilter: true,
    enableSorting: true,
  },
  {
    accessorKey: "status",
    header: "Status",
    cell: ({ getValue }) => {
      const status = getValue() as OrganizationRowStatus;
      return (
        <Text variant={status === "Expired" ? "danger" : undefined}>
          {status}
        </Text>
      );
    },
    filterType: "select",
    filterOptions: STATUSES.map(status => ({ label: status, value: status })),
    enableColumnFilter: true,
    enableSorting: true,
  },
  {
    // Group-by key only: puts the separator rows between the two lists.
    accessorKey: "type",
    header: "Type",
    cell: () => null,
    defaultHidden: true,
    enableGrouping: true,
    showGroupCount: true,
    groupLabelsMap: { membership: orgsLabel, invitation: "Invitations" },
  },
  {
    accessorKey: "actions",
    header: "",
    classNames: {
      header: styles["table-action-column"],
      cell: styles["table-action-column"],
    },
    // Menu lives in the row; don't let its clicks open the org.
    cell: ({ row }) =>
      row.original.membership ? (
        <div
          onClick={e => e.stopPropagation()}
          data-test-id="admin-user-organization-actions">
          <OrganizationActions data={row.original.membership} onReset={onReset} />
        </div>
      ) : null,
  },
];
