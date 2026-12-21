import {
  UsersView,
  toExportFileName,
  useAdminPaths,
} from "@raystack/frontier/admin";
import { useCallback } from "react";
import { useParams, useNavigate, useLocation } from "react-router-dom";
import { clients } from "~/connect/clients";
import { exportCsvFromStream } from "~/utils/helper";
import type { RQLExportRequest } from "@raystack/proton/frontier";

const adminClient = clients.admin({ useBinary: true });

export default function UsersPage() {
  const { userId } = useParams();
  const navigate = useNavigate();
  const location = useLocation();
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
      navigate(`/${paths.users}/${id}/security`);
    },
    [navigate, paths.users],
  );

  return (
    <UsersView
      selectedUserId={userId}
      onCloseDetail={() => navigate(`/${paths.users}`)}
      onExportUsers={onExportUsers}
      onNavigateToUser={onNavigateToUser}
      currentPath={location.pathname}
      onNavigate={navigate}
    />
  );
}
