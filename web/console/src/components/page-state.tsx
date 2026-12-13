/** What a page shows while its data loads or when it could not load. */
export function PageState({ state }: { state: "loading" | "error" }) {
  if (state === "loading") {
    return (
      <div role="status" className="grid gap-2" aria-label="Loading">
        <div className="h-4 w-40 animate-pulse rounded-sm bg-muted motion-reduce:animate-none" />
        <div className="h-24 animate-pulse rounded-md bg-muted motion-reduce:animate-none" />
      </div>
    );
  }
  return (
    <p role="alert" className="m-0 rounded-sm bg-destructive-muted px-3 py-2 text-[13px] text-destructive-text">
      This page could not load. Reload to try again.
    </p>
  );
}
