import { useOverview } from "@/api/pages";
import { PageState } from "@/components/page-state";
import { PageHeader } from "@/components/shell/shell";
import { ago, formatWhen } from "@/lib/format";

const envText: Record<string, string> = { local: "Local", staging: "Staging", prod: "Production" };

export function OverviewPage() {
  const { data, isPending, isError } = useOverview();
  return (
    <>
      <PageHeader title="Overview" />
      <div className="grid gap-2 p-6 max-md:p-4">
        <p className="m-0 text-[13px] font-medium text-muted-foreground">Now</p>
        {isPending ? (
          <PageState state="loading" />
        ) : isError ? (
          <PageState state="error" />
        ) : (
          <dl className="m-0 grid grid-cols-[repeat(auto-fit,minmax(200px,1fr))] rounded-md bg-card shadow-[0_0_0_1px_var(--border-muted)]">
            <div className="grid content-start gap-1 p-4">
              <dt className="text-[13px] text-muted-foreground">Environment</dt>
              <dd className="m-0 text-xl font-semibold">{envText[data.environment] ?? data.environment}</dd>
            </div>
            <div className="grid content-start gap-1 p-4 shadow-[inset_1px_0_0_var(--border-muted)] max-sm:shadow-[inset_0_1px_0_var(--border-muted)]">
              <dt className="text-[13px] text-muted-foreground">Running since</dt>
              <dd className="m-0 text-xl font-semibold tabular-nums">{ago(data.running_since)}</dd>
              <dd className="m-0 text-[13px] text-subtle-foreground tabular-nums">{formatWhen(data.running_since)}</dd>
            </div>
          </dl>
        )}
      </div>
    </>
  );
}
