# Project Lifecycle

Step-by-step guide for creating and managing Andamio projects through the CLI. Projects follow the same transaction pipeline as courses (see [TX-LIFECYCLE.md](TX-LIFECYCLE.md)) but are simpler -- tasks replace modules, contributors replace students, and there is no SLT hash complexity.

## Prerequisites

Before starting, you need:

1. **API key** -- stored via `andamio auth login --api-key <key>`
2. **User JWT** -- obtained via `andamio user login` (browser wallet signing) or `andamio user login --skey <path> --alias <name>` (headless)
3. **Submit URL** -- configured via `andamio config set-submit-url <url>` (the full submit route of any submit API that accepts raw CBOR)
4. **Submit headers** -- if required by your submit provider: `andamio config set-submit-header <header-name> <your-api-key>`
5. **Signing key** -- a Cardano `.skey` file for transaction signing

Verify your setup:

```bash
andamio user status
andamio config show
```

## Project Creation Workflow

### Step 1: Create project on-chain

Build, sign, submit, and register the project creation transaction:

```bash
andamio tx run /v2/tx/instance/owner/project/create \
  --body '{"alias":"<your-alias>"}' \
  --skey ./payment.skey \
  --tx-type project_create \
  --instance-id <project-id>
```

The build response includes the `project_id`; with `--output json`, `tx run` prints it under `build_response`. Save it -- every subsequent command references it.

Wait for the command to report `updated` status. This means the transaction is confirmed on chain. See [TX-LIFECYCLE.md](TX-LIFECYCLE.md) for details on transaction states and recovery.

### Step 2: Register the project

Create the project record with its title and other metadata. The API checks that you are the project's on-chain owner.

```bash
andamio project owner register --project-id <project-id> \
  --title "My Project" \
  --description "A detailed description of the project" \
  --image-url "https://example.com/image.png"
```

`--title` is required. If the project is already registered (409), `register` updates it with the same fields instead, and in text output says so on stderr.

### Step 3: Update project metadata (optional)

Change the title, description or image later:

```bash
andamio project owner update --project-id <project-id> \
  --title "My Project" \
  --description "A detailed description of the project" \
  --image-url "https://example.com/image.png"
```

Only flags you include are sent -- omitted fields remain unchanged.

### Verify creation

```bash
andamio project get <project-id>
andamio project owner list
```

## Task Status Lifecycle

A task's status is stored only while the task is off chain. Once it is minted,
the API reads its status from chain.

```
DRAFT <--> APPROVED --(tasks_manage mints it)--> ON_CHAIN --> EXPIRED
```

| Status | Editable? | Meaning |
|--------|-----------|---------|
| **DRAFT** | Yes | Created off-chain. Can be updated or deleted via CLI. |
| **APPROVED** | No | Holds its task hash, ready to mint. `project task mint` approves each task it mints, with its hash. |
| **ON_CHAIN** | No | Minted on-chain. Read from chain. Immutable. |
| **EXPIRED** | No | On chain and past its expiration. Read from chain. |

A task record is linked to its task on chain only by its task hash, set with
`POST /v2/project/manager/tasks/batch-status` (`status: APPROVED` with
`set_task_hash`). Moving a task back to DRAFT keeps its hash. A task on chain
cannot return to DRAFT or change its hash.

A task stays APPROVED after it is removed on chain. Return it to DRAFT with
`project task return-to-draft` to update, delete or mint it again.

Import skips non-DRAFT tasks with a status-specific message.

## Task Management

Tasks are the work units within a project. They are created off-chain first, then minted on-chain when ready.

### Create tasks

```bash
andamio project task create <project-id> \
  --title "Fix login bug" \
  --lovelace 5000000 \
  --expiration 2026-06-01

andamio project task create <project-id> \
  --title "Write API documentation" \
  --lovelace 3000000 \
  --expiration 2026-07-01
```

### List tasks

```bash
# Manager view (includes draft tasks)
andamio project task list <project-id>

# Public view
andamio project tasks <project-id>
```

### Export tasks to local files

Export all tasks as Markdown files for local editing:

```bash
andamio project task export <project-id>
```

This creates a `tasks/<project-slug>/` directory with one Markdown file per task.

### Edit and reimport

After editing the exported Markdown files locally:

```bash
# Preview changes without applying
andamio project task import <project-id> --dry-run

# Apply changes
andamio project task import <project-id>
```

### Mint tasks on-chain

Once tasks are finalized, mint them on-chain by index:

```bash
andamio project task mint <project-id> \
  --alias <your-alias> \
  --index 1 --index 2 \
  --skey ./payment.skey
```

The command reads each DRAFT task's title, reward and expiration from its draft and builds the `tasks_manage` body itself. A task's title is its on-chain content and must be 140 characters or fewer; a task whose expiration has passed is refused. Each reward token's on-chain asset name is looked up in the token registry (`andamio token list`); a token missing from the registry, or matching more than one entry, is refused rather than guessed. `--deposit-lovelace` and `--deposit-token` set what your wallet adds to the project treasury in the same transaction. With neither, nothing is deposited and the treasury must already cover the rewards. `--dry-run` prints the body without building anything. The command runs the same build, sign, submit, register and poll lifecycle as `tx run`.

After signing and before submitting, the command sets each task's hash and approves it through `tasks/batch-status`, which links the task record to the task it mints. The API answers each task on its own: if any task's hash cannot be set, nothing is submitted and the command names each failed task with the API's reason. Tasks whose hash was set are APPROVED; run the same command again once the failures are fixed. An APPROVED task is minted only when the hash it holds is the one its data produces; a task already on chain is refused.

To write the body by hand instead, use `tx run`:

```bash
andamio tx run /v2/tx/project/manager/tasks/manage \
  --body '{"alias":"<your-alias>","project_id":"<project-id>","tasks":[...]}' \
  --skey ./payment.skey \
  --tx-type tasks_manage
```

### Update and delete draft tasks

```bash
# Update a task by index
andamio project task update <task-index> --project-id <project-id> \
  --title "Updated title" \
  --lovelace 8000000

# Delete a draft task
andamio project task delete <task-index> --project-id <project-id>

# Return a task that was removed on chain to draft
andamio project task return-to-draft <task-index> --project-id <project-id>
```

## Task Commitment Lifecycle

Task commitments track a contributor's progress on a task. They use different status names from course assignment commitments. The API reads a commitment's status from chain, so commitment lists include accepted, rewarded and left rows.

```
DRAFT → COMMITTED                    (evidence submitted on chain)
COMMITTED → ACCEPTED / REFUSED / DENIED   (manager assessment)
COMMITTED → ABANDONED                (contributor left)
ACCEPTED → REWARDED                  (credential claim, or a later submission)
REFUSED  → COMMITTED                 (resubmit)
```

`DRAFT` is evidence saved but not yet submitted on chain.

Terminal states (no further transitions):
- **REWARDED** — credential NFT claimed, task reward distributed from escrow
- **ABANDONED** — contributor left the task
- **DENIED** — manager permanently expelled the contributor; treasury assets clawed back

Assessment outcomes: `accept` (leads to REWARDED via claim), `refuse` (can resubmit), `deny` (permanent expulsion, terminal).

## Assessing Contributions (Manager)

Contributors discover projects, commit to tasks, submit evidence and claim
credentials in the [Andamio app](https://app.andamio.io), which signs and
submits their work in one flow. From the CLI you observe those transitions and
act on the one that is yours: **assessment**.

A commitment moves `COMMITTED` → evidence submitted → `ACCEPTED` / `REFUSED` /
`DENIED` → `REWARDED`. Only the assessment step is yours.

### Plan who can do the work

Before tasks go out, check who actually holds every prerequisite SLT:

```bash
andamio project manager qualified-contributors --project-id <project-id>
```

Capped at 500 aliases; `--output json` surfaces a `truncated` flag when the cap
was hit.

### See what is waiting

```bash
andamio project manager commitments --project-id <project-id>
```

This returns pending **and** already-assessed commitments. Filter to the ones
still needing your judgement — prefer the absence of a decision over matching
status strings, since the status enum can grow new transient values:

```bash
andamio project manager commitments --project-id <project-id> --output json \
  | jq '.data[] | select(.content.task_outcome == null)'
```

### Read what was submitted

Evidence rides on each commitment as `content.evidence`, a Tiptap document,
with `content.task_evidence_hash` alongside it for on-chain verification:

```bash
andamio project manager commitments --project-id <project-id> --output json \
  | jq -r '.data[] | "\(.content.submitted_by): \(.content.evidence)"'
```

### Assess on-chain

```bash
andamio tx run /v2/tx/project/manager/tasks/assess \
  --body '{"alias":"<your-alias>","project_id":"<project-id>","assessment_decisions":[...]}' \
  --skey ./payment.skey \
  --tx-type task_assess
```

To keep a person between the recommendation and the signature, split it:

```bash
andamio tx build /v2/tx/project/manager/tasks/assess --body '<...>' --output json
andamio tx sign --tx <unsigned-tx> --skey ./payment.skey
andamio tx submit --tx <signed-tx>
```

After you accept, the contributor claims their reward in the app. The
commitment reaches `REWARDED` on its own; nothing further is required from you.

## Verifying Task Hashes

Task hashes provide on-chain integrity verification. Use these commands to compute and verify hashes locally.

### Compute a hash from task content

```bash
andamio project task compute-hash \
  --content "Fix login bug" \
  --lovelace 5000000 \
  --expiration 2026-06-01
```

Or compute from a task file:

```bash
andamio project task compute-hash --file tasks/my-project/001-fix-login-bug.md
```

### Verify hashes against on-chain data

```bash
andamio project task verify-hash <project-id>
```

This compares the locally computed hashes against the on-chain values and reports any mismatches. A task whose hash cannot be recomputed (a reward token name that is not valid UTF-8, for example) is reported as unverifiable, with the reason in `error`, and is not counted as a mismatch.

## Troubleshooting

### TX confirmed but database not updated

The transaction reached `confirmed` state but never moved to `updated`. The gateway has automatic recovery mechanisms (state machine retries, state healer, abandoned TX reconciler). See the Recovery Procedures section in [TX-LIFECYCLE.md](TX-LIFECYCLE.md).

```bash
andamio tx status <tx-hash>
```

### Task hash mismatch

If `verify-hash` reports mismatches, the gateway self-heals by adopting on-chain hashes as the source of truth. No manual intervention is needed -- the mismatch will resolve on the next API read.

### Evidence submission fails

Check that your JWT session is still valid:

```bash
andamio user status
```

If the session has expired, re-authenticate:

```bash
andamio user login
```

### Task import fails

Ensure you are authenticated with a JWT (not just an API key) and that you have manager permissions for the project:

```bash
andamio user status
andamio project owner list
```

## Quick Reference

Recommended project lifecycle sequence from creation to contributor credential:

| Step | Role | Command | On-chain? |
|------|------|---------|-----------|
| 1 | Owner | `tx run .../project/create` | Yes |
| 2 | Owner | `project owner register --title ...` | No |
| 3 | Owner | `project owner update` (optional) | No |
| 4 | Manager | `project task create` | No |
| 5 | Manager | `project task export` / edit / `project task import` | No |
| 6 | Manager | `tx run .../tasks/manage` | Yes |
| 7 | Contributor | `tx run .../contributor/commit` | Yes |
| 8 | Contributor | `project contributor update --evidence-file` | No |
| 9 | Manager | `tx run .../tasks/assess` | Yes |
| 10 | Contributor | `tx run .../contributor/credential/claim` | Yes |

Steps 1, 6, 7, 9, and 10 are on-chain transactions that follow the 5-step pipeline described in [TX-LIFECYCLE.md](TX-LIFECYCLE.md). All other steps are off-chain API calls or local operations.
