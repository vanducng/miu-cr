import { Ellipsis, Plus } from "lucide-react";
import { useEffect, useRef, useState, type ReactNode } from "react";
import { useProviders, useProviderWrites, type ConfigProvider, type ProviderAccount } from "@/api/providers";
import { useSession } from "@/api/session";
import { Chip } from "@/components/chip";
import { FormAlert } from "@/components/form/field";
import { PageState } from "@/components/page-state";
import { SettingsTabs } from "@/components/shell/settings-tabs";
import { PageHeader } from "@/components/shell/shell";
import { Button } from "@/components/ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@/components/ui/sheet";
import { formatWhen } from "@/lib/format";
import { cn } from "@/lib/utils";
import { ProviderAccountForm } from "./provider-form";

type Limited = Pick<ProviderAccount, "status" | "limited_until">;

const statusText: Record<ProviderAccount["status"], string> = {
  ready: "Ready",
  used_up: "At its limit",
  rate_limited: "Rate limited",
  quota: "Over the config quota",
  key_refused: "Key refused",
  key_unreadable: "Key unreadable",
};

function StatusChip({ of }: { of: Limited }) {
  const bad = of.status === "key_refused" || of.status === "key_unreadable";
  return <Chip tone={of.status === "ready" ? "ok" : bad ? "bad" : "warn"}>{statusText[of.status]}</Chip>;
}

const host = (url: string) => URL.parse(url)?.host ?? url;
const format = (kind: ProviderAccount["kind"]) => (kind === "openai" ? "OpenAI API" : "Anthropic API");

function Row({ name, chip, model, facts, limited, note, actions }: { name: string; chip: ReactNode; model: string; facts: string[]; limited?: Limited; note?: ReactNode; actions?: ReactNode }) {
  return (
    <li className="grid gap-2 px-4 py-3 [&+li]:shadow-[inset_0_1px_0_var(--border-muted)]">
      <div className="flex items-start gap-3">
        <div className="grid min-w-0 flex-1 gap-0.5">
          <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
            <span className="min-w-0 font-medium [overflow-wrap:anywhere]">{name}</span>
            {chip}
            {limited?.limited_until && <span className="text-[13px] text-muted-foreground tabular-nums">Next try {formatWhen(limited.limited_until)}</span>}
          </div>
          <p className="m-0 text-[13px] text-muted-foreground [overflow-wrap:anywhere]">{[model, ...facts].filter(Boolean).join(", ")}</p>
        </div>
        {actions}
      </div>
      {note}
    </li>
  );
}

function Group({ title, about, children }: { title: string; about: string; children: ReactNode }) {
  return (
    <section className="grid gap-2">
      <div className="grid">
        <h2 className="m-0 text-sm font-medium">{title}</h2>
        <p className="m-0 text-[13px] text-muted-foreground">{about}</p>
      </div>
      <ul className="m-0 list-none rounded-md bg-card p-0 shadow-[0_0_0_1px_var(--border-muted)]">{children}</ul>
    </section>
  );
}

function ConfigRow({ p }: { p: ConfigProvider }) {
  return (
    <Row
      name={p.name}
      chip={<StatusChip of={p} />}
      limited={p}
      model={p.model}
      facts={[format(p.kind), p.base_url && host(p.base_url), p.repos === 1 ? "1 repository" : `${p.repos} repositories`]}
    />
  );
}

/** Asks before an account and its key are removed. Escape and Cancel both keep it. */
function RemoveDialog({ account, onClose }: { account: ProviderAccount; onClose: () => void }) {
  const ref = useRef<HTMLDialogElement>(null);
  const { remove } = useProviderWrites();
  useEffect(() => ref.current?.showModal(), []);
  return (
    <dialog ref={ref} aria-labelledby="remove-title" onClose={onClose} className="m-auto w-[min(400px,calc(100vw-32px))] overscroll-contain rounded-[12px] bg-card p-5 text-foreground shadow-panel backdrop:bg-overlay">
      <h1 id="remove-title" className="m-0 text-base font-semibold [overflow-wrap:anywhere]">
        Remove {account.name}?
      </h1>
      <p className="mb-4 mt-1.5 text-muted-foreground">Its key is deleted from this server. Reviews stop using it at once.</p>
      {remove.error && <FormAlert>{remove.error.message}</FormAlert>}
      <div className="mt-4 flex justify-end gap-2">
        <Button variant="ghost" autoFocus onClick={() => ref.current?.close()}>
          Keep it
        </Button>
        <Button variant="destructive" loading={remove.isPending} onClick={() => remove.mutate(account.id, { onSuccess: () => ref.current?.close() })}>
          Remove account
        </Button>
      </div>
    </dialog>
  );
}

function AccountRow({ account, admin, testing, onTest, onEdit, onRemove }: { account: ProviderAccount; admin: boolean; testing?: ReturnType<typeof useProviderWrites>["test"]; onTest: () => void; onEdit: () => void; onRemove: () => void }) {
  const { save } = useProviderWrites();
  const toggle = () => {
    const { name, kind, base_url, model, auth, preferred } = account;
    save.mutate({ id: account.id, body: { name, kind, base_url, model, auth, preferred, api_key: "", enabled: !account.enabled } });
  };
  const failure = save.error?.message ?? testing?.error?.message ?? (testing?.data && !testing.data.ok ? testing.data.message : undefined);
  return (
    <Row
      name={account.name}
      chip={account.enabled ? <StatusChip of={account} /> : <Chip>Off</Chip>}
      limited={account.enabled ? account : undefined}
      model={account.model}
      facts={[format(account.kind), host(account.base_url), account.key_hint && `key ends in ${account.key_hint}`]}
      note={
        <div role="status" className="empty:hidden">
          {testing?.data?.ok && <p className="m-0 text-[13px] text-success-text">{testing.data.message}</p>}
          {failure && <p className="m-0 max-w-[75ch] text-[13px] text-destructive-text [overflow-wrap:anywhere]">{failure}</p>}
        </div>
      }
      actions={
        admin && (
          <div className="flex shrink-0 items-center gap-1">
            <Button variant="secondary" size="sm" loading={testing?.isPending} onClick={onTest} aria-label={`Test ${account.name}`}>
              Test
            </Button>
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button variant="ghost" size="icon-sm" aria-label={`More for ${account.name}`}>
                  <Ellipsis aria-hidden="true" />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end" className="w-40">
                <DropdownMenuItem onSelect={onEdit}>Edit</DropdownMenuItem>
                <DropdownMenuItem disabled={save.isPending} onSelect={toggle}>
                  {account.enabled ? "Turn off" : "Turn on"}
                </DropdownMenuItem>
                <DropdownMenuSeparator />
                <DropdownMenuItem variant="destructive" onSelect={onRemove}>
                  Remove
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
          </div>
        )
      }
    />
  );
}

/** Settings, AI providers: the accounts reviews run on, in the order they are used. */
export function ProvidersPage() {
  const { data, isPending, isError } = useProviders();
  const { data: session } = useSession();
  const { test } = useProviderWrites();
  const [editing, setEditing] = useState<ProviderAccount | "new">();
  const [removing, setRemoving] = useState<ProviderAccount>();
  const [sheet, setSheet] = useState(false);
  const admin = session?.role === "admin";
  const canAdd = admin && !!data?.can_store_keys;
  const edit = (what: ProviderAccount | "new") => {
    setEditing(what);
    setSheet(true);
  };

  const accounts = data?.accounts ?? [];
  const on = accounts.filter((a) => a.enabled);
  const first = on.filter((a) => a.preferred);
  const backups = on.filter((a) => !a.preferred);
  const off = accounts.filter((a) => !a.enabled);
  const rows = (list: ProviderAccount[]) =>
    list.map((a) => (
      <AccountRow key={a.id} account={a} admin={admin} testing={test.variables === a.id ? test : undefined} onTest={() => test.mutate(a.id)} onEdit={() => edit(a)} onRemove={() => setRemoving(a)} />
    ));

  return (
    <>
      <PageHeader
        trail="Settings"
        title="AI providers"
        actions={
          canAdd && (
            <Button size="sm" onClick={() => edit("new")}>
              <Plus aria-hidden="true" />
              Add account
            </Button>
          )
        }
      />
      <SettingsTabs />
      <div className="grid max-w-[880px] gap-6 p-6 max-md:p-4">
        {isPending ? (
          <PageState state="loading" />
        ) : isError ? (
          <PageState state="error" />
        ) : (
          <>
            <p className={cn("m-0 text-muted-foreground", !admin && "mb-[-8px]")}>
              Reviews use the first provider below that is not at its limit.{!admin && " Only admins can change accounts."}
            </p>
            {admin && !data.can_store_keys && (
              <p role="note" className="m-0 rounded-sm bg-warning-muted px-3 py-2 text-[13px] text-warning-text">
                This server cannot store keys yet. Set MIUCR_OAUTH_KEY on it and restart to add accounts.
              </p>
            )}
            {first.length > 0 && (
              <Group title="First" about="Used before the config file, for every repository.">
                {rows(first)}
              </Group>
            )}
            <Group title="Config file" about="Set in the host's config file, one for each repository.">
              {data.config.map((p) => (
                <ConfigRow key={p.name} p={p} />
              ))}
            </Group>
            <Group title="Backups" about="Used when the providers above are at their limit, oldest first.">
              {backups.length > 0 ? (
                rows(backups)
              ) : (
                <li className="grid justify-items-start gap-3 p-4">
                  <p className="m-0 max-w-[65ch] text-muted-foreground">No backup yet. When every provider above is at its limit, reviews wait until one resets.</p>
                  {canAdd && (
                    <Button variant="outline" size="sm" onClick={() => edit("new")}>
                      Add a backup
                    </Button>
                  )}
                </li>
              )}
            </Group>
            {off.length > 0 && (
              <Group title="Off" about="Kept, but not used.">
                {rows(off)}
              </Group>
            )}
          </>
        )}
      </div>
      <Sheet open={sheet} onOpenChange={setSheet}>
        <SheetContent overlayClassName="bg-overlay data-[state=closed]:duration-150 data-[state=open]:duration-200" className="w-full gap-3 border-0 bg-card data-[state=closed]:duration-150 data-[state=open]:duration-200 sm:max-w-[440px]">
          <SheetHeader className="px-5 pb-0 pt-4">
            <SheetTitle>{editing === "new" ? "Add provider account" : "Edit provider account"}</SheetTitle>
            <SheetDescription className="text-[13px]">Any service that speaks the Anthropic or OpenAI API.</SheetDescription>
          </SheetHeader>
          {editing && (
            <ProviderAccountForm
              key={editing === "new" ? "new" : editing.id}
              account={editing === "new" ? undefined : editing}
              onCancel={() => setSheet(false)}
              onSaved={(id, check) => {
                setSheet(false);
                if (check) test.mutate(id);
              }}
            />
          )}
        </SheetContent>
      </Sheet>
      {removing && <RemoveDialog account={removing} onClose={() => setRemoving(undefined)} />}
    </>
  );
}
