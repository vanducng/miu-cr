import { Outlet, useRouterState } from "@tanstack/react-router";
import { Menu, PanelLeftClose, PanelLeftOpen, X } from "lucide-react";
import { useEffect, useState, type ReactNode } from "react";
import type { Session } from "@/api/client";
import { useSession } from "@/api/session";
import { Sheet, SheetContent, SheetTitle } from "@/components/ui/sheet";
import { cn } from "@/lib/utils";
import { AccountMenu } from "./account-menu";
import { IconSwap } from "./icon-swap";
import { Mark } from "./mark";
import { Nav } from "./nav";
import { useShell } from "./store";

const iconButton =
  "grid size-7 place-items-center rounded-md text-muted-foreground transition-[scale,background-color,color] duration-150 ease-console hover:bg-muted hover:text-foreground active:scale-96 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring";

function Sidebar({ collapsed, onToggle, brand = true }: { collapsed: boolean; onToggle?: () => void; brand?: boolean }) {
  return (
    <nav aria-label="Console" className={cn("flex h-full flex-col gap-0.5 bg-surface-deep px-2.5 py-3 shadow-[inset_-1px_0_0_var(--border)]", collapsed && "px-2")}>
      {brand && (
        <div className={cn("flex items-center gap-2 px-1.5 pb-3 pt-1", collapsed && "flex-col px-0")}>
          <Mark className="size-7 shrink-0" />
          {!collapsed && <span className="whitespace-nowrap font-semibold">Code review</span>}
          {onToggle && (
            <button type="button" className={cn(iconButton, !collapsed && "ml-auto")} onClick={onToggle} aria-label={collapsed ? "Expand menu" : "Collapse menu"} aria-expanded={!collapsed}>
              <IconSwap on={collapsed} a={<PanelLeftClose className="size-4" aria-hidden="true" />} b={<PanelLeftOpen className="size-4" aria-hidden="true" />} />
            </button>
          )}
        </div>
      )}
      <Nav collapsed={collapsed} />
    </nav>
  );
}

/** The signed-in frame: sidebar on wide screens, header and drawer on phones. */
export function Shell() {
  const { data: session } = useSession();
  const collapsed = useShell((s) => s.collapsed);
  const toggle = useShell((s) => s.toggleCollapsed);
  const [drawer, setDrawer] = useState(false);
  const path = useRouterState({ select: (s) => s.location.pathname });
  useEffect(() => setDrawer(false), [path]);
  if (!session) return null;
  return (
    <div className="flex min-h-full flex-col">
      <header className="sticky top-0 z-20 flex h-14 items-center gap-2 bg-surface-deep pl-3.5 pr-3 shadow-[inset_0_-1px_0_var(--border)] md:hidden">
        <Mark className="size-7" />
        <span className="font-semibold">Code review</span>
        <AccountMenu session={session} className="ml-auto size-10" />
        <button type="button" data-menu-button className={cn(iconButton, "size-10")} onClick={() => setDrawer((o) => !o)} aria-label={drawer ? "Close menu" : "Menu"} aria-expanded={drawer}>
          <IconSwap on={drawer} a={<Menu className="size-5" aria-hidden="true" />} b={<X className="size-5" aria-hidden="true" />} />
        </button>
      </header>
      <Sheet open={drawer} onOpenChange={setDrawer}>
        <SheetContent
          side="left"
          showCloseButton={false}
          overlayClassName="top-14 bg-overlay data-[state=closed]:duration-150 data-[state=open]:duration-150"
          className="top-14 h-[calc(100%-3.5rem)] w-[84vw] max-w-80 border-0 p-0 ease-out data-[state=closed]:duration-150 data-[state=open]:duration-150"
          onPointerDownOutside={(e) => {
            if (e.target instanceof Element && e.target.closest("[data-menu-button]")) e.preventDefault();
          }}
        >
          <SheetTitle className="sr-only">Menu</SheetTitle>
          <Sidebar collapsed={false} brand={false} />
        </SheetContent>
      </Sheet>
      <div className={cn("grid flex-1 md:grid-cols-[256px_minmax(0,1fr)]", collapsed && "md:grid-cols-[56px_minmax(0,1fr)]")}>
        <div className="sticky top-0 hidden h-screen md:block">
          <Sidebar collapsed={collapsed} onToggle={toggle} />
        </div>
        <main className="flex min-w-0 flex-col">
          <Outlet />
        </main>
      </div>
    </div>
  );
}

/** A page's header row: its title and actions, and the account menu on wide screens. */
export function PageHeader({ title, trail, actions }: { title: string; trail?: string; actions?: ReactNode }) {
  const { data: session } = useSession();
  return (
    <div className="flex min-h-[52px] items-center gap-2 py-2.5 pl-6 pr-4 text-muted-foreground shadow-[inset_0_-1px_0_var(--border)] max-md:px-4">
      {trail && (
        <>
          <span>{trail}</span>
          <span aria-hidden="true" className="text-hairline-strong">
            /
          </span>
        </>
      )}
      <h1 className="m-0 text-sm font-medium text-foreground">{title}</h1>
      {actions && <div className="ml-auto flex items-center gap-2">{actions}</div>}
      {session && <AccountMenu session={session satisfies Session} className={cn("max-md:hidden", !actions && "ml-auto", actions && "ml-3")} />}
    </div>
  );
}
