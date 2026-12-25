import { zodResolver } from "@hookform/resolvers/zod";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { z } from "zod";
import { useProviderWrites, type ProviderAccount, type ProviderForm } from "@/api/providers";
import { Field, FormAlert, RadioRow, SelectField } from "@/components/form/field";
import { Button } from "@/components/ui/button";
import { SheetFooter } from "@/components/ui/sheet";

type Service = { label: string; kind: ProviderForm["kind"]; auth: ProviderForm["auth"]; url: string; model: string };

/** Endpoints filled in for you. Every one can be edited, so a gateway or proxy works too. */
const services = {
  anthropic: { label: "Anthropic", kind: "anthropic", auth: "api_key", url: "https://api.anthropic.com", model: "claude-opus-5-5" },
  openai: { label: "OpenAI", kind: "openai", auth: "api_key", url: "https://api.openai.com/v1", model: "gpt-5.5" },
  zai: { label: "Z.ai", kind: "anthropic", auth: "bearer", url: "https://api.z.ai/api/anthropic", model: "glm-5.3" },
  openrouter: { label: "OpenRouter", kind: "openai", auth: "api_key", url: "https://openrouter.ai/api/v1", model: "vendor/model" },
  "other-anthropic": { label: "Other, Anthropic format", kind: "anthropic", auth: "bearer", url: "", model: "model-id" },
  "other-openai": { label: "Other, OpenAI format", kind: "openai", auth: "api_key", url: "", model: "model-id" },
} satisfies Record<string, Service>;
type ServiceId = keyof typeof services;
const serviceIds = Object.keys(services) as ServiceId[];

function serviceOf(a: ProviderAccount): ServiceId {
  return serviceIds.find((id) => services[id].kind === a.kind && services[id].url === a.base_url) ?? (a.kind === "openai" ? "other-openai" : "other-anthropic");
}

const schema = z.object({
  service: z.enum(serviceIds),
  name: z.string().trim().min(1, "Enter a name.").max(60, "Use 60 characters or fewer."),
  base_url: z
    .string()
    .trim()
    .regex(/^https?:\/\/[^\s/?#@]+[^\s?#@]*$/i, "Enter an address such as https://api.example.com."),
  model: z.string().trim().min(1, "Enter the model id.").regex(/^\S*$/, "A model id has no spaces."),
  auth: z.enum(["api_key", "bearer"]),
  api_key: z.string().trim().regex(/^\S*$/, "A key has no spaces. Paste it again."),
  use: z.enum(["backup", "first"]),
});

/** Adds an account, or edits the one given. onSaved hears its id and whether it should be tested. */
export function ProviderAccountForm({ account, onSaved, onCancel }: { account?: ProviderAccount; onSaved: (id: number, test: boolean) => void; onCancel: () => void }) {
  const { save } = useProviderWrites();
  const [shown, setShown] = useState(false);
  const form = useForm<z.infer<typeof schema>>({
    resolver: zodResolver(schema),
    defaultValues: account
      ? { service: serviceOf(account), name: account.name, base_url: account.base_url, model: account.model, auth: account.auth, api_key: "", use: account.preferred ? "first" : "backup" }
      : { service: "anthropic", name: "", base_url: services.anthropic.url, model: "", auth: services.anthropic.auth, api_key: "", use: "backup" },
  });
  const { errors } = form.formState;
  const service: Service = services[form.watch("service")];

  const submit = form.handleSubmit(async (v) => {
    if (!account && !v.api_key) {
      form.setError("api_key", { message: "Enter the API key." }, { shouldFocus: true });
      return;
    }
    const kind = services[v.service].kind;
    const body: ProviderForm = {
      name: v.name,
      kind,
      base_url: v.base_url,
      model: v.model,
      auth: kind === "openai" ? "api_key" : v.auth,
      api_key: v.api_key,
      enabled: account?.enabled ?? true,
      preferred: v.use === "first",
    };
    save.mutate(
      { id: account?.id, body },
      {
        onSuccess: (id) => onSaved(id, body.enabled && (!account || !!v.api_key || v.base_url !== account.base_url || v.model !== account.model || body.auth !== account.auth)),
        onError: (e) => {
          if (e.code === "name_taken") form.setError("name", { message: e.message }, { shouldFocus: true });
          if (e.code === "key_required") form.setError("api_key", { message: e.message }, { shouldFocus: true });
        },
      },
    );
  });

  const pick = (id: ServiceId) => {
    form.setValue("base_url", services[id].url);
    form.setValue("auth", services[id].auth);
    form.clearErrors(["base_url", "model"]);
  };
  const plain = { autoCapitalize: "none", autoCorrect: "off", spellCheck: false, autoComplete: "off" } as const;

  return (
    <form className="flex min-h-0 flex-1 flex-col" noValidate onSubmit={submit}>
      <fieldset disabled={save.isPending} className="m-0 grid min-h-0 flex-1 content-start gap-4 overflow-y-auto border-0 px-5 py-1">
        <SelectField label="Service" {...form.register("service", { onChange: (e) => pick(e.target.value) })}>
          {serviceIds.map((id) => (
            <option key={id} value={id}>
              {services[id].label}
            </option>
          ))}
        </SelectField>
        <Field label="Name" placeholder={`${service.label.split(",")[0]} backup`} autoComplete="off" error={errors.name?.message} {...form.register("name")} />
        <Field
          label="Endpoint"
          type="url"
          inputMode="url"
          placeholder="https://"
          hint={`Speaks the ${service.kind === "openai" ? "OpenAI" : "Anthropic"} API. Change it to use a gateway or proxy.`}
          error={errors.base_url?.message}
          {...plain}
          {...form.register("base_url")}
        />
        <Field label="Model" placeholder={service.model} error={errors.model?.message} {...plain} {...form.register("model")} />
        <div className="relative">
          <Field
            label="API key"
            type={shown ? "text" : "password"}
            className="pr-16"
            hint={account ? `${account.key_hint ? `The saved key ends in ${account.key_hint}. ` : ""}Leave this empty to keep the saved key.` : "Stored encrypted. It is never shown again."}
            error={errors.api_key?.message}
            {...plain}
            {...form.register("api_key")}
          />
          <Button type="button" variant="ghost" size="xs" className="absolute right-1.5 top-[33px]" aria-pressed={shown} aria-label="Show API key" onClick={() => setShown((s) => !s)}>
            {shown ? "Hide" : "Show"}
          </Button>
        </div>
        {service.kind === "anthropic" && (
          <SelectField label="Send the key as" {...form.register("auth")}>
            <option value="api_key">x-api-key header</option>
            <option value="bearer">Bearer token</option>
          </SelectField>
        )}
        <fieldset className="m-0 grid gap-2.5 border-0 p-0">
          <legend className="mb-2 p-0 text-[13px] font-medium text-muted-foreground">When to use it</legend>
          <RadioRow value="backup" label="As a backup" hint="Only when the config file's provider is at its limit." {...form.register("use")} />
          <RadioRow value="first" label="First" hint="Before the config file's provider, for every repository." {...form.register("use")} />
        </fieldset>
        {save.error && !["name_taken", "key_required"].includes(save.error.code) && <FormAlert>{save.error.message}</FormAlert>}
      </fieldset>
      <SheetFooter className="flex-row justify-end px-5 py-4 shadow-[inset_0_1px_0_var(--border-muted)]">
        <Button type="button" variant="ghost" onClick={onCancel}>
          Cancel
        </Button>
        <Button type="submit" loading={save.isPending}>
          {account ? "Save changes" : "Add account"}
        </Button>
      </SheetFooter>
    </form>
  );
}
