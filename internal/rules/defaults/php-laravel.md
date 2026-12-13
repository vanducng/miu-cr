---
description: "Stack review context for Laravel changes: authorization, mass assignment, queries, Blade output, CSRF, configuration and queue retries."
globs:
  - "**/*.php"
alwaysApply: false
---
Prefer precision over recall: a false positive costs more reviewer trust than a missed nit. If a concern is plausible but not verifiable from the visible context, ask a short verification question instead of asserting a bug.

Apply this rule only when the diff shows Laravel (an `Illuminate\` import, a controller, model, job, route or Blade file); on other PHP skip it whole.

## Check
- Flag a new or edited action that reads or changes a record with no policy, gate, `authorize()`, `can` middleware or user-scoped query, because any signed-in user can reach another user's record. Allow a deliberately public route. https://laravel.com/docs/13.x/authorization
- Flag unvalidated request data (`$request->all()`, `input()`) passed to `create`, `update` or `fill` on a model that opts out of mass-assignment protection, `$guarded = []` in Laravel 8 to 12 or `#[Unguarded]` in 13, because a user can set a role, owner or price. Allow validated data on a model listing its fields (`$fillable`, `#[Fillable]`). https://laravel.com/docs/12.x/eloquent#mass-assignment https://laravel.com/docs/13.x/eloquent#mass-assignment
- Flag request data interpolated into the SQL text of `DB::raw` or a `*Raw` method, or used as a column or sort name, because it is SQL injection: values go in `?` bindings, and a column needs an allowlist since PDO cannot bind it. https://laravel.com/docs/13.x/queries#raw-expressions
- Flag `{!! !!}` on data a user can set, because only `{{ }}` escapes, so it runs script in another user's session. https://laravel.com/docs/13.x/blade#displaying-unescaped-data
- Flag a state-changing route taken out of CSRF protection, because another site can act as the user. Allow a webhook that verifies its signature. The list is `VerifyCsrfToken::$except` up to Laravel 10, `validateCsrfTokens(except:)` in 11 and 12, and `preventRequestForgery(except:)` in 13. https://laravel.com/docs/10.x/csrf#csrf-excluding-uris https://laravel.com/docs/12.x/csrf#csrf-excluding-uris https://laravel.com/docs/13.x/csrf
- Flag `env()` called outside `config/`, because after `config:cache` it no longer reads `.env`, only real environment variables. https://laravel.com/docs/13.x/configuration#configuration-caching
- Flag a queued job that sends, charges or writes elsewhere when a retry would repeat it, because jobs retry after a timeout or failure. Guards that hold are a done-check written with the effect or a provider idempotency key; `ShouldBeUnique` is not one: it stops a second dispatch, not a retry. https://laravel.com/docs/13.x/queues#max-job-attempts-and-timeout https://laravel.com/docs/13.x/queues#unique-jobs

## Do not flag
- Formatting, naming and import order: a repository rule states its own style.
- Code that arrived by merging the base branch, and code the change only moved or renamed.
- Migrations, seeders, factories and tests.
- Request values passed in the bindings array of a `*Raw` method (`whereRaw('email = ?', [$email])`).
- `{!! !!}` on escaped or purified output (`e()`, a purifier, `links()`).
- Authorization outside the diff: `authorizeResource`, `can:` route middleware, a Form Request `authorize()`.

## Evidence that clears it
- A test that another user gets 403 or 404.
- Validation rules for every field written, and `validated()` passed on.
- A test that runs the job twice.

## Example
Bad: `Order::create($request->all());` on a model with `protected $guarded = [];`
Good: `Order::create($request->validated());` with a Form Request listing each field, on a model with `$fillable`.
