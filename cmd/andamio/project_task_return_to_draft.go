package main

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/Andamio-Platform/andamio-cli/internal/apierr"
	"github.com/Andamio-Platform/andamio-cli/internal/client"
	"github.com/Andamio-Platform/andamio-cli/internal/config"
	"github.com/Andamio-Platform/andamio-cli/internal/output"
	"github.com/spf13/cobra"
)

var projectTaskReturnToDraftCmd = &cobra.Command{
	Use:   "return-to-draft <index>",
	Short: "Return a removed or unminted task to draft",
	Long: `Return an APPROVED task to DRAFT by its index, so it can be updated, deleted
or minted again.

A task stays APPROVED after it is removed on chain, or when a mint that
approved it did not go through. The API only updates and deletes a DRAFT.

A task that is on chain is refused. If a mint of this task is still
confirming, wait for it to finish first.

Requires --project-id flag.

Examples:
  andamio project task return-to-draft 3 --project-id <project-id>

Requires user authentication via 'andamio user login'.`,
	Args: cobra.ExactArgs(1),
	RunE: runTaskReturnToDraft,
}

func init() {
	projectTaskCmd.AddCommand(projectTaskReturnToDraftCmd)
	projectTaskReturnToDraftCmd.Flags().String("project-id", "", "Project ID (required)")
	projectTaskReturnToDraftCmd.MarkFlagRequired("project-id")
}

// returnToDraftResult is the --output json shape.
type returnToDraftResult struct {
	ProjectID  string `json:"project_id"`
	TaskIndex  int    `json:"task_index"`
	TaskStatus string `json:"task_status"`
}

func runTaskReturnToDraft(cmd *cobra.Command, args []string) error {
	ctx := cmd.Context()
	projectID, _ := cmd.Flags().GetString("project-id")

	index, err := strconv.Atoi(args[0])
	if err != nil {
		return fmt.Errorf("invalid index: %s", args[0])
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	c := client.New(cfg)

	projects, err := fetchManagerProjects(ctx, c)
	if err != nil {
		return err
	}
	contributorStateID, err := findProjectPolicyID(projects, projectID)
	if err != nil {
		return err
	}
	resp, err := fetchTasks(ctx, c, projectID)
	if err != nil {
		return err
	}
	if err := checkReturnableToDraft(extractTaskList(resp), index); err != nil {
		return err
	}
	if err := returnTaskToDraft(ctx, c, projectID, contributorStateID, index); err != nil {
		return err
	}

	if output.GetFormat() == output.FormatJSON {
		return output.PrintJSON(returnToDraftResult{ProjectID: projectID, TaskIndex: index, TaskStatus: "DRAFT"})
	}
	fmt.Fprintf(os.Stderr, "Task %d is a draft again.\n", index)
	return nil
}

// checkReturnableToDraft refuses a task the command would not change. The API
// refuses a task on chain too; reading first says which case it is.
func checkReturnableToDraft(items []map[string]interface{}, index int) error {
	for _, item := range items {
		// A chain-only task has no index, so it must not read as index 0.
		v, ok := item["task_index"].(float64)
		if !ok || int(v) != index {
			continue
		}
		status, _ := item["task_status"].(string)
		switch strings.ToUpper(status) {
		case "APPROVED":
			return nil
		case "DRAFT":
			return &apierr.ConflictError{Message: fmt.Sprintf("task %d is already a draft; nothing was changed", index)}
		case "ON_CHAIN", "EXPIRED":
			return &apierr.ConflictError{Message: fmt.Sprintf("task %d is on chain (%s), so it cannot return to draft; nothing was changed. Remove it from the chain first", index, status)}
		default:
			return &apierr.ConflictError{Message: fmt.Sprintf("task %d is %q, and only an APPROVED task returns to draft; nothing was changed", index, status)}
		}
	}
	return &apierr.NotFoundError{Message: fmt.Sprintf("task with index %d not found", index)}
}

// returnTaskToDraft sets one task to DRAFT through the batch-status route. The
// task keeps its hash, and the next mint sets the hash its data then produces.
func returnTaskToDraft(ctx context.Context, c *client.Client, projectID, contributorStateID string, index int) error {
	results, err := postTaskStatuses(ctx, c, contributorStateID, []taskHashItem{{Index: index, Status: "DRAFT"}})
	if err != nil {
		return fmt.Errorf("failed to return task %d to draft: %w", index, err)
	}
	if len(results) != 1 {
		return fmt.Errorf("failed to return task %d to draft: the API answered %d result(s) for 1 task, so its status is unknown. Check with: andamio project task get %d --project-id %s", index, len(results), index, projectID)
	}
	if reason := taskStatusFailure(results[0]); reason != "" {
		return &apierr.ConflictError{Message: fmt.Sprintf("task %d was not returned to draft: %s", index, reason)}
	}
	return nil
}
