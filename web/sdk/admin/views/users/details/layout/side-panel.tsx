import { Avatar, getAvatarColor, SidePanel, Text } from "@raystack/apsara";
import { SidePanelDetails } from "./side-panel-details";
import { SidePanelInvitation } from "./side-panel-invitation";
import styles from "./side-panel.module.css";
import { useUser } from "../user-context";
import { FrontierServiceQueries } from "@raystack/proton/frontier";
import { useQuery } from "@connectrpc/connect-query";

export const UserDetailsSidePanel = () => {
  const { user } = useUser();
  const displayName = user?.title || user?.email || "";

  const {
    data: invitationsResponse,
    isLoading: isInvitationsLoading,
    error: invitationsError,
  } = useQuery(
    FrontierServiceQueries.listUserInvitations,
    // `id` is the user's email, not their uuid — invitations are keyed by email
    // since the invitee may not have an account yet.
    {
      id: user?.email || "",
    },
    {
      enabled: !!user?.email,
      staleTime: 0,
      refetchOnWindowFocus: false,
    },
  );

  const invitations = invitationsResponse?.invitations || [];

  return (
    <SidePanel
      data-test-id="admin-user-details-sidepanel"
      className={styles["side-panel"]}>
      <SidePanel.Header
        title={displayName}
        icon={
          <Avatar
            fallback={displayName?.[0]?.toUpperCase()}
            color={getAvatarColor(user?.id || "")}
            src={user?.avatar}
          />
        }
      />
      <SidePanel.Section>
        <SidePanelDetails />
      </SidePanel.Section>
      {invitationsError ? (
        <SidePanel.Section>
          <Text variant="danger">Failed to load user invitations</Text>
        </SidePanel.Section>
      ) : isInvitationsLoading ? (
        <SidePanel.Section>
          <SidePanelInvitation showTitle isLoading />
        </SidePanel.Section>
      ) : (
        invitations?.map((invite, index) => (
          <SidePanel.Section key={invite.id}>
            <SidePanelInvitation data={invite} showTitle={index === 0} />
          </SidePanel.Section>
        ))
      )}
    </SidePanel>
  );
};
