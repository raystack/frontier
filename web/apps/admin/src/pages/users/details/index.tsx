import { UserDetailsView } from "@raystack/frontier/admin";
import { Outlet, useLocation, useNavigate, useParams } from "react-router-dom";

export default function UserDetailsPage() {
  const { userId = "" } = useParams();
  const location = useLocation();
  const navigate = useNavigate();

  return (
    <UserDetailsView
      userId={userId}
      currentPath={location.pathname}
      onNavigate={navigate}>
      <Outlet />
    </UserDetailsView>
  );
}
