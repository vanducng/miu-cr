import { useId, type ComponentProps, type ReactNode } from "react";
import { ChevronDown } from "lucide-react";
import { cn } from "@/lib/utils";

const input =
  "h-9 w-full rounded-sm border border-border bg-input px-3 text-sm text-foreground transition-[border-color,box-shadow] duration-150 ease-console placeholder:text-subtle-foreground hover:border-hairline-strong focus-visible:outline-none focus-visible:shadow-[inset_0_0_0_2px_var(--ring)] disabled:cursor-not-allowed disabled:opacity-50 aria-invalid:border-destructive aria-invalid:focus-visible:shadow-[inset_0_0_0_2px_var(--destructive)]";

type Shared = { label: string; hint?: string; error?: string };

/** The label, hint and error around one control; the control is described by the last two. */
function Labelled({ label, hint, error, children }: Shared & { children: (aria: { id: string; "aria-invalid"?: true; "aria-describedby"?: string }) => ReactNode }) {
  const id = useId();
  const described = [error && `${id}-error`, hint && `${id}-hint`].filter(Boolean).join(" ");
  return (
    <div className="grid gap-1.5">
      <label htmlFor={id} className="text-[13px] font-medium text-muted-foreground">
        {label}
      </label>
      {children({ id, "aria-invalid": error ? true : undefined, "aria-describedby": described || undefined })}
      {error && (
        <p id={`${id}-error`} className="m-0 text-[13px] text-destructive-text">
          {error}
        </p>
      )}
      {hint && (
        <p id={`${id}-hint`} className="m-0 text-[13px] text-subtle-foreground">
          {hint}
        </p>
      )}
    </div>
  );
}

/** A labelled input with its error, which is announced and tied to the input. */
export function Field({ label, hint, error, className, ...props }: ComponentProps<"input"> & Shared) {
  return (
    <Labelled label={label} hint={hint} error={error}>
      {(aria) => <input className={cn(input, className)} {...aria} {...props} />}
    </Labelled>
  );
}

/** A labelled native select, styled as the inputs are. */
export function SelectField({ label, hint, error, className, children, ...props }: ComponentProps<"select"> & Shared) {
  return (
    <Labelled label={label} hint={hint} error={error}>
      {(aria) => (
        <span className="relative grid">
          <select className={cn(input, "appearance-none pr-9", className)} {...aria} {...props}>
            {children}
          </select>
          <ChevronDown className="pointer-events-none absolute right-3 top-2.5 size-4 text-muted-foreground" aria-hidden="true" />
        </span>
      )}
    </Labelled>
  );
}

/** One choice in a radio group, with a line saying what it does. */
export function RadioRow({ label, hint, ...props }: ComponentProps<"input"> & { label: string; hint: string }) {
  const id = useId();
  return (
    <div className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-2.5">
      <input id={id} type="radio" className="mt-1 size-3.5 accent-primary focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring" aria-describedby={`${id}-hint`} {...props} />
      <label htmlFor={id} className="font-medium">
        {label}
      </label>
      <p id={`${id}-hint`} className="col-start-2 m-0 text-[13px] text-subtle-foreground">
        {hint}
      </p>
    </div>
  );
}

/** A form-level message, announced when it appears. */
export function FormAlert({ children }: { children: string }) {
  return (
    <p role="alert" className="m-0 rounded-sm bg-destructive-muted px-3 py-2 text-[13px] text-destructive-text">
      {children}
    </p>
  );
}
