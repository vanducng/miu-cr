import { Link, useRouterState } from "@tanstack/react-router";
import { ChartLine, GitPullRequest, House, ListChecks, MessageSquare, Settings, Shield, type LucideIcon } from "lucide-react";
import type { ReactElement } from "react";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { cn } from "@/lib/utils";

/** In the collapsed rail, names an icon-only item on hover and focus. */
function RailTip({ on, label, children }: { on: boolean; label: string; children: ReactElement }) {
  if (!on) return children;
  return (
    <Tooltip>
      <TooltipTrigger asChild>{children}</TooltipTrigger>
      <TooltipContent side="right">{label}</TooltipContent>
    </Tooltip>
  );
}

type Item = { label: string; icon: LucideIcon; to?: string; prefix?: string };

const main: Item[] = [
  { label: "Overview", icon: House, to: "/" },
  { label: "Pull requests", icon: GitPullRequest },
  { label: "Security", icon: Shield },
  { label: "Rules", icon: ListChecks },
  { label: "Feedback", icon: MessageSquare },
  { label: "Analytics", icon: ChartLine },
];
const settings: Item = { label: "Settings", icon: Settings, to: "/settings/audit-log", prefix: "/settings" };

const row = "flex h-8 items-center gap-2.5 rounded-md px-2.5 text-muted-foreground transition-colors duration-150 ease-console";

function NavItem({ item, collapsed }: { item: Item; collapsed: boolean }) {
  const Icon = item.icon;
  const inside = useRouterState({ select: (s) => !!item.prefix && s.location.pathname.startsWith(item.prefix) });
  if (!item.to) {
    return (
      <li>
        <RailTip on={collapsed} label={`${item.label}, later`}>
          <span
            className={cn(row, "cursor-default", collapsed && "justify-center px-0")}
            aria-disabled="true"
            aria-label={collapsed ? `${item.label}, later` : undefined}
          >
            <Icon className="size-3.5" aria-hidden="true" />
            {!collapsed && (
              <>
                {item.label}
                <span className="ml-auto text-[13px] text-subtle-foreground">Later</span>
              </>
            )}
          </span>
        </RailTip>
      </li>
    );
  }
  return (
    <li>
      <RailTip on={collapsed} label={item.label}>
        <Link
          to={item.to}
          activeOptions={{ exact: !item.prefix }}
          className={cn(
            row,
            "hover:bg-muted hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring",
            "aria-[current=page]:bg-muted aria-[current=page]:font-medium aria-[current=page]:text-foreground aria-[current=page]:[&_svg]:fill-current/20",
            collapsed && "justify-center px-0",
          )}
          aria-label={collapsed ? item.label : undefined}
          {...(inside && { "aria-current": "page" as const })}
        >
          <Icon className="size-3.5" aria-hidden="true" />
          {!collapsed && item.label}
        </Link>
      </RailTip>
    </li>
  );
}

/** The console's navigation: the pages, then Settings. */
export function Nav({ collapsed = false }: { collapsed?: boolean }) {
  return (
    <>
      <ul className="grid gap-px">
        {main.map((item) => (
          <NavItem key={item.label} item={item} collapsed={collapsed} />
        ))}
      </ul>
      <div className="mx-1 my-2 h-px bg-border" />
      <ul className="grid gap-px">
        <NavItem item={settings} collapsed={collapsed} />
      </ul>
    </>
  );
}
