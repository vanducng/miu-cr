import { expect, test } from "vitest";
import { ago } from "./format";

const now = Date.parse("2026-12-12T12:00:00Z");

test.each([
  ["2026-12-12T11:59:01Z", "just now"],
  ["2026-12-12T11:59:00Z", "1 minute ago"],
  ["2026-12-12T11:00:00Z", "1 hour ago"],
  ["2026-12-12T09:30:00Z", "2 hours ago"],
  ["2026-12-11T12:00:00Z", "yesterday"],
])("%s reads as %s", (iso, want) => {
  expect(ago(iso, now)).toBe(want);
});
