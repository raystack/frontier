import type { ComponentType } from "react";
import { useAdminPaths } from "../../../hooks/useAdminPaths";
import { useTerminology } from "../../../hooks/useTerminology";
import { UserOrganizationsView } from "./organizations";
import { UserSecurityView } from "./security";

export interface UserTab {
  /** Last URL segment of the tab, e.g. `/users/:id/<key>`. */
  key: string;
  label: string;
  /** Tab content; only `UsersView` needs it, routed hosts render their own. */
  View?: ComponentType;
}

/** Built-in user tabs by name, for hosts composing their own `tabs` list. */
export const useUserTabs = () => {
  const t = useTerminology();
  const paths = useAdminPaths();
  return {
    organizations: {
      key: paths.organizations,
      label: t.organization({ plural: true, case: "capital" }),
      View: UserOrganizationsView,
    },
    security: { key: "security", label: "Security", View: UserSecurityView },
  } satisfies Record<string, UserTab>;
};

/** Built-in tabs in display order; the first is the default. */
export const useDefaultUserTabs = (): UserTab[] => {
  const { organizations, security } = useUserTabs();
  return [organizations, security];
};

/** The tab named by the path's last segment, or the default tab. */
export const getActiveTab = (tabs: UserTab[], currentPath = ""): UserTab => {
  const segment = currentPath.split(/[?#]/)[0].split("/").filter(Boolean).pop();
  return tabs.find(tab => tab.key === segment) ?? tabs[0];
};
