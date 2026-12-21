import { DataTable, EmptyState, Flex, Text } from "@raystack/apsara";
import { ExclamationTriangleIcon } from "@radix-ui/react-icons";
import { useEffect } from "react";
import { PageTitle } from "~/admin/components/PageTitle";
import { useAdminPaths } from "~/admin/hooks/useAdminPaths";
import { useTerminology } from "~/admin/hooks/useTerminology";
import { useUser } from "../user-context";
import { getColumns } from "./columns";
import { type OrganizationRow, useOrganizationRows } from "./use-organization-rows";
import styles from "./organizations.module.css";

// Group by row type so a separator row splits memberships from invitations;
// only used when the user has invitations.
const GROUP_QUERY = { group_by: ["type"] };

/** Organizations tab; render inside `UserDetailsView`. */
export const UserOrganizationsView = () => {
  const { user, search, onNavigate } = useUser();
  const { setVisibility, onChange: onSearchChange, query: searchQuery } = search;
  const paths = useAdminPaths();
  const t = useTerminology();
  const orgsLabel = t.organization({ plural: true, case: "capital" });

  const { rows, isLoading, error, invitationsError, refetch } =
    useOrganizationRows(user);

  useEffect(() => {
    setVisibility(true);
    return () => {
      onSearchChange("");
      setVisibility(false);
    };
    // user id: a cached user switch keeps this tab mounted; reset its search.
  }, [setVisibility, onSearchChange, user?.id]);

  if (error) {
    return (
      <EmptyState
        icon={<ExclamationTriangleIcon />}
        heading={`Failed to load ${orgsLabel.toLowerCase()}`}
        subHeading={error.message}
      />
    );
  }

  // Filtered here, not via DataTable's query.search: in client mode Apsara
  // only syncs a non-empty search, so clearing it would leave rows filtered.
  const term = searchQuery.trim().toLowerCase();
  const visibleRows = term
    ? rows.filter(row =>
        [row.name, row.role].some(v => v.toLowerCase().includes(term)),
      )
    : rows;

  const hasInvitations = rows.some(row => row.type === "invitation");

  const onRowClick = (row: OrganizationRow) =>
    onNavigate?.(`/${paths.organizations}/${row.orgId}`);

  return (
    <DataTable
      // Apsara reads group_by only on mount; remount when grouping toggles.
      key={hasInvitations ? "grouped" : "flat"}
      data={visibleRows}
      columns={getColumns({ onReset: refetch, orgsLabel })}
      mode="client"
      isLoading={isLoading}
      query={hasInvitations ? GROUP_QUERY : undefined}
      defaultSort={{ name: "joinedOn", order: "desc" }}
      getRowId={row => row.id}
      onRowClick={onRowClick}>
      <Flex direction="column" className={styles.container}>
        <PageTitle
          title={`${orgsLabel} | ${user?.email} | ${t.user({ plural: true, case: "capital" })}`}
        />
        <DataTable.Toolbar />
        {invitationsError ? (
          <Text variant="danger" className={styles.notice}>
            Failed to load invitations
          </Text>
        ) : null}
        <DataTable.Content
          classNames={{ root: styles.table }}
          emptyState={
            <EmptyState
              icon={<ExclamationTriangleIcon />}
              heading={`No ${orgsLabel.toLowerCase()}`}
            />
          }
        />
      </Flex>
    </DataTable>
  );
};
