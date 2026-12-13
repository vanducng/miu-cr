import createClient from "openapi-fetch";
import type { components, paths } from "./schema.gen";

export type Session = components["schemas"]["Session"];
export type ApiError = components["schemas"]["Error"];

/** How long one API request may take before it is aborted. */
export const requestTimeoutMs = 15_000;

let onSignedOut: (() => void) | undefined;

/** Sets what happens when any request but the password sign-in answers 401. */
export function setSignedOutHandler(fn: (() => void) | undefined) {
  onSignedOut = fn;
}

export const api = createClient<paths>({
  baseUrl: window.location.origin,
  credentials: "same-origin",
  fetch: (request) => globalThis.fetch(request, { signal: AbortSignal.any([request.signal, AbortSignal.timeout(requestTimeoutMs)]) }),
});

api.use({
  onResponse({ request, response }) {
    if (response.status === 401 && !new URL(request.url).pathname.endsWith("/sign-in/password")) onSignedOut?.();
  },
});
