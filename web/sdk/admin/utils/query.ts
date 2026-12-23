import type { RQLRequest } from "@raystack/proton/frontier";

export const isQueryEmpty = (query: Pick<RQLRequest, "filters" | "search">) =>
  query.filters.length === 0 && query.search === "";
