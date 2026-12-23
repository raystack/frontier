import type { RQLExportRequest } from "@raystack/proton/frontier";
import { UsersList } from "./list/list";
import { UserDetailsView } from "./details/user-details";
import { getActiveTab, type UserTab, useDefaultUserTabs } from "./details/tabs";

export type UsersViewProps = {
  /** When set, renders the user detail view for this user ID instead of the list. */
  selectedUserId?: string;
  /** Called when the detail view is closed. Use to navigate back to the users list. */
  onCloseDetail?: () => void;
  /** Callback to export users list as CSV. Shown in navbar when provided. Receives the current filters, search and sort. */
  onExportUsers?: (query: RQLExportRequest) => Promise<void>;
  /** Called when a user row is clicked. Use to navigate to the user detail page. */
  onNavigateToUser?: (userId: string) => void;
  currentPath?: string;
  onNavigate?: (path: string) => void;
  /** Detail tabs in display order, each with a `View`; defaults to the built-in tabs. */
  tabs?: UserTab[];
};

export default function UsersView({
  selectedUserId,
  onCloseDetail,
  onExportUsers,
  onNavigateToUser,
  currentPath,
  onNavigate,
  tabs: customTabs,
}: UsersViewProps = {}) {
  const defaultTabs = useDefaultUserTabs();
  const tabs = customTabs?.length ? customTabs : defaultTabs;

  if (selectedUserId) {
    const { View: ActiveTab } = getActiveTab(tabs, currentPath);
    return (
      <UserDetailsView
        userId={selectedUserId}
        currentPath={currentPath}
        onNavigate={onNavigate}
        tabs={tabs}>
        {ActiveTab ? <ActiveTab /> : null}
      </UserDetailsView>
    );
  }

  return (
    <UsersList
      onExportUsers={onExportUsers}
      onNavigateToUser={onNavigateToUser}
    />
  );
}
