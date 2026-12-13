import { useId, type ComponentProps } from "react";
import { cn } from "@/lib/utils";

const input =
  "h-9 w-full rounded-sm border border-border bg-input px-3 text-sm text-foreground transition-[border-color,box-shadow] duration-150 ease-console placeholder:text-subtle-foreground hover:border-hairline-strong focus-visible:outline-none focus-visible:shadow-[inset_0_0_0_2px_var(--ring)] disabled:cursor-not-allowed disabled:opacity-50 aria-invalid:border-destructive aria-invalid:focus-visible:shadow-[inset_0_0_0_2px_var(--destructive)]";

type FieldProps = ComponentProps<"input"> & { label: string; error?: string };

/** A labelled input with its error, which is announced and tied to the input. */
export function Field({ label, error, className, ...props }: FieldProps) {
  const id = useId();
  const errId = `${id}-error`;
  return (
    <div className="grid gap-1.5">
      <label htmlFor={id} className="text-[13px] font-medium text-muted-foreground">
        {label}
      </label>
      <input id={id} className={cn(input, className)} aria-invalid={error ? true : undefined} aria-describedby={error ? errId : undefined} {...props} />
      {error && (
        <p id={errId} className="m-0 text-[13px] text-destructive-text">
          {error}
        </p>
      )}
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
