import { Link } from "@tanstack/react-router";

const tab =
  "grid h-10 place-items-center text-muted-foreground transition-colors duration-150 ease-console hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring aria-[current=page]:font-medium aria-[current=page]:text-foreground aria-[current=page]:shadow-[inset_0_-2px_0_var(--primary)]";

/** The pages under Settings. */
export function SettingsTabs() {
  return (
    <nav aria-label="Settings" className="flex gap-5 px-6 shadow-[inset_0_-1px_0_var(--border-muted)] max-md:px-4">
      <Link to="/settings/providers" className={tab}>
        AI providers
      </Link>
      <Link to="/settings/audit-log" className={tab}>
        Audit log
      </Link>
    </nav>
  );
}
