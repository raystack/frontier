import { IconButton, Menu } from "@raystack/apsara";
import { DotsHorizontalIcon } from "@radix-ui/react-icons";
import { useMemo, useState } from "react";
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
  const { roles, isLoading } = useOrganizationRoles(data.orgId, {
    enabled: isAssignRoleOpen,
  });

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
      {isAssignRoleOpen && !isLoading && data.orgId && (
        <AssignRole
          roles={roles}
          user={orgUser}
          organizationId={data.orgId}
          organizationName={data.orgTitle || data.orgName}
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
