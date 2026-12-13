import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, type Session } from "./client";

export class SignedOut extends Error {}

export const sessionKey = ["session"] as const;

/** The signed-in session; rejects with SignedOut on a 401 and with an Error on any other failure. */
export async function fetchSession(): Promise<Session> {
  const { data, response } = await api.GET("/console/api/session");
  if (response.status === 401) throw new SignedOut("signed out");
  if (!data) throw new Error(`session unavailable: ${response.status}`);
  return data;
}

export function useSession() {
  return useQuery({ queryKey: sessionKey, queryFn: fetchSession, retry: false, staleTime: 60_000 });
}

/** Ends the session, sending its form token as the API asks. */
export function useSignOut(session: Session, onDone: () => void) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async () => {
      const { response } = await api.POST("/console/api/sign-out", { params: { header: { "X-CSRF-Token": session.csrf } } });
      if (!response.ok) throw new Error(`sign-out failed: ${response.status}`);
    },
    onSuccess: () => {
      qc.removeQueries();
      onDone();
    },
  });
}

export const signInOptionsKey = ["sign-in-options"] as const;

export function useSignInOptions() {
  return useQuery({
    queryKey: signInOptionsKey,
    queryFn: async () => {
      const { data } = await api.GET("/console/api/sign-in-options");
      if (!data) throw new Error("sign-in options unavailable");
      return data;
    },
    staleTime: Infinity,
  });
}

/** Why a password sign-in did not start a session. */
export type SignInRefusal = "refused" | "locked" | "failed";

/** Signs in with the password and, on success, loads the new session. */
export function usePasswordSignIn(onDone: () => void) {
  const qc = useQueryClient();
  return useMutation<void, SignInRefusal, { username: string; password: string }>({
    mutationFn: async (body) => {
      const status = await api.POST("/console/api/sign-in/password", { body }).then(
        ({ response }) => response.status,
        () => 0,
      );
      if (status === 401) throw "refused";
      if (status === 429) throw "locked";
      if (status < 200 || status > 299) throw "failed";
    },
    onSuccess: async () => {
      await qc.invalidateQueries({ queryKey: sessionKey });
      onDone();
    },
  });
}
