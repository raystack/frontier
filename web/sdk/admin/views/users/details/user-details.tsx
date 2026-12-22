import { Flex, EmptyState, Spinner } from "@raystack/apsara";
import { type ReactNode, useCallback, useRef, useState } from "react";
import { PageTitle } from "../../../components/PageTitle";
import UserIcon from "../../../assets/icons/UsersIcon";
import { UserDetailsLayout } from "./layout";
import { UserProvider } from "./user-context";
import { useQuery } from "@connectrpc/connect-query";
import { FrontierServiceQueries } from "@raystack/proton/frontier";
import { useTerminology } from "../../../hooks/useTerminology";
import { type UserTab, useDefaultUserTabs } from "./tabs";

export type UserDetailsViewProps = {
  /** The user ID, typically from route params (e.g. `useParams`). */
  userId: string;
  /** Current browser path (e.g. `location.pathname`) for highlighting active nav tabs. */
  currentPath?: string;
  /** Navigation for tabs, breadcrumbs and row clicks. */
  onNavigate?: (path: string) => void;
  /** Navbar tabs in display order; defaults to the built-in tabs. */
  tabs?: UserTab[];
  /** The active tab, e.g. `UserOrganizationsView` or `UserSecurityView`. */
  children?: ReactNode;
};

export const UserDetailsView = ({
  userId,
  currentPath,
  onNavigate,
  tabs,
  children,
}: UserDetailsViewProps) => {
  const t = useTerminology();
  const defaultTabs = useDefaultUserTabs();
  const [isSearchVisible, setIsSearchVisible] = useState(false);
  const [searchQuery, setSearchQuery] = useState("");
  const onSearchSubmit = useRef<
    ((query: string) => void) | undefined
  >(undefined);
  const setSearchSubmitHandler = useCallback(
    (handler: ((query: string) => void) | undefined) => {
      onSearchSubmit.current = handler;
    },
    [],
  );
  const submitSearch = useCallback((query: string) => {
    onSearchSubmit.current?.(query);
  }, []);
  const { data, isLoading, refetch } = useQuery(
    FrontierServiceQueries.getUser,
    { id: userId },
    {
      enabled: !!userId,
      staleTime: 0,
      refetchOnWindowFocus: false,
      retry: 1,
      retryDelay: 1000,
    },
  );
  const user = data?.user;

  if (isLoading) {
    return (
      <Flex justify="center" align="center" style={{ height: "100vh", width: "100%" }}>
        <Spinner size={6} />
      </Flex>
    );
  }

  if (!user?.id) {
    return (
      <Flex
        style={{ height: "100vh", width: "100%" }}
        align="center"
        justify="center"
      >
        <PageTitle title={`${t.user({ case: "capital" })} not found`} />
        <EmptyState
          icon={<UserIcon />}
          heading={`${t.user({ case: "capital" })} not found`}
          subHeading={`The ${t.user({ case: "lower" })} you are looking for does not exist.`}
        />
      </Flex>
    );
  }

  return (
    <UserProvider
      value={{
        user,
        reset: refetch,
        onNavigate,
        tabs: tabs?.length ? tabs : defaultTabs,
        search: {
          isVisible: isSearchVisible,
          setVisibility: setIsSearchVisible,
          query: searchQuery,
          onChange: setSearchQuery,
          onSubmit: submitSearch,
          setOnSubmit: setSearchSubmitHandler,
        },
      }}>
      <UserDetailsLayout currentPath={currentPath} onNavigate={onNavigate}>
        {children}
      </UserDetailsLayout>
    </UserProvider>
  );
};
