import { IconButton, Menu, toastManager } from "@raystack/apsara";
import { DotsHorizontalIcon } from "@radix-ui/react-icons";
import { useEffect, useMemo, useState } from "react";
import {
  type SearchUserOrganizationsResponse_UserOrganization,
  SearchOrganizationUsersResponse_OrganizationUserSchema,
} from "@raystack/proton/frontier";
import { create } from "@bufbuild/protobuf";
import { useOrganizationRoles } from "~/admin/hooks/useOrganizationRoles";
import { AssignRole } from "~/admin/components/AssignRole";
import { useUser } from "../user-context";

interface OrganizationActionsProps {
  data: SearchUserOrganizationsResponse_UserOrganization;
  onReset: () => void;
}

export const OrganizationActions = ({
  data,
  onReset,
}: OrganizationActionsProps) => {
  const [isAssignRoleOpen, setIsAssignRoleOpen] = useState(false);
  const { user } = useUser();
  // Only the dialog needs roles; fetch them when it opens (cached after).
  const { roles, isLoading, error } = useOrganizationRoles(data.orgId, {
    enabled: isAssignRoleOpen,
  });

  // Don't open an empty dialog when roles fail to load.
  useEffect(() => {
    if (!isAssignRoleOpen || !error) return;
    toastManager.add({
      title: "Failed to load roles",
      description: error.message,
      type: "error",
    });
    setIsAssignRoleOpen(false);
  }, [isAssignRoleOpen, error]);

  // AssignRole expects an org-user shape; build it from this membership row.
  const orgUser = useMemo(
    () =>
      create(
        SearchOrganizationUsersResponse_OrganizationUserSchema,
        Object.assign({}, user ?? {}, {
          roleNames: data.roleNames || [],
          roleTitles: data.roleTitles || [],
          roleIds: data.roleIds || [],
        }),
      ),
    [user, data.roleNames, data.roleTitles, data.roleIds],
  );

  return (
    <>
      {isAssignRoleOpen && !isLoading && !error && data.orgId && (
        <AssignRole
          roles={roles}
          user={orgUser}
          organizationId={data.orgId}
          organizationTitle={data.orgTitle || data.orgName}
          onRoleUpdate={() => {
            setIsAssignRoleOpen(false);
            onReset();
          }}
          onClose={() => setIsAssignRoleOpen(false)}
        />
      )}
      <Menu>
        <Menu.Trigger
          render={
            <IconButton
              size={3}
              data-test-id="admin-user-organization-action-menu">
              <DotsHorizontalIcon />
            </IconButton>
          }
        />
        <Menu.Content>
          <Menu.Item
            onClick={() => setIsAssignRoleOpen(true)}
            data-test-id="admin-user-details-assign-role">
            Assign role...
          </Menu.Item>
        </Menu.Content>
      </Menu>
    </>
  );
};
