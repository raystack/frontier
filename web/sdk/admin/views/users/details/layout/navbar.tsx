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
  const { user, search } = useUser();
  const displayName = user?.title || user?.email || "";
  const t = useTerminology();
  const paths = useAdminPaths();

  const links = [
    {
      name: t.organization({ plural: true, case: "capital" }),
      path: `/${paths.users}/${user?.id}/${paths.organizations}`,
    },
    { name: "Security", path: `/${paths.users}/${user?.id}/security` },
  ];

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
          {links.map((link, index) => {
            const isActive = currentPath.startsWith(link.path);
            return (
              <Chip
                key={link.path + index}
                data-state={isActive ? "active" : undefined}
                variant="filled"
                className={styles["nav-chip"]}
                onClick={() => onNavigate?.(link.path)}
                data-test-id={`admin-nav-link-${link.name}`}>
                {link.name}
              </Chip>
            );
          })}
        </Flex>
      </Flex>
      <Flex align="center" gap={4}>
        {search.isVisible ? (
          <Search
            value={search.query}
            onChange={e => search.onChange(e.target.value)}
            onClear={() => search.onChange("")}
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
