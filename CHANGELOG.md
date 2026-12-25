# Changelog

## Unreleased

### Features

* **REST API + GitHub App auth (M8).** `miucr serve` can run as a deployable
  **single-operator** service. Setting `MIUCR_API_TOKEN` (env-only, like
  `WEBHOOK_SECRET`) enables an authenticated JSON REST API: `POST /v1/reviews
  {owner,repo,number}` returns **202 + a server-generated id** (`crypto/rand`,
  never client-supplied) and enqueues the review on the same worker pool the
  webhook uses; `GET /v1/reviews/{id}` reads the persisted record (`pending` →
  `done`/`failed`) as a **whitelisted** `miucr.cli/v1` envelope (`id, status,
  created_at, findings, stats` — never the host clone path). One shared bearer =
  **one trust boundary** (single-operator, **not** multi-tenant); empty-token
  `401` is checked **before** the constant-time compare; off-allowlist is an
  explicit `403`; the body is capped (`413`). A new `[github] mode = app` opts
  into GitHub **App installation auth** (`app_id`, `installation_id`,
  `private_key_path`): a pure-Go RS256 App JWT (no new module) is exchanged for an
  installation token that is cached in-memory with refresh-before-expiry +
  single-flight. PAT mode (default) + webhook + poll are byte-for-byte unchanged;
  the private key is **path-only** (read, parsed, raw bytes zeroed — never
  logged/persisted) and installation tokens live in memory only.

* **Poll-mode trigger (M4).** `miucr serve --poll` adds an opt-in trigger that
  periodically asks GitHub which PRs need review on an `--repos` allowlist and
  dispatches each one onto the **same** serve review path — the webhook stays the
  default. Two sources: `--poll-source notifications` (default; PRs the PAT is
  subscribed to/requested on) and `--poll-source pulls` (lists open PRs per repo —
  full coverage / cold-start-complete). Per-head-SHA dedup means each distinct
  head is reviewed exactly once (a re-pushed head = one fresh review; **each new
  head SHA is one full LLM review** — the allowlist + dedup are the spend guards).
  `--poll-interval` is a floor; the effective interval is `max(it, X-Poll-Interval)`,
  and rate-limit / transient errors back off without re-reviewing or advancing the
  cursor. Dedup state is a restart-safe JSON cursor under `~/.config/miu/cr`
  (atomic write, pruned by staleness) that **never holds the GitHub token**.
  Poll-only mode needs no `WEBHOOK_SECRET`; webhook+poll share one context and
  drain exactly once on shutdown.

* **Cross-push dedupe (M5).** Inline-comment fingerprints are now line-free
  (`path | category | sha256(normalized quoted code)`), so a finding that
  re-anchors to a different line after a push is no longer re-posted. Dedupe state
  lives in the GitHub comment markers, so it works on the ephemeral CI runner with
  no database. An opt-in SQLite PR-thread store (`MIUCR_PR_STORE`, serve/local
  only — nil on the Action path) adds per-PR resolution tracking with reopen on
  recurrence; finding text is stored locally only and never reaches the envelope.

### ⚠ Migration — one-time re-post on upgrade

Fingerprint markers written before this release used the old **line-based** key
and **will not match** the new content key. As a result, open findings on
**existing** PRs re-post **once** after you upgrade (each as a fresh inline
comment with a new marker); subsequent re-runs dedupe normally. On a
**scheduled-action** repo this can post a burst across many open PRs, so run the
first M5 review **manually** (or off-hours) to absorb the one-time re-post before
the next scheduled run.

## [0.94.1](https://github.com/vanducng/miu-cr/compare/v0.94.0...v0.94.1) (2026-12-25)


### Bug Fixes

* **agent:** give queued tool calls more rounds before a large review fails ([#378](https://github.com/vanducng/miu-cr/issues/378)) ([63a3b0a](https://github.com/vanducng/miu-cr/commit/63a3b0a291f5cd95ad8217ea82ae652cd6c8be04))

## [0.94.0](https://github.com/vanducng/miu-cr/compare/v0.93.1...v0.94.0) (2026-12-25)


### Features

* **engine:** review large diffs in batches and on the whole diff ([#376](https://github.com/vanducng/miu-cr/issues/376)) ([8827b18](https://github.com/vanducng/miu-cr/commit/8827b1845b8418e6217d203dd985d34305a710e8))

## [0.93.1](https://github.com/vanducng/miu-cr/compare/v0.93.0...v0.93.1) (2026-12-25)


### Bug Fixes

* **github:** say when a failed review pass left files unreviewed ([#374](https://github.com/vanducng/miu-cr/issues/374)) ([17f5a62](https://github.com/vanducng/miu-cr/commit/17f5a62e2611ad4da5088fc58c7fcd4c842a5109))

## [0.93.0](https://github.com/vanducng/miu-cr/compare/v0.92.5...v0.93.0) (2026-12-24)


### Features

* **review:** read only changed files on follow-up reviews ([#372](https://github.com/vanducng/miu-cr/issues/372)) ([9ac994d](https://github.com/vanducng/miu-cr/commit/9ac994dc896747a09706ba0032180a8f6e07099e))

## [0.92.5](https://github.com/vanducng/miu-cr/compare/v0.92.4...v0.92.5) (2026-11-08)


### Bug Fixes

* **agent:** bound each provider call and name the deadline that fired ([#367](https://github.com/vanducng/miu-cr/issues/367)) ([32e3559](https://github.com/vanducng/miu-cr/commit/32e3559757a215f9c7c7b1f1fbf5c16c144cde05))

## [0.92.4](https://github.com/vanducng/miu-cr/compare/v0.92.3...v0.92.4) (2026-11-01)


### Bug Fixes

* **agent:** use adaptive thinking and no temperature for current Claude models ([#365](https://github.com/vanducng/miu-cr/issues/365)) ([7ad982a](https://github.com/vanducng/miu-cr/commit/7ad982a0d415b0accdca377860ca72461755398f))

## [0.92.3](https://github.com/vanducng/miu-cr/compare/v0.92.2...v0.92.3) (2026-10-29)


### Bug Fixes

* **docs:** focus the search input when the dialog itself holds focus ([#361](https://github.com/vanducng/miu-cr/issues/361)) ([4daca78](https://github.com/vanducng/miu-cr/commit/4daca78d76f32c9303dfc406e2be1eac72a01b3a))

## [0.92.2](https://github.com/vanducng/miu-cr/compare/v0.92.1...v0.92.2) (2026-10-29)


### Bug Fixes

* **docs:** focus the search input even when Pagefind mounts late ([#359](https://github.com/vanducng/miu-cr/issues/359)) ([670c60f](https://github.com/vanducng/miu-cr/commit/670c60fea835a4ae771bfa19451650bc861d5a7e))

## [0.92.1](https://github.com/vanducng/miu-cr/compare/v0.92.0...v0.92.1) (2026-10-29)


### Bug Fixes

* **mcp:** inherit the review timeout; thin docs, skill, and agent Markdown ([#355](https://github.com/vanducng/miu-cr/issues/355)) ([32c9e35](https://github.com/vanducng/miu-cr/commit/32c9e35f8b7c475f76fa9e15d82b29c434f0c11a))

## [0.92.0](https://github.com/vanducng/miu-cr/compare/v0.91.0...v0.92.0) (2026-10-28)


### Features

* **rules:** judge change size from the repo unit ([#353](https://github.com/vanducng/miu-cr/issues/353)) ([d1d6cda](https://github.com/vanducng/miu-cr/commit/d1d6cda96ff73fada3172653574b0fafb5178528))

## [0.91.0](https://github.com/vanducng/miu-cr/compare/v0.90.17...v0.91.0) (2026-10-27)


### Features

* **host:** per-repo provider override ([#348](https://github.com/vanducng/miu-cr/issues/348)) ([e07f323](https://github.com/vanducng/miu-cr/commit/e07f323e01f7f3408bae0e3ccc0eb3f201269ccd))
* **oauth:** persist login in the postgres store ([#349](https://github.com/vanducng/miu-cr/issues/349)) ([c311667](https://github.com/vanducng/miu-cr/commit/c31166774379279bc1c57cd83965f43f82d27438))

## [0.90.17](https://github.com/vanducng/miu-cr/compare/v0.90.16...v0.90.17) (2026-10-27)


### Bug Fixes

* **review:** limit follow-up findings to the new diff ([#350](https://github.com/vanducng/miu-cr/issues/350)) ([bc36fbd](https://github.com/vanducng/miu-cr/commit/bc36fbd9ae98b18d9f98235cac6350efcb4c2d5a))

## [0.90.16](https://github.com/vanducng/miu-cr/compare/v0.90.15...v0.90.16) (2026-10-27)


### Bug Fixes

* **github:** posted one thread reply per comment ([#344](https://github.com/vanducng/miu-cr/issues/344)) ([e8fe3a7](https://github.com/vanducng/miu-cr/commit/e8fe3a74a06b88a36e19344f7a3f5ced8bfea7d4))

## [0.90.15](https://github.com/vanducng/miu-cr/compare/v0.90.14...v0.90.15) (2026-10-23)


### Bug Fixes

* **github:** omit request URLs from review error notices ([#345](https://github.com/vanducng/miu-cr/issues/345)) ([af9328d](https://github.com/vanducng/miu-cr/commit/af9328d1a1e163c6e046375d9b2c45cdf4743e23))

## [0.90.14](https://github.com/vanducng/miu-cr/compare/v0.90.13...v0.90.14) (2026-10-16)


### Bug Fixes

* **github:** do not treat a cancelled check as a failing head ([#342](https://github.com/vanducng/miu-cr/issues/342)) ([3d7cf27](https://github.com/vanducng/miu-cr/commit/3d7cf27a4d5be1584c1efb5a3cbd5d10e2a444b9))

## [0.90.13](https://github.com/vanducng/miu-cr/compare/v0.90.12...v0.90.13) (2026-10-14)


### Bug Fixes

* **serve:** sync more open PRs and stop warning on an in-flight reply ([#340](https://github.com/vanducng/miu-cr/issues/340)) ([eb67805](https://github.com/vanducng/miu-cr/commit/eb6780562e1f1e7536396710c1e0481799df8ee4))

## [0.90.12](https://github.com/vanducng/miu-cr/compare/v0.90.11...v0.90.12) (2026-10-13)


### Bug Fixes

* **github:** keep a moved check when the patch budget runs out ([#338](https://github.com/vanducng/miu-cr/issues/338)) ([376e0b1](https://github.com/vanducng/miu-cr/commit/376e0b1c461ab6d39b9e49ef6c5ab02896d6b6b7))

## [0.90.11](https://github.com/vanducng/miu-cr/compare/v0.90.10...v0.90.11) (2026-10-13)


### Bug Fixes

* **github:** judge a moved check from the whole commit ([#336](https://github.com/vanducng/miu-cr/issues/336)) ([9391667](https://github.com/vanducng/miu-cr/commit/93916676b04ba757924596dfdb87a817bb333175))

## [0.90.10](https://github.com/vanducng/miu-cr/compare/v0.90.9...v0.90.10) (2026-10-13)


### Bug Fixes

* **agent:** retry an opaque provider internal error ([#334](https://github.com/vanducng/miu-cr/issues/334)) ([65350f7](https://github.com/vanducng/miu-cr/commit/65350f705b5d843250703677601caafa943f8e68))

## [0.90.9](https://github.com/vanducng/miu-cr/compare/v0.90.8...v0.90.9) (2026-10-12)


### Bug Fixes

* **github:** show the file name on the open-finding notice ([#332](https://github.com/vanducng/miu-cr/issues/332)) ([c23566e](https://github.com/vanducng/miu-cr/commit/c23566ecca0e6c2722fcb744ff21eff63aec321c))

## [0.90.8](https://github.com/vanducng/miu-cr/compare/v0.90.7...v0.90.8) (2026-10-12)


### Bug Fixes

* **agent:** keep low and medium defects in the review ([#330](https://github.com/vanducng/miu-cr/issues/330)) ([ed21ba5](https://github.com/vanducng/miu-cr/commit/ed21ba53bd938080d9fc92b77d98319a1dd0cc9a))

## [0.90.7](https://github.com/vanducng/miu-cr/compare/v0.90.6...v0.90.7) (2026-10-12)


### Bug Fixes

* **agent:** think with Grok and shorten a clean debounce ([#328](https://github.com/vanducng/miu-cr/issues/328)) ([012d8e6](https://github.com/vanducng/miu-cr/commit/012d8e61fcd5668c0638c0c3d1a02bd9e23c8bec))

## [0.90.6](https://github.com/vanducng/miu-cr/compare/v0.90.5...v0.90.6) (2026-10-12)


### Bug Fixes

* **agent:** retry a model-catalog 400 ([#326](https://github.com/vanducng/miu-cr/issues/326)) ([37d1736](https://github.com/vanducng/miu-cr/commit/37d1736392685032dc44600fda37f67a8663848e))

## [0.90.5](https://github.com/vanducng/miu-cr/compare/v0.90.4...v0.90.5) (2026-10-12)


### Bug Fixes

* **github:** approve a cleared head and shorten fix replies ([#324](https://github.com/vanducng/miu-cr/issues/324)) ([8e79569](https://github.com/vanducng/miu-cr/commit/8e79569ae347d5f95f84614bcde23676d2311b5f))

## [0.90.4](https://github.com/vanducng/miu-cr/compare/v0.90.3...v0.90.4) (2026-10-11)


### Bug Fixes

* **agent:** fit tools-less prompts under gateway send budgets ([#322](https://github.com/vanducng/miu-cr/issues/322)) ([c3f6fb2](https://github.com/vanducng/miu-cr/commit/c3f6fb2f0bdc50118fdb5492f15aa5fe918dde61))

## [0.90.3](https://github.com/vanducng/miu-cr/compare/v0.90.2...v0.90.3) (2026-10-11)


### Bug Fixes

* **github:** mention the author once and shorten review prose ([9981585](https://github.com/vanducng/miu-cr/commit/9981585ad5f13b68ea2b093da3a9927c9c8042f1))
* **github:** mention the author once and shorten review prose ([c59fd5e](https://github.com/vanducng/miu-cr/commit/c59fd5e46b8f2bc1033eafc583142c2a337da3cf))

## [0.90.2](https://github.com/vanducng/miu-cr/compare/v0.90.1...v0.90.2) (2026-10-11)


### Bug Fixes

* **github:** do not judge another reviewer's matching fingerprint ([5e4f7c2](https://github.com/vanducng/miu-cr/commit/5e4f7c2aeb88d50d7f1d53cd81c34e450c4fa481))
* **github:** ignore replies on another reviewer's finding ([1b23c43](https://github.com/vanducng/miu-cr/commit/1b23c43bd1b6dc3c9d73d3f7d7abd2583514f911))
* **github:** ignore replies on another reviewer's finding ([7b5a0d9](https://github.com/vanducng/miu-cr/commit/7b5a0d9e6c702df773d999a272fda0cab07e31fb))

## [0.90.1](https://github.com/vanducng/miu-cr/compare/v0.90.0...v0.90.1) (2026-10-11)


### Bug Fixes

* **github:** do not link a removed file in a reply ([954c3c6](https://github.com/vanducng/miu-cr/commit/954c3c6ff73d9ed4a127db7d81e61a6847f86a3b))
* **github:** keep reply wording and blob links on live files ([0da1a07](https://github.com/vanducng/miu-cr/commit/0da1a07aef2e862877162c2793a44cc6826a089e))
* **github:** keep the judge reason and test reply pickup ([30cba17](https://github.com/vanducng/miu-cr/commit/30cba178245bc94185f7b0c5d524c5b259594eb5))
* **github:** leave double-backtick paths as code ([7324527](https://github.com/vanducng/miu-cr/commit/732452718a0552b8f9673bcc9a99de1becee82e1))
* **host:** answer pull request replies on the next poll ([0fbbff2](https://github.com/vanducng/miu-cr/commit/0fbbff2b1569030b9d93a3d8c034c4c2aa308a0b))
* **host:** answer pull request replies on the next poll ([0ba9637](https://github.com/vanducng/miu-cr/commit/0ba9637e9b513dd4a9cef3d227c72c28b33f82d6))
* **host:** drop the unused reply-scan result ([cbce58b](https://github.com/vanducng/miu-cr/commit/cbce58b583cd3ce6a2f6bc7782f0124c6ffdd384))
* **host:** list thread replies on every poll ([74bb86e](https://github.com/vanducng/miu-cr/commit/74bb86eaf63ea359892e8ca5db25f626f68319c4))

## [0.90.0](https://github.com/vanducng/miu-cr/compare/v0.89.12...v0.90.0) (2026-10-10)


### Features

* **github:** answer review-thread replies and surface off-diff findings ([6b83cfd](https://github.com/vanducng/miu-cr/commit/6b83cfda7ce27aaa53cf8544305a18abc8de8306))
* **github:** answer review-thread replies and surface off-diff findings ([7f8d714](https://github.com/vanducng/miu-cr/commit/7f8d7141df352cc0829ccf1b4e850c5d04150ea2))


### Bug Fixes

* **github:** abort a publish that cannot reread the ledger ([fa9d476](https://github.com/vanducng/miu-cr/commit/fa9d476b750fc1574ec866c0b1482300e0aa0e2f))
* **github:** answer webhook reply failures and match paths exactly ([0490b4b](https://github.com/vanducng/miu-cr/commit/0490b4b79f560a4f658776409ff730f33608efb0))
* **github:** bound reply retries and align the gate with deferrals ([9b71b65](https://github.com/vanducng/miu-cr/commit/9b71b65b25913825c1d97ba9686d26694e318727))
* **github:** cool down quota failures and cover the host reply scan ([4fa82bd](https://github.com/vanducng/miu-cr/commit/4fa82bd413f5733a327533bd8bbe254d75aa072c))
* **github:** do not claim a handled reply is on the wrong thread ([64e3d69](https://github.com/vanducng/miu-cr/commit/64e3d695dd78b983c10671369f4bdc97d5d6731d))
* **github:** do not retry rate limits or close a reopened finding ([20e485d](https://github.com/vanducng/miu-cr/commit/20e485d185f93e1f1c613a78bce58b893617b361))
* **github:** honor quota reset windows and keep clipped text valid ([d78beab](https://github.com/vanducng/miu-cr/commit/d78beab46e63d7889c445e57d5313d1620043c7a))
* **github:** keep rate-limit retries and still publish a check ([022d6ad](https://github.com/vanducng/miu-cr/commit/022d6ad5f7d504ce2bfb358892ac61ad6fa76d04))
* **github:** keep reply judgment off the summary lock ([ed46514](https://github.com/vanducng/miu-cr/commit/ed46514ef0f1496ebf76ed2d68b878f33731fa73))
* **github:** keep the ledger on error notices and stop bad verdict loops ([824f17f](https://github.com/vanducng/miu-cr/commit/824f17f1b3403104d47a1bf7622c0a1f45e8c60b))
* **github:** keep the ledger trust bit when the summary is reread ([812f52a](https://github.com/vanducng/miu-cr/commit/812f52a82917a2360cccb73d1e132227bac53dbf))
* **github:** let a named reply reach an unposted finding ([86998c0](https://github.com/vanducng/miu-cr/commit/86998c08ad170aa6ff900f130b0fab19f3c75b62))
* **github:** page commit files and read both rate-limit windows ([74d2bbe](https://github.com/vanducng/miu-cr/commit/74d2bbe956158c4d0d0c22edebfed511e52d15bf))
* **github:** post one failure note and gate checks on blocking findings ([c5746b9](https://github.com/vanducng/miu-cr/commit/c5746b9620082d89d21bed41db61a9ecffefb534))
* **github:** post the webhook failure note after the job context ends ([eba3dde](https://github.com/vanducng/miu-cr/commit/eba3ddeed58fe1243422ee5b72732615686016d9))
* **github:** reload the ledger for checks and honor provider rate limits ([3fdf6e5](https://github.com/vanducng/miu-cr/commit/3fdf6e5dbcd7c65f7577a6fde4e5eecbe13cdd02))
* **github:** retry the ledger reload and gate dry runs the same way ([fd9bf41](https://github.com/vanducng/miu-cr/commit/fd9bf41ef32cc039244e7d64880ef9b288341377))
* **github:** serialize summary updates and restrict who can close findings ([ad9e3be](https://github.com/vanducng/miu-cr/commit/ad9e3be1044efe00c566cd66e5b2819d806b0071))
* **github:** stop replaying handled replies and racing the thread sync ([80054bb](https://github.com/vanducng/miu-cr/commit/80054bbddba7fe2589b2d3e3931b0bf04d52cbfa))
* **serve:** skip a busy summary update and cover reply judge requests ([90fe578](https://github.com/vanducng/miu-cr/commit/90fe57870309e5b3d342ed9209fa2297070b34b2))

## [0.89.12](https://github.com/vanducng/miu-cr/compare/v0.89.11...v0.89.12) (2026-10-09)


### Bug Fixes

* **github:** keep deferred approval on the caller's own summary ([#310](https://github.com/vanducng/miu-cr/issues/310)) ([5004d7a](https://github.com/vanducng/miu-cr/commit/5004d7a4569c121d0303fd5caafcf778344001f1))

## [0.89.11](https://github.com/vanducng/miu-cr/compare/v0.89.10...v0.89.11) (2026-10-09)


### Bug Fixes

* **github:** approve a clean review once CI succeeds ([#308](https://github.com/vanducng/miu-cr/issues/308)) ([5422a83](https://github.com/vanducng/miu-cr/commit/5422a83cee9b22c9cde7ea32e93f590ec825e5e8))

## [0.89.10](https://github.com/vanducng/miu-cr/compare/v0.89.9...v0.89.10) (2026-09-16)


### Bug Fixes

* **github:** preserve file indent on one-click suggestions ([9d8516d](https://github.com/vanducng/miu-cr/commit/9d8516d094f780ffd4070a87e3c80b86d20135b1))

## [0.89.9](https://github.com/vanducng/miu-cr/compare/v0.89.8...v0.89.9) (2026-08-24)


### Bug Fixes

* **github:** retry unexpected EOF when listing PR comments ([024ab35](https://github.com/vanducng/miu-cr/commit/024ab3597841435756f9afb01ec4a073ed1bf355)), closes [#303](https://github.com/vanducng/miu-cr/issues/303)

## [0.89.8](https://github.com/vanducng/miu-cr/compare/v0.89.7...v0.89.8) (2026-07-29)


### Bug Fixes

* **docs:** keep header search clickable ([#298](https://github.com/vanducng/miu-cr/issues/298)) ([9b5a415](https://github.com/vanducng/miu-cr/commit/9b5a41549d5af61a2f169d84cc5ae9ccdf20bf7e))

## [0.89.7](https://github.com/vanducng/miu-cr/compare/v0.89.6...v0.89.7) (2026-07-29)


### Bug Fixes

* **docs:** scope search trigger sizing ([#296](https://github.com/vanducng/miu-cr/issues/296)) ([3d50366](https://github.com/vanducng/miu-cr/commit/3d50366e18e2e06052386b7a5157ee1a3da82ad9))

## [0.89.6](https://github.com/vanducng/miu-cr/compare/v0.89.5...v0.89.6) (2026-07-29)


### Bug Fixes

* **docs:** restore shell spacing ([#294](https://github.com/vanducng/miu-cr/issues/294)) ([01b8108](https://github.com/vanducng/miu-cr/commit/01b810898a3f74599fa19dc2234e9aca80d61259))

## [0.89.5](https://github.com/vanducng/miu-cr/compare/v0.89.4...v0.89.5) (2026-07-29)


### Bug Fixes

* **docs:** center navigation shell ([#292](https://github.com/vanducng/miu-cr/issues/292)) ([6a439e6](https://github.com/vanducng/miu-cr/commit/6a439e68271931a60c6a2ec98f0625833126a32a))

## [0.89.4](https://github.com/vanducng/miu-cr/compare/v0.89.3...v0.89.4) (2026-07-29)


### Bug Fixes

* **docs:** restore Starlight layout ([#290](https://github.com/vanducng/miu-cr/issues/290)) ([63c10c9](https://github.com/vanducng/miu-cr/commit/63c10c96549f248edec6bce200f7ae213eb37050))

## [0.89.3](https://github.com/vanducng/miu-cr/compare/v0.89.2...v0.89.3) (2026-07-21)


### Bug Fixes

* **github:** gate approvals on PR readiness ([#288](https://github.com/vanducng/miu-cr/issues/288)) ([a2d2fa7](https://github.com/vanducng/miu-cr/commit/a2d2fa72ecd9d73784a8bdc4cdd1910e4447bfec))

## [0.89.2](https://github.com/vanducng/miu-cr/compare/v0.89.1...v0.89.2) (2026-07-20)


### Bug Fixes

* review deleted files before approval ([c257b0a](https://github.com/vanducng/miu-cr/commit/c257b0ac42ae78f00a8fa399415d22f9ca369506))

## [0.89.1](https://github.com/vanducng/miu-cr/compare/v0.89.0...v0.89.1) (2026-07-19)


### Bug Fixes

* **github:** approved resolved reviews at published head ([#284](https://github.com/vanducng/miu-cr/issues/284)) ([c757055](https://github.com/vanducng/miu-cr/commit/c757055ddec10e0852b7b8157c0fa70bacc2e5e6))

## [0.89.0](https://github.com/vanducng/miu-cr/compare/v0.88.0...v0.89.0) (2026-07-16)


### Features

* **engine:** inline whole small files and caller sites to cut review turns ([#282](https://github.com/vanducng/miu-cr/issues/282)) ([0234b96](https://github.com/vanducng/miu-cr/commit/0234b96aa6029fdda5cb4c84c2f5f5f11e28eafb))

## [0.88.0](https://github.com/vanducng/miu-cr/compare/v0.87.0...v0.88.0) (2026-07-16)


### Features

* **engine:** prefetch referenced definitions via a per-review symbol index ([#278](https://github.com/vanducng/miu-cr/issues/278)) ([d62d603](https://github.com/vanducng/miu-cr/commit/d62d60338fb32efc09ca6785acdd106caf8fe405))

## [0.87.0](https://github.com/vanducng/miu-cr/compare/v0.86.0...v0.87.0) (2026-07-16)


### Features

* **host:** per-repo anchor_recovery override in host YAML ([#279](https://github.com/vanducng/miu-cr/issues/279)) ([54cd7f7](https://github.com/vanducng/miu-cr/commit/54cd7f75caca5cd2e9481bf47ecadcd811dd8bbc))

## [0.86.0](https://github.com/vanducng/miu-cr/compare/v0.85.3...v0.86.0) (2026-07-16)


### Features

* **review:** recover lost findings and cut wasted review turns ([#276](https://github.com/vanducng/miu-cr/issues/276)) ([a271090](https://github.com/vanducng/miu-cr/commit/a271090605e13f14c79804f0907579fe7431a4b2))
* **rules:** add precision suppressions to default rule docs ([#275](https://github.com/vanducng/miu-cr/issues/275)) ([4c6f516](https://github.com/vanducng/miu-cr/commit/4c6f516af4e181adedb05128ca845942780dfc27))

## [0.85.3](https://github.com/vanducng/miu-cr/compare/v0.85.2...v0.85.3) (2026-07-12)


### Bug Fixes

* **github:** surfaced queued review status ([#273](https://github.com/vanducng/miu-cr/issues/273)) ([b9ce173](https://github.com/vanducng/miu-cr/commit/b9ce173b7d212227e4c4f979cfc25c5e3fae5bcc))

## [0.85.2](https://github.com/vanducng/miu-cr/compare/v0.85.1...v0.85.2) (2026-07-04)


### Bug Fixes

* **github:** publish reviews from captured diffs ([#271](https://github.com/vanducng/miu-cr/issues/271)) ([5614a1e](https://github.com/vanducng/miu-cr/commit/5614a1e9c14fd080971b5f24a089e2ba6d63c374))

## [0.85.1](https://github.com/vanducng/miu-cr/compare/v0.85.0...v0.85.1) (2026-07-04)


### Bug Fixes

* **github:** keep completed summary visible during re-review ([bba5742](https://github.com/vanducng/miu-cr/commit/bba574277ff308a04e78bca5fc562f6b5ec3d1b6))

## [0.85.0](https://github.com/vanducng/miu-cr/compare/v0.84.1...v0.85.0) (2026-07-03)


### Features

* **github:** added PR review acknowledgement ([#266](https://github.com/vanducng/miu-cr/issues/266)) ([146882a](https://github.com/vanducng/miu-cr/commit/146882ac70abc60a97adff5ef39682a02d150a2d))

## [0.84.1](https://github.com/vanducng/miu-cr/compare/v0.84.0...v0.84.1) (2026-07-03)


### Bug Fixes

* **review:** lead walkthrough with substance; flag tests that miss the changed path ([#264](https://github.com/vanducng/miu-cr/issues/264)) ([bed460d](https://github.com/vanducng/miu-cr/commit/bed460da865ca3bf0dd017a4cff256bf976b9c4b))

## [0.84.0](https://github.com/vanducng/miu-cr/compare/v0.83.0...v0.84.0) (2026-07-03)


### Features

* **host:** approve on resolution when the ledger clears ([#262](https://github.com/vanducng/miu-cr/issues/262)) ([fd5855c](https://github.com/vanducng/miu-cr/commit/fd5855cef269de9976d9ff7cf235e20c0aa2c31d))

## [0.83.0](https://github.com/vanducng/miu-cr/compare/v0.82.6...v0.83.0) (2026-07-03)


### Features

* **host:** add review debounce to coalesce rapid PR pushes ([#260](https://github.com/vanducng/miu-cr/issues/260)) ([49b8c40](https://github.com/vanducng/miu-cr/commit/49b8c4070fd07caa9b98d40586c91c390b711b22))

## [0.82.6](https://github.com/vanducng/miu-cr/compare/v0.82.5...v0.82.6) (2026-07-03)


### Bug Fixes

* **review:** raise default review timeout to 30m (stalled 8m) ([#258](https://github.com/vanducng/miu-cr/issues/258)) ([c5c4c8d](https://github.com/vanducng/miu-cr/commit/c5c4c8deb6f30f57cd0a9a52db8eaa90eb0f2266))

## [0.82.5](https://github.com/vanducng/miu-cr/compare/v0.82.4...v0.82.5) (2026-07-03)


### Bug Fixes

* **agent:** tick waiting progress during long provider calls ([#256](https://github.com/vanducng/miu-cr/issues/256)) ([268ea10](https://github.com/vanducng/miu-cr/commit/268ea10e423b9b405ce1aa21f470789b215d9a8e))

## [0.82.4](https://github.com/vanducng/miu-cr/compare/v0.82.3...v0.82.4) (2026-07-02)


### Bug Fixes

* **store,agent:** lock WAL sidecars; report real turn ceiling on finalize ([#254](https://github.com/vanducng/miu-cr/issues/254)) ([b08d7c5](https://github.com/vanducng/miu-cr/commit/b08d7c5b6c880a00e35363f1b2b51e03f6a8f9e6))

## [0.82.3](https://github.com/vanducng/miu-cr/compare/v0.82.2...v0.82.3) (2026-07-02)


### Bug Fixes

* **oauth:** don't wrap a nil error when the cached record vanishes ([#252](https://github.com/vanducng/miu-cr/issues/252)) ([d6d5043](https://github.com/vanducng/miu-cr/commit/d6d504377a6cb078638462a347751e040a6e3f2b))

## [0.82.2](https://github.com/vanducng/miu-cr/compare/v0.82.1...v0.82.2) (2026-07-02)


### Bug Fixes

* **agent:** give forced finalization bounded JSON-repair rounds ([#250](https://github.com/vanducng/miu-cr/issues/250)) ([0ae84ce](https://github.com/vanducng/miu-cr/commit/0ae84ce0f203cb90c667bbcf4628a5b7e32f1873))

## [0.82.1](https://github.com/vanducng/miu-cr/compare/v0.82.0...v0.82.1) (2026-07-02)


### Bug Fixes

* **engine:** structure finding rationales into scannable lines ([#247](https://github.com/vanducng/miu-cr/issues/247)) ([59a63d5](https://github.com/vanducng/miu-cr/commit/59a63d546c08e6fc95fbe66a332964d8c333cd89))

## [0.82.0](https://github.com/vanducng/miu-cr/compare/v0.81.0...v0.82.0) (2026-07-02)


### Features

* **github:** preserve inline code spans in finding rationales ([#245](https://github.com/vanducng/miu-cr/issues/245)) ([2482b00](https://github.com/vanducng/miu-cr/commit/2482b003b1b31556adec1c9d84040bd2649ffca7))

## [0.81.0](https://github.com/vanducng/miu-cr/compare/v0.80.2...v0.81.0) (2026-07-01)


### Features

* **host:** make review thinking level configurable (per-repo) ([#243](https://github.com/vanducng/miu-cr/issues/243)) ([a6b18f1](https://github.com/vanducng/miu-cr/commit/a6b18f1b0acc75ec400244065b8f2f591d2c1cbc))

## [0.80.2](https://github.com/vanducng/miu-cr/compare/v0.80.1...v0.80.2) (2026-06-30)


### Bug Fixes

* **serve:** don't post an error summary when a review is canceled ([#241](https://github.com/vanducng/miu-cr/issues/241)) ([038f440](https://github.com/vanducng/miu-cr/commit/038f4400111f3056fa413ab55767d4fa03a8c0aa))

## [0.80.1](https://github.com/vanducng/miu-cr/compare/v0.80.0...v0.80.1) (2026-06-30)


### Bug Fixes

* **host:** carry code_summary through mergeHostReview ([#239](https://github.com/vanducng/miu-cr/issues/239)) ([316eb1a](https://github.com/vanducng/miu-cr/commit/316eb1a24860b1a3e8bb0d690aabcdb31c692390))

## [0.80.0](https://github.com/vanducng/miu-cr/compare/v0.79.0...v0.80.0) (2026-06-30)


### Features

* **review:** code_summary config — walkthrough on, file-change table off by default ([#237](https://github.com/vanducng/miu-cr/issues/237)) ([5526170](https://github.com/vanducng/miu-cr/commit/55261704a076bc7e9875ff83923177a140018250))

## [0.79.0](https://github.com/vanducng/miu-cr/compare/v0.78.0...v0.79.0) (2026-06-30)


### Features

* **github:** format review error notices ([#235](https://github.com/vanducng/miu-cr/issues/235)) ([84739d2](https://github.com/vanducng/miu-cr/commit/84739d205158375212ee07b27e1d39332c878b6c))

## [0.78.0](https://github.com/vanducng/miu-cr/compare/v0.77.0...v0.78.0) (2026-06-30)


### Features

* **github:** added review passed encouragement notes ([9e14a25](https://github.com/vanducng/miu-cr/commit/9e14a25e9050ebc6919555052a150e3c7e075ceb))

## [0.77.0](https://github.com/vanducng/miu-cr/compare/v0.76.0...v0.77.0) (2026-06-29)


### Features

* **cli:** show turn_reasons in trace, render answer last ([#230](https://github.com/vanducng/miu-cr/issues/230)) ([f991c7a](https://github.com/vanducng/miu-cr/commit/f991c7a23d19ce0e8a9f32dc02df6eb31c427a00))

## [0.76.0](https://github.com/vanducng/miu-cr/compare/v0.75.0...v0.76.0) (2026-06-29)


### Features

* **serve:** emit superseded/closed cancels as review-lifecycle suppressed ([#228](https://github.com/vanducng/miu-cr/issues/228)) ([da15e28](https://github.com/vanducng/miu-cr/commit/da15e2850485024b7dd3802ccf12e4ef79261fa1))

## [0.75.0](https://github.com/vanducng/miu-cr/compare/v0.74.0...v0.75.0) (2026-06-29)


### Features

* **serve:** structured review-lifecycle events at Info ([#226](https://github.com/vanducng/miu-cr/issues/226)) ([1906be1](https://github.com/vanducng/miu-cr/commit/1906be1f7ec0bd2382a4b4cc57d024162efd5565))

## [0.74.0](https://github.com/vanducng/miu-cr/compare/v0.73.1...v0.74.0) (2026-06-29)


### Features

* **engine:** capture per-turn reasoning on the review trace ([#223](https://github.com/vanducng/miu-cr/issues/223)) ([10e4393](https://github.com/vanducng/miu-cr/commit/10e439368cab724e81070f792fed6e45f4a17c6d))
* **rules:** CI-coverage-gap + wait/poll-loop review checks ([#224](https://github.com/vanducng/miu-cr/issues/224)) ([593ec82](https://github.com/vanducng/miu-cr/commit/593ec829f83344f5af5132e979e5af9b86cbbb11))

## [0.73.1](https://github.com/vanducng/miu-cr/compare/v0.73.0...v0.73.1) (2026-06-29)


### Bug Fixes

* **config:** bound credential redaction to token chars ([#221](https://github.com/vanducng/miu-cr/issues/221)) ([b7f4afb](https://github.com/vanducng/miu-cr/commit/b7f4afb208f9523499a29855a389ff69f3018434))

## [0.73.0](https://github.com/vanducng/miu-cr/compare/v0.72.1...v0.73.0) (2026-06-29)


### Features

* **review:** exposed tool turns and trace results ([#219](https://github.com/vanducng/miu-cr/issues/219)) ([1270772](https://github.com/vanducng/miu-cr/commit/12707723e73a3062cb9f8afd8168039c15d25760))

## [0.72.1](https://github.com/vanducng/miu-cr/compare/v0.72.0...v0.72.1) (2026-06-29)


### Bug Fixes

* **host:** supersede stale PR head reviews ([e49027b](https://github.com/vanducng/miu-cr/commit/e49027bd32c4e5e7bff4eebc098ab09e46fc20c1))

## [0.72.0](https://github.com/vanducng/miu-cr/compare/v0.71.2...v0.72.0) (2026-06-29)


### Features

* **review:** minimal format approves clean PRs silently, drops footer ([#215](https://github.com/vanducng/miu-cr/issues/215)) ([735ce75](https://github.com/vanducng/miu-cr/commit/735ce75ad1daf7cf7d6b895a07dcb4c3be89f092))

## [0.71.2](https://github.com/vanducng/miu-cr/compare/v0.71.1...v0.71.2) (2026-06-29)


### Bug Fixes

* **host:** cancel reviews when PRs close ([ca26eb7](https://github.com/vanducng/miu-cr/commit/ca26eb75ec5bbb78ac1da481614b16c363f464ad))

## [0.71.1](https://github.com/vanducng/miu-cr/compare/v0.71.0...v0.71.1) (2026-06-29)


### Bug Fixes

* **host:** keep timeout retries durable ([#211](https://github.com/vanducng/miu-cr/issues/211)) ([d53f203](https://github.com/vanducng/miu-cr/commit/d53f2031f625b2335c5b6c28b97b64accc5ca0f5))

## [0.71.0](https://github.com/vanducng/miu-cr/compare/v0.70.0...v0.71.0) (2026-06-29)


### Features

* **review:** clarified symbol context tool guidance ([#208](https://github.com/vanducng/miu-cr/issues/208)) ([cfcf300](https://github.com/vanducng/miu-cr/commit/cfcf3003578851201ac20b3be62c13f474aaeafd))
* **summary:** link the 💬 conversation marker to its thread ([#209](https://github.com/vanducng/miu-cr/issues/209)) ([3da9d3e](https://github.com/vanducng/miu-cr/commit/3da9d3ece552147d0c81fbe5b8cdcbff14007821))

## [0.70.0](https://github.com/vanducng/miu-cr/compare/v0.69.0...v0.70.0) (2026-06-28)


### Features

* **review:** add symbol context tool ([#205](https://github.com/vanducng/miu-cr/issues/205)) ([7cfa2db](https://github.com/vanducng/miu-cr/commit/7cfa2dbc98623ab543b020393fab303904c42e0f))

## [0.69.0](https://github.com/vanducng/miu-cr/compare/v0.68.0...v0.69.0) (2026-06-28)


### Features

* **summary:** clearer conversation-resolved row in the ledger ([#204](https://github.com/vanducng/miu-cr/issues/204)) ([f1e07e8](https://github.com/vanducng/miu-cr/commit/f1e07e860da4f317f43a9ecc0c14f3ce4390a43d))

## [0.68.0](https://github.com/vanducng/miu-cr/compare/v0.67.0...v0.68.0) (2026-06-28)


### Features

* **trace:** resolve owner/repo#number to a PR's latest review ([#202](https://github.com/vanducng/miu-cr/issues/202)) ([a2e3b5b](https://github.com/vanducng/miu-cr/commit/a2e3b5b871852ce4456c3d06f457cf60191e69b3))

## [0.67.0](https://github.com/vanducng/miu-cr/compare/v0.66.0...v0.67.0) (2026-06-28)


### Features

* **host:** identifiable review logs — short head_sha, pr_title, correlated trace ([#200](https://github.com/vanducng/miu-cr/issues/200)) ([aad6bed](https://github.com/vanducng/miu-cr/commit/aad6bedaa9f100960947bf5901e5d08c67734c42))

## [0.66.0](https://github.com/vanducng/miu-cr/compare/v0.65.0...v0.66.0) (2026-06-28)


### Features

* **review:** injection-safe XML prompt format (default) + reasoning capture ([#197](https://github.com/vanducng/miu-cr/issues/197)) ([65e8df7](https://github.com/vanducng/miu-cr/commit/65e8df74b3b752c1ae7f5306dd0e1fa3e7d7633e))

## [0.65.0](https://github.com/vanducng/miu-cr/compare/v0.64.0...v0.65.0) (2026-06-28)


### Features

* **host:** synced resolved review conversations ([#195](https://github.com/vanducng/miu-cr/issues/195)) ([0edff53](https://github.com/vanducng/miu-cr/commit/0edff5312810e57f257fac7c8a899623f6b2f85c))

## [0.64.0](https://github.com/vanducng/miu-cr/compare/v0.63.0...v0.64.0) (2026-06-28)


### Features

* **logs:** improve trace payload readability ([e4a5dbf](https://github.com/vanducng/miu-cr/commit/e4a5dbfea528053dcbf033a9571c108e7a1bf88a))

## [0.63.0](https://github.com/vanducng/miu-cr/compare/v0.62.0...v0.63.0) (2026-06-28)


### Features

* **quota:** meter cache + patch-repair tokens, expose cache-hit ratio ([#190](https://github.com/vanducng/miu-cr/issues/190)) ([45c8221](https://github.com/vanducng/miu-cr/commit/45c8221c43bc76cc52801b0e5111563ae0a1badd))

## [0.62.0](https://github.com/vanducng/miu-cr/compare/v0.61.4...v0.62.0) (2026-06-28)


### Features

* **quota:** per-provider usage quota config ([#186](https://github.com/vanducng/miu-cr/issues/186)) ([1261997](https://github.com/vanducng/miu-cr/commit/1261997320ef1ebbe2ecc80856cd6ca3f7c7881d))

## [0.61.4](https://github.com/vanducng/miu-cr/compare/v0.61.3...v0.61.4) (2026-06-28)


### Bug Fixes

* **review:** combine all-clear result into one badge ([#187](https://github.com/vanducng/miu-cr/issues/187)) ([2c55530](https://github.com/vanducng/miu-cr/commit/2c555305a91e7ad28b239dee8a4a76d9cbc960b8))

## [0.61.3](https://github.com/vanducng/miu-cr/compare/v0.61.2...v0.61.3) (2026-06-28)


### Bug Fixes

* **host:** heartbeat running review leases ([#184](https://github.com/vanducng/miu-cr/issues/184)) ([ad743be](https://github.com/vanducng/miu-cr/commit/ad743be3e520551ed2101845083e41ea312a8eae))

## [0.61.2](https://github.com/vanducng/miu-cr/compare/v0.61.1...v0.61.2) (2026-06-28)


### Bug Fixes

* **review:** improve summary footer and filter logs ([4c68046](https://github.com/vanducng/miu-cr/commit/4c680467c30b7e880e4af7b148c6bc085d66499e))

## [0.61.1](https://github.com/vanducng/miu-cr/compare/v0.61.0...v0.61.1) (2026-06-28)


### Bug Fixes

* **host:** keep publish options out of review hashes ([#178](https://github.com/vanducng/miu-cr/issues/178)) ([fba9e0b](https://github.com/vanducng/miu-cr/commit/fba9e0b6055c37ccfe1c32e027ff35f2ccc86f79))

## [0.61.0](https://github.com/vanducng/miu-cr/compare/v0.60.0...v0.61.0) (2026-06-28)


### Features

* **review:** tag off-diff findings + richer all-clear result ([#176](https://github.com/vanducng/miu-cr/issues/176)) ([15c395a](https://github.com/vanducng/miu-cr/commit/15c395a9d8c5345ca9ca4a3b4805653c159816df))

## [0.60.0](https://github.com/vanducng/miu-cr/compare/v0.59.0...v0.60.0) (2026-06-28)


### Features

* **review:** add approval policy thresholds ([#175](https://github.com/vanducng/miu-cr/issues/175)) ([896b4fa](https://github.com/vanducng/miu-cr/commit/896b4fa6a3069e9cf3da660797676556cd487ba9))

## [0.59.0](https://github.com/vanducng/miu-cr/compare/v0.58.1...v0.59.0) (2026-06-28)


### Features

* **review:** add full/minimal output format presets ([#173](https://github.com/vanducng/miu-cr/issues/173)) ([fc92bf5](https://github.com/vanducng/miu-cr/commit/fc92bf50033e3f891c24b0a220aa271cec1427ff))

## [0.58.1](https://github.com/vanducng/miu-cr/compare/v0.58.0...v0.58.1) (2026-06-28)


### Bug Fixes

* **github:** respect resolved review threads in summary ([#170](https://github.com/vanducng/miu-cr/issues/170)) ([a741d42](https://github.com/vanducng/miu-cr/commit/a741d42877976c328da4702b69e6a2b8549948d5))

## [0.58.0](https://github.com/vanducng/miu-cr/compare/v0.57.0...v0.58.0) (2026-06-28)


### Features

* **host:** add pull request filter rules ([c3aa767](https://github.com/vanducng/miu-cr/commit/c3aa767389d2f58ff98abfdb58840c9ef9e2a3dc))

## [0.57.0](https://github.com/vanducng/miu-cr/compare/v0.56.3...v0.57.0) (2026-06-27)


### Features

* **review:** added configurable subagent fanout ([#167](https://github.com/vanducng/miu-cr/issues/167)) ([584807b](https://github.com/vanducng/miu-cr/commit/584807bc4cf0d9c802b07636750bb243e18cad82))

## [0.56.3](https://github.com/vanducng/miu-cr/compare/v0.56.2...v0.56.3) (2026-06-27)


### Bug Fixes

* **host:** cancel queued jobs and close sessions for closed PRs ([#165](https://github.com/vanducng/miu-cr/issues/165)) ([357becf](https://github.com/vanducng/miu-cr/commit/357becfe543870ea023f4df66b71c8457043737b)), closes [#157](https://github.com/vanducng/miu-cr/issues/157)

## [0.56.2](https://github.com/vanducng/miu-cr/compare/v0.56.1...v0.56.2) (2026-06-27)


### Bug Fixes

* **agent:** prefer profile credentials for gateway providers ([#162](https://github.com/vanducng/miu-cr/issues/162)) ([7f7196b](https://github.com/vanducng/miu-cr/commit/7f7196b564091581027c19ea5bb4bd8249886972))

## [0.56.1](https://github.com/vanducng/miu-cr/compare/v0.56.0...v0.56.1) (2026-06-27)


### Performance Improvements

* **review:** skip posted same-head reruns ([#161](https://github.com/vanducng/miu-cr/issues/161)) ([ff46f86](https://github.com/vanducng/miu-cr/commit/ff46f868da46b4d64fae7195f48b443aa0c1d2d9))

## [0.56.0](https://github.com/vanducng/miu-cr/compare/v0.55.0...v0.56.0) (2026-06-27)


### Features

* **host:** hot reload review config ([6048013](https://github.com/vanducng/miu-cr/commit/6048013d7190447e6afc02de3db5064ece5e923d))

## [0.55.0](https://github.com/vanducng/miu-cr/compare/v0.54.0...v0.55.0) (2026-06-27)


### Features

* **review:** expose trace telemetry in stats ([#158](https://github.com/vanducng/miu-cr/issues/158)) ([04ed989](https://github.com/vanducng/miu-cr/commit/04ed989d329195df3dc580712e20e18a03bb01e7))

## [0.54.0](https://github.com/vanducng/miu-cr/compare/v0.53.0...v0.54.0) (2026-06-27)


### Features

* **review:** post a PR comment when a --post review fails ([#154](https://github.com/vanducng/miu-cr/issues/154)) ([a6e9fb8](https://github.com/vanducng/miu-cr/commit/a6e9fb8de5e1850eee713b36ff1b6c59909c7aae))

## [0.53.0](https://github.com/vanducng/miu-cr/compare/v0.52.1...v0.53.0) (2026-06-27)


### Features

* serve install.sh from cr.miu.sh ([#149](https://github.com/vanducng/miu-cr/issues/149)) ([f7c15b8](https://github.com/vanducng/miu-cr/commit/f7c15b84fd8fb00047ccc02a42d8fda5e092d442))

## [0.52.1](https://github.com/vanducng/miu-cr/compare/v0.52.0...v0.52.1) (2026-06-27)


### Bug Fixes

* compile on windows (syscall.O_NOFOLLOW is unix-only) ([#148](https://github.com/vanducng/miu-cr/issues/148)) ([6d4a32f](https://github.com/vanducng/miu-cr/commit/6d4a32f7393fd05c724f5f8d9e81e9f601a6c5ae))

## [0.52.0](https://github.com/vanducng/miu-cr/compare/v0.51.0...v0.52.0) (2026-06-27)


### Features

* **host:** added review host poller ([#137](https://github.com/vanducng/miu-cr/issues/137)) ([1f2278b](https://github.com/vanducng/miu-cr/commit/1f2278bee99cf787a18cd3e47cfaeb4736ed49ed))

## [0.51.0](https://github.com/vanducng/miu-cr/compare/v0.50.0...v0.51.0) (2026-06-27)


### Features

* add reviewer evaluation harness ([7695357](https://github.com/vanducng/miu-cr/commit/7695357de504664910c1496ffa0ab6e60629c761))

## [0.50.0](https://github.com/vanducng/miu-cr/compare/v0.49.0...v0.50.0) (2026-06-27)


### Features

* review at temperature 0 by default, configurable via [review].temperature ([#143](https://github.com/vanducng/miu-cr/issues/143)) ([ce32902](https://github.com/vanducng/miu-cr/commit/ce32902599c8025c514f60a6095edfc90867c8b8))

## [0.49.0](https://github.com/vanducng/miu-cr/compare/v0.48.1...v0.49.0) (2026-06-27)


### Features

* link ledger Location to the inline review thread + simplify Resolved table ([#141](https://github.com/vanducng/miu-cr/issues/141)) ([c987611](https://github.com/vanducng/miu-cr/commit/c9876113540e7390248956d05e240ba952235572))

## [0.48.1](https://github.com/vanducng/miu-cr/compare/v0.48.0...v0.48.1) (2026-06-27)


### Bug Fixes

* render walkthrough code spans + drop redundant open count ([#138](https://github.com/vanducng/miu-cr/issues/138)) ([1985ba3](https://github.com/vanducng/miu-cr/commit/1985ba373897944e84fea4357ed3b27feb3a8562))

## [0.48.0](https://github.com/vanducng/miu-cr/compare/v0.47.1...v0.48.0) (2026-06-26)


### Features

* **review:** sharpen cross-call concurrency review ([0ca8991](https://github.com/vanducng/miu-cr/commit/0ca8991ff898524b9b90b7566b07989d0a13f72b))

## [0.47.1](https://github.com/vanducng/miu-cr/compare/v0.47.0...v0.47.1) (2026-06-26)


### Bug Fixes

* **review:** define priority severity rubric ([#133](https://github.com/vanducng/miu-cr/issues/133)) ([63e168e](https://github.com/vanducng/miu-cr/commit/63e168e10a58878e8db3a0bea0e5ef4a869c7377))

## [0.47.0](https://github.com/vanducng/miu-cr/compare/v0.46.0...v0.47.0) (2026-06-26)


### Features

* refine PR summary ledger layout for scannability ([#131](https://github.com/vanducng/miu-cr/issues/131)) ([78cda62](https://github.com/vanducng/miu-cr/commit/78cda62038131c9e397ffbb84c994c268da29a2f))

## [0.46.0](https://github.com/vanducng/miu-cr/compare/v0.45.0...v0.46.0) (2026-06-26)


### Features

* **config:** added provider auth commands ([#129](https://github.com/vanducng/miu-cr/issues/129)) ([11865d1](https://github.com/vanducng/miu-cr/commit/11865d1c8fc095e85c6e20df672854fe5ed4cf35))

## [0.45.0](https://github.com/vanducng/miu-cr/compare/v0.44.0...v0.45.0) (2026-06-26)


### Features

* track finding lifecycle in the PR summary ledger ([#127](https://github.com/vanducng/miu-cr/issues/127)) ([46edf82](https://github.com/vanducng/miu-cr/commit/46edf82c78501b4da18a81409297af8dd370b371))

## [0.44.0](https://github.com/vanducng/miu-cr/compare/v0.43.0...v0.44.0) (2026-06-26)


### Features

* auto-select deep context hops ([#125](https://github.com/vanducng/miu-cr/issues/125)) ([e2695e0](https://github.com/vanducng/miu-cr/commit/e2695e092d591947972561dfeb4d38f1bf08fc3e))

## [0.43.0](https://github.com/vanducng/miu-cr/compare/v0.42.0...v0.43.0) (2026-06-26)


### Features

* add deep context hops ([#123](https://github.com/vanducng/miu-cr/issues/123)) ([aec8b71](https://github.com/vanducng/miu-cr/commit/aec8b71db709ceb0b2ac642d6b622ca6e886f18a))

## [0.42.0](https://github.com/vanducng/miu-cr/compare/v0.41.0...v0.42.0) (2026-06-26)


### Features

* **review:** append miucr version to the summary footer ([#118](https://github.com/vanducng/miu-cr/issues/118)) ([791130f](https://github.com/vanducng/miu-cr/commit/791130f7bea23740229dca92379e0b0fd5d2168c))

## [0.41.0](https://github.com/vanducng/miu-cr/compare/v0.40.0...v0.41.0) (2026-06-26)


### Features

* **review:** summary UX — What-changed section, inline-findings CTA, graceful walkthrough cap ([#116](https://github.com/vanducng/miu-cr/issues/116)) ([66084d8](https://github.com/vanducng/miu-cr/commit/66084d8b9b1745227486763a1f30337ca8a222ed))

## [0.40.0](https://github.com/vanducng/miu-cr/compare/v0.39.0...v0.40.0) (2026-06-25)


### Features

* **review:** redesign PR summary cover per reviewer feedback ([#112](https://github.com/vanducng/miu-cr/issues/112)) ([8deaca3](https://github.com/vanducng/miu-cr/commit/8deaca3def90b6708972297c866900b65c657a9e))

## [0.39.0](https://github.com/vanducng/miu-cr/compare/v0.38.1...v0.39.0) (2026-06-25)


### Features

* **review:** summary-first ordering, repo-linked footer, transient retry, stricter grounded suggestions ([340ee76](https://github.com/vanducng/miu-cr/commit/340ee761a42226517e6970f28e8366e3485adce0))

## [0.38.1](https://github.com/vanducng/miu-cr/compare/v0.38.0...v0.38.1) (2026-06-25)


### Bug Fixes

* **docs:** quote frontmatter descriptions containing colons so Astro parses them ([bf04bd0](https://github.com/vanducng/miu-cr/commit/bf04bd092f64c4f775eea296e393acb3dba59f80))

## [0.38.0](https://github.com/vanducng/miu-cr/compare/v0.37.0...v0.38.0) (2026-06-25)


### Features

* **review:** --patch-repair second pass + model-controlled grounded suggestions ([20465e2](https://github.com/vanducng/miu-cr/commit/20465e2c13e6f3928202d71d9e34b27c1a095768))

## [0.37.0](https://github.com/vanducng/miu-cr/compare/v0.36.0...v0.37.0) (2026-06-25)


### Features

* **review:** readable summary cover (commit subject, sorted files, explained metrics, drop review_id) ([7c09990](https://github.com/vanducng/miu-cr/commit/7c09990db8087f2b604247efc953b1f85617c32e))

## [0.36.0](https://github.com/vanducng/miu-cr/compare/v0.35.0...v0.36.0) (2026-06-25)


### Features

* **review:** combine agent-handoff + review-internals; cleaner no-issues badge ([5b4c16b](https://github.com/vanducng/miu-cr/commit/5b4c16bc5bc5cfb32320eb2ab3a763b1353dbd05))

## [0.35.0](https://github.com/vanducng/miu-cr/compare/v0.34.0...v0.35.0) (2026-06-25)


### Features

* **review:** upsert one summary issue-comment (greptile-style), demote metadata to collapsed details ([453d665](https://github.com/vanducng/miu-cr/commit/453d665a26bc34fbb994f6270aca22ee918c2afc))

## [0.34.0](https://github.com/vanducng/miu-cr/compare/v0.33.1...v0.34.0) (2026-06-25)


### Features

* **review:** conversational /miucr review (instruction + PR conversation context + comment trigger) ([b7bbf5c](https://github.com/vanducng/miu-cr/commit/b7bbf5cd805e1b74b355aeb3daa478c981f2ab33))

## [0.33.1](https://github.com/vanducng/miu-cr/compare/v0.33.0...v0.33.1) (2026-06-25)


### Bug Fixes

* **agent:** scoped grep tool to one file ([#92](https://github.com/vanducng/miu-cr/issues/92)) ([b2df14b](https://github.com/vanducng/miu-cr/commit/b2df14b69d500525f4e75195f77e7e3fd732e3ae))

## [0.33.0](https://github.com/vanducng/miu-cr/compare/v0.32.0...v0.33.0) (2026-06-25)


### Features

* **config:** config set + config edit (merge, no overwrite; secrets stay in env) ([7181057](https://github.com/vanducng/miu-cr/commit/71810577bc2fe1989c81a41a2ef62b886ddf8aac))

## [0.32.0](https://github.com/vanducng/miu-cr/compare/v0.31.0...v0.32.0) (2026-06-25)


### Features

* **cli:** timestamp progress log lines ([3e809b5](https://github.com/vanducng/miu-cr/commit/3e809b51ef44b20490e407c024242a6258fb042c))

## [0.31.0](https://github.com/vanducng/miu-cr/compare/v0.30.0...v0.31.0) (2026-06-25)


### Features

* **review,docs:** anti-slop review prose, short commit links, de-slopped README ([2ff20b9](https://github.com/vanducng/miu-cr/commit/2ff20b943d6c0f97ea04b81ccdf67a92bee43b98))

## [0.30.0](https://github.com/vanducng/miu-cr/compare/v0.29.0...v0.30.0) (2026-06-25)


### Features

* **config,auth:** config show + whoami/logout + richer [review] config + forceful patch prompt ([232d959](https://github.com/vanducng/miu-cr/commit/232d959ee286c2fe0cb09e1692776e866a1c1fd8))
* **review:** Px-colored count badges, visible metadata line, auto-merge release PRs ([47be536](https://github.com/vanducng/miu-cr/commit/47be536558b1569d5ab844733a1ad991c13eaa2c))
* **rules:** project review rules encoding miu-cr conventions ([25b3a64](https://github.com/vanducng/miu-cr/commit/25b3a64f6824a04f5d39fcd4bf8d0ff09d23c301))

## [0.29.0](https://github.com/vanducng/miu-cr/compare/v0.28.1...v0.29.0) (2026-06-25)


### Features

* **review:** shields.io badges + a smaller Code Review header ([106a7ea](https://github.com/vanducng/miu-cr/commit/106a7ea7086528fff8d926f8cb636b45bca87919))

## [0.28.1](https://github.com/vanducng/miu-cr/compare/v0.28.0...v0.28.1) (2026-06-25)


### Bug Fixes

* **action:** retry + soft-pass the review on a retryable provider error ([6266317](https://github.com/vanducng/miu-cr/commit/6266317179c08f07001a1385d759d7e3b903f859))

## [0.28.0](https://github.com/vanducng/miu-cr/compare/v0.27.0...v0.28.0) (2026-06-25)


### Features

* **review:** codex/greptile-style review presentation ([2ca5fdc](https://github.com/vanducng/miu-cr/commit/2ca5fdcf6df838b0d60a3870d50e73eafbca1d8b))

## [0.27.0](https://github.com/vanducng/miu-cr/compare/v0.26.0...v0.27.0) (2026-06-25)


### Features

* **trace:** full review-trace capture + miucr trace + --trace ([6b3d1cb](https://github.com/vanducng/miu-cr/commit/6b3d1cb095d3f59cf1a0ffd93b45e7d67ec8375a))

## [0.26.0](https://github.com/vanducng/miu-cr/compare/v0.25.0...v0.26.0) (2026-06-24)


### Features

* **review:** suggestions for wrap/guard fixes + convention cross-referencing ([57954da](https://github.com/vanducng/miu-cr/commit/57954da7af425dde565cdb6e1ad0aeda192b4f54))

## [0.25.0](https://github.com/vanducng/miu-cr/compare/v0.24.0...v0.25.0) (2026-06-24)


### Features

* **action:** emit one-click suggestions by default (--suggest) ([c9b9357](https://github.com/vanducng/miu-cr/commit/c9b9357c7226f1abd716181f23eedebc531892e0))

## [0.24.0](https://github.com/vanducng/miu-cr/compare/v0.23.1...v0.24.0) (2026-06-24)


### Features

* **errors:** typed, actionable, retryable error taxonomy on the day-1 failure paths ([ff16663](https://github.com/vanducng/miu-cr/commit/ff166638e426d7ec32956251d0eb208fd5514e14))

## [0.23.1](https://github.com/vanducng/miu-cr/compare/v0.23.0...v0.23.1) (2026-06-24)


### Bug Fixes

* **review:** rule-link path must be repo-root-relative (was 404ing) ([adec2c0](https://github.com/vanducng/miu-cr/commit/adec2c05faccca580495c6d53195a0ba7a95d140))

## [0.23.0](https://github.com/vanducng/miu-cr/compare/v0.22.1...v0.23.0) (2026-06-24)


### Features

* **review:** codex-grade findings — scannable titles + rule grounding (one pass) ([b6713e0](https://github.com/vanducng/miu-cr/commit/b6713e0fff4177d82f4ed9f19048ace4d0c4e10d))

## [0.22.1](https://github.com/vanducng/miu-cr/compare/v0.22.0...v0.22.1) (2026-06-24)


### Bug Fixes

* **pr-review:** rename the summary heading to Code Review ([005978a](https://github.com/vanducng/miu-cr/commit/005978aa9e6d79c8bb42fabbb85ae7da201366cd))

## [0.22.0](https://github.com/vanducng/miu-cr/compare/v0.21.0...v0.22.0) (2026-06-24)


### Features

* **pr-review:** walkthrough + per-file digest + opt-in Mermaid + --min-severity (one pass) ([377efbe](https://github.com/vanducng/miu-cr/commit/377efbe895d1081b1301e0db0462152e469803f2))


### Bug Fixes

* **review:** guide suggested_patch toward clean drop-in replacements ([b0331db](https://github.com/vanducng/miu-cr/commit/b0331dbbf00e2022049e08d5a41e1a0915283c13))

## [0.21.0](https://github.com/vanducng/miu-cr/compare/v0.20.1...v0.21.0) (2026-06-23)


### Features

* visibility program — ChatGPT-plan auth, richer review summary + incremental, stack rules, config model ([ccdee42](https://github.com/vanducng/miu-cr/commit/ccdee429686a8af2217690bf0d1df5aa8320c3b0))

## [0.20.1](https://github.com/vanducng/miu-cr/compare/v0.20.0...v0.20.1) (2026-06-23)


### Bug Fixes

* **examples:** pre-commit review timeout 120s -&gt; 300s ([f40db0e](https://github.com/vanducng/miu-cr/commit/f40db0e916983d88f286be0ddf170d359f968ae6))

## [0.20.0](https://github.com/vanducng/miu-cr/compare/v0.19.0...v0.20.0) (2026-06-22)


### Features

* **pr-review:** link a finding's category to your rule docs (reviewdog [#9](https://github.com/vanducng/miu-cr/issues/9)) ([8484d81](https://github.com/vanducng/miu-cr/commit/8484d81117a52ffc9803480de40ef0fd423040d1))

## [0.19.0](https://github.com/vanducng/miu-cr/compare/v0.18.0...v0.19.0) (2026-06-22)


### Features

* **pr-review:** GitHub Checks-API reporter + Actions fork fallback (reviewdog P3) ([0a68f1f](https://github.com/vanducng/miu-cr/commit/0a68f1f709abeae28148e92257598e49977d933e))

## [0.18.0](https://github.com/vanducng/miu-cr/compare/v0.17.0...v0.18.0) (2026-06-22)


### Features

* **pr-review:** terminal pretty reporter + SARIF + --filter-mode + Action SARIF upload (reviewdog P2) ([b2ce6c7](https://github.com/vanducng/miu-cr/commit/b2ce6c73c1f193a1b40cffb8f4daef2fbe2415d6))

## [0.17.0](https://github.com/vanducng/miu-cr/compare/v0.16.0...v0.17.0) (2026-06-22)


### Features

* **pr-review:** multi-line range comments + overflow block + blob permalinks (reviewdog P1) ([fc79643](https://github.com/vanducng/miu-cr/commit/fc79643cfdfa8c3a35e3a8dddcea994f4821f8f8))

## [0.16.0](https://github.com/vanducng/miu-cr/compare/v0.15.0...v0.16.0) (2026-06-22)


### Features

* persist review history + miucr history (list/show/prune) ([b441316](https://github.com/vanducng/miu-cr/commit/b441316a81dbc3c60befae74b19e42ac13485d62))

## [0.15.0](https://github.com/vanducng/miu-cr/compare/v0.14.2...v0.15.0) (2026-06-22)


### Features

* **auth:** explicit auth=oauth|api_key + OAuth login beats ambient OPENAI_API_KEY ([0b4fc67](https://github.com/vanducng/miu-cr/commit/0b4fc67c41686243b39fdbc824cbd1586275b58b))
* **review:** --verbose/-v progress logs (auto on a TTY) ([e1d4f87](https://github.com/vanducng/miu-cr/commit/e1d4f87072a3cded56456af32a52f64701f306aa))

## [0.14.2](https://github.com/vanducng/miu-cr/compare/v0.14.1...v0.14.2) (2026-06-22)


### Bug Fixes

* **codex:** tool-loop function_call echo + default token-budget for large PRs + drop prof.Model ([b1c54bb](https://github.com/vanducng/miu-cr/commit/b1c54bbf561192cf671e04d9c1f4e2327e4a4c1b))

## [0.14.1](https://github.com/vanducng/miu-cr/compare/v0.14.0...v0.14.1) (2026-06-22)


### Bug Fixes

* codex reviews on ChatGPT plan + init OAuth/UX/Ctrl-C + config samples + docs-deploy CI ([3718d17](https://github.com/vanducng/miu-cr/commit/3718d17d2aae3104bf480fd1817ec704aa4b8ee0))

## [0.14.0](https://github.com/vanducng/miu-cr/compare/v0.13.0...v0.14.0) (2026-06-22)


### Features

* miucr upgrade (self-update) + neutral docs + OAuth-path fixes ([e11bd15](https://github.com/vanducng/miu-cr/commit/e11bd1559f9409d25f31ccf8ed9914b292621fb2))

## [0.13.0](https://github.com/vanducng/miu-cr/compare/v0.12.0...v0.13.0) (2026-06-22)


### Features

* miucr login (Codex OAuth) + reviews on your ChatGPT plan + README onboarding + auto-versioned docs ([1eb8a3b](https://github.com/vanducng/miu-cr/commit/1eb8a3b1810151000416017742864296c54ec62b))

## [0.12.0](https://github.com/vanducng/miu-cr/compare/v0.11.0...v0.12.0) (2026-06-22)


### Features

* onboarding (miucr init) + examples + docs overhaul ([78e5f96](https://github.com/vanducng/miu-cr/commit/78e5f96a25584a22494d7031a0380e010a5738f3))

## [0.11.0](https://github.com/vanducng/miu-cr/compare/v0.10.0...v0.11.0) (2026-06-22)


### Features

* REST API + GitHub App installation auth — deployable single-operator service (M8) ([099dbf7](https://github.com/vanducng/miu-cr/commit/099dbf7033e17d8f056354a4c82cbff0fa820442))

## [0.10.0](https://github.com/vanducng/miu-cr/compare/v0.9.0...v0.10.0) (2026-06-21)


### Features

* opt-in notifications poller / pull-mode trigger (serve --poll) (M4) ([bab82f1](https://github.com/vanducng/miu-cr/commit/bab82f17912a3a588652b2a63df4f78e1e0a9c59))

## [0.9.0](https://github.com/vanducng/miu-cr/compare/v0.8.0...v0.9.0) (2026-06-21)


### Features

* opt-in embeddings + pgvector semantic code-recall (M7) ([a5efd6c](https://github.com/vanducng/miu-cr/commit/a5efd6cf27903d4f28bbd05d66b0db3b9a4036f4))

## [0.8.0](https://github.com/vanducng/miu-cr/compare/v0.7.0...v0.8.0) (2026-06-21)


### Features

* opt-in Postgres store backend behind the M5 store interfaces (M6) ([2ef9c1f](https://github.com/vanducng/miu-cr/commit/2ef9c1f93071e4b260c05a8bf26c22869a21b6a7))

## [0.7.0](https://github.com/vanducng/miu-cr/compare/v0.6.0...v0.7.0) (2026-06-21)


### Features

* PR-thread store — content-stable cross-push dedupe + resolution/reopen (M5) ([d3e7d58](https://github.com/vanducng/miu-cr/commit/d3e7d58b1b57f550ec2767cb8dc125414db60ed1))

## [0.6.0](https://github.com/vanducng/miu-cr/compare/v0.5.0...v0.6.0) (2026-06-21)


### Features

* auto-approve + auto-fix — review --pr --suggest / --approve-clean (M9) ([4af2c34](https://github.com/vanducng/miu-cr/commit/4af2c3447145b367ed557b53a893326b6a6ac59f))

## [0.5.0](https://github.com/vanducng/miu-cr/compare/v0.4.0...v0.5.0) (2026-06-21)


### Features

* project rules + markdown-context with built-in defaults (.miu/cr namespace) ([4645987](https://github.com/vanducng/miu-cr/commit/464598763bbc292049293502b0d52f86d85eddda))

## [0.4.0](https://github.com/vanducng/miu-cr/compare/v0.3.0...v0.4.0) (2026-06-21)


### Features

* serve daemon + GitHub webhook + reusable GHA action (M3) ([#5](https://github.com/vanducng/miu-cr/issues/5)) ([66dfe2f](https://github.com/vanducng/miu-cr/commit/66dfe2f42e80cbb804898d6def2cf6ca4425f582))

## [0.3.0](https://github.com/vanducng/miu-cr/compare/v0.2.0...v0.3.0) (2026-06-21)


### Features

* GitHub PR review with inline publish (M2) ([#3](https://github.com/vanducng/miu-cr/issues/3)) ([8aec4f2](https://github.com/vanducng/miu-cr/commit/8aec4f2e96466f50332b3ed115704b5279a16e76))

## [0.2.0](https://github.com/vanducng/miu-cr/compare/v0.1.1...v0.2.0) (2026-06-21)


### Features

* config-driven provider registry; extensible LLM provider foundation ([#1](https://github.com/vanducng/miu-cr/issues/1)) ([52bb345](https://github.com/vanducng/miu-cr/commit/52bb345022997da7c48974cdd2ffb78664a59a1e))
