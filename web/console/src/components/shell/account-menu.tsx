import { Link, useNavigate } from "@tanstack/react-router";
import { LogOut, Settings } from "lucide-react";
import type { Session } from "@/api/client";
import { useSignOut } from "@/api/session";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { cn } from "@/lib/utils";

const roleText: Record<Session["role"], string> = { admin: "Admin", operator: "Operator", member: "Member" };

export function initials(login: string) {
  return login.replace(/^[-_.]+/, "").slice(0, 2).toUpperCase();
}

function Avatar({ login, className }: { login: string; className?: string }) {
  return (
    <span
      aria-hidden="true"
      className={cn(
        "grid size-7 shrink-0 place-items-center rounded-full bg-mark-tile text-xs font-semibold text-mark-head outline outline-1 -outline-offset-1 outline-black/10 dark:outline-white/10",
        className,
      )}
    >
      {initials(login)}
    </span>
  );
}

/** The avatar at the top right and its menu: who is signed in, Settings and Sign out. */
export function AccountMenu({ session, className }: { session: Session; className?: string }) {
  const navigate = useNavigate();
  const signOut = useSignOut(session, () => navigate({ to: "/sign-in" }));
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        className={cn(
          "grid size-8 place-items-center rounded-full transition-[scale,background-color] duration-150 ease-console hover:bg-muted active:scale-96 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring data-[state=open]:bg-muted",
          className,
        )}
        aria-label="Account menu"
      >
        <Avatar login={session.login} />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" sideOffset={6} className="w-72 p-1">
        <DropdownMenuLabel className="flex items-center gap-2.5 px-2 py-2 font-normal">
          <Avatar login={session.login} className="size-8" />
          <span className="grid leading-tight">
            <span className="font-medium">{session.login}</span>
            <span className="text-[13px] text-muted-foreground">{roleText[session.role]}</span>
          </span>
        </DropdownMenuLabel>
        <DropdownMenuSeparator />
        <DropdownMenuItem asChild>
          <Link to="/settings/audit-log">
            <Settings aria-hidden="true" />
            Settings
          </Link>
        </DropdownMenuItem>
        <DropdownMenuSeparator />
        <DropdownMenuItem disabled={signOut.isPending} onSelect={() => signOut.mutate()}>
          <LogOut aria-hidden="true" />
          Sign out
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
