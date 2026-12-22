import { User } from "@raystack/proton/frontier";
import { createContext, useContext } from "react";
import type { SearchConfig } from "../../organizations/details/contexts/organization-context";
import type { UserTab } from "./tabs";

interface UserContextType {
  user: User | undefined;
  reset?: () => void;
  search: SearchConfig & {
    /** Called with the current query on Enter, or an empty string on clear. */
    onSubmit?: (query: string) => void;
    /** Register in an effect and unregister with undefined in its cleanup; registration does not trigger a render. */
    setOnSubmit: (handler: ((query: string) => void) | undefined) => void;
  };
  onNavigate?: (path: string) => void;
  tabs: UserTab[];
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
