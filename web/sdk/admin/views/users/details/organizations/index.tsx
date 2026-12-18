import { DataTable, EmptyState, Flex } from "@raystack/apsara";
import { ExclamationTriangleIcon } from "@radix-ui/react-icons";
import { useQuery } from "@connectrpc/connect-query";
import {
  AdminServiceQueries,
  type SearchUserOrganizationsResponse_UserOrganization,
} from "@raystack/proton/frontier";
import { PageTitle } from "~/admin/components/PageTitle";
import { useAdminPaths } from "~/admin/hooks/useAdminPaths";
import { useTerminology } from "~/admin/hooks/useTerminology";
import { useUser } from "../user-context";
import { getColumns } from "./columns";
import styles from "./organizations.module.css";

interface UserDetailsOrganizationsContentProps {
  onNavigate?: (path: string) => void;
}

export const UserDetailsOrganizationsContent = ({
  onNavigate,
}: UserDetailsOrganizationsContentProps) => {
  const { user } = useUser();
  const paths = useAdminPaths();
  const t = useTerminology();
  const orgsLabel = t.organization({ plural: true, case: "capital" });

  const { data, isLoading, error, refetch } = useQuery(
    AdminServiceQueries.searchUserOrganizations,
    { id: user?.id || "", query: {} },
    { enabled: !!user?.id, staleTime: 0, refetchOnWindowFocus: false },
  );

  if (error) {
    return (
      <EmptyState
        icon={<ExclamationTriangleIcon />}
        heading={`Failed to load ${orgsLabel.toLowerCase()}`}
        subHeading={error.message}
      />
    );
  }

  const onRowClick = (row: SearchUserOrganizationsResponse_UserOrganization) =>
    onNavigate?.(`/${paths.organizations}/${row.orgId}`);

  return (
    <DataTable
      data={data?.userOrganizations || []}
      columns={getColumns({ onReset: refetch })}
      mode="client"
      isLoading={isLoading}
      defaultSort={{ name: "orgJoinedOn", order: "desc" }}
      onRowClick={onRowClick}>
      <Flex direction="column" className={styles.container}>
        <PageTitle title={`${orgsLabel} | ${user?.email} | Users`} />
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
