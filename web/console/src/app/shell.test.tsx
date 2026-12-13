import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryHistory, RouterProvider } from "@tanstack/react-router";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { requestTimeoutMs } from "@/api/client";
import { sessionKey } from "@/api/session";
import { makeQueryClient } from "./query";
import { makeRouter } from "./router";

const session = { login: "agent-check", role: "admin", method: "password", csrf: "form-token-1234567890", expires_at: "2026-12-12T17:00:00Z" };

type Call = { method: string; path: string; headers: Headers };
let calls: Call[];
let signedIn: boolean;
let signInStatus: number;
let release: (() => void) | undefined;
let audit: Response | (() => Response);
let sessionStatus: number;
let signOutStatus: number;
let signOutGate: Promise<void> | undefined;
let signInRejects: boolean;
let options: { environment: string; password: boolean; github: boolean };

beforeEach(() => {
  calls = [];
  signedIn = true;
  signInStatus = 204;
  release = undefined;
  audit = () =>
    Response.json({
      entries: [
        { action: "console.sign_in", login: "agent-check", method: "password", result: "done", created_at: "2026-12-12T09:05:00Z" },
        { action: "console.sign_in", login: "", method: "password", result: "refused", created_at: "2026-12-12T09:01:00Z" },
      ],
    });
  sessionStatus = 200;
  signOutStatus = 204;
  signOutGate = undefined;
  signInRejects = false;
  options = { environment: "staging", password: true, github: false };
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: Request) => {
      const path = new URL(input.url).pathname;
      calls.push({ method: input.method, path, headers: input.headers });
      if (path === "/console/api/session") {
        if (sessionStatus !== 200) return Response.json({ error: "x", message: "x" }, { status: sessionStatus });
        return signedIn ? Response.json(session) : Response.json({ error: "signed_out", message: "Sign in first." }, { status: 401 });
      }
      if (path === "/console/api/sign-in-options") return Response.json(options);
      if (path === "/console/api/sign-in/password") {
        if (signInRejects) throw new TypeError("Failed to fetch");
        if (release === undefined) {
          await new Promise<void>((r) => (release = r));
        }
        if (signInStatus === 204) signedIn = true;
        return signInStatus === 204 ? new Response(null, { status: 204 }) : Response.json({ error: "x", message: "x" }, { status: signInStatus });
      }
      if (path === "/console/api/overview") return Response.json({ environment: "staging", running_since: "2026-12-12T08:00:00Z" });
      if (path === "/console/api/audit") return typeof audit === "function" ? audit() : audit;
      if (path === "/console/api/sign-out") {
        await signOutGate;
        signedIn = false;
        return signOutStatus === 204 ? new Response(null, { status: 204 }) : Response.json({ error: "signed_out", message: "x" }, { status: signOutStatus });
      }
      return Response.json({ error: "not_found", message: "No." }, { status: 404 });
    }),
  );
});

afterEach(() => {
  vi.unstubAllGlobals();
  localStorage.clear();
});

function renderAt(path: string) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = makeRouter(qc, createMemoryHistory({ initialEntries: [path] }));
  render(
    <QueryClientProvider client={qc}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  return Object.assign(router, { qc });
}

async function openAccountMenu(user: ReturnType<typeof userEvent.setup>) {
  const [button] = await screen.findAllByRole("button", { name: "Account menu" });
  await user.click(button);
  return screen.findByRole("menu");
}

test("a signed-out visitor is sent to sign-in", async () => {
  signedIn = false;
  const router = renderAt("/console/");
  await waitFor(() => expect(router.state.location.pathname).toBe("/sign-in"));
});

test("the sidebar holds navigation and marks the current page", async () => {
  renderAt("/console/");
  const nav = await screen.findByRole("navigation", { name: "Console" });
  expect(nav).toHaveTextContent("Pull requestsLater");
  const current = nav.querySelector('[aria-current="page"]');
  expect(current).toHaveTextContent("Overview");
  expect(nav).not.toHaveTextContent("agent-check");
});

test("the phone drawer lists the pages without repeating the mark and name the header already shows", async () => {
  const user = userEvent.setup();
  renderAt("/console/");
  await user.click(await screen.findByRole("button", { name: "Menu" }));
  const drawer = await screen.findByRole("dialog", { name: "Menu" });
  expect(within(drawer).queryByText("Code review")).toBeNull();
  expect(within(drawer).getByRole("link", { name: "Overview" })).toBeVisible();
});

test("the account menu shows who is signed in and signs out with the form token", async () => {
  const user = userEvent.setup();
  const router = renderAt("/console/");
  const [button] = await screen.findAllByRole("button", { name: "Account menu" });
  await user.click(button);
  const menu = await screen.findByRole("menu");
  expect(menu).toHaveTextContent("agent-check");
  expect(menu).toHaveTextContent("Admin");
  expect(menu).toHaveTextContent("Settings");
  await user.click(screen.getByRole("menuitem", { name: "Sign out" }));
  await waitFor(() => expect(router.state.location.pathname).toBe("/sign-in"));
  const post = calls.find((c) => c.path === "/console/api/sign-out");
  expect(post?.method).toBe("POST");
  expect(post?.headers.get("X-CSRF-Token")).toBe(session.csrf);
  expect(router.qc.getQueryData(sessionKey)).toBeUndefined();
});

test("sign-out stays disabled while it runs, so it is sent once", async () => {
  const user = userEvent.setup();
  let open = () => {};
  signOutGate = new Promise<void>((r) => (open = r));
  const router = renderAt("/console/");
  await openAccountMenu(user);
  await user.click(screen.getByRole("menuitem", { name: "Sign out" }));
  await openAccountMenu(user);
  expect(screen.getByRole("menuitem", { name: "Sign out" })).toHaveAttribute("data-disabled");
  open();
  await waitFor(() => expect(router.state.location.pathname).toBe("/sign-in"));
  expect(calls.filter((c) => c.path === "/console/api/sign-out")).toHaveLength(1);
});

test("a sign-out the server answers 401 still ends on sign-in with nothing cached", async () => {
  const user = userEvent.setup();
  signOutStatus = 401;
  const router = renderAt("/console/");
  await openAccountMenu(user);
  await user.click(screen.getByRole("menuitem", { name: "Sign out" }));
  await waitFor(() => expect(router.state.location.pathname).toBe("/sign-in"));
  expect(router.qc.getQueryData(sessionKey)).toBeUndefined();
});

test("a session the server ends while the app is open returns to sign-in", async () => {
  const router = renderAt("/console/");
  await screen.findByRole("navigation", { name: "Console" });
  signedIn = false;
  await router.qc.refetchQueries({ queryKey: sessionKey });
  await waitFor(() => expect(router.state.location.pathname).toBe("/sign-in"));
  expect(router.qc.getQueryData(sessionKey)).toBeUndefined();
});

test("a session call that fails says so instead of opening sign-in", async () => {
  sessionStatus = 500;
  const router = renderAt("/console/");
  expect(await screen.findByRole("alert")).toHaveTextContent("The console did not answer.");
  expect(router.state.location.pathname).toBe("/");
});

test("Try again after a failed session call opens the shell once the API answers", async () => {
  const user = userEvent.setup();
  sessionStatus = 500;
  renderAt("/console/");
  await screen.findByRole("alert");
  sessionStatus = 200;
  await user.click(screen.getByRole("button", { name: "Try again" }));
  expect(await screen.findByRole("navigation", { name: "Console" })).toBeInTheDocument();
});

test("a refused sign-in is not treated as a signed-out session", async () => {
  const user = userEvent.setup();
  signedIn = false;
  signInStatus = 401;
  release = () => {};
  const router = renderAt("/console/sign-in");
  await screen.findByText("Staging");
  const options = router.qc.getQueryData(["sign-in-options"]);
  await fillSignIn(user);
  await screen.findByRole("alert");
  expect(router.qc.getQueryData(["sign-in-options"])).toBe(options);
});

test("every request carries a timeout", async () => {
  const timeout = vi.spyOn(AbortSignal, "timeout");
  renderAt("/console/");
  await screen.findByRole("navigation", { name: "Console" });
  expect(requestTimeoutMs).toBe(15_000);
  expect(timeout).toHaveBeenCalledWith(requestTimeoutMs);
  const init = (globalThis.fetch as ReturnType<typeof vi.fn>).mock.calls[0][1] as RequestInit;
  expect(init.signal).toBeInstanceOf(AbortSignal);
  timeout.mockRestore();
});

test("the collapse button narrows the sidebar to icons and says how to expand it", async () => {
  const user = userEvent.setup();
  renderAt("/console/");
  await user.click(await screen.findByRole("button", { name: "Collapse menu" }));
  const expand = screen.getByRole("button", { name: "Expand menu" });
  expect(expand).toHaveAttribute("aria-expanded", "false");
  const nav = screen.getByRole("navigation", { name: "Console" });
  expect(nav).not.toHaveTextContent("Pull requests");
  expect(screen.getByRole("link", { name: "Overview" })).toBeInTheDocument();
  expect(nav.querySelector('[aria-label="Pull requests, later"]')).not.toBeNull();
});

async function fillSignIn(user: ReturnType<typeof userEvent.setup>, password = "a-long-password-1") {
  await user.type(await screen.findByLabelText("Username"), "agent-check");
  await user.type(screen.getByLabelText("Password"), password);
  await user.click(screen.getByRole("button", { name: "Sign in" }));
}

test("an empty sign-in names each missing field and sends nothing", async () => {
  const user = userEvent.setup();
  signedIn = false;
  renderAt("/console/sign-in");
  await user.click(await screen.findByRole("button", { name: "Sign in" }));
  expect(screen.getByLabelText("Username")).toHaveAttribute("aria-invalid", "true");
  expect(screen.getByLabelText("Username")).toHaveAccessibleDescription("Enter the username.");
  expect(screen.getByLabelText("Password")).toHaveAccessibleDescription("Enter the password.");
  expect(calls.some((c) => c.path === "/console/api/sign-in/password")).toBe(false);
});

test("a sign-in shows its progress, then opens the overview", async () => {
  const user = userEvent.setup();
  signedIn = false;
  const router = renderAt("/console/sign-in");
  expect(await screen.findByText("Staging")).toBeInTheDocument();
  await fillSignIn(user);
  const button = await screen.findByRole("button", { name: "Sign in" });
  await waitFor(() => expect(button).toHaveAttribute("aria-busy", "true"));
  expect(button).toBeDisabled();
  expect(screen.getByLabelText("Password")).toBeDisabled();
  release?.();
  await waitFor(() => expect(router.state.location.pathname).toBe("/"));
  expect(await screen.findByRole("navigation", { name: "Console" })).toBeInTheDocument();
});

test.each([
  [401, "That username and password did not match."],
  [429, "Too many failed attempts. Try again in a few minutes."],
  [500, "Something went wrong. Try again."],
  [0, "Something went wrong. Try again."],
])("a %i sign-in says why and stays on the page", async (status, text) => {
  const user = userEvent.setup();
  signedIn = false;
  signInStatus = status;
  signInRejects = status === 0;
  release = () => {};
  const router = renderAt("/console/sign-in");
  await fillSignIn(user);
  expect(await screen.findByRole("alert")).toHaveTextContent(text);
  expect(router.state.location.pathname).toBe("/sign-in");
  expect(screen.getByRole("button", { name: "Sign in" })).toBeEnabled();
});

test("the overview names the environment and when this server started", async () => {
  renderAt("/console/");
  expect(await screen.findByText("Staging")).toBeInTheDocument();
  expect(screen.getByText("Dec 12, 08:00 UTC")).toBeInTheDocument();
});

test("the audit log lists actions newest first in plain words", async () => {
  renderAt("/console/settings/audit-log");
  const table = await screen.findByRole("table");
  const rows = within(table).getAllByRole("row");
  expect(rows).toHaveLength(3);
  expect(rows[1]).toHaveTextContent("Signed in with the password");
  expect(rows[1]).toHaveTextContent("agent-check");
  expect(rows[1]).toHaveTextContent("Done");
  expect(rows[2]).toHaveTextContent("Sign-in did not finish");
  expect(rows[2]).toHaveTextContent("Unknown");
  expect(rows[2]).toHaveTextContent("Refused");
});

test("an empty audit log says so", async () => {
  audit = Response.json({ entries: [] });
  renderAt("/console/settings/audit-log");
  expect(await screen.findByText("Nothing has been recorded yet.")).toBeInTheDocument();
  expect(screen.queryByText("The latest 200 actions, newest first.")).toBeNull();
});

test("an audit log that cannot load says so", async () => {
  audit = Response.json({ error: "failed", message: "x" }, { status: 500 });
  renderAt("/console/settings/audit-log");
  expect(await screen.findByRole("alert")).toHaveTextContent("This page could not load.");
});

test("with GitHub on, sign-in leads with GitHub and keeps the password second", async () => {
  signedIn = false;
  options = { environment: "staging", password: true, github: true };
  renderAt("/console/sign-in");
  const github = await screen.findByRole("link", { name: "Sign in with GitHub" });
  expect(github).toHaveAttribute("href", "/console/sign-in/github");
  expect(screen.getByRole("button", { name: "Sign in" })).toHaveAttribute("data-variant", "outline");
});

test("with GitHub only, there is no password form", async () => {
  signedIn = false;
  options = { environment: "prod", password: false, github: true };
  renderAt("/console/sign-in");
  await screen.findByRole("link", { name: "Sign in with GitHub" });
  expect(screen.queryByLabelText("Password")).toBeNull();
  expect(document.querySelector(".bg-warning-muted")).toBeNull();
});

test.each([
  ["github_refused", "Your GitHub account has no access to this console. Ask a console admin."],
  ["github_failed", "GitHub sign-in did not finish. Try again."],
  ["locked", "Too many failed attempts. Try again in a few minutes."],
])("a GitHub sign-in sent back with %s says why", async (error, text) => {
  signedIn = false;
  options = { environment: "staging", password: true, github: true };
  renderAt(`/console/sign-in?error=${error}`);
  expect(await screen.findByRole("alert")).toHaveTextContent(text);
});

test.each(["%3Cscript%3E", "__proto__", "constructor", "toString", "hasOwnProperty"])("an unknown error parameter %s shows nothing", async (error) => {
  signedIn = false;
  options = { environment: "staging", password: true, github: true };
  renderAt(`/console/sign-in?error=${error}`);
  await screen.findByRole("link", { name: "Sign in with GitHub" });
  expect(screen.queryByRole("alert")).toBeNull();
});

test.each([
  ["done", "Signed in with GitHub", "Done"],
  ["refused", "Sign-in did not finish", "Refused"],
  ["failed", "Sign-in did not finish", "Failed"],
  ["denied", "Sign-in did not finish", "Failed"],
  ["bad_state", "Sign-in did not finish", "Failed"],
])("a GitHub sign-in that ended %s reads as %s, %s", async (result, action, chip) => {
  audit = Response.json({ entries: [{ action: "console.sign_in", method: "github", result, created_at: "2026-12-12T09:05:00Z" }] });
  renderAt("/console/settings/audit-log");
  const row = (await screen.findAllByRole("row"))[1];
  expect(row).toHaveTextContent(action);
  expect(row).toHaveTextContent(chip);
  if (result !== "done") expect(row).not.toHaveTextContent("Done");
});

test("a failed page query is tried once more, not three times", () => {
  expect(makeQueryClient().getDefaultOptions().queries?.retry).toBe(1);
});

test("the audit log names how each sign-in happened, and its footnote shows only with rows", async () => {
  audit = Response.json({
    entries: [{ action: "console.sign_in", login: "octo-admin", method: "github", result: "done", created_at: "2026-12-12T09:05:00Z" }],
  });
  renderAt("/console/settings/audit-log");
  expect((await screen.findAllByText("Signed in with GitHub")).length).toBeGreaterThan(0);
  expect(screen.getByText("The latest 200 actions, newest first.")).toBeInTheDocument();
});
