---
description: "Stack review context for any PHP change: secrets, password hashing, comparisons, deserialization, injection, file paths and uploads."
globs:
  - "**/*.php"
alwaysApply: false
---
Prefer precision over recall: a false positive costs more reviewer trust than a missed nit. If a concern is plausible but not verifiable from the visible context, ask a short verification question instead of asserting a bug.

These hold for any PHP. Do not flag a missing framework helper when a plain PHP function does the same.

## Check
- Flag a password, token, session id or full request payload written to a log, because logs are read widely. https://cheatsheetseries.owasp.org/cheatsheets/Logging_Cheat_Sheet.html
- Flag a password stored with `md5`, `sha1` or plain `hash()`, because fast hashes crack offline; use `password_hash` or a hasher built on it. https://www.php.net/manual/en/function.password-hash.php https://cheatsheetseries.owasp.org/cheatsheets/Password_Storage_Cheat_Sheet.html
- Flag a secret or signature compared with `==` or `===`, because timing leaks the match; use `hash_equals`. https://www.php.net/manual/en/function.hash-equals.php
- Flag `unserialize` on any value a user can set, because it can build objects that run code. https://www.php.net/manual/en/function.unserialize.php
- Flag `eval`, `extract`, `exec` or `system` reached by request data, because it runs the user's code or command or overwrites variables. https://cheatsheetseries.owasp.org/cheatsheets/Laravel_Cheat_Sheet.html https://cheatsheetseries.owasp.org/cheatsheets/OS_Command_Injection_Defense_Cheat_Sheet.html
- Flag request data in a file path (`include`, `file_get_contents`, `fopen`), because `../` escapes the folder. https://owasp.org/www-community/attacks/Path_Traversal
- Flag an upload kept under the client's file name, in the web root, or without a type and size check, because it can overwrite files or serve a script. https://cheatsheetseries.owasp.org/cheatsheets/File_Upload_Cheat_Sheet.html

## Do not flag
- Formatting, naming and import order: a repository rule states its own style.
- Code that arrived by merging the base branch, and code the change only moved or renamed.
- Tests, fixtures and local scripts with no user input.
- A hash used as a checksum or cache key.

## Evidence that clears it
- The value is redacted before the log call.
- An allowlist or `basename` on the path; a generated file name.
- Framework validation of type and size (Laravel `mimes` and `max`).

## Example
Bad: `if ($request->input('token') == $user->api_token) {`
Good: `if (hash_equals($user->api_token, (string) $request->input('token'))) {`
