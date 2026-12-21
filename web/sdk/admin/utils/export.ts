import type { RQLExportRequest } from "@raystack/proton/frontier";

export const isFilteredExport = (query: RQLExportRequest) =>
  query.filters.length > 0 || query.search !== "";

export const toExportFileName = (fileName: string, query: RQLExportRequest) =>
  isFilteredExport(query)
    ? fileName.replace(/(\.csv)?$/i, "-filtered$1")
    : fileName;
