import {
  OrganizationListView,
  toExportFileName,
  useAdminPaths,
} from "@raystack/frontier/admin";
import { useCallback, useContext, useEffect, useState } from "react";
import { useNavigate } from "react-router-dom";
import { AppContext } from "~/contexts/App";
import { clients } from "~/connect/clients";
import { exportCsvFromStream } from "~/utils/helper";
import type { RQLExportRequest } from "@raystack/proton/frontier";

const adminClient = clients.admin({ useBinary: true });

async function loadCountries(): Promise<string[]> {
  const data = await import("~/assets/data/countries.json");
  return (data.default as { name: string }[]).map((c) => c.name);
}

export default function OrganizationListPage() {
  const navigate = useNavigate();
  const { config } = useContext(AppContext);
  const paths = useAdminPaths();
  const [countries, setCountries] = useState<string[]>([]);

  useEffect(() => {
    loadCountries().then(setCountries);
  }, []);

  const onNavigateToOrg = useCallback(
    // Slug in the URL, id in router state: id is the stable key; the slug is display-only.
    (slug: string, orgId: string) =>
      navigate(`/${paths.organizations}/${slug}`, { state: { orgId } }),
    [navigate, paths.organizations],
  );

  const onExportCsv = useCallback(async (query: RQLExportRequest) => {
    await exportCsvFromStream(
      adminClient.exportOrganizations,
      { query },
      toExportFileName("organizations.csv", query),
    );
  }, []);

  return (
    <OrganizationListView
      appName={config?.title}
      appUrl={config?.app_url}
      organizationTypes={config?.organization_types}
      countries={countries}
      onNavigateToOrg={onNavigateToOrg}
      onExportCsv={onExportCsv}
    />
  );
}
