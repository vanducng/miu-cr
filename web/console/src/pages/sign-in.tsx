import { zodResolver } from "@hookform/resolvers/zod";
import { getRouteApi, useNavigate } from "@tanstack/react-router";
import { useForm } from "react-hook-form";
import { z } from "zod";
import { usePasswordSignIn, useSignInOptions, type SignInRefusal } from "@/api/session";
import { Field, FormAlert } from "@/components/form/field";
import { GitHubMark } from "@/components/github-mark";
import { Mark } from "@/components/shell/mark";
import { Button } from "@/components/ui/button";

const schema = z.object({
  username: z.string().trim().min(1, "Enter the username."),
  password: z.string().min(1, "Enter the password."),
});

const refusalText: Record<SignInRefusal, string> = {
  refused: "That username and password did not match.",
  locked: "Too many failed attempts. Try again in a few minutes.",
  failed: "Something went wrong. Try again.",
};

const envText: Record<string, string> = { local: "Local", staging: "Staging" };

/** Why the GitHub sign-in sent the browser back, by the server's error parameter. */
const githubErrorText = new Map<string, string>(Object.entries({
  github_refused: "Your GitHub account has no access to this console. Ask a console admin.",
  github_failed: "GitHub sign-in did not finish. Try again.",
  locked: "Too many failed attempts. Try again in a few minutes.",
}));

const route = getRouteApi("/sign-in");

function PasswordForm({ secondary }: { secondary: boolean }) {
  const navigate = useNavigate();
  const signIn = usePasswordSignIn(() => navigate({ to: "/" }));
  const form = useForm<z.infer<typeof schema>>({ resolver: zodResolver(schema), defaultValues: { username: "", password: "" } });
  const { errors } = form.formState;
  return (
    <form className="grid gap-3" noValidate onSubmit={form.handleSubmit((v) => signIn.mutate(v))}>
      <Field label="Username" autoComplete="username" disabled={signIn.isPending} error={errors.username?.message} {...form.register("username")} />
      <Field label="Password" type="password" autoComplete="current-password" disabled={signIn.isPending} error={errors.password?.message} {...form.register("password")} />
      {signIn.error && <FormAlert>{refusalText[signIn.error]}</FormAlert>}
      <Button type="submit" size="lg" variant={secondary ? "outline" : "default"} className="mt-1 w-full" loading={signIn.isPending}>
        Sign in
      </Button>
    </form>
  );
}

/** The sign-in page: the methods this environment offers. */
export function SignInPage() {
  const { data: options } = useSignInOptions();
  const { error } = route.useSearch();
  const errorText = error ? githubErrorText.get(error) : undefined;
  return (
    <div className="grid min-h-screen place-items-center px-5 py-10">
      <div className="w-full max-w-[380px] rounded-[12px] bg-card px-6 pb-6 pt-7 shadow-[0_0_0_1px_var(--border-muted),var(--shadow-panel)]">
        <Mark className="mx-auto block size-11" />
        <h1 className="mb-5 mt-3.5 text-center text-xl font-semibold">Sign in to Code review</h1>
        <div className="grid gap-4">
          {errorText && <FormAlert>{errorText}</FormAlert>}
          {options?.github && (
            <Button asChild size="lg" className="w-full">
              <a href="/console/sign-in/github">
                <GitHubMark className="size-4" />
                Sign in with GitHub
              </a>
            </Button>
          )}
          {options?.github && options.password && (
            <div className="flex items-center gap-3 text-[13px] text-muted-foreground" aria-hidden="true">
              <span className="h-px flex-1 bg-border" />
              or
              <span className="h-px flex-1 bg-border" />
            </div>
          )}
          {options?.password && <PasswordForm secondary={options.github} />}
          {options && envText[options.environment] && (
            <div className="flex justify-center">
              <span className="rounded-sm bg-warning-muted px-1.5 py-0.5 text-[13px] font-medium text-warning-text">{envText[options.environment]}</span>
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
