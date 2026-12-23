import { createColumnHelper, tableFeatures, useTable } from "@tanstack/react-table";
import type { components } from "@/api/schema.gen";
import { useAudit } from "@/api/pages";
import { Chip } from "@/components/chip";
import { PageState } from "@/components/page-state";
import { SettingsTabs } from "@/components/shell/settings-tabs";
import { PageHeader } from "@/components/shell/shell";
import { formatWhen } from "@/lib/format";

type Entry = components["schemas"]["AuditEntry"];

const providerText: Record<string, string | undefined> = {
  "provider.add": "Added",
  "provider.update": "Changed",
  "provider.remove": "Removed",
  "provider.test": "Tested",
};

/** The plain words for one audit row's action. */
export function actionText(e: Entry) {
  if (e.action === "console.sign_in" && e.result !== "done") return "Sign-in did not finish";
  if (e.action === "console.sign_in") return e.method === "password" ? "Signed in with the password" : "Signed in with GitHub";
  if (e.action === "console.sign_out") return "Signed out";
  const provider = providerText[e.action];
  if (provider) return `${provider} provider account ${e.detail}`;
  return e.action;
}

/** The chip for a row's result: only "done" reads as done. */
export function resultChip(result: string) {
  if (result === "done") return <Chip tone="ok">Done</Chip>;
  return <Chip tone="bad">{result === "refused" ? "Refused" : "Failed"}</Chip>;
}

const features = tableFeatures({});
const col = createColumnHelper<typeof features, Entry>();
const wideColumns = new Set(["login", "created_at"]);
const columns = col.columns([
  col.display({
    id: "action",
    header: "Action",
    cell: ({ row }) => (
      <>
        {actionText(row.original)}
        <span className="block text-[13px] text-subtle-foreground tabular-nums md:hidden">
          {formatWhen(row.original.created_at)}
          {row.original.login && `, ${row.original.login}`}
        </span>
      </>
    ),
  }),
  col.accessor("login", { header: "Who", cell: (c) => c.getValue() || "Unknown" }),
  col.accessor("created_at", { header: "When", cell: (c) => <span className="tabular-nums">{formatWhen(c.getValue())}</span> }),
  col.accessor("result", {
    header: "Result",
    cell: (c) => resultChip(c.getValue()),
  }),
]);

function AuditTable({ entries }: { entries: Entry[] }) {
  const table = useTable({ features, columns, data: entries });
  if (entries.length === 0) {
    return <p className="m-0 rounded-md bg-card p-6 text-center text-muted-foreground shadow-[0_0_0_1px_var(--border-muted)]">Nothing has been recorded yet.</p>;
  }
  const wide = (id: string) => (wideColumns.has(id) ? "max-md:hidden" : "");
  return (
    <div role="region" aria-label="Audit log" tabIndex={0} className="overflow-x-auto rounded-md bg-card shadow-[0_0_0_1px_var(--border-muted)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring">
      <table className="w-full border-collapse text-left">
        <thead>
          {table.getHeaderGroups().map((g) => (
            <tr key={g.id}>
              {g.headers.map((h) => (
                <th key={h.id} scope="col" className={`px-4 py-2.5 text-[13px] font-medium text-muted-foreground shadow-[inset_0_-1px_0_var(--border-muted)] ${wide(h.column.id)}`}>
                  <table.FlexRender header={h} />
                </th>
              ))}
            </tr>
          ))}
        </thead>
        <tbody>
          {table.getRowModel().rows.map((r) => (
            <tr key={r.id} className="[&+tr>td]:shadow-[inset_0_1px_0_var(--border-muted)]">
              {r.getAllCells().map((cell) => (
                <td key={cell.id} className={`px-4 py-3 align-top ${wide(cell.column.id)}`}>
                  <table.FlexRender cell={cell} />
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

export function AuditLogPage() {
  const { data, isPending, isError } = useAudit();
  return (
    <>
      <PageHeader trail="Settings" title="Audit log" />
      <SettingsTabs />
      <div className="grid gap-2 p-6 max-md:p-4">
        {isPending ? <PageState state="loading" /> : isError ? <PageState state="error" /> : <AuditTable entries={data} />}
        {data && data.length > 0 && <p className="m-0 text-[13px] text-subtle-foreground">The latest 200 actions, newest first.</p>}
      </div>
    </>
  );
}
