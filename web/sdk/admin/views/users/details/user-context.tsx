import { User } from "@raystack/proton/frontier";
import { createContext, useContext } from "react";
import type { SearchConfig } from "../../organizations/details/contexts/organization-context";

interface UserContextType {
  user: User | undefined;
  reset?: () => void;
  search: SearchConfig;
  onNavigate?: (path: string) => void;
}

const UserContext = createContext<UserContextType | undefined>(undefined);

export const UserProvider = UserContext.Provider;

export const useUser = () => {
  const context = useContext(UserContext);
  if (context === undefined) {
    throw new Error("useUser must be used within a UserProvider");
  }
  return context;
};
