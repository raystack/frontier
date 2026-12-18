import { Flex, EmptyState, Spinner } from "@raystack/apsara";
import { useState } from "react";
import { PageTitle } from "../../../components/PageTitle";
import UserIcon from "../../../assets/icons/UsersIcon";
import { UserDetailsLayout } from "./layout";
import { UserProvider } from "./user-context";
import { useQuery } from "@connectrpc/connect-query";
import type { User } from "@raystack/proton/frontier";
import { FrontierServiceQueries } from "@raystack/proton/frontier";
import { UserDetailsSecurityContent } from "./security/security";
import { UserDetailsOrganizationsContent } from "./organizations";
import { useTerminology } from "../../../hooks/useTerminology";

interface UserDetailContentProps {
  user: User;
  refetch: () => void;
  currentPath?: string;
  onNavigate?: (path: string) => void;
}

export const UserDetailContent = ({ user, refetch, currentPath, onNavigate }: UserDetailContentProps) => {
  const [isSearchVisible, setIsSearchVisible] = useState(false);
  const [searchQuery, setSearchQuery] = useState("");

  return (
    <UserProvider
      value={{
        user,
        reset: refetch,
        search: {
          isVisible: isSearchVisible,
          setVisibility: setIsSearchVisible,
          query: searchQuery,
          onChange: setSearchQuery,
        },
      }}>
      <UserDetailsLayout currentPath={currentPath} onNavigate={onNavigate}>
        {currentPath?.endsWith("/security") ? (
          <UserDetailsSecurityContent />
        ) : (
          <UserDetailsOrganizationsContent onNavigate={onNavigate} />
        )}
      </UserDetailsLayout>
    </UserProvider>
  );
};

interface UserDetailsByUserIdProps {
  userId: string;
  currentPath?: string;
  onNavigate?: (path: string) => void;
}

export const UserDetailsByUserId = ({ userId, currentPath, onNavigate }: UserDetailsByUserIdProps) => {
  const t = useTerminology();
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

  return <UserDetailContent user={user} refetch={refetch} currentPath={currentPath} onNavigate={onNavigate} />;
};
