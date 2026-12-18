import { DataTable, EmptyState, Flex } from "@raystack/apsara";
import { ExclamationTriangleIcon } from "@radix-ui/react-icons";
import { useQuery } from "@connectrpc/connect-query";
import {
  AdminServiceQueries,
  type SearchUserOrganizationsResponse_UserOrganization,
} from "@raystack/proton/frontier";
import { useEffect } from "react";
import { PageTitle } from "~/admin/components/PageTitle";
import { useAdminPaths } from "~/admin/hooks/useAdminPaths";
import { useTerminology } from "~/admin/hooks/useTerminology";
import { useUser } from "../user-context";
import { getColumns, getNameLabel, getRoleLabel } from "./columns";
import styles from "./organizations.module.css";

interface UserDetailsOrganizationsContentProps {
  onNavigate?: (path: string) => void;
}

export const UserDetailsOrganizationsContent = ({
  onNavigate,
}: UserDetailsOrganizationsContentProps) => {
  const { user, search } = useUser();
  const { setVisibility, onChange: onSearchChange, query: searchQuery } = search;
  const paths = useAdminPaths();
  const t = useTerminology();
  const orgsLabel = t.organization({ plural: true, case: "capital" });

  const { data, isLoading, error, refetch } = useQuery(
    AdminServiceQueries.searchUserOrganizations,
    { id: user?.id || "", query: {} },
    { enabled: !!user?.id, staleTime: 0, refetchOnWindowFocus: false },
  );

  useEffect(() => {
    setVisibility(true);
    return () => {
      onSearchChange("");
      setVisibility(false);
    };
  }, [setVisibility, onSearchChange]);

  if (error) {
    return (
      <EmptyState
        icon={<ExclamationTriangleIcon />}
        heading={`Failed to load ${orgsLabel.toLowerCase()}`}
        subHeading={error.message}
      />
    );
  }

  const userOrganizations = data?.userOrganizations || [];
  const roleOptions = [...new Set(userOrganizations.map(getRoleLabel))];
  // Filtered here, not via DataTable's query.search: in client mode Apsara
  // only syncs a non-empty search, so clearing it would leave rows filtered.
  const term = searchQuery.trim().toLowerCase();
  const rows = term
    ? userOrganizations.filter(org =>
        [getNameLabel(org), getRoleLabel(org)].some(v =>
          v.toLowerCase().includes(term),
        ),
      )
    : userOrganizations;

  const onRowClick = (row: SearchUserOrganizationsResponse_UserOrganization) =>
    onNavigate?.(`/${paths.organizations}/${row.orgId}`);

  return (
    <DataTable
      data={rows}
      columns={getColumns({ onReset: refetch, roleOptions })}
      mode="client"
      isLoading={isLoading}
      defaultSort={{ name: "joinedOn", order: "desc" }}
      onRowClick={onRowClick}>
      <Flex direction="column" className={styles.container}>
        <PageTitle title={`${orgsLabel} | ${user?.email} | Users`} />
        <DataTable.Toolbar />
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
