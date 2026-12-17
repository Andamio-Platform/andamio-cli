package main

import (
	"context"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Andamio-Platform/andamio-cli/internal/cardano"
	"github.com/Andamio-Platform/andamio-cli/internal/client"
	"github.com/Andamio-Platform/andamio-cli/internal/config"
	"github.com/Andamio-Platform/andamio-cli/internal/output"
	"github.com/spf13/cobra"
)

const (
	tasksManageEndpoint = "/v2/tx/project/manager/tasks/manage"
	tasksManageTxType   = "tasks_manage"

	// taskBatchStatusPath sets a task's hash and moves it between DRAFT and
	// APPROVED.
	taskBatchStatusPath = "/api/v2/project/manager/tasks/batch-status"

	// maxProjectContentLength is the on-chain cap on a task's project_content,
	// which is its title.
	maxProjectContentLength = 140

	// millisecondEpochThreshold separates a seconds timestamp from a
	// milliseconds one (2000-01-01 in ms), as the Andamio app does.
	millisecondEpochThreshold = 946684800000
)

var projectTaskMintCmd = &cobra.Command{
	Use:   "mint <project-id>",
	Short: "Mint draft tasks on-chain (tasks_manage transaction)",
	Long: `Mint one or more DRAFT tasks on-chain. Name the tasks by index; the command
reads each task's title, reward and expiration from its draft and builds the
tasks_manage transaction body itself.

Each task's on-chain project_content is its title as stored, which must be 140
characters or fewer. A task whose expiration has passed is refused.

A task record is linked to the task minted on chain only by its task hash. The
command computes each task's hash and, after signing and before submitting,
sets it on the record and approves the task (POST
/v2/project/manager/tasks/batch-status, status APPROVED with set_task_hash).
If any task's hash cannot be set, nothing is submitted and the command names
each failed task with the API's reason. Tasks whose hash was set are APPROVED;
run the same command again once the failures are fixed. An APPROVED task is
minted only when the hash it holds is the one its data produces.

A reward token's on-chain asset name is looked up in the token registry by
policy id and name. A token missing from the registry, or matching more than
one registry entry, is refused rather than guessed. Check with: andamio token list

--deposit-lovelace and --deposit-token set deposit_value, what your wallet adds
to the project treasury in the same transaction. With neither, deposit_value
is sent empty and the treasury must already cover the rewards being minted.
The command prints the rewards the tasks lock, so you can choose a deposit.

This is an on-chain transaction. Like 'tx run', the command runs the full
lifecycle: build, sign with your local .skey, submit, register and poll for
confirmation. --skey defaults to the 'wallet create' default wallet.

Use --dry-run to print the request body without building anything.

Find task indexes with: andamio project task list <project-id>

Examples:
  andamio project task mint <project-id> --alias manager-01 --index 1 --skey ./payment.skey
  andamio project task mint <project-id> --alias manager-01 --index 1 --index 2 --deposit-lovelace 10000000
  andamio project task mint <project-id> --alias manager-01 --index 3 --dry-run --output json`,
	Args: cobra.ExactArgs(1),
	RunE: runProjectTaskMint,
}

func init() {
	projectTaskCmd.AddCommand(projectTaskMintCmd)

	f := projectTaskMintCmd.Flags()
	f.String("alias", "", "Your Manager alias (required)")
	projectTaskMintCmd.MarkFlagRequired("alias")
	f.IntSlice("index", nil, "Index of a DRAFT task to mint (repeatable, required)")
	projectTaskMintCmd.MarkFlagRequired("index")
	f.Int64("deposit-lovelace", 0, "Lovelace to deposit into the project treasury with this transaction")
	f.StringArray("deposit-token", nil, `Native asset to deposit (repeatable, format: "policy_id,asset_name,quantity")`)
	addManageTxFlags(projectTaskMintCmd)
}

// taskDataV2 is one entry of ManageTasksTxRequest.tasks_to_add. No omitempty:
// every key is sent, native_assets as [] when there are none.
type taskDataV2 struct {
	ProjectContent  string          `json:"project_content"`
	ExpirationPosix int64           `json:"expiration_posix"`
	LovelaceAmount  int64           `json:"lovelace_amount"`
	NativeAssets    [][]interface{} `json:"native_assets"`
}

// manageTasksBody is ManageTasksTxRequest. Every key is always sent.
type manageTasksBody struct {
	Alias              string          `json:"alias"`
	ProjectID          string          `json:"project_id"`
	ContributorStateID string          `json:"contributor_state_id"`
	TasksToAdd         []taskDataV2    `json:"tasks_to_add"`
	TasksToRemove      []taskDataV2    `json:"tasks_to_remove"`
	DepositValue       [][]interface{} `json:"deposit_value"`
}

// MintTaskSummary names each task in a mint body by its draft index, with the
// task hash its data produces on chain.
type MintTaskSummary struct {
	TaskIndex      int    `json:"task_index"`
	TaskHash       string `json:"task_hash"`
	LovelaceAmount int64  `json:"lovelace_amount"`
	// SetTaskHash is true when the record does not yet hold TaskHash as an
	// APPROVED task, so the command sets it before submitting.
	SetTaskHash bool `json:"set_task_hash"`
}

// mintTaskAsset is one native asset of a draft task reward.
//
// The manager tasks list names a draft's reward tokens by their decoded
// (display) name, not the hex asset name that goes on chain, so the hex is
// looked up in the token registry by resolveTaskAssetNames. Re-encoding the
// display name is not safe: a name that already looks like hex ("CAFE")
// would be taken as hex, and a registry entry's decoded name can be set
// freely when the token is registered.
type mintTaskAsset struct {
	PolicyID    string
	DisplayName string // as the tasks list names it
	AssetName   string // hex, valid once HexKnown
	HexKnown    bool
	Quantity    int64
}

// mintTaskSource is what task mint reads from one draft task.
type mintTaskSource struct {
	Index           int
	Status          string
	StoredHash      string // the record's task_hash; empty when it has none
	Title           string
	ExpirationPosix int64 // milliseconds
	LovelaceAmount  int64
	Assets          []mintTaskAsset
}

// assetClass renders a native asset the way the tx API names one:
// "<policy_id>.<asset_name_hex>", or the bare policy id for an empty name.
func assetClass(policyID, assetNameHex string) string {
	if assetNameHex == "" {
		return policyID
	}
	return policyID + "." + assetNameHex
}

// buildManageTasksBody builds the tasks_manage body that mints the given
// draft tasks and deposits the given value.
func buildManageTasksBody(alias, projectID, contributorStateID string, tasks []mintTaskSource, deposit [][]interface{}) (manageTasksBody, []MintTaskSummary, error) {
	if contributorStateID == "" {
		return manageTasksBody{}, nil, fmt.Errorf("project %s has no contributor_state_id (may not be on-chain yet)", projectID)
	}
	if deposit == nil {
		deposit = [][]interface{}{}
	}
	body := manageTasksBody{
		Alias:              alias,
		ProjectID:          projectID,
		ContributorStateID: contributorStateID,
		TasksToAdd:         make([]taskDataV2, 0, len(tasks)),
		TasksToRemove:      []taskDataV2{},
		DepositValue:       deposit,
	}
	summaries := make([]MintTaskSummary, 0, len(tasks))

	for _, t := range tasks {
		if !isMintableTaskStatus(t.Status) {
			status := t.Status
			if status == "" {
				status = "unknown"
			}
			return manageTasksBody{}, nil, fmt.Errorf("task %d is %s; only DRAFT tasks, and APPROVED tasks holding their task hash, can be minted", t.Index, status)
		}
		if t.Title == "" {
			return manageTasksBody{}, nil, fmt.Errorf("task %d has no title, which is its on-chain content", t.Index)
		}
		if n := utf8.RuneCountInString(t.Title); n > maxProjectContentLength {
			return manageTasksBody{}, nil, fmt.Errorf("task %d: its title is %d characters and the on-chain limit is %d. Shorten it with: andamio project task update %d --project-id %s --title \"...\"", t.Index, n, maxProjectContentLength, t.Index, projectID)
		}
		if t.ExpirationPosix <= 0 {
			return manageTasksBody{}, nil, fmt.Errorf("task %d has no expiration", t.Index)
		}
		if now := time.Now().UnixMilli(); t.ExpirationPosix <= now {
			return manageTasksBody{}, nil, fmt.Errorf("task %d expired at %s. Set a later one with: andamio project task update %d --project-id %s --expiration YYYY-MM-DD", t.Index, time.UnixMilli(t.ExpirationPosix).UTC().Format(time.RFC3339), t.Index, projectID)
		}
		if t.LovelaceAmount < 0 {
			return manageTasksBody{}, nil, fmt.Errorf("task %d has a negative lovelace amount", t.Index)
		}

		assets := make([][]interface{}, 0, len(t.Assets))
		hashAssets := make([]cardano.NativeAsset, 0, len(t.Assets))
		for _, a := range t.Assets {
			if !a.HexKnown {
				return manageTasksBody{}, nil, fmt.Errorf("task %d: the on-chain name of reward token %q was not resolved", t.Index, a.DisplayName)
			}
			if a.Quantity < 0 {
				return manageTasksBody{}, nil, fmt.Errorf("task %d has a negative quantity for asset %s", t.Index, assetClass(a.PolicyID, a.AssetName))
			}
			assets = append(assets, []interface{}{assetClass(a.PolicyID, a.AssetName), a.Quantity})
			hashAssets = append(hashAssets, cardano.NativeAsset{PolicyID: a.PolicyID, TokenName: a.AssetName, Quantity: uint64(a.Quantity)})
		}

		body.TasksToAdd = append(body.TasksToAdd, taskDataV2{
			ProjectContent:  t.Title,
			ExpirationPosix: t.ExpirationPosix,
			LovelaceAmount:  t.LovelaceAmount,
			NativeAssets:    assets,
		})

		hash, err := cardano.ComputeTaskHash(cardano.TaskData{
			ProjectContent: t.Title,
			ExpirationTime: uint64(t.ExpirationPosix),
			LovelaceAmount: uint64(t.LovelaceAmount),
			NativeAssets:   hashAssets,
		})
		if err != nil {
			return manageTasksBody{}, nil, fmt.Errorf("task %d: %w", t.Index, err)
		}
		// An APPROVED task was approved with its hash, by this command or
		// another client. Mint it only when that hash is the one its data
		// produces: otherwise the minted task could not be linked to it.
		approved := strings.EqualFold(t.Status, "APPROVED")
		if approved && t.StoredHash == "" {
			return manageTasksBody{}, nil, fmt.Errorf("task %d is APPROVED but holds no task hash, so the minted task could not be linked to it", t.Index)
		}
		if approved && !strings.EqualFold(t.StoredHash, hash) {
			return manageTasksBody{}, nil, fmt.Errorf("task %d is APPROVED with task hash %s, but its data hashes to %s. Minting it would create a task its record does not match", t.Index, t.StoredHash, hash)
		}
		summaries = append(summaries, MintTaskSummary{TaskIndex: t.Index, TaskHash: hash, LovelaceAmount: t.LovelaceAmount, SetTaskHash: !approved})
	}
	return body, summaries, nil
}

// buildDepositValue turns --deposit-lovelace and --deposit-token into a
// deposit_value list. Nothing to deposit is an empty list, never null.
func buildDepositValue(lovelace int64, tokens []TaskToken) ([][]interface{}, error) {
	if lovelace < 0 {
		return nil, fmt.Errorf("--deposit-lovelace must be non-negative, got %d", lovelace)
	}
	out := [][]interface{}{}
	if lovelace > 0 {
		out = append(out, []interface{}{"lovelace", lovelace})
	}
	for _, t := range tokens {
		q, err := strconv.ParseInt(t.Quantity, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid --deposit-token quantity %q", t.Quantity)
		}
		if q == 0 {
			continue
		}
		out = append(out, []interface{}{assetClass(t.PolicyID, t.AssetName), q})
	}
	return out, nil
}

// numberField reads an integer the gateway may send as a JSON number or a
// numeric string.
func numberField(m map[string]interface{}, name string) (int64, bool) {
	switch v := m[name].(type) {
	case float64:
		return int64(v), true
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		if err == nil {
			return n, true
		}
	}
	return 0, false
}

// taskSourceFromItem reads one entry of the manager tasks list
// (MergedTaskListItem).
func taskSourceFromItem(item map[string]interface{}) (mintTaskSource, bool) {
	idx, ok := numberField(item, "task_index")
	if !ok {
		content, _ := item["content"].(map[string]interface{})
		if content == nil {
			return mintTaskSource{}, false
		}
		if idx, ok = numberField(content, "task_index"); !ok {
			return mintTaskSource{}, false
		}
	}
	// A task index is non-negative and fits an int on every platform; an
	// out-of-range value from the gateway is unreadable, not truncated.
	if idx < 0 || idx > math.MaxInt32 {
		return mintTaskSource{}, false
	}
	src := mintTaskSource{Index: int(idx)}
	src.Status, _ = item["task_status"].(string)
	src.StoredHash, _ = item["task_hash"].(string)
	if content, ok := item["content"].(map[string]interface{}); ok {
		src.Title, _ = content["title"].(string)
	}
	src.LovelaceAmount, _ = numberField(item, "lovelace_amount")

	if exp, ok := numberField(item, "expiration_posix"); ok && exp > 0 {
		src.ExpirationPosix = exp
	} else if iso, ok := item["expiration"].(string); ok && iso != "" {
		if t, err := time.Parse(time.RFC3339, iso); err == nil {
			src.ExpirationPosix = t.UnixMilli()
		}
	}
	if src.ExpirationPosix > 0 && src.ExpirationPosix < millisecondEpochThreshold {
		src.ExpirationPosix *= 1000
	}

	if assets, ok := item["assets"].([]interface{}); ok {
		for _, raw := range assets {
			a, ok := raw.(map[string]interface{})
			if !ok {
				continue
			}
			asset := mintTaskAsset{}
			asset.PolicyID, _ = a["policy_id"].(string)
			asset.DisplayName, _ = a["name"].(string)
			// A hex asset_name, when the gateway sends one, is the on-chain
			// name itself and needs no registry lookup.
			if hexName, ok := a["asset_name"].(string); ok {
				asset.AssetName, asset.HexKnown = hexName, true
			}
			qty, ok := numberField(a, "amount")
			if !ok {
				qty, _ = numberField(a, "quantity")
			}
			asset.Quantity = qty
			src.Assets = append(src.Assets, asset)
		}
	}
	return src, true
}

// resolveTaskAssetNames sets the hex asset name of every reward token whose
// hex is not yet known, from the token registry entry with the same policy
// id and decoded name. It refuses rather than guesses: no match or more than
// one distinct hex for a token is an error, and so is a hex name that does
// not decode. An empty display name is refused too: it would match any
// policy-only entry under that policy. Tasks that cannot be minted are
// skipped, since the build refuses them with a clearer message.
// registryWarning is the registry's degraded-read warning, if any.
func resolveTaskAssetNames(sources []mintTaskSource, registry []interface{}, registryWarning string) error {
	for si := range sources {
		t := &sources[si]
		if !isMintableTaskStatus(t.Status) {
			continue
		}
		for ai := range t.Assets {
			a := &t.Assets[ai]
			if !a.HexKnown && a.DisplayName == "" {
				return fmt.Errorf("task %d: a reward token under policy %s has no name in the task list, so its on-chain asset name cannot be determined", t.Index, a.PolicyID)
			}
			if !a.HexKnown {
				var matches []string
				for _, raw := range registry {
					e, ok := raw.(map[string]interface{})
					if !ok {
						continue
					}
					policyID, _ := e["policy_id"].(string)
					decoded, _ := e["asset_name_decoded"].(string)
					hexName, _ := e["asset_name"].(string)
					if policyID != a.PolicyID || decoded != a.DisplayName {
						continue
					}
					dup := false
					for _, m := range matches {
						dup = dup || m == hexName
					}
					if !dup {
						matches = append(matches, hexName)
					}
				}
				switch len(matches) {
				case 0:
					msg := fmt.Sprintf("task %d: reward token %q (policy %s) is not in the token registry, so its on-chain asset name cannot be determined. Check with: andamio token list", t.Index, a.DisplayName, a.PolicyID)
					if registryWarning != "" {
						msg += fmt.Sprintf(" (the registry read was degraded: %s)", registryWarning)
					}
					return fmt.Errorf("%s", msg)
				case 1:
					a.AssetName, a.HexKnown = matches[0], true
				default:
					return fmt.Errorf("task %d: reward token %q (policy %s) matches %d registry entries with different asset names (%s); refusing to guess", t.Index, a.DisplayName, a.PolicyID, len(matches), strings.Join(matches, ", "))
				}
			}
			if a.AssetName != "" && !isHex(a.AssetName) {
				return fmt.Errorf("task %d: reward token %q has asset name %q, which is not hex", t.Index, a.DisplayName, a.AssetName)
			}
		}
	}
	return nil
}

func runProjectTaskMint(cmd *cobra.Command, args []string) error {
	projectID := args[0]
	alias, _ := cmd.Flags().GetString("alias")
	indexes, _ := cmd.Flags().GetIntSlice("index")
	depositLovelace, _ := cmd.Flags().GetInt64("deposit-lovelace")
	depositTokenFlags, _ := cmd.Flags().GetStringArray("deposit-token")
	dryRun, _ := cmd.Flags().GetBool("dry-run")
	isJSON := output.GetFormat() == output.FormatJSON

	if len(indexes) == 0 {
		return fmt.Errorf("--index is required. List tasks with: andamio project task list %s", projectID)
	}
	seen := make(map[int]bool, len(indexes))
	for _, i := range indexes {
		if seen[i] {
			return fmt.Errorf("task %d is named twice", i)
		}
		seen[i] = true
	}

	var depositTokens []TaskToken
	if len(depositTokenFlags) > 0 {
		var err error
		if depositTokens, err = parseTokenFlags(depositTokenFlags); err != nil {
			return fmt.Errorf("%s", strings.ReplaceAll(err.Error(), "--token", "--deposit-token"))
		}
	}
	deposit, err := buildDepositValue(depositLovelace, depositTokens)
	if err != nil {
		return err
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	c := client.New(cfg)
	ctx := cmd.Context()

	proj, err := resolveProject(ctx, c, args)
	if err != nil {
		return err
	}
	resp, err := fetchTasks(ctx, c, proj.ProjectID)
	if err != nil {
		return err
	}

	byIndex := make(map[int]mintTaskSource)
	for _, item := range extractTaskList(resp) {
		if src, ok := taskSourceFromItem(item); ok {
			if _, dup := byIndex[src.Index]; !dup {
				byIndex[src.Index] = src
			}
		}
	}
	sources := make([]mintTaskSource, 0, len(indexes))
	for _, i := range indexes {
		src, ok := byIndex[i]
		if !ok {
			if warning := metaWarning(resp); warning != "" {
				return fmt.Errorf("task %d not found in project %s, and the task list was degraded: %s", i, proj.ProjectID, warning)
			}
			return fmt.Errorf("task %d not found in project %s. List tasks with: andamio project task list %s", i, proj.ProjectID, proj.ProjectID)
		}
		sources = append(sources, src)
	}

	needsRegistry := false
	for _, src := range sources {
		if !isMintableTaskStatus(src.Status) {
			continue
		}
		for _, a := range src.Assets {
			needsRegistry = needsRegistry || !a.HexKnown
		}
	}
	var registry []interface{}
	var registryWarning string
	if needsRegistry {
		envelope, data, err := fetchTokenRegistry(ctx, c)
		if err != nil {
			return fmt.Errorf("failed to read the token registry to resolve reward asset names: %w", err)
		}
		registry, registryWarning = data, metaWarning(envelope)
	}
	if err := resolveTaskAssetNames(sources, registry, registryWarning); err != nil {
		return err
	}

	body, summaries, err := buildManageTasksBody(alias, proj.ProjectID, proj.ContributorStateID, sources, deposit)
	if err != nil {
		return err
	}

	var locked int64
	for _, s := range summaries {
		locked += s.LovelaceAmount
	}
	if !isJSON {
		fmt.Fprintf(os.Stderr, "Minting %d task(s) for project %s. Rewards locked: %d lovelace", len(summaries), proj.ProjectID, locked)
		if len(body.DepositValue) == 0 {
			fmt.Fprintf(os.Stderr, "; no deposit, so the treasury must cover them.\n")
		} else {
			fmt.Fprintf(os.Stderr, "; deposit: %v.\n", body.DepositValue)
		}
	}

	if dryRun {
		return printManageBodyPreview(ManageBodyPreview{
			DryRun:   true,
			Endpoint: tasksManageEndpoint,
			TxType:   tasksManageTxType,
			Body:     body,
			Tasks:    summaries,
		}, isJSON)
	}

	if !isJSON {
		for _, s := range summaries {
			fmt.Fprintf(os.Stderr, "  task %d: task_hash %s\n", s.TaskIndex, s.TaskHash)
		}
	}
	var setHashes func(context.Context) error
	if items := taskHashItems(summaries); len(items) > 0 {
		setHashes = func(ctx context.Context) error {
			if err := setTaskHashes(ctx, c, proj.ProjectID, proj.ContributorStateID, items); err != nil {
				return err
			}
			if !isJSON {
				fmt.Fprintf(os.Stderr, "  \u2713 Set the task hash of %d task(s) and approved them\n", len(items))
			}
			return nil
		}
	}
	return runManageTx(cmd, cfg, c, tasksManageEndpoint, tasksManageTxType, proj.ProjectID, body, setHashes, "Tasks minted.")
}

// isMintableTaskStatus reports whether task mint takes a task in this status:
// a DRAFT, or an APPROVED task, which buildManageTasksBody mints only when its
// stored hash matches its data.
func isMintableTaskStatus(status string) bool {
	return strings.EqualFold(status, "DRAFT") || strings.EqualFold(status, "APPROVED")
}

// taskHashItem is one entry of the batch-status request's tasks list.
type taskHashItem struct {
	Index       int    `json:"index"`
	Status      string `json:"status"`
	SetTaskHash string `json:"set_task_hash,omitempty"`
}

// taskHashItems lists the tasks whose hash the command sets before
// submitting: every task of the mint not already APPROVED with its hash.
func taskHashItems(summaries []MintTaskSummary) []taskHashItem {
	var items []taskHashItem
	for _, s := range summaries {
		if s.SetTaskHash {
			items = append(items, taskHashItem{Index: s.TaskIndex, Status: "APPROVED", SetTaskHash: s.TaskHash})
		}
	}
	return items
}

// postTaskStatuses sends items to the manager batch-status route and returns
// its per-task results, in request order. The list is empty when the answer
// holds none.
func postTaskStatuses(ctx context.Context, c *client.Client, contributorStateID string, items []taskHashItem) ([]interface{}, error) {
	payload := map[string]interface{}{
		"contributor_state_id": contributorStateID,
		"tasks":                items,
	}
	var resp map[string]interface{}
	if err := c.Post(ctx, taskBatchStatusPath, payload, &resp); err != nil {
		return nil, err
	}
	results, ok := resp["results"].([]interface{})
	if !ok {
		if data, isMap := resp["data"].(map[string]interface{}); isMap {
			results, _ = data["results"].([]interface{})
		}
	}
	return results, nil
}

// taskStatusFailure returns why one batch-status result failed, or "" when it
// succeeded.
func taskStatusFailure(result interface{}) string {
	r, _ := result.(map[string]interface{})
	if success, _ := r["success"].(bool); success {
		return ""
	}
	if reason, _ := r["error"].(string); reason != "" {
		return reason
	}
	return "no reason given"
}

// setTaskHashes sets each task's hash and approves it through the manager
// batch-status route, the only way to link a task record to its task on chain.
//
// The route answers 200 with one result per task in request order, and writes
// every task it can: a task it refuses fails on its own (success false, with
// an error). Any failed task is an error naming each one, so the caller
// submits nothing.
func setTaskHashes(ctx context.Context, c *client.Client, projectID, contributorStateID string, items []taskHashItem) error {
	results, err := postTaskStatuses(ctx, c, contributorStateID, items)
	if err != nil {
		return fmt.Errorf("failed to set task hashes: %w", err)
	}
	if len(results) != len(items) {
		return fmt.Errorf("failed to set task hashes: the API answered %d result(s) for %d task(s), so which tasks were approved is unknown; nothing was submitted. Check with: andamio project task list %s", len(results), len(items), projectID)
	}

	var failed []string
	for i, result := range results {
		reason := taskStatusFailure(result)
		if reason == "" {
			continue
		}
		failed = append(failed, fmt.Sprintf("  task %d: %s", items[i].Index, reason))
	}
	if len(failed) == 0 {
		return nil
	}
	msg := fmt.Sprintf("the task hash of %d of %d task(s) could not be set, so nothing was submitted:\n%s", len(failed), len(items), strings.Join(failed, "\n"))
	if set := len(items) - len(failed); set > 0 {
		msg += fmt.Sprintf("\nThe other %d task(s) are now APPROVED with their hash; run the same command again to mint them once the failures are fixed", set)
	}
	return fmt.Errorf("%s", msg)
}
