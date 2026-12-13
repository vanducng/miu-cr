import type { QueryClient } from "@tanstack/react-query";
import type { ReactElement } from "react";
import { expect, test, vi } from "vitest";

const rendered: ReactElement[] = [];

vi.mock("react-dom/client", () => ({
  createRoot: () => ({ render: (element: ReactElement) => rendered.push(element) }),
}));

test("the app renders with the shared query client", async () => {
  await import("./main");
  const strict = rendered[0] as ReactElement<{ children: ReactElement<{ client: QueryClient }> }>;
  const client = strict.props.children.props.client;
  expect(client.getDefaultOptions().queries?.retry).toBe(1);
});
