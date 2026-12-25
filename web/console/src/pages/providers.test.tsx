import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryHistory, RouterProvider } from "@tanstack/react-router";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import type { ProviderAccount } from "@/api/providers";
import { makeRouter } from "@/app/router";

const backup: ProviderAccount = {
  id: 7, name: "Team key", kind: "anthropic", base_url: "https://api.anthropic.com", model: "claude-opus-5-5", auth: "api_key",
  key_hint: "a1b2", enabled: true, preferred: false, status: "used_up", limited_until: "2026-12-26T02:00:00Z",
};

let role: string;
let canStore: boolean;
let accounts: ProviderAccount[];
let refuse: { status: number; error: string; message: string } | undefined;
let posts: { path: string; body: unknown; csrf: string | null }[];

beforeEach(() => {
  role = "admin";
  canStore = true;
  accounts = [backup];
  refuse = undefined;
  posts = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: Request) => {
      const path = new URL(input.url).pathname;
      if (path === "/console/api/session") return Response.json({ login: "a", role, method: "password", csrf: "form-token", expires_at: "2026-12-26T17:00:00Z" });
      if (input.method === "POST") {
        const text = await input.text();
        posts.push({ path, body: text ? JSON.parse(text) : undefined, csrf: input.headers.get("X-CSRF-Token") });
        if (refuse) return Response.json({ error: refuse.error, message: refuse.message }, { status: refuse.status });
        if (path.endsWith("/test")) return Response.json({ ok: true, message: "The account answered." });
        if (path === "/console/api/providers") {
          const { api_key: _, ...rest } = posts.at(-1)!.body as ProviderAccount & { api_key: string };
          const added = { ...rest, id: 8, key_hint: "wxyz", status: "ready" as const, limited_until: null };
          accounts = [...accounts, added];
          return Response.json(added);
        }
        return new Response(null, { status: 204 });
      }
      return Response.json({
        accounts,
        can_store_keys: canStore,
        config: [{ name: "zai", kind: "anthropic", base_url: "https://api.z.ai/api/anthropic", model: "glm-5.3", repos: 2, status: "ready", limited_until: null }],
      });
    }),
  );
});
afterEach(() => vi.unstubAllGlobals());

function open() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={qc}>
      <RouterProvider router={makeRouter(qc, createMemoryHistory({ initialEntries: ["/console/settings/providers"] }))} />
    </QueryClientProvider>,
  );
  return userEvent.setup();
}

test("an account is added with its own endpoint, then tested", async () => {
  const user = open();
  await user.click(await screen.findByRole("button", { name: "Add account" }));
  await user.selectOptions(screen.getByLabelText("Service"), "OpenAI");
  expect(screen.getByLabelText("Endpoint")).toHaveValue("https://api.openai.com/v1");
  expect(screen.queryByLabelText("Send the key as")).toBeNull();
  await user.clear(screen.getByLabelText("Endpoint"));
  await user.type(screen.getByLabelText("Endpoint"), "https://proxy.example/v1");
  await user.type(screen.getByLabelText("Name"), "Proxy");
  await user.type(screen.getByLabelText("Model"), "gpt-5.5");
  const submit = screen.getByRole("button", { name: "Add account" });
  await user.click(submit);
  expect(screen.getByLabelText("API key")).toHaveAccessibleDescription(/Enter the API key/);
  expect(posts).toHaveLength(0);
  await user.type(screen.getByLabelText("API key"), "test-key-wxyz");
  await user.click(submit);
  expect(await screen.findByText("The account answered.")).toBeInTheDocument();
  expect(posts[0]).toEqual({
    path: "/console/api/providers",
    csrf: "form-token",
    body: { name: "Proxy", kind: "openai", base_url: "https://proxy.example/v1", model: "gpt-5.5", auth: "api_key", api_key: "test-key-wxyz", enabled: true, preferred: false },
  });
  expect(posts[1].path).toBe("/console/api/providers/8/test");
});

test("a limited account says when it is tried again, and Settings stays marked", async () => {
  open();
  expect(await screen.findByText("At its limit")).toBeInTheDocument();
  expect(screen.getByText("Next try Dec 26, 02:00 UTC")).toBeInTheDocument();
  expect(screen.getByRole("navigation", { name: "Console" }).querySelector('[aria-current="page"]')).toHaveTextContent("Settings");
});

test("editing keeps the saved key unless the endpoint moves, and shows the server's refusal on the key", async () => {
  const user = open();
  await user.click(await screen.findByRole("button", { name: "More for Team key" }));
  await user.click(await screen.findByRole("menuitem", { name: "Edit" }));
  expect(await screen.findByLabelText("API key")).toHaveValue("");
  expect(screen.getByLabelText("API key")).toHaveAccessibleDescription(/ends in a1b2/);
  refuse = { status: 400, error: "key_required", message: "Enter the API key again to send it to a new endpoint." };
  await user.click(screen.getByRole("button", { name: "Save changes" }));
  await waitFor(() => expect(screen.getByLabelText("API key")).toHaveAccessibleDescription(/Enter the API key again/));
  expect(screen.getByLabelText("API key")).toHaveFocus();
});

test("turning an account off sends no key", async () => {
  const user = open();
  await user.click(await screen.findByRole("button", { name: "More for Team key" }));
  await user.click(await screen.findByRole("menuitem", { name: "Turn off" }));
  await waitFor(() => expect(posts[0]).toMatchObject({ path: "/console/api/providers/7", body: { enabled: false, api_key: "" } }));
});

test.each([
  ["member", true, "Only admins can change accounts."],
  ["admin", false, "This server cannot store keys yet."],
])("a %s with key storage %s cannot add accounts and sees why", async (r, store, text) => {
  role = r;
  canStore = store;
  accounts = [];
  open();
  expect(await screen.findByText(new RegExp(text))).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: /Add/ })).toBeNull();
});
