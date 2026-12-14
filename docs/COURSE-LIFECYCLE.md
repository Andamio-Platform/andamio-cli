# Course Lifecycle

Step-by-step guide for creating and managing courses with the Andamio CLI, ensuring on-chain and off-chain (database) state stay in sync throughout.

For the underlying transaction pipeline and recovery procedures, see [TX-LIFECYCLE.md](TX-LIFECYCLE.md).

## Prerequisites

Before starting, configure the CLI with all required credentials:

```bash
# Store your API key (read access)
andamio auth login --api-key <your-api-key>

# Authenticate with your wallet (edit access)
andamio user login

# Set the Cardano submit endpoint (the full submit route of any submit API
# that accepts raw CBOR; see "Submitting transactions" in the README)
andamio config set-submit-url https://<your-submit-api>/tx/submit

# If your submit provider needs an API key, set its header
andamio config set-submit-header <header-name> <your-api-key>
```

You also need a Cardano `.skey` file for signing transactions.

Verify your setup:

```bash
andamio user status
andamio config show
```

## Module Status Lifecycle

Modules move through three states. Understanding these states is critical for knowing which operations are allowed at each stage.

```
DRAFT --> APPROVED --> ON_CHAIN
```

Since Andamio API 2.6.0, `ON_CHAIN` is read from chain rather than stored. A module reads `ON_CHAIN` once andamioscan lists a minted module with the same SLT hash. No command sets it, and `update-module-status` accepts only `DRAFT` and `APPROVED`.

| Status | SLTs editable? | Content editable? | How it transitions |
|--------|---------------|-------------------|-------------------|
| **DRAFT** | Yes | Yes | Created by `course import --create`. Full import works. |
| **APPROVED** | No (locked) | Yes | Set by `register-module`, or by `update-module-status --status APPROVED --slt-hash <hash>`. |
| **ON_CHAIN** | No (locked) | Yes | Read from chain once the module is minted and andamioscan lists it with a matching SLT hash. Its SLTs are the ones on chain. An on-chain module cannot return to DRAFT. |

Once SLTs are locked, `course import` skips sending SLT data to avoid `SLT_LOCKED` errors. Lessons, introduction, and assignment content remain editable at all statuses.

## Course Creation Workflow

### Step 1: Create course on-chain

Mint the course instance on Cardano. The `tx run` command handles the full build-sign-submit-register-poll pipeline.

```bash
andamio tx run /v2/tx/instance/owner/course/create \
  --body '{"alias":"<your-alias>"}' \
  --skey ./payment.skey \
  --tx-type course_create \
  --instance-id <course-id> \
  --metadata title="My Course" \
  --metadata description="What the course teaches"
```

The build response includes the `course_id`. Save it -- every subsequent command references it.

`tx run` registers the transaction with the API, so the API writes the course record when the transaction confirms, with the `title`, `description` and `image_url` passed as `--metadata`. There is no separate register step.

**Verify**: Wait for `state: updated` in the poll output, confirming both chain and DB are in sync.

### Step 2: Set the rest of the course metadata (optional)

Change the title or description, or set what `--metadata` does not carry:

```bash
andamio course owner update --course-id <course-id> \
  --video-url "https://example.com/video.mp4" \
  --public
```

Flags: `--title`, `--description`, `--image-url`, `--video-url`, `--public`, `--live`. Only flags you include are sent.

`course owner register` is for recovery only: a course that exists on-chain but whose creation transaction was never registered with the API, or whose pending record expired. After `tx run` it answers 409 (already registered).

**Verify**: Confirm the course exists:

```bash
andamio course get <course-id>
```

### Step 3: Prepare module content locally

Create a compiled module directory with the following structure:

```
compiled/my-course/101/
  outline.md            # Required: frontmatter + SLT list
  lesson-1.md           # One per SLT
  lesson-2.md
  introduction.md       # Optional
  assignment.md         # Optional
  assets/               # Optional: images
    diagram.png
```

**outline.md** format:

```markdown
---
title: "Module 101: Foundations"
code: "101"
---

## SLTs

1. Describe the protocol architecture
2. Build a basic transaction
3. Verify credential hashes
```

`title` and `code` are the only `outline.md` frontmatter keys import reads.

Each `lesson-N.md` corresponds to the Nth SLT. The first `# Heading` in each file becomes the lesson title; the remaining content becomes the body.

To give a lesson a video, open its file with a `video_url` frontmatter block:

```markdown
---
video_url: "https://www.youtube.com/watch?v=dQw4w9WgXcQ"
---

# Describe the protocol architecture

Lesson body...
```

A URL sets the lesson's video, `video_url: ""` clears it, and a file with no `video_url` key keeps whatever the module already has. `video_url` is the only key a lesson file supports; another key or an invalid URL fails the import before anything is sent. The Andamio app embeds YouTube links only, so import warns on other URLs and still sends them. `course export` writes the block back for every lesson that has a video.

### Step 4: Import content to create a DRAFT module

Import the compiled directory. The `--create` flag creates the module if it does not already exist in the database:

```bash
andamio course import ./compiled/my-course/101 --course-id <course-id> --create
```

This command:
1. Parses `outline.md` to extract the module code, SLTs, and metadata.
2. Creates the module in **DRAFT** status.
3. Computes and stores the SLT hash (Blake2b-256 of the Plutus-encoded SLT list).
4. Uploads lessons, introduction, and assignment content.
5. Uploads any new images from `assets/` to the CDN.

Note the SLT hash from the output. You can also compute it independently:

```bash
andamio course credential compute-hash --file ./compiled/my-course/101/outline.md
```

**Verify**: Check that the module appears:

```bash
andamio course modules <course-id>
```

### Step 5: Mint the module on-chain

Mint the imported module. No status change comes first.

```bash
andamio course teacher mint-modules \
  --course-id <course-id> \
  --alias <your-alias> \
  --module-code 101 \
  --skey ./payment.skey
```

The command reads the module's SLTs from the record Step 4 created and builds the `modules_manage` body itself, so the SLT texts in the transaction are the imported ones, byte for byte. It computes the SLT hash first and refuses a module whose record carries a different `slt_hash`, one already `ON_CHAIN`, and one with no SLTs. `--module-code` is repeatable, and `--dry-run` prints the body without building anything. The command runs the same build, sign, submit, register and poll lifecycle as `tx run`.

The module that Step 4 imported is a DRAFT. A record stores its `slt_hash` only on approval, and the gateway matches the on-chain module to the record by that hash, so a minted DRAFT isn't linked until it's approved. The command prints the `register-module` command for each DRAFT, hash included: run it in Step 6 once the mint is confirmed. An APPROVED module reads `ON_CHAIN` once andamioscan indexes the mint.

**Verify**: A `state: updated` response means the gateway successfully matched and synced. Proceed to Step 7.

If the response shows `state: failed`, the gateway could not match the module. Proceed to Step 6.

If the TX fails to build or submit, nothing on the module changed. Fix the cause and submit again.

### Step 6: Register module

Run this after minting a DRAFT, with the command Step 5 printed. It checks the draft's SLTs against the hash and approves the module, which links it to the minted one. It also recovers a module that Step 5 returned `state: failed` for, such as one minted with `tx run` and a hand-written body.

Manually link them by providing the SLT hash:

```bash
andamio course teacher register-module \
  --course-id <course-id> \
  --module-code 101 \
  --slt-hash <hash-from-step-4>
```

This sets the module status to **APPROVED**, which locks SLTs.

### Step 7: Confirm the module is live

Since Andamio API 2.6.0, publishing writes nothing: a module is live when it is on chain. Confirm it from the module list. The module should read `module_status: ON_CHAIN` and `is_live: true`:

```bash
andamio course modules <course-id> --output json
```

`publish-module` still runs and changes nothing. It is not a liveness check: it stays quiet for any module with an SLT hash, including an `APPROVED` module that is not on chain yet.

### Step 8: Update content (ongoing)

After modules are published, you can continue updating lessons, introduction, and assignment content. SLTs are locked and will be skipped automatically.

```bash
andamio course import ./compiled/my-course/101 --course-id <course-id>
```

To import all modules in a course at once:

```bash
andamio course import-all ./compiled/my-course --course-id <course-id>
```

### Step 9: Quiz assignments (optional)

An assignment can be a quiz instead of a Tiptap document: a `{"type": "quiz", "version": 1, ...}` envelope stored in the assignment's `content_json`, which the Andamio app grades client-side. The gateway and db-api treat `content_json` as opaque, so publishing a quiz is an ordinary module update — but `course import` converts Markdown, so quizzes have their own path.

Publish a quiz file directly:

```bash
# Preview: validates the envelope, prints question count / threshold / ids, sends nothing
andamio course import-assignment <course-id> 101 quiz.json --dry-run

# Publish. The existing assignment's title, description, image_url and video_url
# are preserved; --title / --description override. A module with no assignment
# yet requires --title.
andamio course import-assignment <course-id> 101 quiz.json --title "Module Quiz"
```

Only the `assignment` key is sent — lessons, SLTs and the introduction are untouched. After the POST the module is re-fetched and `assignment.content_json` is deep-compared to the file; a mismatch, a degraded (206) read-back, or a read-back request that fails exits 1 with `kind: verify`, meaning the update was applied but could not be confirmed and should be inspected.

**Published modules.** Assignments are editable in any module status; only SLTs lock after DRAFT (db-api's aggregate update soft-skips SLTs on non-DRAFT modules and states that lessons, assignments and introductions remain editable). `import-assignment` therefore works on DRAFT, APPROVED and ON_CHAIN modules alike. This statement rests on the gateway and db-api source; see the release notes for the live verification status.

**In a module directory** the quiz lives at `assignment.quiz.json` in place of `assignment.md`. `course export` writes that file for a quiz module and no `assignment.md`; `course import` validates it and sends it back verbatim, so export followed by import of a quiz module is a server-side no-op. A directory holding both `assignment.md` and `assignment.quiz.json` is refused before any request. A file in that slot that is not a valid v1 quiz (for example an envelope from a newer app version) is preserved on disk but blocks re-import of the whole directory, lessons and introduction included, until it is valid.

Validation enforces the union of the two apps' rules (`src/lib/quiz/quiz-envelope.ts` in fcb-fan-engagement-app and in andamio-app-v2; see `testdata/quiz/SOURCE.md`). Every violated rule is reported, and there is no bypass flag.

## Assignment Commitment Lifecycle

Assignment commitments track a student's progress through a module. They use different status names and transitions from project task commitments.

```
AWAITING_SUBMISSION → SUBMITTED              (commit TX)
                      SUBMITTED → ACCEPTED / REFUSED  (assess TX)
                      SUBMITTED → LEFT                (leave TX)
ACCEPTED → CREDENTIAL_CLAIMED                (claim TX)
REFUSED  → SUBMITTED                         (resubmit via new commit TX)
```

The gateway reads the status from chain, so it changes once the transaction is on chain. There are no pending states. When the chain read fails, `commitment_status` and `assignment_outcome` are absent, meaning unknown: read the commitment again.

**Key difference from project tasks:** Assignments have **no separate evidence-update TX**. On-chain, commit and submit use the same redeemer, so evidence resubmission is a full new commit TX.

Terminal states (no further transitions):
- **CREDENTIAL_CLAIMED** — credential NFT claimed by student
- **LEFT** — student left the module voluntarily

## Assessing Submissions (Teacher)

Learners enrol, submit evidence and claim credentials in the [Andamio
app](https://app.andamio.io), which signs and submits their work in one flow.
From the CLI you observe those transitions and act on the one that is yours:
**assessment**.

A commitment moves through `AWAITING_SUBMISSION` → `SUBMITTED` → `ACCEPTED` /
`REFUSED` → `CREDENTIAL_CLAIMED`. Only the middle step is yours. Everything
below picks up at `SUBMITTED`.

### See what is waiting

```bash
andamio teacher assignments list --course <course-id>
```

The Status column shows each commitment's state. For scripting, filter to the
ones actually awaiting your judgement:

```bash
andamio teacher assignments list --course <course-id> --output json \
  | jq '.data[] | select(.content.commitment_status == "SUBMITTED")'
```

### Read what was submitted

```bash
andamio teacher assignments get <course-id> <module-code> <student-alias> \
  --output json | jq -r '.content.evidence_text'
```

Evidence comes in two shapes. Written work is a Tiptap document. A prompts
assignment (a written assignment asked in parts) stores a `prompts-evidence`
envelope with one answer per part. `content.evidence_text` is either one
rendered as Markdown, so read it for the prose. `content.evidence` is the raw
value, which is what the on-chain commitment hash is computed over; read that if
you are verifying a hash.

For a prompts assignment, `content.evidence_answers` lists each answer as
`{prompt_id, label, question, answer}`. To review a prompts module in a
spreadsheet, export it as CSV:

```bash
# one row per answer
andamio teacher assignments list --course <course-id> --module-code <module-code> \
  --output csv > answers.csv

# one row per student, one column per prompt
andamio teacher assignments list --course <course-id> --module-code <module-code> \
  --output csv --wide > answers-wide.csv
```

### Build the assessment transaction

Assessment is one transaction carrying every decision — accepts **and**
refuses. The transaction records your decision for every submission you
assessed, not only the passing ones.

```bash
andamio teacher assessment build \
  --course-id <course-id> \
  --alias <your-teacher-alias> \
  --decision student-01=accept \
  --decision student-02=refuse
```

Nothing is signed or submitted. You get the unsigned transaction alongside the
decision set it was built from, so you can check what you are about to approve.

For a large cohort, pass a file instead:

```bash
andamio teacher assessment build --course-id <course-id> --alias <you> \
  --decisions-file decisions.json --output json
```

```json
[
  {"alias": "student-01", "outcome": "accept"},
  {"alias": "student-02", "outcome": "refuse"}
]
```

### Sign and submit

Separate steps, deliberately — this is where a person approves what an agent
recommended:

```bash
andamio tx sign --tx <unsigned-tx> --skey ./payment.skey
andamio tx submit --tx <signed-tx>
```

If you want the whole lifecycle in one command instead, `tx run` still does
build → sign → submit → register → confirm:

```bash
andamio tx run /v2/tx/course/teacher/assignments/assess \
  --body '{"alias":"<you>","course_id":"<course-id>","assignment_decisions":[{"alias":"student-01","outcome":"accept"}]}' \
  --skey ./payment.skey \
  --tx-type assessment_assess
```

The assess transaction is the only way to record a decision. Once it is on
chain, an accepted learner claims their credential in the app. The commitment
reaches `CREDENTIAL_CLAIMED` on its own; nothing further is required from you.

## Verifying Hashes

SLT hashes are the link between on-chain modules and their database records. Use these commands to verify integrity.

### Compute hash from local content

From individual SLT flags:

```bash
andamio course credential compute-hash \
  --slt "Describe the protocol architecture" \
  --slt "Build a basic transaction" \
  --slt "Verify credential hashes"
```

From an outline file:

```bash
andamio course credential compute-hash --file ./compiled/my-course/101/outline.md
```

Add `--output json` for structured output including the hash, SLT count, and SLT texts.

### Verify against on-chain data

Compare locally computed hashes against the API-stored values for all modules in a course:

```bash
andamio course credential verify-hash <course-id>
```

This fetches each module's SLTs from the API, re-computes the hash, and reports mismatches.

## Troubleshooting

### `modules_manage` TX confirmed but module stuck in APPROVED

**Cause**: Since Andamio API 2.6.0, `ON_CHAIN` is read from andamioscan, so one of these holds:

- andamioscan has not indexed the transaction yet. Wait and check again.
- andamioscan is unavailable. The CLI prints the gateway's partial-data warning on stderr, and on-chain modules read `APPROVED` until it recovers.
- The SLT hash stored for the module does not match the module on chain. The SLT texts in a hand-written `tx run` body differed from the imported outline. `mint-modules` sends the record's own texts, so it cannot cause this.

**Fix**: Check the module and compare hashes:

```bash
andamio course modules <course-id> --output json
andamio course credential verify-hash <course-id>
```

If the hashes differ, the on-chain SLTs are the source of truth. Use `register-module` (Step 6) with the on-chain hash.

### "Module not found" after `modules_manage` TX

**Cause**: The gateway could not find a DB module with a matching SLT hash when the on-chain transaction confirmed. This happens when the module was never imported (no DB record), or the SLTs in the TX body do not match the imported SLTs.

**Fix**: Always import content first (Step 4), which computes and stores the hash, before minting on-chain (Step 5). `mint-modules` refuses a module with no record. With a hand-written `tx run` body, ensure its SLT texts exactly match the outline.

If the TX already confirmed, use `register-module` (Step 6) to manually link the records.

### "slt_index out of range"

**Cause**: The module was registered (status is APPROVED) but has no SLT records in the database. This can happen if `register-module` was called before content was imported.

**Fix**: If the module is not on chain yet, reset it to DRAFT, import content, then re-register. Since Andamio API 2.6.0 the gateway refuses to move an on-chain module back to DRAFT, because its SLTs are fixed on chain. For an on-chain module, re-import without the DRAFT step: lessons, introduction and assignment update, and SLTs are skipped.

```bash
andamio course teacher update-module-status \
  --course-id <course-id> \
  --module-code 101 \
  --status DRAFT

andamio course import ./compiled/my-course/101 --course-id <course-id>
```

### "course_module_code already exists" on register-module

**Cause**: A module with that code already exists in the database, created by a prior `course import --create` or a partial earlier run.

**Fix**: `register-module` is now idempotent on hash match. Re-running it is safe:

- If the existing module is in **DRAFT** with a matching `slt_hash`, `register-module` advances it to APPROVED and exits 0.
- If the existing module is already **APPROVED / ON_CHAIN** with a matching `slt_hash`, `register-module` exits 0 as a no-op.
- If the existing module's `slt_hash` does **not** match what you supplied, `register-module` exits non-zero and names both hashes. The escape hatch is destructive — delete and re-import with correct SLTs:

```bash
andamio course teacher delete-module --course-id <course-id> --module-code 101
andamio course import ./compiled/my-course/101 --course-id <course-id> --create
```

### TX confirmed but DB update failed

The transaction is on-chain but the database did not sync. This is the `failed` terminal state in the TX pipeline.

The gateway has automatic recovery mechanisms (retries, state healer, abandoned TX reconciler). Check the current status:

```bash
andamio tx status <tx-hash>
```

See [TX-LIFECYCLE.md](TX-LIFECYCLE.md) for detailed recovery procedures.

### SLTs differ between local content and on-chain

If `verify-hash` reports mismatches, the local SLTs were modified after minting. On-chain state is the source of truth. Update local content to match, or use `verify-hash --output json` to inspect the exact differences.

## Quick Reference

Recommended sequence for creating a course with modules:

| Step | Command | Result |
|------|---------|--------|
| 1 | `tx run .../course/create --metadata title=...` | Course minted on-chain, DB record created with its title |
| 2 | `course owner update` (optional) | Remaining course metadata stored in DB |
| 3 | Prepare `outline.md`, `lesson-N.md` files | Local content ready |
| 4 | `course import --create` | DRAFT module in DB with SLT hash |
| 5 | `tx run .../modules/manage` | Modules minted on-chain, read as ON_CHAIN once indexed |
| 6 | `course teacher register-module` | Link a minted DRAFT (or recover a failed match) |
| 7 | `course modules <course-id> --output json` | Confirms the module reads ON_CHAIN and live |
| 8 | `course import` (no `--create`) | Update content anytime (SLTs locked, content open) |

Key principle: **always create the DB record before the on-chain record**. The gateway matches them by SLT hash. If the DB module does not exist or has a different hash, the module does not read as ON_CHAIN until `register-module` links it.
