---
# Checks adapted from cloudflare/security-audit-skill (MIT).
description: Baseline security checks for any change.
alwaysApply: true
---
Prefer precision over recall: a false positive costs more reviewer trust than a missed nit. If a concern is plausible but not verifiable from the visible context, ask a short verification question instead of asserting a bug.

# Security

Report only a proven boundary failure: visible code shows input or a lower-privilege caller reaching a sink it should not. Severity needs impact (P0/P1: reachable data access, code execution or takeover); a hardening gap with no shown path is P3/P4.

- Injection: SQL, command, template, XSS.
- Secrets in code, logs, errors or responses.
- A missing peer access check (what sibling routes, jobs or queries apply); the wrong identity (user, tenant, session) trusted.
- SSRF, path traversal, open redirects; unsafe deserialization and uploads.
- Webhooks acting before the signature check; replays.
- CI and supply chain: PR text in a workflow `run:`; `pull_request_target` running PR code; unpinned third-party actions; unknown-source or look-alike dependencies, install scripts.
- Public exposure, wildcard IAM, personal data in logs or responses.
- Input-fed work without a timeout or size limit.
- Prompt injection reaching tools; model output run as code.

Do not report when:
- String-built SQL interpolates only compile-time constants or allowlisted identifiers (table/column names), with all values still parameterized.
- The high-entropy string is a test fixture, documented dummy/example key, public key, or content hash/checksum — not a live credential.
- The path or URL comes from operator-controlled config, CLI flags, or environment — not from remote/user input.
- HTML goes through an auto-escaping template engine and escaping is not explicitly bypassed.
- The URL is localhost/internal and lives in dev or test configuration.
- The sink and its input handling pre-date the diff; the change only moved or renamed the code.
