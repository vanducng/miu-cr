import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "./client";
import type { components } from "./schema.gen";
import { useSession } from "./session";

export type ProviderAccount = components["schemas"]["ProviderAccount"];
export type ConfigProvider = components["schemas"]["ConfigProvider"];
export type ProviderForm = components["schemas"]["ProviderForm"];

const providersKey = ["providers"] as const;

/** A refusal in the server's own words, which are written for people. */
export class ApiRefusal extends Error {
  constructor(
    readonly code: string,
    message: string,
  ) {
    super(message);
  }
}

type Answer<T> = { data?: T; error?: components["schemas"]["Error"]; response: Response };

async function answered<T>(call: Promise<Answer<T>>): Promise<T | undefined> {
  const { data, error, response } = await call.catch(() => {
    throw new ApiRefusal("offline", "The console did not answer. Try again.");
  });
  if (!response.ok) throw new ApiRefusal(error?.error ?? "failed", error?.message ?? "Something went wrong. Try again.");
  return data;
}

export function useProviders() {
  return useQuery({
    queryKey: providersKey,
    queryFn: async () => {
      const { data } = await api.GET("/console/api/providers");
      if (!data) throw new Error("providers unavailable");
      return data;
    },
  });
}

/** Writes to provider accounts; each one reloads the list and the audit log. */
export function useProviderWrites() {
  const qc = useQueryClient();
  const { data: session } = useSession();
  const header = { "X-CSRF-Token": session?.csrf ?? "" };
  const onSettled = () => Promise.all([qc.invalidateQueries({ queryKey: providersKey }), qc.invalidateQueries({ queryKey: ["audit"] })]);
  return {
    save: useMutation<number, ApiRefusal, { id?: number; body: ProviderForm }>({
      mutationFn: async ({ id, body }) => {
        if (id === undefined) return (await answered(api.POST("/console/api/providers", { params: { header }, body })))!.id;
        await answered(api.POST("/console/api/providers/{id}", { params: { header, path: { id } }, body }));
        return id;
      },
      onSettled,
    }),
    remove: useMutation<void, ApiRefusal, number>({
      mutationFn: async (id) => void (await answered(api.POST("/console/api/providers/{id}/remove", { params: { header, path: { id } } }))),
      onSettled,
    }),
    test: useMutation<components["schemas"]["ProviderTest"], ApiRefusal, number>({
      mutationFn: async (id) => (await answered(api.POST("/console/api/providers/{id}/test", { params: { header, path: { id } } })))!,
      onSettled,
    }),
  };
}
