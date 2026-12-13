import { useQuery } from "@tanstack/react-query";
import { api } from "./client";

export function useOverview() {
  return useQuery({
    queryKey: ["overview"],
    queryFn: async () => {
      const { data } = await api.GET("/console/api/overview");
      if (!data) throw new Error("overview unavailable");
      return data;
    },
  });
}

export function useAudit() {
  return useQuery({
    queryKey: ["audit"],
    queryFn: async () => {
      const { data } = await api.GET("/console/api/audit");
      if (!data) throw new Error("audit log unavailable");
      return data.entries;
    },
  });
}
