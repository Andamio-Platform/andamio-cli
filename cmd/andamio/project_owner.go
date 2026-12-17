package main

import (
	"fmt"
	"os"

	"github.com/Andamio-Platform/andamio-cli/internal/client"
	"github.com/Andamio-Platform/andamio-cli/internal/config"
	"github.com/Andamio-Platform/andamio-cli/internal/output"
	"github.com/spf13/cobra"
)

var projectOwnerCmd = &cobra.Command{
	Use:               "owner",
	Short:             "Project owner operations (requires user login)",
	PersistentPreRunE: jwtAuthPreRunE,
}

var projectOwnerListCmd = &cobra.Command{
	Use:   "list",
	Short: "List projects you own",
	RunE: func(cmd *cobra.Command, args []string) error {
		return printList(
			cmd.Context(),
			"/api/v2/project/owner/projects/list",
			"No owned projects found.",
			"content.title", "project_id", true,
		)
	},
}

var projectOwnerUpdateCmd = &cobra.Command{
	Use:   "update",
	Short: "Update project metadata",
	Long: `Update an existing project's metadata. Only specified flags are updated; omitted fields are unchanged.

Examples:
  andamio project owner update --project-id <id> --title "New Title"
  andamio project owner update --project-id <id> --description "Updated description" --public=false`,
	RunE: runProjectOwnerUpdate,
}

var projectOwnerRegisterCmd = &cobra.Command{
	Use:   "register",
	Short: "Create the off-chain record for a project you created on-chain",
	Long: `Create the off-chain record for a project after its creation transaction
confirms. The API checks that you are the project's on-chain owner.

Flow:
  1. andamio tx run /v2/tx/instance/owner/project/create --body '...' --skey ... --tx-type project_create
     (waits for confirmation; with --output json, build_response holds the project_id)
  2. andamio project owner register --project-id <id> --title "My Project"

If the project is already registered (409), register posts the same fields to
the update route instead and, in text output, says so on stderr. Change the
title, description or image later with 'andamio project owner update'.

The API stores only the title, description and image URL; it ignores
--video-url, --category and --public.

Examples:
  andamio project owner register --project-id <id> --title "My Project"
  andamio project owner register --project-id <id> --title "My Project" --description "Build things"`,
	RunE: runProjectOwnerRegister,
}

func init() {
	projectCmd.AddCommand(projectOwnerCmd)
	projectOwnerCmd.AddCommand(projectOwnerListCmd)
	projectOwnerCmd.AddCommand(projectOwnerUpdateCmd)
	projectOwnerCmd.AddCommand(projectOwnerRegisterCmd)

	// update flags
	projectOwnerUpdateCmd.Flags().String("project-id", "", "Project ID (required)")
	projectOwnerUpdateCmd.MarkFlagRequired("project-id")
	projectOwnerUpdateCmd.Flags().String("title", "", "Project title")
	projectOwnerUpdateCmd.Flags().String("description", "", "Project description")
	projectOwnerUpdateCmd.Flags().String("image-url", "", "Project image URL")
	projectOwnerUpdateCmd.Flags().String("video-url", "", "Project video URL")
	projectOwnerUpdateCmd.Flags().Bool("public", false, "Set project public visibility")

	// register flags
	projectOwnerRegisterCmd.Flags().String("project-id", "", "Project ID (required)")
	projectOwnerRegisterCmd.MarkFlagRequired("project-id")
	projectOwnerRegisterCmd.Flags().String("tx-hash", "", "Transaction hash from on-chain creation")
	projectOwnerRegisterCmd.Flags().String("title", "", "Project title (required)")
	projectOwnerRegisterCmd.MarkFlagRequired("title")
	projectOwnerRegisterCmd.Flags().String("description", "", "Project description")
	projectOwnerRegisterCmd.Flags().String("image-url", "", "Project image URL")
	projectOwnerRegisterCmd.Flags().String("video-url", "", "Project video URL")
	projectOwnerRegisterCmd.Flags().String("category", "", "Project category")
	projectOwnerRegisterCmd.Flags().Bool("public", false, "Make project publicly visible")
}

func runProjectOwnerUpdate(cmd *cobra.Command, args []string) error {
	projectID, _ := cmd.Flags().GetString("project-id")
	isJSON := output.GetFormat() == output.FormatJSON

	data := map[string]interface{}{}
	if cmd.Flags().Changed("title") {
		v, _ := cmd.Flags().GetString("title")
		data["title"] = v
	}
	if cmd.Flags().Changed("description") {
		v, _ := cmd.Flags().GetString("description")
		data["description"] = v
	}
	if cmd.Flags().Changed("image-url") {
		v, _ := cmd.Flags().GetString("image-url")
		data["image_url"] = v
	}
	if cmd.Flags().Changed("video-url") {
		v, _ := cmd.Flags().GetString("video-url")
		data["video_url"] = v
	}
	if cmd.Flags().Changed("public") {
		v, _ := cmd.Flags().GetBool("public")
		data["is_public"] = v
	}

	if len(data) == 0 {
		return fmt.Errorf("no fields to update. Specify at least one of: --title, --description, --image-url, --video-url, --public")
	}

	payload := map[string]interface{}{
		"project_id": projectID,
		"data":       data,
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}

	if !isJSON {
		fmt.Fprintf(os.Stderr, "Updating project %s\n", projectID)
	}

	c := client.New(cfg)
	var resp map[string]interface{}
	if err := c.Post(cmd.Context(), "/api/v2/project/owner/project/update", payload, &resp); err != nil {
		return fmt.Errorf("failed to update project: %w", err)
	}

	if isJSON {
		return output.PrintJSON(resp)
	}

	fmt.Fprintf(os.Stderr, "Project updated.\n")
	if id, ok := resp["project_id"].(string); ok {
		fmt.Printf("project_id: %s\n", id)
	}
	return nil
}

func runProjectOwnerRegister(cmd *cobra.Command, args []string) error {
	projectID, _ := cmd.Flags().GetString("project-id")
	isJSON := output.GetFormat() == output.FormatJSON

	payload := map[string]interface{}{
		"project_id": projectID,
	}
	if v, _ := cmd.Flags().GetString("tx-hash"); v != "" {
		payload["tx_hash"] = v
	}
	title, _ := cmd.Flags().GetString("title")
	if title == "" {
		return fmt.Errorf("--title must not be empty")
	}
	payload["title"] = title
	if v, _ := cmd.Flags().GetString("description"); v != "" {
		payload["description"] = v
	}
	if v, _ := cmd.Flags().GetString("image-url"); v != "" {
		payload["image_url"] = v
	}
	if v, _ := cmd.Flags().GetString("video-url"); v != "" {
		payload["video_url"] = v
	}
	if v, _ := cmd.Flags().GetString("category"); v != "" {
		payload["category"] = v
	}
	if cmd.Flags().Changed("public") {
		v, _ := cmd.Flags().GetBool("public")
		payload["is_public"] = v
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}

	if !isJSON {
		fmt.Fprintf(os.Stderr, "Registering project %s\n", projectID)
	}

	c := client.New(cfg)
	var resp map[string]interface{}
	updated, err := registerOrUpdate(cmd.Context(), c,
		"/api/v2/project/owner/project/register", "/api/v2/project/owner/project/update",
		"project_id", payload, &resp)
	if err != nil {
		return fmt.Errorf("failed to register project: %w", err)
	}

	if isJSON {
		return output.PrintJSON(resp)
	}

	if updated {
		fmt.Fprintf(os.Stderr, "Project already registered; updated it with the given fields.\n")
	} else {
		fmt.Fprintf(os.Stderr, "Project registered.\n")
	}
	if id, ok := resp["project_id"].(string); ok {
		fmt.Printf("project_id: %s\n", id)
	}
	return nil
}
