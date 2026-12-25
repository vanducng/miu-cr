import { QueryClient } from "@tanstack/react-query";
import { createRootRouteWithContext, createRoute, createRouter, Outlet, redirect, useRouter, type RouterHistory } from "@tanstack/react-router";
import { setSignedOutHandler } from "@/api/client";
import { fetchSession, sessionKey, SignedOut } from "@/api/session";
import { Shell } from "@/components/shell/shell";
import { Button } from "@/components/ui/button";
import { AuditLogPage } from "@/pages/audit-log";
import { OverviewPage } from "@/pages/overview";
import { ProvidersPage } from "@/pages/providers";
import { TooltipProvider } from "@/components/ui/tooltip";
import { SignInPage } from "@/pages/sign-in";

type Context = { queryClient: QueryClient };

const root = createRootRouteWithContext<Context>()({
  component: () => (
    <TooltipProvider delayDuration={300}>
      <Outlet />
    </TooltipProvider>
  ),
});

const signIn = createRoute({
  getParentRoute: () => root,
  path: "/sign-in",
  validateSearch: (search: Record<string, unknown>): { error?: string } => (typeof search.error === "string" ? { error: search.error } : {}),
  component: SignInPage,
});

const signedIn = createRoute({
  getParentRoute: () => root,
  id: "signed-in",
  beforeLoad: async ({ context }) => {
    try {
      await context.queryClient.ensureQueryData({ queryKey: sessionKey, queryFn: fetchSession });
    } catch (err) {
      if (err instanceof SignedOut) throw redirect({ to: "/sign-in" });
      throw err;
    }
  },
  component: Shell,
  errorComponent: function SessionError({ reset }) {
    const router = useRouter();
    return (
      <div role="alert" className="grid min-h-screen place-items-center px-5">
        <div className="grid justify-items-center gap-3 text-center">
          <p className="m-0">The console did not answer. Try again in a moment.</p>
          <Button
            variant="outline"
            onClick={() => {
              reset();
              void router.invalidate();
            }}
          >
            Try again
          </Button>
        </div>
      </div>
    );
  },
});

const overview = createRoute({
  getParentRoute: () => signedIn,
  path: "/",
  component: OverviewPage,
});

const auditLog = createRoute({
  getParentRoute: () => signedIn,
  path: "/settings/audit-log",
  component: AuditLogPage,
});

const providers = createRoute({
  getParentRoute: () => signedIn,
  path: "/settings/providers",
  component: ProvidersPage,
});

export const routeTree = root.addChildren([signIn, signedIn.addChildren([overview, auditLog, providers])]);

/** The console router. Any 401 drops every cached answer and opens sign-in. */
export function makeRouter(queryClient: QueryClient, history?: RouterHistory) {
  const router = createRouter({ routeTree, basepath: "/console", context: { queryClient }, defaultPreload: "intent", history });
  setSignedOutHandler(() => {
    queryClient.removeQueries();
    void router.navigate({ to: "/sign-in" });
  });
  return router;
}

declare module "@tanstack/react-router" {
  interface Register {
    router: ReturnType<typeof makeRouter>;
  }
}
