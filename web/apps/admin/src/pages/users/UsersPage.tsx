import { UsersView, useAdminPaths } from "@raystack/frontier/admin";
import { useCallback } from "react";
import { useNavigate } from "react-router-dom";
import { clients } from "~/connect/clients";
import { exportCsvFromStream } from "~/utils/helper";

const adminClient = clients.admin({ useBinary: true });

export default function UsersPage() {
  const navigate = useNavigate();
  const paths = useAdminPaths();

  const onExportUsers = useCallback(async () => {
    await exportCsvFromStream(adminClient.exportUsers, {}, "users.csv");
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
