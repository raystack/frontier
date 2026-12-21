import { Avatar, getAvatarColor, SidePanel } from "@raystack/apsara";
import { SidePanelDetails } from "./side-panel-details";
import styles from "./side-panel.module.css";
import { useUser } from "../user-context";

export const UserDetailsSidePanel = () => {
  const { user } = useUser();
  const displayName = user?.title || user?.email || "";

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
    </SidePanel>
  );
};
