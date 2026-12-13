import { QueryClient } from "@tanstack/react-query";

/** The app's query client: a failed page query is tried once more, so its error shows in about a second. */
export function makeQueryClient() {
  return new QueryClient({ defaultOptions: { queries: { retry: 1 } } });
}
