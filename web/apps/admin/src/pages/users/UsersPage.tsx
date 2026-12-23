import { UsersView, useAdminPaths } from "@raystack/frontier/admin";
import { useCallback } from "react";
import { useNavigate } from "react-router-dom";
import { clients } from "~/connect/clients";
import { exportCsvFromStream, toExportFileName } from "~/utils/helper";
import type { RQLExportRequest } from "@raystack/proton/frontier";

const adminClient = clients.admin({ useBinary: true });

export default function UsersPage() {
  const navigate = useNavigate();
  const paths = useAdminPaths();

  const onExportUsers = useCallback(async (query: RQLExportRequest) => {
    await exportCsvFromStream(
      adminClient.exportUsers,
      { query },
      toExportFileName("users.csv", query),
    );
  }, []);

  const onNavigateToUser = useCallback(
    (id: string) => {
      navigate(`/${paths.users}/${id}/${paths.organizations}`);
    },
    [navigate, paths.users, paths.organizations],
  );

  return (
    <UsersView
      onExportUsers={onExportUsers}
      onNavigateToUser={onNavigateToUser}
    />
  );
}
