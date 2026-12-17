# Changelog

All notable changes to `andamio-cli` are documented in this file.

The format follows [Keep a Changelog 1.1.0](https://keepachangelog.com/en/1.1.0/). Dates use `YYYY-MM-DD`. Version numbers follow [Semantic Versioning](https://semver.org/spec/v2.0.0.html): from 1.0.0 onward, breaking changes ship only in major versions. **Breaking changes to the `--output json` envelope shape are called out explicitly** so scripts and agents can audit their integrations before upgrading.

## [Unreleased]

## [1.4.0-rc.2] - 2026-12-17

Andamio API: 2.8.0

### Changed

- **`project task mint` links each task record to its task on chain** (#226). After signing and before submitting, it sets each task's hash and approves it through `POST /v2/project/manager/tasks/batch-status`, the only way the Andamio API links the two. The API answers each task on its own; if any task's hash cannot be set, nothing is submitted and the command names each failed task with the API's reason. Tasks whose hash was set are APPROVED, and the command mints an APPROVED task when the hash it holds is the one its data produces, so running it again picks them up. The `--dry-run --output json` task summary gains `set_task_hash`.

- **Project help and docs follow the chain-read task and commitment state** (#226). `project manager commitments` help and `docs/PROJECT-LIFECYCLE.md` stop naming `PENDING_TX_*` statuses, which the Andamio API no longer returns. A task is `DRAFT`, `APPROVED`, `ON_CHAIN` or `EXPIRED`; a commitment is `DRAFT`, `COMMITTED`, `ACCEPTED`, `REFUSED`, `DENIED`, `REWARDED` or `ABANDONED`. `project task import` gives a reason for skipping an `APPROVED` or `EXPIRED` task instead of a `PENDING_TX` one.

- **A course is created with `course owner register` after its transaction confirms** (#234). The documented flow was `tx run` for `course_create` with `--metadata title=...`, relying on the API to write the course record from the registration metadata. The API is moving to creating the record only through the owner register route, which checks that the caller is the course's on-chain owner. The flow is now `tx run` (no `--metadata`), wait for confirmation, then `course owner register --course-id <id> --title ...`. When the course is already registered (409), `register` updates it with the same fields instead and, in text output, says so on stderr, so the flow works against the API before and after that change. `register` is no longer described as recovery only. A script that treated exit 6 from `register` as "already registered" now gets exit 0 after the update. The deprecated `course owner create` registers the same way.

- **A project is created with `project owner register` after its transaction confirms** (#235). As for courses: the flow is now `tx run` for `project_create` (no `--metadata`), wait for confirmation, then `project owner register --project-id <id> --title ...`. When the project is already registered (409), `register` updates it with the same fields instead and, in text output, says so on stderr; it exits 0, not 6. The API stores only the title, description and image URL for a project, so `register` help now says `--video-url`, `--category` and `--public` are ignored. `register` is no longer described as recovery only.

- **Submit-URL examples no longer name blockfrost.io** (#231). blockfrost.io closes its preprod API on 30 Dec 2026 and its mainnet API on 31 Jan 2027. `config set-submit-url`, `config set-submit-header` and `tx submit` help, the redirect error and the lifecycle docs now use a generic `https://<your-submit-api>/tx/submit`. The README keeps one working example, Demeter's Blockfrost-compatible API, and says it is an example, not a requirement. Submitting works as before: any submit API that accepts a raw CBOR transaction.

- **`project task verify-hash` counts unverifiable tasks separately.** A task whose hash cannot be recomputed (its row has `error` set) is no longer counted in `mismatches`. It is counted in a new `unverifiable` field in the JSON output and in the summary line, and the text output marks it with `?` instead of a cross. `mismatches` now means only that the recomputed hash differs. A script that read `mismatches > 0` as "something needs attention" should check `unverifiable` as well.

### Removed

- **`project owner create` is removed, outside a major version** (#235). It posted to `/api/v2/project/owner/project/create`, a route the API does not serve, so it never worked. It exits 4 (`kind: removed_command`) and points at `tx run` for `project_create` followed by `project owner register`.

### Fixed

- **Project credential claims no longer register another task's hash** (#226). `tx run` with `--tx-type project_credential_claim` looked up a `task_hash` for the registration metadata: the project's first `ACCEPTED` commitment, or any chain-only one, or failing those the project's first task. Commitment lists are now built from chain and include accepted, rewarded and left rows, so that could name a task the claim was not for. A claim names no task and the Andamio API no longer reads one, so the CLI sends none. Against an API version that still needs it, pass `--metadata task_hash=<hash>`. `project_join`, `task_submit` and `task_assess` still copy the `task_hash` their own body names.

- **A submit API that refuses the API key now says what to check.** A 401 or 403 from the submit API (some providers send an empty body) now ends with a hint to check the API key header set with `config set-submit-header` or `--submit-header`, instead of a bare `submit API error 401:`.

## [1.4.0-rc.1] - 2026-12-07

### Added

- **`course teacher mint-modules` and `project task mint` build the manage transaction bodies** (#215). `tx run` for `modules_manage` and `tasks_manage` needed a hand-written body. Name the modules by `--module-code` or the tasks by `--index`, and the command reads what was already imported and runs the same build, sign, submit, register and poll lifecycle as `tx run`. A module's SLTs go into the body exactly as its record holds them, so the minted module's hash is the hash of its SLTs. A DRAFT is minted, but its record stores `slt_hash` only on approval, so it isn't linked to the minted module until then. For each DRAFT the command, and `--dry-run`, prints the `register-module --slt-hash` command that links it, hash included (#221). A module whose stored `slt_hash` differs from the hash of its SLTs is refused, and so is a module with no stored `slt_hash` that isn't a DRAFT. Every required key is sent, empty lists included. `--dry-run` prints the body and builds nothing. `project task mint` takes `--deposit-lovelace` and `--deposit-token` for `deposit_value`, which is empty by default. It refuses a task whose expiration has passed, and takes each reward token's hex asset name from the token registry, refusing a token it cannot match to exactly one entry. `tx run` with a hand-written body still works.

### Changed

- **`built` in `andamio --version --output json` is now the commit date.** Release binaries take their timestamp from the tagged commit instead of the build clock, so building the same tag twice gives identical archives. The value is still RFC3339 UTC. Release archives also ship with build provenance, which `gh attestation verify` can check.
- **The Homebrew cask clears macOS quarantine through `postflight_steps`** (#213). The cask's install hook moves from a Ruby `postflight` block, which GoReleaser has deprecated, to Homebrew's steps DSL. Homebrew older than 6.0.16 can't parse the new cask: run `brew update`, then install or upgrade again.

### Fixed

- **The documented course and project creation flow no longer ends in a 409** (#179). The `course owner register` and `project owner register` help, and `docs/COURSE-LIFECYCLE.md` and `docs/PROJECT-LIFECYCLE.md`, gave the flow as `tx run` for the create transaction, then `register`. `tx run` registers the transaction, so the API writes the record when it confirms, and `register` then answered 409 (already registered), leaving a course or project with no title. The flow is now `tx run` with `--metadata title=...` (and `description`, `image_url`), then `owner update` for anything else. `register` is described as recovery only, for a creation transaction that was never registered with the API. The `project owner update` example in the lifecycle doc no longer passes `--category`, which it does not have.
- **`course teacher register-module` can link a module minted before it was approved** (#222). The API stores a module's `slt_hash` only on approval, so a DRAFT that was never approved has none, and the recovery stopped with "slt_hash field is missing or empty (response shape may have changed)" before it reached its DRAFT → APPROVED step: the very case it is there for. It now hashes the draft's SLTs instead. If they produce `--slt-hash`, the module is approved with it and links to the minted module; if not, the command stops, changes nothing, and doesn't suggest `delete-module`. An empty hash on any other status is still reported as before.
- **`course import` can add an SLT to a DRAFT module that already has SLTs.** Every SLT was sent with an `slt_index`, and the API ignores an index with no SLT behind it, so an added SLT was dropped while the import reported success, and the lesson for it was skipped as beyond the module's SLT count. An added SLT is now sent without `slt_index`, so the API creates it, and its lesson goes in the same request. If the API reports fewer SLTs created than the import added, the command now stops with an error instead of reporting success.
- **A submit URL that redirects is now reported as a failed submit.** The CLI used to follow the redirect, which sends the transaction nowhere. Blockfrost redirects a wrong path (one missing `/v0`, for example) to its homepage, which answers 200, so `tx run` printed "Submitted to network" and then waited for a transaction that was never sent until it timed out. `tx run` and `tx submit` now stop with an error naming the redirect. The `config set-submit-url` examples had that wrong Blockfrost path and now show the full `/api/v0/tx/submit` URL for both networks, and the README's Networks section covers setting up a submit service.
- **`project task verify-hash` no longer reports false mismatches for reward tokens whose names look like hex.** An on-chain task's reward token arrives under its on-chain name, which the command now always hex-encodes. Before, a name such as `CAFE` or `2024` was taken as hex already, and the task reported a hash mismatch that was not there. A token name that is not valid UTF-8 (a CIP-68 fungible token, for example) is changed before it reaches the CLI, so its task is now reported as unverifiable in `error` instead of as a mismatch.
- **`course import --create` works again during an on-chain outage** (#186). The gateway reworded its merged-read warnings, so the warning sent when on-chain data is unavailable now reads "On-chain state not available, ...". The CLI only recognised the old "Andamioscan unavailable, ..." text, so it treated the new warning as possibly hiding off-chain content and stopped with the degraded-read error, even though the module list was complete. Off-chain warnings and unrecognised text still stop the import, as before.

## [1.3.0] - 2026-11-04

### Added

- **`course export --output json` reports file titles.** A new `titles` field maps each lesson, introduction and assignment file in `files` to its title, so a script no longer has to read the file's heading. It includes a quiz assignment's title, which `assignment.quiz.json` has no heading for. Files without a title, and `outline.md` (its title is the top-level `title`), have no entry, and the field is left out when nothing has a title. `files` is unchanged.

### Changed

- **Course module help and docs follow Andamio API 2.6.0.** A module's status is `DRAFT`, `APPROVED` or `ON_CHAIN`, and 2.6.0 reads `ON_CHAIN` from chain instead of storing it. `docs/COURSE-LIFECYCLE.md` drops the step that set `PENDING_TX` before minting, which 2.6.0 refuses, and the README stops resetting on-chain modules to `DRAFT` before re-import, which 2.6.0 also refuses. `register-module` now treats a `PENDING_TX` module as an unexpected status. Only a gateway older than 2.6.0 can report one.
- **`course owner register --tx-hash` is ignored.** Andamio API 2.6.0 no longer takes `tx_hash` on the register request, so the CLI stops sending it. The flag is still accepted, so scripts that pass it keep working until it is removed in 2.0.0.
- **Course commitment statuses are read from chain.** `teacher assignments list` help and `docs/COURSE-LIFECYCLE.md` stop listing `PENDING_TX_*` course statuses, which Andamio API 2.6.0 no longer returns.

### Removed

- **`course teacher review` is removed, outside a major version.** It exits 4 (`kind: removed_command`) and points at `teacher assessment build`, `tx sign` and `tx submit`. The gateway route it called records nothing, but the command reported the commitment as reviewed and exited 0. A script relying on it was already failing silently, so it now fails loudly. A course assessment is recorded only by the assess transaction.

### Deprecated

- **`dev` and `apikey` are deprecated and will be removed in 2.0.0.** API keys are managed in the developer portal at https://app.andamio.io/api-setup. Every `dev` command (`login`, `logout`, `refresh`, `status`, `keys list`, `keys create`, `keys delete`) and both `apikey` commands still work. Each prints where keys are managed on stderr, in every output mode. Stdout, exit codes and `--output json` shapes are unchanged, so `dev keys create | pbcopy` still captures only the key.

### Fixed

- **`spec fetch` and `spec paths` read the public spec at `/openapi/swagger.public.json`.** The gateway no longer serves `/openapi/swagger.json`, so both commands got a 404. The public spec does not list the developer auth, developer key and billing routes, which the deprecated `dev` and `apikey` commands call.
- **`project task import` no longer skips the DRAFT check when it can't fetch the existing tasks.** If the task list request failed, the error was ignored and every file with an `index` was sent as an update, including tasks that are on-chain or have a pending transaction. The import now stops with an error before sending anything, with or without `--dry-run`.

## [1.2.0] - 2026-10-13

### Added

- **`andamio wallet create`** — generates a payment/stake key pair entirely offline (via Bursa, already a dependency for `tx sign`) and writes `payment.skey`/`payment.vkey`/`stake.skey`/`stake.vkey` plus `address.txt` (the wallet's payment address) to `~/.andamio/wallet/<name>/` (`--name` defaults to `default`), `0600`. Closes the actual on-ramp gap behind `tx sign`/`tx run`: both commands require `--skey`, but there was never a supported way to produce one — the only prior path was deriving one from a mnemonic via `docker run inputoutput/cardano-addresses`. The `.skey` files are BIP32-extended keys (`PaymentExtendedSigningKeyShelley_ed25519_bip32`), the same format `cardano-cli` writes for mnemonic-derived wallets. The mnemonic is written to `mnemonic.txt` (`0600`) alongside the keys by default, since the CLI's commands must all run without a TTY and can't gate on an interactive "did you save it?" confirmation; `--no-write-mnemonic` opts back into shown-once-only. Refuses to run if any wallet file (including a lone `mnemonic.txt`) already exists in the target directory; `--force` overwrites, and a forced overwrite with `--no-write-mnemonic` removes the previous wallet's `mnemonic.txt` rather than leaving it beside the new keys. `--output-dir` for a fully custom location. `--network`, when omitted, matches the configured gateway (`config.BaseURL`, e.g. `andamio config set-url https://mainnet.api.andamio.io` → a mainnet wallet with zero flags) via the new `config.NetworkForBaseURL`, falling back to `preprod` when the gateway doesn't identify a network; an explicit `--network` that disagrees with the configured gateway is still honored but warns about the mismatch. `--output json` emits `{address, address_path, stake_address, payment_skey_path, payment_vkey_path, stake_skey_path, stake_vkey_path}`, plus `mnemonic_path` when `mnemonic.txt` was written and a `warnings` array when any warning was raised (currently: the network mismatch), so JSON-only callers see it too. Every run prints a security warning to stderr, in every output mode, scaled to what it actually did — always covering the `.skey` files' ability to move funds unconfirmed and the consequences of exposure, plus a plaintext-mnemonic warning when `mnemonic.txt` is written, the mnemonic itself with a lost-forever warning when `--no-write-mnemonic` is passed instead, and an extra hardware-wallet nudge on mainnet. Files are staged as `0600` temp files and renamed into place only once all of them are written, so a `--force` overwrite that fails partway never costs the existing wallet its mnemonic, and overwritten files always end up `0600` whatever they were before. `--no-write-mnemonic` is refused, before anything is generated, when stderr isn't a terminal (CI, agents, `2>file`), since "shown once" would mean "kept in a log". An existing wallet without `--force` exits `6` / `conflict`.

- **`andamio wallet address`** — prints the payment address of a local wallet (`--name`, default `default`, or `--dir`), for funding it, looking it up on an explorer, or filling a tx body's `change_address`/`used_addresses`. Text output is the bare address on stdout (`addr=$(andamio wallet address)`); `--output json` emits `{address, wallet_dir, source}`. Reads `address.txt`; for wallets created before `address.txt` existed, derives the address from `payment.vkey`/`stake.vkey` instead (`source: "vkeys"`, with a note on stderr), using `--network` or the configured gateway's network. Only public files are read. No wallet at the target exits `2` / `not_found`.

### Changed

- **`project task get` prints a readable view by default.** It used to print raw JSON whatever `--output` said. In text mode it now prints the five fields `task list` shows (index, title, status, lovelace, expiration), then the description, one line per reward token and the task hash when the task has them. `--output json` still gives the full task object, including the rich-text `content_json`. Scripts that pipe `task get` into `jq` need `--output json`.

- **`tx sign --skey` and `tx run --skey` are no longer required flags.** Both fall back to `~/.andamio/wallet/default/payment.skey` (the path `wallet create` writes by default) when `--skey` is omitted, and fail with an actionable error naming `andamio wallet create` if neither the flag nor the default wallet exist. `--skey` still overrides when passed, but an explicitly empty value (`--skey ""`, e.g. an unset shell variable) is an error rather than a fallback. Whenever the default wallet is used, both commands say so: a warning on stderr in every output mode, and a `warnings` array in `--output json` (new optional field on both results). No default wallet exits `2` / `not_found`. The fallback is deliberately limited to these two generic commands: `course owner teachers` still requires `--skey`, since an Owner action must be signed by the Owner's key. Additive — existing scripts that always pass `--skey` are unaffected.

### Deprecated

- **`course owner create` now registers the course, and is deprecated** (andamio-api#884). The API removed `POST /v2/course/owner/course/create`, so the command posts the same metadata to `/v2/course/owner/course/register`, the route `course owner register` uses. Its flags are unchanged and `--title` stays optional. `--pending-tx-hash` is still accepted and ignored. Cobra prints a deprecation notice on every run. Move scripts to `course owner register`; the command retires at the next major.
- **`course owner register --tx-hash` is deprecated** (andamio-api#884). The API stops taking `tx_hash` on the register request when that change ships. The CLI still sends it when given, because the API stores it until then, and it is ignored after.

### Fixed

- **`token list` reads the token registry from its new path** (andamio-api#884): `/api/v2/project/user/token-registry/list`. It falls back to the old `/api/v2/token/user/tokens/list` when the new path answers 404, so the command works against a gateway on either side of that change. The `{data: [...]}` body was already handled.

- **`user login` keeps its progress and the auth URL off stdout.** The browser flow printed "Opening browser...", the auth URL and "Waiting for authentication..." to stdout on every run, and the URL carries the CSRF state. Progress now goes to stderr, and the URL is printed (to stderr) only when the browser fails to open, matching `dev login`. (cli#109)
- `project task update` with no field flags (`--title`, `--lovelace`, `--expiration`, `--content`, `--content-file`, `--token`) now errors before any request, instead of sending an empty update.

- **`tx sign`, `tx run`, `user login` and `dev login` signed with the wrong key when given a BIP32-extended `.skey`** (`...ExtendedSigningKeyShelley_ed25519_bip32`, e.g. a `cardano-cli`/`cardano-addresses` key derived from a mnemonic). The loader treated the extended key's scalar as a fresh 32-byte seed and re-hashed it, producing a different keypair from the one that owns the address. The local signature self-check still passed, so the failure only showed up on-chain as `MissingVKeyWitnessesUTXOW` (or as a rejected login signature). Extended keys are now detected by their declared `type` and signed with BIP32-Ed25519 directly; plain 32-byte-seed keys are unaffected.

## [1.1.2] - 2026-09-28

### Added

- **Read prompts assignment answers (cli#171).** A prompts assignment is a written assignment asked in parts, one short answer each. `teacher assignments list` and `get` now decode its evidence: `content.evidence_text` renders each answer under its label and question, and a new `content.evidence_answers` array gives `{prompt_id, label, question, answer}` records for `jq` and agents. `content.evidence` is still passed through unchanged, so hashes still verify.
- **CSV and Markdown for `teacher assignments`.** `-o csv` writes one row per answer (`student_alias, course_module_code, status, prompt_id, label, question, answer`), with a written submission as one row carrying its Markdown. `-o markdown` writes one section per student. Both used to print raw Go maps. A CSV cell that starts with `=`, `+`, `-`, `@`, a tab or a carriage return, after any leading spaces, gets a leading single quote, so a learner's answer cannot run as a formula when the file opens in Excel or Sheets. The guard covers the `--wide` header too, since its prompt-id columns come from learner-submitted evidence, and `--wide` refuses a prompt id that is empty or matches a fixed column.
- **`teacher assignments list --wide` and `--module-code`.** `--module-code <code>` (with `--course`) keeps one module's rows in every output format. `--wide` with `-o csv` writes one row per student and one column per prompt id, for one prompts module. It refuses a result that spans modules and says to pass `--course` and `--module-code`.

## [1.1.1] - 2026-09-21

### Added

- **`video_url` frontmatter on `lesson-N.md`.** A teacher can now set a lesson's video from the CLI. `course import` reads an optional YAML block at the top of a lesson file: `video_url: "<url>"` sets the lesson's video, `video_url: ""` clears it, and a file with no `video_url` key keeps the stored value, as before. `video_url` is the only supported key; another key, or a value that is not an absolute `http`/`https` URL, fails the import before any request and names the file. `course export` writes the block for each lesson that has a video, so export followed by import leaves the module unchanged. Lesson files without frontmatter import and export exactly as they did, including a lesson that opens with a `---` thematic break.

  The Andamio app embeds YouTube links only, so import warns on stderr (in every output mode) when the URL is anything else, and still sends it. In text modes import also prints a line for each lesson whose stored video it changes.

### Fixed

- `docs/COURSE-LIFECYCLE.md` showed `description`, `image_url` and `video_url` keys in the `outline.md` example. Import has only ever read `title` and `code` there; the example now says so.

## [1.1.0] - 2026-09-06

### Added

- **`andamio course import-assignment <course-id> <module-code> <file.json>`** — publishes a quiz assignment (a `{"type": "quiz", "version": 1, …}` envelope, the format the Andamio app grades client-side) as the module's `assignment.content_json`, verbatim, sending only the `assignment` key. Until now this was a hand-built `curl` against the module-update endpoint with the JWT copied out of `~/.andamio/config.json` — the gap #62 closed for module creation, reopened for quizzes.

  The envelope is validated before any request with the union of the rules the two Andamio apps enforce (fcb-fan-engagement-app and andamio-app-v2, each `src/lib/quiz/quiz-envelope.ts`, pinned by fixtures under `testdata/quiz/`) — any course on the gateway is viewable in app.andamio.io, so a quiz the CLI accepts renders in both. Every violated rule is listed, and there is no bypass flag. The existing assignment's title, description, image and video URLs are preserved unless `--title` / `--description` override them. After the update the module is re-fetched and the stored value deep-compared to the file, so the command proves the opaque-`jsonb` assumption on the live gateway rather than trusting it. `--dry-run` prints the summary (question count, pass threshold, question ids, title source) and sends nothing; `--show-payload` adds the payload; `--output json` emits `{course_id, module_code, module_status, assignment: {title, title_source, question_count, pass_threshold, question_ids}, verified}`.

  Works on published modules too: db-api's aggregate update soft-skips only SLTs on a non-DRAFT module and edits assignments in any status. That statement rests on the gateway and db-api source as of this change; the live preprod check on an `ON_CHAIN` module had not been run when it was written. (#165)

- **`kind: verify` in the `--output json` error envelope** — a write the gateway accepted but whose read-back did not confirm the stored value: it differs from what was sent, the read-back was degraded (206), or the read-back request itself failed. Every failure after the accepted write classifies as `verify`; the cause stays inspectable through `errors.Unwrap`. It shares exit 1 with the other kinds that are already distinguishable by name. The distinction matters because the alternatives both mislead: success would hide that the stored value is wrong, `server` would hide that the module *was* modified. Emitted by `course import-assignment`. Additive — no existing kind changes. (#165)

- **`assignment.quiz.json` in the module directory format.** `course import <dir>` sends it verbatim as the assignment's `content_json` after validating it as a v1 quiz, preserving the existing title; a directory holding both `assignment.md` and `assignment.quiz.json` is refused before any request, and so is `--create` for a module that does not exist yet (a quiz file carries no title; publish it with `import-assignment --title` after the module exists). `--dry-run` reports `Assignment: quiz (N questions, threshold M)` and `--output json` gains an additive `assignment_quiz` summary object. (#165)

### Fixed

- **`course export` no longer destroys a quiz assignment.** It ran the Markdown converter over the envelope, matched no node type, and wrote an empty `assignment.md` — which a later `course import` of that directory published as the assignment, replacing the quiz with an empty text document. A non-`doc` assignment is now written verbatim to `assignment.quiz.json` and no `assignment.md` is produced, so export followed by import of a quiz module is a server-side no-op. Re-exporting into the same directory with `--force` removes whichever assignment file no longer matches the module, both when the assignment is gone, and says so on stderr. (#165, #59)

## [1.0.0] - 2026-08-27

**Andamio CLI 1.0 is a developer tool for the people who author work and assess it: course Owners and Teachers, and project Managers.**

If you own, teach or manage on Andamio, **your workflows are unchanged.** Everything you do today — creating courses and projects, importing and publishing module content, minting tasks, reviewing submissions, signing transactions with a local `.skey` — works exactly as it did in 0.13, and this release adds to it.

### Requires Andamio API 2.5 or later

**1.0 is supported against Andamio API 2.5 and later only.** It was built and verified against 2.5, which carries a contract naming change and a new pagination convention; it has never been tested against the 2.4 line. Running 1.0 against a 2.4 gateway is unsupported, and the failures would not be limited to the new commands.

**Both preprod and mainnet run 2.5.** Mainnet cut over on 2026-08-25 (`andamio-ops#189`), and 1.0 was re-verified against the promoted build (`v2.5.0-rc5`, #154) before tagging, so this release is the one to use on either network. The requirement still matters for anyone pointing the CLI at a self-hosted or pinned gateway on the 2.4 line: stay on 0.13.x there.

Supporting two gateway contracts from one CLI was the alternative, and we chose not to: it would mean every command carrying two code paths, with the version-detection logic itself untested against the older one. Declaring the requirement is the honest statement of what was actually verified.

What 1.0 adds is a designed automation surface for assessment. Our own tooling has been driving the CLI with `--output json` for months; this release makes that a supported path rather than a happy accident.

### Added

- **`andamio teacher assessment build`** — builds a course assignment assessment transaction and stops. Nothing is signed, nothing is submitted. Pass decisions as `--decision <student-alias>=<accept|refuse>` (repeatable) or `--decisions-file <path>` for a cohort.

  The point is the human gate. An assessment decision should not be automated end to end: a program can recommend one, but a person approves it — and that approval only means something if the person can see what they are approving. Previously an agent built the transaction with `tx build`, received opaque CBOR, and then described in its own prose what that CBOR supposedly encoded. The `--output json` envelope now carries the decision set alongside `unsigned_tx`, so both come from one command.

  Stated plainly, in the help text and here: the echoed decisions are the request the CLI sent, **not** a decode of the transaction the gateway returned. It narrows the trust gap rather than closing it. Decoding the transaction requires Plutus datum interpretation and is deliberately out of scope for 1.0.

  Duplicate aliases are rejected rather than last-wins. Two conflicting outcomes for one learner means the caller lost track of its own decision set, and silently picking one would put a credential decision on-chain that nobody made.

- **`content.evidence_text` on `teacher assignments list` / `get`** — the learner's submission rendered as Markdown, alongside the raw Tiptap document that remains in `content.evidence`. Read the first for the prose; read the second to verify an on-chain commitment hash. Additive, so existing consumers are unaffected. Previously every caller walked the Tiptap tree itself.

- **`andamio help exit-codes`** — a help topic documenting the exit-code and error-kind contract, reachable from the binary rather than only from the repo.

- **`kind` field in the `--output json` error envelope** — a stable, machine-readable failure name (`not_found`, `auth`, `conflict`, `server`, `backpressure`, `removed_command`, `unreachable`, `canceled`, `error`). Exit code and `kind` derive from the same classification and cannot disagree. Text-mode output is unchanged.

- **Exit code 5, `unreachable`** — the request never reached the service. Transport failures previously exited 1, indistinguishable from a malformed flag or a decode failure. Cancellation and `--timeout` expiry are deliberately *not* classified this way: an operator pressing Ctrl-C is not the service being down.

- **Exit code 7, `tier_limit`** — the account's current plan does not permit the action, and the remedy is billing-side: revoke a key, upgrade, or subscribe. Not retry, not re-auth. The first member is the developer API-key cap on `dev keys create`; future plan-gated refusals reuse this kind rather than allocating new exit codes. Text output carries the gateway's own sentence plus one line naming `andamio dev keys list`, `andamio dev keys delete <id>`, and upgrading; `--output json` is `{"error": …, "kind": "tier_limit"}` with no new fields.

  Classification keys on the gateway's error code (`tier_limit_exceeded`), not on HTTP status, and runs before the status mapping — the API answers 429 for this today and is ruled to change to 403, and the CLI must not need a release to keep up. **Behavior change:** a 429 carrying that code previously reported `backpressure` / exit 1 ("retry later" — which could never come true for a key cap); it now exits 7. A 429 without the code (rate limits, monthly/daily quotas) still reports `backpressure`. (#159, product-circle#321)

### Removed

- **`andamio course student ...` and `andamio project contributor ...`** — the learner and contributor command surface. Learners and contributors use the [Andamio app](https://app.andamio.io), which signs and submits their work in one flow.

  Running a removed command tells you what happened and where the operation lives now, rather than showing a generic error. It exits 4 with `kind: removed_command`, so a script can detect it. This works for every retired command in every invocation shape, including with the flags a pre-1.0 tutorial would have told you to pass.

  **This is a change to the CLI, not to the API.** The gateway routes these commands used are unaffected and remain available — what 1.0 removes is the CLI's decision to expose them. Removing part of the surface would have left a tool that has to explain itself: a learner who can read but not commit, submit but not create.

  **Scoped out, not ruled out.** Learner support may return in a later release if there is a reason for it. Its absence from 1.0 is a scope decision.

- **The `🎓 Learning` section and learner counts from `andamio user me`** (text output only). `--output json` still passes the gateway payload through verbatim, including `student.enrolled_courses` and the enrolled/completed/contributing counts — the CLI does not edit an API response it does not own.

### Changed

- **Behavior change: an expired stored session no longer poisons API-key access.** The CLI now decodes the stored JWT's `exp` claim locally (no signature check, 30-second early-expiry skew) and drops a known-expired token from outgoing requests, so either-auth commands (`course list`, `course get`, `course modules`, …) that previously exited 3 with an expired JWT now **succeed on the API key alone (exit 0)** with a one-line warning on stderr. **If a script used one of these commands as a session-liveness probe, switch it to `user status --output json` and branch on `session_expired`** — that field now uses the same skew-inclusive predicate as enforcement, so probe and behavior cannot disagree. (`user_authenticated` remains presence-based and expiry-blind.) Note for consumers of `course modules`/`slts`/`lesson`/`intro`/`assignment`: with a fresh JWT these prefer the richer teacher endpoints; once the JWT expires they return the plain user-endpoint shape (no draft modules, no lesson-presence fields) at exit 0 — scripts diffing that output should treat missing draft content as a session-expiry signal (`session_expired`), not as deletions. JWT-required commands (`course owner *`, `teacher *`, `project task *`, `course export/import`, `tx build/register/run`, …) still exit 3, but now fail fast client-side with the expiry time and recovery command in the message instead of a generic gateway 401. Undecodable tokens are sent as-is (fail open — the gateway stays the authority). `user status --output json` additionally gains `session_expires_at`/`session_expired`/`session_remaining_seconds` for headless-login and `ANDAMIO_JWT` sessions (derived from the token's `exp`) that previously reported no expiry fields at all, and headless `user login --output json` now includes `expires_at`.

- **BREAKING: conflict errors now exit 6 instead of 1.** A 409 was already a typed error internally but shared exit 1 with every unclassified failure, so a script could not tell a genuine conflict from an unexpected error. **If you branch on exit 1 for conflicts, update to 6.** This is the only exit-code change to an existing path; codes 0–3 are unchanged and remain fixed.

- **BREAKING: `course owner teachers` now requires `--skey`, `--alias`, and a configured submit URL.** Appointing a teacher is an on-chain action, not a database write, and the route this command used was a DB proxy that wrote the role with no originating transaction. It now signs and submits like every other state-changing operation.

  **If you script this command, add `--alias <your-owner-alias>` and `--skey <path>`, and make sure `andamio config set-submit-url` has been run.** `--add` and `--remove` keep their names and behavior. New pass-throughs: `--no-wait`, `--timeout`, `--submit-url`, `--submit-header`, `--metadata`, matching `tx run`.

  Under `--output json` the command now emits the transaction `RunResult` envelope (`state`, `tx_hash`, and step progress) rather than the gateway's former write response. Text mode still ends with `Teachers updated.`

- `andamio --help` describes a three-role tool rather than "query courses, credentials, and more". README and the in-repo guides match.
- `spec paths` announces when it is serving a local `openapi.json` instead of
  fetching, printing the file's date and age to stderr. It previously used
  whatever was in the working directory silently, however old — which is how a
  months-old spec listing removed routes sent an earlier debugging session down
  a dead path. The notice fires in **every** output mode, including
  `--output json`: a bare `[]specPathEntry` looks identical whether it came from
  a fresh fetch or a year-old file, so scripts had no signal at all. stdout is
  unchanged and stays parseable; pipe `2>/dev/null` to silence it.

### Fixed

- **`course teacher publish-module` no longer warns "may not have been linked" on every publish.** The check read a `source` field the publish response never carries (it belongs to the merged read endpoints), so the warning — and its `register-module` hint — fired unconditionally, including for a module that came back `ON_CHAIN` with its `slt_hash` set in the same response. Linkage is now read from what the response actually says (`module_status` / `slt_hash`); the warning fires only for a module that is not linked. (#158)

- **`course create-module --approve --output json` now echoes the `slt_hash` it computed** (and `module_status: "APPROVED"`), so a caller no longer needs a follow-up `update-module-status` to learn the hash the command sent. Both fields are omitted without `--approve`. (#158)

- **Reads no longer fail on a degraded gateway (206 Partial Content).** `client.Get` accepted only 200, so the merged read endpoints' documented degraded answer — the normal `data` plus `meta.warning` when one backend is unavailable — surfaced as `API error 206: {…the data…}`, exit 1. `Get` now accepts the full 2xx range like every other verb. On a 206 the data is decoded normally and exits 0 (a partial result is not an error, any more than an empty one is); `meta.warning` stays in the `--output json` envelope for `get`-style commands and prints as `warning: …` on stderr in text mode. List commands keep their existing JSON shape unchanged on a 206 (a bare array — its shape must not depend on gateway health) and print the warning on stderr in every mode; the empty-list `{"data":[]}` envelope carries `meta`. Found on the 1.0 preprod dry-run. (#157)

- **`project manager qualified-contributors` reported zero contributors for every project.** The decoder used camelCase field tags (`projectId`, `totalCount`) and read the payload without unwrapping the gateway's `data` envelope, so every field silently stayed at its zero value — a project with fifty qualified contributors printed "No qualified contributors found." like one with none. Fixed to the real wire shape, pinned by a fixture. **`--output json` now passes the gateway payload through unchanged, in snake_case** (`project_id`, `aliases`, `total_count`, `truncated`, `status`) — the camelCase shape the 0.12.1 notes described was never actually emitted with data in it. The new `status` field explains an empty list (`ok` vs `no_prerequisites_configured`); text mode says which. (#90)

- **`course slts <course-id>` with no module code now says "module-code required"** instead of "course-id required" — the old message blamed the one argument that was supplied. (#157)

- **An expired JWT no longer bricks the CLI until a manual logout** (#134). Previously the dead token rode on every request — including the headless login-session endpoint itself — and the gateway's fail-closed 401 blocked even re-login until the user thought to run `user logout` first. `user login` now works over an expired stored session in both flows — the browser flow's "already authenticated" guard treats an expired JWT as unauthenticated, and the headless flow never sends the stored token on the login request at all (which also makes headless re-login work over tokens the CLI cannot even decode). Headless logins also now persist the session expiry (decoded from the token), so `user status` can finally say `EXPIRED` instead of "active (no expiry info)" — and its recovery hint drops the obsolete `logout &&` step. Expired **developer** JWTs on dual-credential surfaces (`dev keys *`, `apikey usage/profile`) fail fast with a `dev refresh` hint and are never silently stripped.

- **An unrecognized command now fails instead of reporting success.** `andamio bogus-command` — and any typo like `andamio course lst` — previously printed the help text to **stdout** and exited **0**. A script doing `andamio course lst --output json | jq '.data[]'` got help text in the pipe and a success code. Unrecognized commands now write to stderr, leave stdout clean, exit non-zero, and suggest a near match where there is one. Asking a group what it offers (`andamio course` with no arguments) still prints help and exits 0.

- `andamio teacher assignments get` returned an untyped error (exit 1) when a course had no commitments, while the otherwise-identical "no matching student" branch a few lines later correctly exited 2. Both now exit 2 with `kind: not_found`, so "this course has nothing" is no longer indistinguishable from a server failure.

- The assess-transaction example in `docs/andamio-cli-context.md` documented fields that do not exist (`assessments`, `student_alias`, `result: "pass"`). The real shape is `assignment_decisions`, `alias`, `outcome: "accept"`. An agent following the old example would have built a request the API rejects. `teacher assessment build` now owns that payload shape so it cannot be got wrong by hand.

- **`course owner teachers` works again** (#140). The command POSTed to `/api/v2/course/owner/teachers/update`, a route `andamio-api#689` removed on 2026-07-28 — so it was broken against API 2.5, the only version 1.0 supports, with no fallback. Since Owner teacher management is in 1.0's declared scope, this was a release blocker rather than a latent issue. It now runs the canonical transaction path (`POST /v2/tx/course/owner/teachers/manage`, tx type `teachers_update`) through the same build→sign→submit→register→poll lifecycle as `tx run`. See the BREAKING note under **Changed** for the new required flags.
- `tx pending` no longer exits 1 when nothing is pending. The gateway returns a
  bare `[]` on HTTP 200 for an empty result, and the shared `getJSON` helper
  decoded every response into a map, so an empty pending list surfaced as
  `json: cannot unmarshal array into Go value of type map[string]interface {}`
  — a Go-internals message, and a violation of the documented rule that an empty
  result is exit 0 with an empty collection. All 11 routes sharing that helper
  were affected. **No `--output json` envelope shape changed**: responses that
  were already objects are byte-identical.
- `spec fetch` works again. It requested `/api/v1/docs/doc.json`, which
  andamio-api#652 removed on 2026-07-28, so it returned `API error 404` against
  every current gateway. Both `spec fetch` and `spec paths`' network fallback
  now use `/openapi/swagger.json`. A non-200 on that fallback also reports the
  status and URL instead of the downstream symptom `no paths found in spec`.

### Security

- Updated `golang.org/x/crypto` from v0.49.0 to v0.52.0, clearing 13 advisories
  (7 critical, 2 high, 4 moderate) reported against the previous version. The CLI
  uses only `blake2b` from that module — for transaction-body hashing in
  `internal/cardano` — and every advisory is in the SSH surface (agent constraint
  forwarding, `VerifiedPublicKeyCallback` permission skipping, a channel-write
  infinite loop, RSA/DSA parameter handling, certificate restriction bypass), none
  of which this binary reaches. **No known exploit path existed in the CLI**; the
  bump is so that a supply-chain scan of a 1.0 binary comes back clean rather than
  requiring that explanation each time.

  Signing behaviour is unchanged and verified byte-for-byte: the same unsigned
  preprod transaction signed with pre- and post-bump builds produces an identical
  2732-character signed transaction and an identical Blake2b transaction hash. The
  on-chain hash vectors in `internal/cardano` (`TestComputeSltHash_OnChainVector`,
  `TestComputeTaskHash_OnChainVectors`) pass unchanged. `golang.org/x/text`
  (v0.35.0 → v0.37.0) and `golang.org/x/sys` (v0.42.0 → v0.45.0) moved as
  transitive requirements of the new `x/crypto`.

## [0.13.3] - 2026-06-05

### Fixed
- `andamio course import` / `import-all` image uploads now derive the correct app host on **mainnet**. `uploadImage` previously did a plain `.api.` → `.app.` substitution, which no-ops on the mainnet base URL `https://api.andamio.io` (no subdomain prefix) and POSTed images to the API gateway `https://api.andamio.io/api/upload` → **404**. Lesson text imported fine but every image failed and lessons were stored with unresolved `assets/<file>` references (broken images on-platform). Hit during the Cardano Go PBL mainnet import — 11 images across modules 099/100/102/202. Re-import picks up the images once a fixed binary is installed. The 0.13.2 fix corrected the same bug in `buildAuthURL` (browser auth); this generalizes that dual-host logic into a single shared `appURLFromBase` helper and routes all three derivation sites through it. Regression tests `TestUploadURLDerivation`, `TestAppURLFromBase` pin both host shapes. Closes #117.
- `andamio dev login` (browser flow) Origin allow-list (`deriveAppOrigin`) carried the same latent single-`.api.`-replace bug and would have misderived the allowed Origin to the API host on mainnet, rejecting the legitimate app-origin callback POST. Now routes through `appURLFromBase`; the empty/unparseable fail-closed contract is preserved. Regression test `TestDeriveAppOrigin` covers mainnet, preprod, and both fail-closed paths.

## [0.13.2] - 2026-06-04

### Fixed
- `andamio user login` and `andamio dev login` (browser flows) now derive the correct app host on **production**. `buildAuthURL` previously did a plain `.api.` → `.app.` substitution, which silently no-ops on the production base URL `https://api.andamio.io` (no subdomain prefix) and sent the browser to the API gateway — which 404s on `/auth/cli` and `/auth/dev-cli`. The conversion now handles both host shapes: `https://preprod.api.andamio.io` → `https://preprod.app.andamio.io` and `https://api.andamio.io` → `https://app.andamio.io`. Regression test `TestBuildAuthURL` pins both. No envelope or contract change.

## [0.13.1] - 2026-05-25

### Fixed
- `andamio dev login` post-login summary message (both browser and headless flows) no longer hardcodes "Developer JWT (60 min) + refresh token (30 days) stored." The displayed durations are now computed at print time from the gateway-returned `dev_jwt_expires_at` and `dev_refresh_token_expires_at` timestamps that were already being persisted to config, so the message tells the operator the actual lifetime of the credentials they just received rather than the lifetime the v2.3 contract documents. Discovered against current preprod, where the deployed gateway is minting ~6-day JWTs (tracked separately in `Andamio-Platform/andamio-api#509`) while the CLI was still printing "60 min" — `andamio dev status` already parsed the gateway truth, so the two messages contradicted each other after the same login. The hardcoded strings remain as **fallback values** when the timestamp field is missing, unparseable, or already in the past — the previous wording continues to surface only in those degraded paths. No envelope or contract change; the `--output json` shape is identical and continues to surface the raw `*_expires_at` strings unchanged. Closes #115.

### Added
- `andamio dev login` (no args) now supports a **browser-wallet** flow that mirrors the existing `andamio user login` browser-wallet path. The CLI starts an ephemeral local HTTP listener, opens the system browser to `{appURL}/auth/dev-cli?redirect_uri=…&state=…`, and waits for the andamio-app-v2 dev-portal page to POST back a 60-min developer JWT + 30-day rotation refresh token + alias + wallet address via a JSON callback. Same flow developers already use to claim their API keys at app.andamio.io — closes the longstanding gap that left browser-wallet developers unable to complete `dev login` at all (their `.skey` lives inside the Eternl/Lace/Nami extension by design and isn't exportable). Requires `andamio auth login --api-key <key>` first; the dev-portal surface is dual-credential and the gateway returns 401 without `X-API-Key`. A `cfg.APIKey == ""` pre-flight guard fires before the browser opens with an actionable `auth login --api-key` hint. 5-minute callback timeout matches the gateway's session window. The CLI listener also serves a CORS preflight (`OPTIONS /callback`) with `Access-Control-Allow-Private-Network: true` so Chrome's Private Network Access spec allows the HTTPS-origin → 127.0.0.1 POST. The existing `andamio dev login --skey <path> --alias <name> --address <bech32>` headless mode is unchanged and remains the right path for CI/CD, ops automation, and devkit. Closes #100. App-side companions: `Andamio-Platform/andamio-app-v2#699` (the `/auth/dev-cli` page) and `Andamio-Platform/andamio-app-v2#700` (the wire-format contract issue).

### Fixed
- `andamio dev login` (browser flow) callback handler now matches the POST + JSON wire contract that `Andamio-Platform/andamio-app-v2#699` ships. The originally-planned GET + query-string handler returned 405 to the app's `fetch(..., { method: "POST", body: JSON.stringify(...) })` call and produced a `callback_failed` page in the browser, leaving the operator with `Waiting for authentication...` until the 5-minute timeout fired. The new handler accepts `POST /callback` with `Content-Type: application/json`, decodes `DevCliSuccessPayload` (`dev_jwt`, `dev_jwt_expires_at`, `dev_refresh_token`, `dev_refresh_token_expires_at`, `alias`, `address`, `state`) or `DevCliErrorPayload` (`error`, `state`), gates on a CSRF state token first, validates required fields, and persists the dev slot exactly as before. Defense-in-depth additions over the GET variant: 64 KiB body cap (`http.MaxBytesReader`), `DisallowUnknownFields` on the JSON decoder (catches future contract drift), and an `Origin`-header allow-list derived from `cfg.BaseURL` that rejects browser-originated POSTs from any origin other than the corresponding `.app.` URL. Loopback diagnostics (`curl http://127.0.0.1:<port>/callback`) still work — only browser-originated POSTs with a mismatched `Origin` are rejected. The previously-shipped browser flow was never functional end-to-end against preprod, so no operator workflow is broken by this change; this fixes the end-to-end break before it can ship in a tagged release. Closes #113. Wire-format source of truth: `andamio-app-v2/src/lib/cli-auth-params.ts`.

### Changed
- `andamio dev login` no longer marks `--skey`, `--alias`, and `--address` as required at the cobra layer. The new no-flags invocation is now valid (it triggers the browser flow above). The dispatcher discriminator is `cmd.Flags().Changed()` — not empty-string equality — so `andamio dev login --skey ""` (from an unset shell variable) correctly routes to the headless branch where `LoadSigningKey` surfaces the real "empty skey" problem to the operator, rather than silently opening a browser the script didn't ask for. Partial-flag invocations (any subset of the three flags set) now return an application-level error naming the specific missing flag(s) AND both modes, so the operator can fix forward in either direction. **Backward-compatibility note for automation:** scripts that previously relied on cobra's exit-1 flag-validation error to short-circuit when `--skey`/`--alias`/`--address` were unset must now pass all three flags explicitly (headless mode) OR omit all three (browser mode); the in-between state is the new partial-flag error.
- `andamio dev login --output json` envelope shape change for the **browser-flow** path only. The new wire contract (`Andamio-Platform/andamio-app-v2#699`'s `DevCliSuccessPayload`) does not carry `dev_id`, `tier`, or `key_hash`, so browser-flow envelopes now omit all three (`omitempty` JSON tags). Headless `andamio dev login --skey … --output json` continues to populate all three fields from the gateway response and is unchanged. Scripts that need `dev_id` / `tier` / `key_hash` after a browser-flow login should call `andamio dev status --output json` (a separate enhancement could populate them via `/v2/auth/developer/account/me` if the operator UX warrants it; tracked separately).

## [0.13.0] - 2026-05-22

### Added
- `andamio teacher assignments list` (text mode) now renders a `Status` column populated from `content.commitment_status` — the raw API enum, displayed verbatim with no aliasing. Operators can see at a glance whether each row is `AWAITING_SUBMISSION`, `SUBMITTED`, `ACCEPTED`, `REFUSED`, `CREDENTIAL_CLAIMED`, `LEFT`, or transient `PENDING_TX_*`. The column width is dynamic with a 20-rune floor so future enum additions are never truncated. Rows from the no-`--course` summary (which lacks the nested status field) render `"—"` as a placeholder rather than blanking the cell; re-run with `--course <id>` to get the DB status. JSON output already passed the gateway envelope through verbatim and is unchanged — a regression test now pins that contract so a future struct-decode refactor can't silently drop nested `commitment_status` or `on_chain_status`. Closes #93.

### Fixed
- `andamio apikey usage` and `andamio apikey profile` no longer return `401 "Authorization header with Developer JWT required"` against the live gateway. These commands routed through the JWT-stripping `getAPIKeyJSON` helper (sending only `X-API-Key`), but the gateway moved `/api/v2/apikey/developer/*` behind `developerJWTAuth` — the same **dual-credential** stack as `/api/v2/keys`: `V2AuthMiddleware` requires `X-API-Key`, then `developerJWTAuth` requires `Authorization: Bearer <devJWT>`. With only the API key on the wire, the second middleware always 401'd, leaving these two commands unreachable by any user regardless of how they authenticated. They now route through the shared `devKeysClient` (preserves `X-API-Key`, promotes `DevJWT` into the JWT slot) — the identical correction shipped for `dev keys` in 0.12.1. Both `auth login --api-key <key>` AND `dev login` are now required preconditions; an empty dev slot short-circuits with an actionable `andamio dev login …` hint instead of a raw gateway 401. Regression tests in `cmd/andamio/apikey_test.go` pin the dual-credential contract on the wire (dev JWT in `Authorization`, api key in `X-API-Key`, wallet JWT does not leak) and the no-dev-auth remediation message.

## [0.12.1] - 2026-05-07

### Fixed
- `andamio dev keys list|create|delete` no longer return 401 against the live gateway. The 0.12.0 implementation cleared `APIKey` from the cloned cfg before sending requests to `/api/v2/keys`, mirroring the `cmd/andamio/apikey.go` "single-credential isolation" pattern. That pattern was incorrect for this surface: the gateway middleware stack on `/api/v2/keys` is **dual** — `V2AuthMiddleware` validates `X-API-Key` for app-level auth and billing, then `developerJWTAuth` validates the developer JWT. Sending dev-JWT alone fails at the first middleware. The clone now preserves `APIKey` and only promotes `DevJWT` into the `UserJWT` slot so both `X-API-Key` and `Authorization: Bearer <devJWT>` ride on the wire. The previous "tests pin no-X-API-Key" assertions in `cmd/andamio/dev_keys_test.go` are flipped to assert the dual-credential contract instead. Both `auth login --api-key <key>` AND `dev login` are now required preconditions for `dev keys` commands; the gateway returns its own 401 if `X-API-Key` is empty.

## [0.12.0] - 2026-05-06

### Security
- `internal/config.Save` is now atomic: writes go to a sibling tempfile (`os.CreateTemp` with `O_CREAT|O_EXCL` + explicit `0600`), then `os.Rename` onto the canonical path. Replaces the prior `os.WriteFile + os.Chmod` sequence, closing two failure modes the chmod backstop alone could not: **(1)** the TOCTOU window where secret bytes (`UserJWT`, `DevJWT`, `DevRefreshToken`) touched disk under a previously-relaxed mode (e.g., 0644 from a manual chmod or a non-Unix backup restore) before chmod tightened — a co-tenant polling the path could read the secrets in the microsecond gap; **(2)** concurrent-writer corruption where parallel `Save` calls (CI matrix, double-shell `dev refresh`) interleaved bytes via WriteFile's truncate+write and produced malformed JSON, locking subsequent `Load` calls out. Rename is atomic on POSIX same-filesystem and inherits the tempfile's 0600. Tempfile is cleaned up on any error path so a failed save leaves no garbage. Regression tests in `internal/config/config_test.go` cover concurrent writers (20 goroutines, well-formed JSON + atomic value), tempfile-not-leaked-on-success, and the existing 0600 + reset-permissions guards. Closes #84 item 1.
- **Env-sourced credentials are no longer persisted to disk** on subsequent `Save`. Previously, `ANDAMIO_DEV_REFRESH_TOKEN` (and `ANDAMIO_JWT`, `ANDAMIO_DEV_JWT`) injected by ephemeral CI/CD agents would be written to `~/.andamio/config.json` on every successful command — defeating the documented "ephemeral" contract and leaking the credential to container layers, forensic images, etc. `Load` now snapshots the env values into an unexported `envInjected` field; `Save` strips fields whose current value still matches the snapshot. **Rotation keeps working** — when `dev refresh` mutates `cfg.DevRefreshToken` to the gateway-rotated value, the new value differs from the snapshot and is persisted normally so subsequent CLI commands in the same job can use it. Non-credential env overrides (`ANDAMIO_SUBMIT_URL`, `ANDAMIO_SUBMIT_HEADERS`) are intentionally NOT tracked — they're configuration, not secrets, and persisting them is the documented behavior. Closes #84 item 2.

### Added
- `andamio dev login|logout|refresh|status` — new top-level `dev` subcommand tree for developer-portal authentication, parallel to (and independent of) the existing `user` login. Wires onto andamio-api #410's CIP-30 signature-verified developer-login surface — the legacy lookup-only `/v2/auth/developer/account/login` is intentionally skipped (it returns 410 Gone behind the gateway's kill-switch flag and does not satisfy the wallet-ownership requirement) (#80).
  - `dev login --skey <path> --alias <name> --address <bech32>` mints an RS256 developer JWT via a headless CIP-8 nonce-signing flow: opens a 5-min session at `/v2/auth/developer/login/session` keyed to `(alias, wallet_address)`, signs the returned nonce with the local `.skey`, and posts the signature to `/v2/auth/developer/login/complete` to receive a 60-minute JWT plus a 30-day single-use rotation refresh token. Wallet-scoped (user) JWTs are not accepted by the developer-JWT middleware and vice versa, so the dev JWT lives in a distinct config slot (`dev_jwt`) that does not clobber the wallet/user JWT.
  - `dev refresh` rotates the JWT using the stored refresh token via `/v2/auth/developer/token/refresh` — the rotation is single-use server-side, so the CLI updates both stored tokens in lockstep. A 401 on refresh (token expired, revoked, or already rotated) bubbles as a typed `*apierr.AuthError` with a re-login hint inline.
  - `dev logout` clears the entire dev slot — JWT, refresh token, alias, ID, tier, key hash. Gate matches command intent: clearing fires when **either** `dev_jwt` **or** `dev_refresh_token` is persisted, so a stranded refresh token (env-override path, manual config edit, expired-but-not-refreshed JWT) still gets wiped. Independent of `user logout`.
  - `dev status` reports JWT expiry, refresh-token expiry, tier (e.g. `pioneer`), and alias/ID. Two clocks are surfaced separately in both text and JSON envelopes (`jwt_expires_at`/`refresh_token_expires_at`, plus `*_expired` and `*_remaining_seconds` for scriptable branching).
  - **`--output json` envelopes** (the scripting surface):
    - `dev login` emits `{alias, dev_id, tier, key_hash, jwt_expires_at, refresh_token_expires_at}` via the typed `devSessionResult` struct. JWT and refresh-token bodies themselves are deliberately absent — they belong only on disk, not on stdout. A regression test asserts the absence.
    - `dev refresh` emits the same `devSessionResult` shape with `key_hash` omitted (refresh does not re-sign). All three commands (`login`, `refresh`, `status`) agree on the `refresh_token_expires_at` key name so scripts can reuse the same path.
    - `dev status` emits `{api_key_set, base_url, dev_authenticated, refresh_token_stored, dev_alias?, dev_id?, dev_tier?, dev_key_hash?, jwt_expires_at?, jwt_expired?, jwt_remaining_seconds, refresh_token_expires_at?, refresh_token_expired?, refresh_token_remaining_seconds}`. The `*_expired` `*bool` is present iff the timestamp parsed. `*_remaining_seconds` is **always present** so sub-second windows surface as 0 instead of being conflated with "no signal" — branch on `*_expired` to disambiguate "fully expired" from "not parseable". Branch on `dev_authenticated` first.
    - `dev logout` emits `{cleared: bool}` so cleanup pipelines can branch on whether credentials were actually removed (`true`) vs. nothing was stored (`false`).
  - Runtime override: `ANDAMIO_DEV_JWT` and `ANDAMIO_DEV_REFRESH_TOKEN` env vars (parallel to `ANDAMIO_JWT` for the user slot). The refresh-token override lets ephemeral CI/CD agents inject a rotation credential at job start, run `dev refresh` once, and read the rotated token from the resulting config — no commit-the-token-to-the-image antipattern needed.
  - 401 on `dev refresh` (refresh token expired, revoked, or already rotated) now clears the entire dev slot and persists, so subsequent `dev status` reports the truth instead of pointing at a server-side-dead refresh token. Other `AuthError` statuses (403) bubble unchanged — they may be transient policy decisions, not credential death.
  - 401 on `dev login` `/complete` now hints at the most likely root cause: "developer authentication failed (likely the wallet address does not match the .skey signing key — re-check --address and --skey)". The typed `*apierr.AuthError` remains reachable via `errors.As` for callers that branch on it.
  - `dev login` pre-checks the gateway-supplied session expiry locally before posting `/complete`. A signing operation that outlives the 5-min server window (slow hardware wallet, OS sleep) now surfaces a clear "session expired during signing" error instead of misleading the user with the address/`.skey` mismatch hint.
- `Config.DevJWT`, `Config.DevJWTExpiresAt`, `Config.DevAlias`, `Config.DevID`, `Config.DevKeyHash`, `Config.DevTier`, `Config.DevRefreshToken`, `Config.DevRefreshTokenExpiresAt` fields on the persisted CLI config; `Config.HasDevAuth()` and `Config.ClearDevAuth()` helpers mirror the user-side equivalents and clear only the dev slot when called (#80).
- `andamio dev keys list|create|delete` — wraps andamio-api's `/v2/keys` developer-facing surface (added in #410). All three endpoints require the developer JWT minted by `dev login`; the gateway's `developerJWTAuth` middleware rejects wallet/user JWTs and bare api-keys. Unified mainnet + preprod listing (mainnet entries lack `last4` from legacy storage). `delete <id>` returns 204 on success; 404 indistinguishably means "not found" or "not owned by you" per the gateway's threat model — error message names both possibilities. The CLI also rejects malformed ids client-side (UUID-format check + `url.PathEscape`) before they hit the wire, so `dev keys delete 'foo?evil'` and `dev keys delete '../auth'` return a clean validation error instead of confusing 4xx responses or, worse, targeting a different resource than the user named. Stable error codes (`tier_limit_exceeded` 429, `invalid_environment` 422, `preprod_routing_disabled`/`preprod_unavailable` 503) preserved verbatim in error messages so scripts can branch on them. Routing isolation: clones the loaded cfg with `APIKey` cleared and `DevJWT` promoted into `UserJWT` so only `Authorization: Bearer <devJWT>` rides on the wire — no dual-credential request that the middleware would reject. Mirrors the existing `apikey.go` clone pattern. (#80, PR-B).
  - **`--output json` envelopes** (the scripting surface):
    - `dev keys list` emits `{keys: [{id, name, environment, last4, created_at}]}` — gateway `ListKeysResponse` shape passed through verbatim. Mainnet entries have `last4: ""`.
    - `dev keys create` emits `{id, name, environment, key, last4, created_at}` via the typed `devKeysCreateResponse` struct. The `key` field carries the raw API key — this is the **only** command in the dev tree that surfaces a credential on stdout, deliberately departing from `dev login`/`dev refresh` because the gateway makes the raw value unrecoverable. Text mode keeps the raw key on stdout and routes the WARNING + metadata to stderr so `andamio dev keys create … | pbcopy` captures the key alone. JSON mode also emits the WARNING + metadata to stderr (so a human running `--output json` interactively for a one-off still sees the one-time-use disclaimer); scripts that want clean stderr pipe `2>/dev/null`. The `key` field is typed as `devRawKey` (a string-aliased type with `slog.LogValuer` returning `"[redacted]"`) so future slog instrumentation cannot accidentally log the secret — JSON serialization and text printing are unaffected.
    - `dev keys delete` emits `{id, deleted: true}` via the typed `devKeysDeleteResult` struct. 404s surface as a returned error (with the "not found OR not owned" disambiguation) rather than `deleted: false`.
- `Client.Delete(ctx, path, result)` — new HTTP client method for resource-revoke endpoints. Mirrors `Post`/`Put`'s shape: pass `nil` for 204 No Content endpoints (the common case — `DELETE /v2/keys/{id}` is one), pass a struct pointer for 200-with-body endpoints. Returns nil on any 2xx. Used by `dev keys delete`; reusable by future revoke surfaces.
- `project manager qualified-contributors --project-id <id>` — list aliases qualified to commit to a managed project. Wraps gateway `GET /api/v2/project/manager/contributors/get-qualified` (andamio-api v2.3). Text mode prints one alias per line to stdout; JSON mode passes through the `{projectId, aliases, totalCount, truncated}` envelope. Server-capped at 500 aliases — text mode emits a stderr warning when `truncated=true`. Error messages: 403 → "not a manager of project <id>", 404 → "project <id> not found", 502 → "scan temporarily unavailable, retry later" (#70).
- `apierr.AuthError.HTTPStatus` field carrying the originating 401/403 status code. Lets callers branch on authentication-vs-authorization failures without substring-matching `Message`. Backward compatible: hand-built `&apierr.AuthError{Message: "..."}` literals default the new field to zero (#70).
- `course import --show-payload` (and `course import-all --show-payload`) — emit the full Tiptap JSON payload on `--dry-run`. Default dry-run is now summary-only; scripts that previously had to `tail -20` past hundreds of lines of JSON to reach the summary no longer need to. When `--show-payload` is set, the payload prints to stderr (not stdout) so piped JSON consumers remain unaffected (#61).
- `CHANGELOG.md` at the repo root as the source of truth for user-facing release notes (#67).
- `andamio --version --output json` emits `{version, commit, built}` as structured JSON. `commit` is the 7-character short form matching the plain-text `--version` output; `built` is the verbatim ldflag-injected timestamp (RFC3339 UTC for goreleaser builds; `"unknown"` for dev builds without ldflags). Plain-text `--version` output now uses the same 7-character short commit for both release and dev builds (#67).
- `scripts/release.sh` preflight check that warns when the target version has no heading in `CHANGELOG.md` before tagging (#67).
- `apierr.ConflictError` typed error for HTTP 409 responses. Surfaced by `internal/client.Get`/`Post`/`Put` so callers can use `errors.As(err, &conflict)` instead of string-matching gateway error bodies (#64, #68).
- `apierr.ServerError` typed error for HTTP 5xx responses. Carries the raw status code so retry classifiers can branch on server-side failure without parsing error strings (#65).
- `apierr.BackpressureError` typed error for HTTP 408/425/429. Carries the parsed `Retry-After` hint when present so retry backoff can honor server-supplied pacing (#65).
- `Client.PostWithRetry` for opt-in bounded retries on idempotent POST calls. Retries transient network errors, 5xx responses, and 408/425/429 backpressure signals (honoring `Retry-After` when present); never retries 4xx semantic failures (401/403/404/409). Default schedule: 3 attempts total with exponential backoff + ±20% jitter (#65).
- `Client.SetOnRetry` for registering a callback fired between retry attempts. Lets the cobra layer log "retrying..." progress to stderr without `internal/client` taking a dependency on `internal/output` (#65).
- `RegisterModuleEnvelope` typed struct is the single source of truth for the `course teacher register-module` `--output json` contract. Replaces three hand-rolled `map[string]interface{}` literals that previously drifted against the docstring and Long help. Scripts should branch on `.action`; `.status` and `.slt_hash` now reflect gateway canonical values on the `already_registered` branch (#66).

### Changed
- `project manager commitments --project-id <id>` now reflects `andamio-api` v2.3 semantics: the gateway returns **all** task commitments — pending review and already-assessed (with evidence, evidence hash, assessor, and decision) — for the manager's project. Pre-v2.3 the endpoint returned only pending rows. The `--project-id` flag remains client-side required (`MarkFlagRequired` was always enforced); the gateway now also rejects missing `project_id` server-side with `400 project_id is required`. The `--output json` envelope passes the gateway response through verbatim, so callers can filter by `content.commitment_status`, `source`, or `task_outcome` with `jq`. **No `--output json` schema break** — fields are added (evidence + decision details on assessed rows), none removed. Fixture: `internal/client/testdata/v2-3-manager-commitments-list-response.md` (#78).
- `project manager commitments` text-mode columns repaired. The pre-v2.3 column keys (`content.title` and `commitment_id`) referenced fields the gateway never populates on `ManagerCommitmentItem`, so text mode rendered empty cells regardless of input. Replaced with `submitted_by` (title) + `task_hash` (id) — both top-level required fields on every row regardless of pending/assessed/source. Empty-result message updated from "No pending assessments found." to "No commitments found." (#78).
- **Breaking (`--output json` consumers of `course teacher register-module`):** the response is now wrapped in an envelope `{action, status, slt_hash, advanced_from, response}`. Gateway fields that were previously returned at the top level are now nested under `.response`. Scripts that branch on gateway fields must read them under `.response.*`. The `action` field (`"registered"` / `"advanced"` / `"already_registered"`) is the new branching key (#57, #63).
- `course teacher register-module` is now idempotent on `slt_hash` match. A duplicate-module 409 from the gateway no longer fails: if the existing module is in `DRAFT` with a matching hash, it is advanced to `APPROVED`; if already `APPROVED`/`PENDING_TX`/`ON_CHAIN` with a matching hash, it exits 0 as a no-op; hash mismatches still exit non-zero and point at `delete-module` (#57, #63).
- `isModuleAlreadyExistsError` migrated from pure string matching to a three-gate check: `errors.As(*apierr.ConflictError)` + `"already exists"` body substring + `"course_module_code"` body substring. Closes out the tech-debt TODO left by #63 and applies Prevention Strategy #2 from `docs/solutions/feature-implementations/cli-course-module-management-commands.md` (#64, #68).
- `internal/client` methods (`Get`/`Post`/`Put`) now take `context.Context` as their first argument. Cobra handlers pass `cmd.Context()` so Ctrl-C cancels in-flight gateway requests instead of waiting for the 30s wall-clock timeout. Root-level `signal.NotifyContext` wiring in `main.go` ensures every subcommand inherits a cancellable context (#65).
- `register-module` recovery now tolerates transient gateway failures. The teacher-modules-list lookup that runs after a 409 conflict retries up to 3 times on 5xx or network errors before giving up. Users may see a brief "retrying..." note on stderr during recovery (suppressed in `--output json` mode); scripts that strictly parse stderr content should note the possible new lines (#65).
- **Cosmetic JSON ordering (`course teacher register-module` with `--output json`):** envelope keys now emit in declaration order (`action, status, slt_hash, advanced_from, response`) rather than alphabetical order (`action, advanced_from, response, slt_hash, status`). Consumers parsing JSON with `jq` / `JSON.parse` see identical data; byte-for-byte output-diff consumers will see a diff. Same five keys, same types, same null semantics (#66).
- `course teacher register-module` `--output json` envelope's `slt_hash` on the `already_registered` branch now reflects the canonical stored hash (from the teacher modules list) rather than echoing the supplied input. A caller that registers with `"ABC123"` against a module stored as `"abc123"` now sees `.slt_hash == "abc123"` in the envelope, matching what `course modules --output json` returns for the same module. The `registered` and `advanced` branches continue to fall back to the supplied hash when the gateway response is minimal (today's observed behavior) — the asymmetry is documented; full gateway-state population on those branches lights up automatically when real preprod fixtures land (#66, todo #021).

### Fixed
- `course teacher register-module` idempotency recovery now fires correctly. The gateway returns HTTP 400 (not 409) for `DUPLICATE_CODE`, so the typed-`ConflictError` gate was silently failing. `isModuleAlreadyExistsError` now layers a body-token fallback that matches `"already exists"` + `"course_module_code"` regardless of status code, with a stderr warning about the status drift. Strict 409 path remains primary; fallback is a belt-and-braces bridge until andamio-api is fixed. Fixture: `internal/client/testdata/preprod-duplicate-module-response.md` (todo #021).
- `andamio --version --output JSON` (uppercase or mixed-case) now emits JSON instead of silently falling through to text. `buildVersionOutput` uses `strings.EqualFold` for the JSON match — Cobra's `--version` path bypasses `output.SetFormat` (which lowercases), so the check has to do the normalization itself. Non-`json` values (xml/csv/markdown/invalid) still fall through to text; test pins this behavior so future strict-validation work is a deliberate change (todo #024).
- `scripts/release.sh` preflight now hard-blocks when `## [Unreleased]` has content but no `## [$VERSION]` heading exists — the "maintainer accumulated bullets under Unreleased but forgot to rename the heading" failure mode. Empty Unreleased still soft-prompts as before (todo #026).
- `user status` no longer prints `User ID: undefined` when the browser wallet-auth callback returned a literal `"undefined"` or `"null"` URL query value. New `sanitizeCallbackValue` helper drops those JavaScript-style literals (plus pure whitespace) at the store site, so historic configs don't leak them either. The `--output json` envelope already used `omitempty` on `user_id`; sanitization keeps the JSON output aligned with the text output (#60).
- `course import` now errors loudly when the gateway reports 0 SLTs created AND 0 updated but the local module had SLTs to apply. Previously this silently succeeded with `slts_created: 0`, which also caused all subsequent lesson imports to no-op (no SLT slots to attach to). The guard fires only when SLTs were sent (module not locked) and is bypassed on `--dry-run` (#62).

## [0.11.2] - 2026-04-08

### Fixed
- `slt_hash` lookup now finds the hash when it's nested under `content.course_module_code` in the API response, restoring correct behavior for courses with merged on-chain modules.
- Task content larger than 64 bytes is now serialized with `PlutusTx` chunked CBOR encoding, matching the contract-side expectation for long task payloads.

## [0.11.1] - 2026-04-07

### Fixed
- Lesson, intro, and assignment fetches now use the teacher endpoint for draft modules. The user-scoped GET endpoints silently return empty for unpublished content; the teacher endpoint returns both draft and on-chain modules.

## [0.11.0] - 2026-04-06

### Added
- Tables are now supported when importing lesson/assignment Markdown into Tiptap — multi-column content renders correctly in the app after import.

### Fixed
- `project_credential_claim` TX builds now correctly resolve `task_hash` when the task was registered from an on-chain source.

### Changed
- `draft-before-mint` workflow: `course import --create` explicitly marks new modules as `DRAFT` until the on-chain mint is confirmed, replacing the previous implicit flow. `task_hash` metadata is now attached automatically during draft creation.

## [0.10.2] - 2026-04-03

### Added
- `project task compute-hash` and `course credential compute-hash` commands for computing task/SLT hashes locally without requiring authentication.
- `compute-hash` is also accessible as a verification step in the `verify-hash` flows.

## Earlier releases

Release notes for `v0.10.1` and earlier are available on GitHub Releases: <https://github.com/Andamio-Platform/andamio-cli/releases>. Tags go back to `v0.5.0` (2026-03-20). Noteworthy themes across the early releases:

- **v0.10.0 → v0.10.1** (2026-03-31 → 2026-04-01) — project task lifecycle improvements, hash-related fixes.
- **v0.9.x** (2026-03-24 → 2026-03-27) — project task management commands, commitment flows.
- **v0.8.x** (2026-03-23) — `andamio course export`/`import` improvements, `course create` scaffolding.
- **v0.6.0 → v0.7.0** (2026-03-21 → 2026-03-23) — early content-import work, goldmark/Tiptap converter.
