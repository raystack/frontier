import {
  Avatar,
  Breadcrumb,
  Chip,
  Flex,
  IconButton,
  Search,
  getAvatarColor,
} from "@raystack/apsara";
import { SidebarIcon } from "@raystack/apsara/icons";
import UserIcon from "../../../../assets/icons/UsersIcon";
import styles from "../../../../components/navbar.module.css";
import { useUser } from "../user-context";
import { useTerminology } from "../../../../hooks/useTerminology";
import { useAdminPaths } from "../../../../hooks/useAdminPaths";
import { getActiveTab } from "../tabs";

interface UserDetailsNavbarProps {
  toggleSidePanel: () => void;
  currentPath?: string;
  onNavigate?: (path: string) => void;
}

export const UserDetailsNavbar = ({
  toggleSidePanel,
  currentPath = "",
  onNavigate,
}: UserDetailsNavbarProps) => {
  const { user, search, tabs } = useUser();
  const displayName = user?.title || user?.email || "";
  const t = useTerminology();
  const paths = useAdminPaths();

  const activeTab = getActiveTab(tabs, currentPath);

  return (
    <nav className={styles.navbar}>
      <Flex gap={5} align="center">
        <Breadcrumb size="small">
          <Breadcrumb.Item
            href={`/${paths.users}`}
            leadingIcon={<UserIcon />}
            data-test-id="admin-user-details-breadcrumb-users">
            {t.user({ plural: true, case: "capital" })}
          </Breadcrumb.Item>
          <Breadcrumb.Separator />
          <Breadcrumb.Item
            href={`/${paths.users}/${user?.id}`}
            leadingIcon={
              <Avatar
                color={getAvatarColor(user?.id || "")}
                src={user?.avatar}
                fallback={displayName?.[0]?.toUpperCase()}
                size={1}
              />
            }
            data-test-id="admin-user-details-breadcrumb-user">
            {displayName}
          </Breadcrumb.Item>
        </Breadcrumb>
        <Flex gap={3}>
          {tabs.map(tab => (
            <Chip
              key={tab.key}
              data-state={tab.key === activeTab.key ? "active" : undefined}
              variant="filled"
              className={styles["nav-chip"]}
              onClick={() =>
                onNavigate?.(`/${paths.users}/${user?.id}/${tab.key}`)
              }
              data-test-id={`admin-nav-link-${tab.label}`}>
              {tab.label}
            </Chip>
          ))}
        </Flex>
      </Flex>
      <Flex align="center" gap={4}>
        {search.isVisible ? (
          <Search
            value={search.query}
            onChange={e => search.onChange(e.target.value)}
            onKeyDown={e => {
              if (e.key === "Enter" && !e.nativeEvent.isComposing && e.keyCode !== 229) {
                search.onSubmit?.(e.currentTarget.value);
              }
            }}
            onClear={() => {
              search.onChange("");
              search.onSubmit?.("");
            }}
            placeholder="Search"
            size="small"
            showClearButton
            data-test-id="admin-user-details-navbar-search"
          />
        ) : null}
        <IconButton
          size={3}
          data-test-id="admin-user-details-sidepanel-button"
          onClick={toggleSidePanel}>
          <SidebarIcon />
        </IconButton>
      </Flex>
    </nav>
  );
};
