import { useMemo } from "react";
import { createQueryOptions, useQuery, useTransport } from "@connectrpc/connect-query";
import { useQueries } from "@tanstack/react-query";
import { create } from "@bufbuild/protobuf";
import {
  AdminServiceQueries,
  FrontierServiceQueries,
  ListOrganizationRolesRequestSchema,
  ListRolesRequestSchema,
  type SearchUserOrganizationsResponse_UserOrganization,
  type User,
} from "@raystack/proton/frontier";
import { SCOPES, SHARED_QUERY_STALE_TIME } from "~/admin/utils/constants";
import {
  formatInviteExpiry,
  isNullTimestamp,
  timestampToDate,
} from "~/admin/utils/connect-timestamp";

export type OrganizationRowType = "membership" | "invitation";
export type OrganizationRowStatus = "Member" | "Pending" | "Expired";

/** One table row: a membership or a pending invitation, in plain values. */
export interface OrganizationRow {
  id: string;
  /** Group key; memberships come first, so invitations render at the bottom. */
  type: OrganizationRowType;
  orgId: string;
  name: string;
  avatar?: string;
  role: string;
  joinedOn: Date | null;
  status: OrganizationRowStatus;
  /** Set on membership rows only; feeds the assign role action. */
  membership?: SearchUserOrganizationsResponse_UserOrganization;
}

const joinTitles = (titles: (string | undefined)[]) =>
  titles.filter(Boolean).join(", ") || "-";

/** Memberships plus invitations of a user, merged for one table. */
export const useOrganizationRows = (user?: User) => {
  const transport = useTransport();

  const memberships = useQuery(
    AdminServiceQueries.searchUserOrganizations,
    { id: user?.id || "", query: {} },
    { enabled: !!user?.id, staleTime: 0, refetchOnWindowFocus: false },
  );

  // Invitations are keyed by email: the invitee may not have an account yet.
  const invitations = useQuery(
    FrontierServiceQueries.listUserInvitations,
    { id: user?.email || "" },
    { enabled: !!user?.email, staleTime: 0, refetchOnWindowFocus: false },
  );

  const invites = useMemo(
    () => invitations.data?.invitations || [],
    [invitations.data],
  );
  const inviteOrgIds = useMemo(
    () => [...new Set(invites.map(invite => invite.orgId).filter(Boolean))],
    [invites],
  );

  // Invitations carry only ids; resolve org and role titles. Same query keys
  // as useOrganizationLookup / useOrganizationRoles, so the cache is shared.
  const defaultRoles = useQuery(
    FrontierServiceQueries.listRoles,
    create(ListRolesRequestSchema, { scopes: [SCOPES.ORG] }),
    { enabled: inviteOrgIds.length > 0, staleTime: SHARED_QUERY_STALE_TIME },
  );
  const orgs = useQueries({
    queries: inviteOrgIds.map(id => ({
      ...createQueryOptions(FrontierServiceQueries.getOrganization, { id }, { transport }),
      staleTime: 5 * 60 * 1000,
    })),
  });
  const orgRoles = useQueries({
    queries: inviteOrgIds.map(orgId => ({
      ...createQueryOptions(
        FrontierServiceQueries.listOrganizationRoles,
        create(ListOrganizationRolesRequestSchema, { orgId, scopes: [SCOPES.ORG] }),
        { transport },
      ),
      staleTime: SHARED_QUERY_STALE_TIME,
    })),
  });

  const rows = useMemo<OrganizationRow[]>(() => {
    const membershipRows: OrganizationRow[] = (
      memberships.data?.userOrganizations || []
    ).map(org => ({
      id: `membership-${org.orgId}`,
      type: "membership",
      orgId: org.orgId,
      name: org.orgTitle || org.orgName || "",
      avatar: org.orgAvatar,
      role: joinTitles(org.roleTitles || []),
      joinedOn: isNullTimestamp(org.orgJoinedOn) ? null : timestampToDate(org.orgJoinedOn),
      status: "Member",
      membership: org,
    }));

    const roleTitleById = new Map(
      [
        ...(defaultRoles.data?.roles || []),
        ...orgRoles.flatMap(query => query.data?.roles || []),
      ].map(role => [role.id, role.title || role.name]),
    );
    const orgById = new Map(
      orgs.map((query, i) => [inviteOrgIds[i], query.data?.organization]),
    );

    const invitationRows: OrganizationRow[] = invites.map(invite => {
      const org = orgById.get(invite.orgId);
      return {
        id: `invitation-${invite.id}`,
        type: "invitation",
        orgId: invite.orgId,
        name: org?.title || org?.name || invite.orgId,
        avatar: org?.avatar,
        role: joinTitles((invite.roleIds || []).map(id => roleTitleById.get(id))),
        joinedOn: null,
        status: formatInviteExpiry(invite.expiresAt).isExpired ? "Expired" : "Pending",
      };
    });

    return [...membershipRows, ...invitationRows];
  }, [memberships.data, invites, inviteOrgIds, orgs, orgRoles, defaultRoles.data]);

  return {
    rows,
    isLoading: memberships.isLoading || invitations.isLoading,
    error: memberships.error,
    invitationsError: invitations.error,
    refetch: memberships.refetch,
  };
};
