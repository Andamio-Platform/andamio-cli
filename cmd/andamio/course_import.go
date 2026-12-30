package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Andamio-Platform/andamio-cli/internal/cardano"
	"github.com/Andamio-Platform/andamio-cli/internal/client"
	"github.com/Andamio-Platform/andamio-cli/internal/config"
	"github.com/Andamio-Platform/andamio-cli/internal/output"
	"github.com/Andamio-Platform/andamio-cli/internal/quiz"
	"github.com/adrg/frontmatter"
	"github.com/spf13/cobra"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

var (
	sltLineRe         = regexp.MustCompile(`^\d+[\.\)]\s+(.+)$`)
	lessonNumRe       = regexp.MustCompile(`lesson-(\d+)\.md`)
	errModuleNotFound = errors.New("module not found")
	// errDegradedRead is returned by fetchExistingModule when the module was
	// not in the list AND the gateway flagged the list as degraded (206 with
	// meta.warning). The merged list carries `content` only from db-api, so
	// on a db-api outage every module comes back chain-only with no content
	// and looks absent. That is not "not found": a write would null the
	// module's metadata and --create would try to duplicate it. Callers must
	// refuse to send. Deliberately does NOT wrap errModuleNotFound.
	errDegradedRead = errors.New("module list was degraded")
)

func init() {
	courseCmd.AddCommand(courseImportCmd)
	courseImportCmd.Flags().String("course-id", "", "Course ID to import into")
	courseImportCmd.Flags().String("course", "", "Course name or substring (alternative to --course-id)")
	courseImportCmd.Flags().Bool("dry-run", false, "Preview the import without sending. Shows summary only; use --show-payload to also emit the full API payload")
	courseImportCmd.Flags().Bool("show-payload", false, "Also print the full API payload (Tiptap JSON etc.) on --dry-run. Noisy for multi-lesson modules")
	courseImportCmd.Flags().Bool("create", false, "Create the module if it doesn't exist")
	courseImportCmd.Flags().Int("sort-order", 0, "Sort order when creating a new module (used with --create)")
}

var courseImportCmd = &cobra.Command{
	Use:   "import <path>",
	Short: "Import a compiled module to update course content",
	Long: `Import a compiled module directory to update an existing course module.

The directory should contain:
  - outline.md (with YAML frontmatter: title, code), listing the SLTs as
    numbered items under a "## SLTs" heading
  - lesson-N.md files (one per SLT). A lesson may open with YAML frontmatter
    holding video_url: a URL sets the lesson's video, an empty value clears
    it, and no key leaves it unchanged. The Andamio app embeds YouTube links
    only; other URLs are sent with a warning.
  - introduction.md (optional)
  - assignment.md (optional) — or assignment.quiz.json for a quiz assignment,
    never both. A quiz file is validated as a v1 quiz envelope and sent
    verbatim; the module's existing assignment title is preserved.

Examples:
  andamio course import ./compiled/my-course/101 --course-id abc123
  andamio course import ./compiled/my-course/101 --course "Intro to Cardano"

New images in assets/ are automatically uploaded to the CDN.
Previously uploaded images are preserved via .image-manifest.json.

Requires user authentication via 'andamio user login'.`,
	Args: cobra.ExactArgs(1),
	PreRunE: func(cmd *cobra.Command, args []string) error {
		return requireUserAuth()
	},
	RunE: runCourseImport,
}

// ImportData holds the parsed module content for import
type ImportData struct {
	Title        string
	ModuleCode   string
	SLTs         []string
	Lessons      []LessonImport
	Introduction *ContentSection
	Assignment   *ContentSection
	// AssignmentQuiz is set when the assignment came from assignment.quiz.json:
	// the validated envelope's digest for the dry-run summary and the result.
	AssignmentQuiz *quiz.Summary
	ImageWarnings  []string
	ImageManifest  map[string]string // filename → original URL from .image-manifest.json
	// VideoWarnings are lesson video_url values the Andamio app cannot embed.
	// importModule prints them once, in every output mode.
	VideoWarnings []string
}

// LessonImport holds a single lesson's data
type LessonImport struct {
	Index      int
	Title      string
	TiptapJSON map[string]interface{}
	// VideoURLSet is true when the file's frontmatter carried a video_url
	// key. VideoURL is then the value to send, and empty means clear the
	// stored video. False leaves the stored value alone.
	VideoURLSet bool
	VideoURL    string
}

// ContentSection holds parsed content with title extracted from H1.
//
// Exactly one of TiptapJSON and RawJSON is set. TiptapJSON is the converted
// Markdown; RawJSON is the bytes of assignment.quiz.json, sent as
// content_json without re-encoding so the envelope reaches the gateway as
// the author wrote it (byte-for-byte modulo encoding/json's compaction —
// equality with the stored value is structural, see KTD3 in the #165 plan).
type ContentSection struct {
	Title      string
	TiptapJSON map[string]interface{}
	RawJSON    json.RawMessage
}

// OutlineFrontmatter is the YAML frontmatter structure in outline.md
type OutlineFrontmatter struct {
	Title string `yaml:"title"`
	Code  string `yaml:"code"`
}

// ImportResult holds the result of an import operation for structured output
type ImportResult struct {
	CourseID      string `json:"course_id"`
	ModuleCode    string `json:"module_code"`
	Title         string `json:"title"`
	ModuleStatus  string `json:"module_status"`
	SLTsLocked    bool   `json:"slts_locked"`
	SLTCount      int    `json:"slt_count"`
	SltHash       string `json:"slt_hash,omitempty"`
	LessonCount   int    `json:"lesson_count"`
	HasIntro      bool   `json:"has_introduction"`
	HasAssignment bool   `json:"has_assignment"`
	// AssignmentQuiz is present only when the assignment came from
	// assignment.quiz.json (additive; Markdown assignments omit it).
	AssignmentQuiz *quiz.Summary          `json:"assignment_quiz,omitempty"`
	ManifestUsed   int                    `json:"manifest_images"`
	ImagesUploaded int                    `json:"images_uploaded,omitempty"`
	FailedImages   []string               `json:"failed_images,omitempty"`
	DryRun         bool                   `json:"dry_run,omitempty"`
	Changes        map[string]interface{} `json:"changes"`
}

// ImportParams holds the parameters for importing a single module.
type ImportParams struct {
	Ctx         context.Context
	Client      *client.Client
	Config      *config.Config
	ModuleDir   string
	CourseID    string
	CreateMode  bool
	DryRun      bool
	ShowPayload bool // when DryRun, also print the full API payload to stdout
	SortOrder   int
	Quiet       bool // suppress progress output (JSON mode)
}

// importModule is the shared orchestration logic for importing a single module.
// Used by both `course import` and `course import-all`.
func importModule(p ImportParams) (*ImportResult, error) {
	// Read and parse the compiled module
	data, err := readCompiledModule(p.ModuleDir)
	if err != nil {
		return nil, err
	}

	// Printed here rather than in the parser: the directory is read again
	// after image uploads, and the warning should appear once.
	for _, w := range data.VideoWarnings {
		fmt.Fprintf(os.Stderr, "Warning: %s\n", w)
	}

	if !p.Quiet && len(data.ImageManifest) > 0 {
		fmt.Printf("Found image manifest: %d image(s) will use original URLs\n", len(data.ImageManifest))
	}

	// Upload new images (not in manifest) to the app's CDN, then update manifest on disk
	var imagesUploaded int
	if len(data.ImageWarnings) > 0 {
		if p.DryRun {
			if !p.Quiet {
				fmt.Printf("Dry-run: %d new image(s) would be uploaded:\n", len(data.ImageWarnings))
				for _, img := range data.ImageWarnings {
					fmt.Printf("  %s\n", img)
				}
			}
		} else {
			if !p.Quiet {
				fmt.Printf("Uploading %d new image(s)...\n", len(data.ImageWarnings))
			}
			assetsDir := filepath.Join(p.ModuleDir, "assets")
			var failed []string
			imagesUploaded, failed = uploadNewImages(p.Config, assetsDir, data.ImageWarnings, data.ImageManifest)

			if !p.Quiet {
				if imagesUploaded > 0 {
					fmt.Printf("  Uploaded %d image(s)\n", imagesUploaded)
				}
				for _, f := range failed {
					fmt.Printf("  Failed: %s\n", f)
				}
			}

			// Write updated manifest to disk so re-read picks up new URLs
			if imagesUploaded > 0 {
				manifestData, _ := json.MarshalIndent(data.ImageManifest, "", "  ")
				os.WriteFile(filepath.Join(assetsDir, ".image-manifest.json"), manifestData, 0644)

				// Re-read module with updated manifest (new URLs now resolve during conversion)
				data, err = readCompiledModule(p.ModuleDir)
				if err != nil {
					return nil, err
				}
			}

			data.ImageWarnings = failed
		}
	}

	// Fetch current module state to determine SLT lock status and preserve metadata
	existing, err := fetchExistingModule(p.Ctx, p.Client, p.CourseID, data.ModuleCode)
	if err != nil {
		if errors.Is(err, errDegradedRead) {
			return nil, fmt.Errorf("%w; nothing was sent — retry when the gateway is healthy", err)
		}
		// Only trigger creation for "not found" errors, not auth/network failures
		if p.CreateMode && errors.Is(err, errModuleNotFound) {
			// A quiz file carries no title and a brand-new module has no
			// assignment to take one from, so the update after the create
			// would be refused (R5). Refuse here, before the create POST,
			// rather than leaving an empty module behind — the condition is
			// fully known before any request.
			if data.Assignment != nil && data.Assignment.RawJSON != nil {
				return nil, fmt.Errorf("title required for a module with no existing assignment: assignment.quiz.json carries no title and module %s does not exist yet. Create the module first (import the directory without assignment.quiz.json, or 'andamio course create-module'), then publish the quiz with 'andamio course import-assignment %s %s assignment.quiz.json --title <title>'", data.ModuleCode, p.CourseID, data.ModuleCode)
			}
			if p.DryRun {
				if !p.Quiet {
					fmt.Printf("Dry-run: would create module %s (%s) with sort_order %d\n", data.Title, data.ModuleCode, p.SortOrder)
				}
				var earlyHash string
				if len(data.SLTs) > 0 {
					earlyHash = cardano.ComputeSltHash(data.SLTs)
				}
				return &ImportResult{
					CourseID:       p.CourseID,
					ModuleCode:     data.ModuleCode,
					Title:          data.Title,
					DryRun:         true,
					SLTCount:       len(data.SLTs),
					SltHash:        earlyHash,
					LessonCount:    len(data.Lessons),
					HasIntro:       data.Introduction != nil,
					HasAssignment:  data.Assignment != nil,
					AssignmentQuiz: data.AssignmentQuiz,
					Changes:        map[string]interface{}{"would_create_module": true},
				}, nil
			}
			if !p.Quiet {
				fmt.Printf("Module %s not found — creating...\n", data.ModuleCode)
			}
			createPayload := map[string]interface{}{
				"course_id":          p.CourseID,
				"course_module_code": data.ModuleCode,
				"title":              data.Title,
				"sort_order":         p.SortOrder,
			}
			var createResp map[string]interface{}
			if err := p.Client.Post(p.Ctx, "/api/v2/course/teacher/course-module/create", createPayload, &createResp); err != nil {
				return nil, fmt.Errorf("failed to create module: %w", err)
			}
			if !p.Quiet {
				fmt.Printf("Created module: %s (%s)\n", data.Title, data.ModuleCode)
			}
			// Re-fetch the newly created module
			existing, err = fetchExistingModule(p.Ctx, p.Client, p.CourseID, data.ModuleCode)
			if err != nil {
				return nil, fmt.Errorf("failed to fetch newly created module: %w", err)
			}
		} else {
			return nil, err
		}
	}
	sltsLocked := existing.Status != "DRAFT"
	if !p.Quiet && sltsLocked {
		fmt.Printf("Module status is %s — SLTs are locked, updating content only\n", existing.Status)
	}

	var sltHash string
	if len(data.SLTs) > 0 {
		sltHash = cardano.ComputeSltHash(data.SLTs)
	}

	// Update the module via API (or dump payload in dry-run mode)
	resp, err := updateModuleContent(p.Ctx, p.Client, p.CourseID, data, existing, sltsLocked, p.DryRun, p.ShowPayload)
	if err != nil {
		return nil, err
	}

	// Extract changes summary from API response
	changes, _ := resp["changes"].(map[string]interface{})
	if changes == nil {
		changes = map[string]interface{}{}
	}

	// Safety net for issue #62 silent-SLT-failure mode.
	if err := checkSilentSLTFailure(p.DryRun, sltsLocked, existing.SLTCount, len(data.SLTs), changes); err != nil {
		return nil, err
	}
	if err := checkAddedSLTsCreated(p.DryRun, sltsLocked, existing.SLTCount, len(data.SLTs), changes); err != nil {
		return nil, err
	}

	return &ImportResult{
		CourseID:       p.CourseID,
		ModuleCode:     data.ModuleCode,
		Title:          data.Title,
		ModuleStatus:   existing.Status,
		SLTsLocked:     sltsLocked,
		SLTCount:       len(data.SLTs),
		SltHash:        sltHash,
		LessonCount:    len(data.Lessons),
		HasIntro:       data.Introduction != nil,
		HasAssignment:  data.Assignment != nil,
		AssignmentQuiz: data.AssignmentQuiz,
		ManifestUsed:   len(data.ImageManifest),
		ImagesUploaded: imagesUploaded,
		FailedImages:   data.ImageWarnings,
		DryRun:         p.DryRun,
		Changes:        changes,
	}, nil
}

// checkSilentSLTFailure returns an error describing issue #62's silent-SLT-
// failure mode when the preconditions match. Returns nil otherwise.
//
// The scoped condition (existingSLTCount == 0) is deliberate:
//   - Fresh shell (SLTCount == 0) + 0 creates/updates = gateway rejected
//     the payload silently. This is exactly the bug #62 describes.
//   - Module had SLTs and user re-imports identical ones = gateway
//     returns 0 creates + 0 updates because nothing changed. Legitimate
//     idempotent success. Guard MUST NOT fire here.
//
// Without the SLTCount check the guard false-positives on every
// unchanged re-import (reported during ce:review of PR #73).
//
// Type assertions use the blank identifier deliberately: missing keys
// default to 0, which is the same signal as explicit 0 values — both
// indicate the gateway didn't confirm SLT handling, so the guard
// should fire either way.
func checkSilentSLTFailure(dryRun, sltsLocked bool, existingSLTCount, newSLTCount int, changes map[string]interface{}) error {
	if dryRun || sltsLocked || newSLTCount == 0 || existingSLTCount != 0 {
		return nil
	}
	created, _ := changes["slts_created"].(float64)
	updated, _ := changes["slts_updated"].(float64)
	if created != 0 || updated != 0 {
		return nil
	}
	return fmt.Errorf(
		"import reported 0 SLTs created and 0 updated, but the module had %d SLT(s) to apply and was freshly-shelled (0 existing SLTs). "+
			"This usually means the gateway rejected the payload silently. "+
			"Re-run with --output json and inspect .changes to see the full response; "+
			"if the module is truly fresh, verify it was created via 'andamio course create-module' (which seeds SLTs correctly) "+
			"rather than a raw curl to /course-module/create",
		newSLTCount)
}

// checkAddedSLTsCreated returns an error when an import adds SLTs to a DRAFT
// module that already has some, and the API reports fewer created than were
// added. checkSilentSLTFailure covers only a module with no SLTs; without
// this, an added SLT the API did not create was reported as imported.
func checkAddedSLTsCreated(dryRun, sltsLocked bool, existingSLTCount, newSLTCount int, changes map[string]interface{}) error {
	if dryRun || sltsLocked || existingSLTCount == 0 || newSLTCount <= existingSLTCount {
		return nil
	}
	added := newSLTCount - existingSLTCount
	created, _ := changes["slts_created"].(float64)
	if int(created) >= added {
		return nil
	}
	return fmt.Errorf(
		"import added %d SLT(s) to a module that had %d, but the API reported %.0f created. "+
			"The module's SLTs may not match outline.md: check them with 'andamio course slts <course-id> <module-code>' before minting",
		added, existingSLTCount, created)
}

func runCourseImport(cmd *cobra.Command, args []string) error {
	ctx := cmd.Context()
	moduleDir := args[0]
	dryRun, _ := cmd.Flags().GetBool("dry-run")
	showPayload, _ := cmd.Flags().GetBool("show-payload")
	createMode, _ := cmd.Flags().GetBool("create")
	sortOrder, _ := cmd.Flags().GetInt("sort-order")
	isJSON := output.GetFormat() == output.FormatJSON

	// Resolve course ID from --course-id or --course flag
	courseID, err := resolveCourseIDFromFlags(ctx, cmd)
	if err != nil {
		return err
	}

	// Validate directory exists
	info, err := os.Stat(moduleDir)
	if err != nil {
		return fmt.Errorf("directory not found: %s", moduleDir)
	}
	if !info.IsDir() {
		return fmt.Errorf("not a directory: %s", moduleDir)
	}

	if !isJSON {
		fmt.Printf("Reading module from %s...\n", moduleDir)
	}

	// Load config and create client
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	c := client.New(cfg)

	importResult, err := importModule(ImportParams{
		Ctx:         ctx,
		Client:      c,
		Config:      cfg,
		ModuleDir:   moduleDir,
		CourseID:    courseID,
		CreateMode:  createMode,
		DryRun:      dryRun,
		ShowPayload: showPayload,
		SortOrder:   sortOrder,
		Quiet:       isJSON,
	})
	if err != nil {
		return err
	}

	if isJSON {
		return output.PrintJSON(importResult)
	}

	// Text TUI output
	r := importResult
	fmt.Println()
	fmt.Printf("  Module:  %s (%s)\n", r.Title, r.ModuleCode)
	fmt.Printf("  Course:  %s\n", r.CourseID)
	fmt.Println()
	fmt.Println("  Content:")
	fmt.Printf("    SLTs:          %d\n", r.SLTCount)
	fmt.Printf("    Lessons:       %d\n", r.LessonCount)
	if r.HasIntro {
		fmt.Printf("    Introduction:  yes\n")
	}
	if r.AssignmentQuiz != nil {
		fmt.Printf("    Assignment:    quiz (%d questions, threshold %d)\n", r.AssignmentQuiz.QuestionCount, r.AssignmentQuiz.PassThreshold)
	} else if r.HasAssignment {
		fmt.Printf("    Assignment:    yes\n")
	}

	// Show changes from API response
	changes := r.Changes
	if len(changes) > 0 {
		fmt.Println()
		fmt.Println("  Changes:")
		if v, ok := changes["slts_created"].(float64); ok && v > 0 {
			fmt.Printf("    SLTs created:       %.0f\n", v)
		}
		if v, ok := changes["slts_updated"].(float64); ok && v > 0 {
			fmt.Printf("    SLTs updated:       %.0f\n", v)
		}
		if v, ok := changes["slts_deleted"].(float64); ok && v > 0 {
			fmt.Printf("    SLTs deleted:       %.0f\n", v)
		}
		if v, ok := changes["lessons_created"].(float64); ok && v > 0 {
			fmt.Printf("    Lessons created:    %.0f\n", v)
		}
		if v, ok := changes["lessons_updated"].(float64); ok && v > 0 {
			fmt.Printf("    Lessons updated:    %.0f\n", v)
		}
		if v, ok := changes["lessons_deleted"].(float64); ok && v > 0 {
			fmt.Printf("    Lessons deleted:    %.0f\n", v)
		}
		if v, ok := changes["introduction_created"].(bool); ok && v {
			fmt.Printf("    Introduction:       created\n")
		}
		if v, ok := changes["introduction_updated"].(bool); ok && v {
			fmt.Printf("    Introduction:       updated\n")
		}
		if v, ok := changes["assignment_created"].(bool); ok && v {
			fmt.Printf("    Assignment:         created\n")
		}
		if v, ok := changes["assignment_updated"].(bool); ok && v {
			fmt.Printf("    Assignment:         updated\n")
		}
	}

	if r.ManifestUsed > 0 || r.ImagesUploaded > 0 {
		fmt.Printf("\n  Images:\n")
		if r.ManifestUsed > 0 {
			fmt.Printf("    Manifest:   %d preserved via CDN URLs\n", r.ManifestUsed)
		}
		if r.ImagesUploaded > 0 {
			fmt.Printf("    Uploaded:   %d new image(s) to CDN\n", r.ImagesUploaded)
		}
		if len(r.FailedImages) > 0 {
			fmt.Printf("    Failed:     %d image(s) could not be uploaded\n", len(r.FailedImages))
		}
	}

	fmt.Println()
	return nil
}

// readOutlineMetadata reads only the title and code from outline.md frontmatter.
// Use this when you don't need lesson content (e.g., create-module command).
func readOutlineMetadata(dir string) (title, code string, err error) {
	outlineBytes, err := os.ReadFile(filepath.Join(dir, "outline.md"))
	if err != nil {
		return "", "", fmt.Errorf("missing outline.md: %w", err)
	}
	var fm OutlineFrontmatter
	if _, err := frontmatter.Parse(bytes.NewReader(outlineBytes), &fm); err != nil {
		return "", "", fmt.Errorf("invalid outline.md frontmatter: %w", err)
	}
	if fm.Code == "" {
		return "", "", fmt.Errorf("outline.md missing 'code' in frontmatter")
	}
	return fm.Title, fm.Code, nil
}

func readCompiledModule(dir string) (*ImportData, error) {
	data := &ImportData{}

	// Read outline.md
	outlinePath := filepath.Join(dir, "outline.md")
	outlineBytes, err := os.ReadFile(outlinePath)
	if err != nil {
		return nil, fmt.Errorf("missing outline.md: %w", err)
	}

	var fm OutlineFrontmatter
	content, err := frontmatter.Parse(bytes.NewReader(outlineBytes), &fm)
	if err != nil {
		return nil, fmt.Errorf("invalid outline.md frontmatter: %w", err)
	}

	data.Title = fm.Title
	data.ModuleCode = fm.Code

	if data.ModuleCode == "" {
		return nil, fmt.Errorf("outline.md missing 'code' in frontmatter")
	}

	// Parse SLTs from outline content
	data.SLTs = parseSLTsFromOutline(string(content))

	// Load image manifest BEFORE converting any content
	assetsDir := filepath.Join(dir, "assets")
	data.ImageManifest = loadImageManifest(assetsDir)

	// Check for images in assets/ that are NOT in the manifest (new images)
	if info, err := os.Stat(assetsDir); err == nil && info.IsDir() {
		files, _ := os.ReadDir(assetsDir)
		for _, f := range files {
			if f.IsDir() || f.Name() == ".image-manifest.json" {
				continue
			}
			if _, inManifest := data.ImageManifest[f.Name()]; !inManifest {
				data.ImageWarnings = append(data.ImageWarnings, f.Name())
			}
		}
	}

	// Read lesson files
	lessonFiles, err := filepath.Glob(filepath.Join(dir, "lesson-*.md"))
	if err != nil {
		return nil, fmt.Errorf("failed to find lesson files: %w", err)
	}

	// Sort lesson files by number
	sort.Slice(lessonFiles, func(i, j int) bool {
		numI := extractLessonNumber(lessonFiles[i])
		numJ := extractLessonNumber(lessonFiles[j])
		return numI < numJ
	})

	for _, lessonFile := range lessonFiles {
		lessonNum := extractLessonNumber(lessonFile)
		content, err := os.ReadFile(lessonFile)
		if err != nil {
			return nil, fmt.Errorf("failed to read %s: %w", filepath.Base(lessonFile), err)
		}

		lessonMD, video, err := parseLessonFrontmatter(string(content), filepath.Base(lessonFile))
		if err != nil {
			return nil, err
		}
		if video.Warning != "" {
			data.VideoWarnings = append(data.VideoWarnings, video.Warning)
		}

		// Extract H1 as title, convert remaining body to Tiptap (matches app behavior)
		title, body := extractH1Title(lessonMD)
		if title == "" && output.GetFormat() != output.FormatJSON {
			fmt.Printf("Warning: %s has no # title heading — lesson will import without a title\n", filepath.Base(lessonFile))
		}
		tiptap, err := markdownToTiptap(body, data.ImageManifest)
		if err != nil {
			return nil, fmt.Errorf("failed to convert %s: %w", filepath.Base(lessonFile), err)
		}

		data.Lessons = append(data.Lessons, LessonImport{
			Index:       lessonNum,
			Title:       title,
			TiptapJSON:  tiptap,
			VideoURLSet: video.Set,
			VideoURL:    video.URL,
		})
	}

	// Warn if lesson count doesn't match SLT count (lessons are optional per format guide)
	if len(data.Lessons) > len(data.SLTs) {
		return nil, fmt.Errorf("found %d lesson files but outline only lists %d SLTs (expected a '## SLTs' section with numbered items)", len(data.Lessons), len(data.SLTs))
	}
	if len(data.Lessons) < len(data.SLTs) && len(data.Lessons) > 0 {
		if output.GetFormat() != output.FormatJSON {
			fmt.Printf("Note: %d lesson files for %d SLTs (lessons are optional)\n", len(data.Lessons), len(data.SLTs))
		}
	}

	// Read introduction.md if exists — H1 → title, rest → content_json
	introPath := filepath.Join(dir, "introduction.md")
	if introBytes, err := os.ReadFile(introPath); err == nil && len(introBytes) > 0 {
		title, body := extractH1Title(string(introBytes))
		if title == "" && output.GetFormat() != output.FormatJSON {
			fmt.Printf("Warning: introduction.md has no # title heading\n")
		}
		tiptap, err := markdownToTiptap(body, data.ImageManifest)
		if err != nil {
			return nil, fmt.Errorf("failed to convert introduction.md: %w", err)
		}
		data.Introduction = &ContentSection{Title: title, TiptapJSON: tiptap}
	}

	// The assignment is either assignment.md (Markdown → Tiptap, H1 → title)
	// or assignment.quiz.json (a quiz envelope sent verbatim). Both present is
	// an error here, before any request: the ambiguity is never resolved by
	// picking one (#165).
	// Only a missing file means "no assignment": an unreadable one (EACCES,
	// a directory in its place) must fail, not silently drop the assignment
	// from the payload. A zero-byte assignment.md is ignored, as the Markdown
	// path always has, so it never conflicts with a quiz file.
	assignBytes, mdErr := os.ReadFile(filepath.Join(dir, "assignment.md"))
	if mdErr != nil && !os.IsNotExist(mdErr) {
		return nil, fmt.Errorf("failed to read assignment.md: %w", mdErr)
	}
	quizBytes, quizErr := os.ReadFile(filepath.Join(dir, "assignment.quiz.json"))
	if quizErr != nil && !os.IsNotExist(quizErr) {
		return nil, fmt.Errorf("failed to read assignment.quiz.json: %w", quizErr)
	}
	hasMD := mdErr == nil && len(assignBytes) > 0
	hasQuiz := quizErr == nil
	if hasMD && hasQuiz {
		return nil, fmt.Errorf("both assignment.md and assignment.quiz.json exist in %s — a module has one assignment; remove the file that is not the assignment you mean to publish", dir)
	}

	if hasMD {
		title, body := extractH1Title(string(assignBytes))
		if title == "" && output.GetFormat() != output.FormatJSON {
			fmt.Printf("Warning: assignment.md has no # title heading\n")
		}
		tiptap, err := markdownToTiptap(body, data.ImageManifest)
		if err != nil {
			return nil, fmt.Errorf("failed to convert assignment.md: %w", err)
		}
		data.Assignment = &ContentSection{Title: title, TiptapJSON: tiptap}
	}

	if hasQuiz {
		_, summary, err := parseQuizFile(quizBytes, "assignment.quiz.json")
		if err != nil {
			return nil, err
		}
		// Title stays empty on purpose: the update merge then keeps the
		// module's existing assignment title, which is what export relies on.
		data.Assignment = &ContentSection{RawJSON: json.RawMessage(quizBytes)}
		data.AssignmentQuiz = &summary
	}

	return data, nil
}

// parseQuizFile recognizes and validates a quiz envelope read from name,
// returning the decoded envelope and its summary. Every failure is an error
// that names the file: a Tiptap doc points the author at the Markdown path,
// any other non-quiz type is refused, and an invalid quiz lists every
// violated rule on its own line. There is no bypass (R16).
func parseQuizFile(raw []byte, name string) (map[string]interface{}, quiz.Summary, error) {
	env, kind, issues, err := quiz.Parse(raw)
	if err != nil {
		return nil, quiz.Summary{}, fmt.Errorf("%s: %w", name, err)
	}
	switch kind {
	case quiz.Doc:
		return nil, quiz.Summary{}, fmt.Errorf("%s is a Tiptap document, not a quiz. Tiptap assignments are authored as assignment.md in a module directory and published with 'andamio course import <dir>'", name)
	case quiz.Quiz:
		// validated below
	default:
		return nil, quiz.Summary{}, fmt.Errorf("%s is not a quiz envelope: expected an object with \"type\": \"quiz\", \"version\": 1 and a \"questions\" array", name)
	}
	if len(issues) > 0 {
		lines := make([]string, 0, len(issues)+1)
		lines = append(lines, fmt.Sprintf("%s is not a valid quiz (%d issue(s)):", name, len(issues)))
		for _, is := range issues {
			lines = append(lines, "  "+is.String())
		}
		return nil, quiz.Summary{}, errors.New(strings.Join(lines, "\n"))
	}
	return env, quiz.Summarize(env), nil
}

// loadImageManifest reads .image-manifest.json from the assets directory.
// Returns an empty map if the file doesn't exist.
// Warns on parse errors rather than silently degrading.
func loadImageManifest(assetsDir string) map[string]string {
	manifestPath := filepath.Join(assetsDir, ".image-manifest.json")
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		if !os.IsNotExist(err) && output.GetFormat() != output.FormatJSON {
			fmt.Printf("Warning: could not read image manifest: %v\n", err)
		}
		return make(map[string]string)
	}

	var raw map[string]string
	if err := json.Unmarshal(data, &raw); err != nil {
		if output.GetFormat() != output.FormatJSON {
			fmt.Printf("Warning: could not parse image manifest: %v\n", err)
		}
		return make(map[string]string)
	}

	// Validate manifest URLs — only trust http/https schemes
	manifest := make(map[string]string, len(raw))
	for filename, url := range raw {
		if strings.HasPrefix(url, "https://") || strings.HasPrefix(url, "http://") {
			manifest[filename] = url
		} else if output.GetFormat() != output.FormatJSON {
			fmt.Printf("Warning: skipping manifest entry with invalid URL scheme: %s\n", filename)
		}
	}

	return manifest
}

// imageBlockNode creates a Tiptap imageBlock node matching the app's format.
func imageBlockNode(src, alt string) map[string]interface{} {
	return map[string]interface{}{
		"type": "imageBlock",
		"attrs": map[string]interface{}{
			"src":   src,
			"alt":   alt,
			"width": "600",
			"align": "center",
		},
	}
}

// extractH1Title extracts the first H1 heading as a title and returns the remaining markdown.
// This matches how the app parses lesson/intro/assignment files: H1 → title field, rest → content_json.
func extractH1Title(md string) (title string, body string) {
	lines := strings.Split(md, "\n")
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "# ") && !strings.HasPrefix(trimmed, "## ") {
			title = strings.TrimPrefix(trimmed, "# ")
			// Body is everything after the H1 line, trimmed
			body = strings.TrimSpace(strings.Join(lines[i+1:], "\n"))
			return title, body
		}
		// Skip blank lines at the top before the H1
		if trimmed != "" {
			// Non-blank, non-H1 line — no title found
			break
		}
	}
	// No H1 found, entire content is the body
	return "", strings.TrimSpace(md)
}

// lessonVideoURLKey is the only frontmatter key a lesson file may carry.
const lessonVideoURLKey = "video_url"

// leadingFrontmatterBlock returns the text between a `---` line that opens
// the file (blank lines may precede it) and the next `---` line.
func leadingFrontmatterBlock(md string) (block string, ok bool) {
	lines := strings.Split(md, "\n")
	start := -1
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if start < 0 {
			if trimmed == "" {
				continue
			}
			if trimmed != "---" {
				return "", false
			}
			start = i
			continue
		}
		if trimmed == "---" {
			return strings.Join(lines[start+1:i], "\n"), true
		}
	}
	return "", false
}

// lessonVideo is what a lesson file's frontmatter says about its video. Set
// is false when there is no block or no video_url key; Set with an empty URL
// means clear. Warning is non-empty when the app cannot embed URL.
type lessonVideo struct {
	Set     bool
	URL     string
	Warning string
}

// parseLessonFrontmatter splits an optional YAML frontmatter block off a
// lesson file and returns the remaining Markdown plus the video_url it
// carried.
//
// A lesson may legitimately open with a thematic break and contain a second
// one, which is indistinguishable from a frontmatter block by delimiters
// alone. So a block counts as frontmatter only when it decodes to a non-empty
// YAML mapping; anything else is returned untouched as Markdown. The exception
// is a block that mentions video_url and fails to decode: that is an author's
// broken frontmatter, and importing it as body text would hide the mistake.
func parseLessonFrontmatter(md, name string) (string, lessonVideo, error) {
	block, ok := leadingFrontmatterBlock(md)
	if !ok {
		return md, lessonVideo{}, nil
	}

	var fm map[string]interface{}
	rest, parseErr := frontmatter.Parse(strings.NewReader(md), &fm)
	if parseErr != nil {
		if strings.Contains(block, lessonVideoURLKey) {
			return "", lessonVideo{}, fmt.Errorf("invalid frontmatter in %s: %w", name, parseErr)
		}
		return md, lessonVideo{}, nil
	}
	if len(fm) == 0 {
		return md, lessonVideo{}, nil
	}

	for key := range fm {
		if key != lessonVideoURLKey {
			return "", lessonVideo{}, fmt.Errorf("unsupported frontmatter key %q in %s: lesson files support only %s (if this is lesson text between two thematic breaks, write the first break as *** instead of ---)", key, name, lessonVideoURLKey)
		}
	}

	video := lessonVideo{Set: true}
	switch v := fm[lessonVideoURLKey].(type) {
	case nil:
	case string:
		video.URL = strings.TrimSpace(v)
	default:
		return "", lessonVideo{}, fmt.Errorf("invalid %s in %s: expected a URL string, got %T", lessonVideoURLKey, name, v)
	}
	if video.URL != "" {
		u, err := validateLessonVideoURL(video.URL)
		if err != nil {
			return "", lessonVideo{}, fmt.Errorf("invalid %s in %s: %w", lessonVideoURLKey, name, err)
		}
		if !isYouTubeVideoURL(u) {
			video.Warning = fmt.Sprintf("%s: %s %q is not a YouTube video link. The Andamio app embeds only YouTube videos, so learners will not see it there.", name, lessonVideoURLKey, video.URL)
		}
	}
	return string(rest), video, nil
}

// validateLessonVideoURL requires an absolute http or https URL with a host.
func validateLessonVideoURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("%q is not a URL", raw)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("%q must be an absolute http or https URL", raw)
	}
	if u.Host == "" {
		return nil, fmt.Errorf("%q has no host", raw)
	}
	return u, nil
}

var (
	youTubeHosts = map[string]bool{
		"youtube.com":              true,
		"www.youtube.com":          true,
		"m.youtube.com":            true,
		"youtu.be":                 true,
		"youtube-nocookie.com":     true,
		"www.youtube-nocookie.com": true,
	}
	youTubeVideoIDRe    = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)
	youTubeIDPathPrefix = []string{"/shorts/", "/embed/", "/live/", "/v/"}
)

// isYouTubeVideoURL reports whether the Andamio app can embed u. It mirrors
// parseYouTubeVideoId in andamio-app-v2 src/lib/youtube-embed.ts: an exact
// host allow-list and an 11-character video id. A rule change there is
// re-mirrored by hand.
func isYouTubeVideoURL(u *url.URL) bool {
	host := strings.ToLower(u.Hostname())
	if !youTubeHosts[host] {
		return false
	}
	if host == "youtu.be" {
		id, _, _ := strings.Cut(strings.TrimPrefix(u.Path, "/"), "/")
		return youTubeVideoIDRe.MatchString(id)
	}
	if u.Path == "/watch" {
		return youTubeVideoIDRe.MatchString(u.Query().Get("v"))
	}
	for _, prefix := range youTubeIDPathPrefix {
		if strings.HasPrefix(u.Path, prefix) {
			id, _, _ := strings.Cut(strings.TrimPrefix(u.Path, prefix), "/")
			// "videoseries" is the playlist embed segment, not a video id.
			return id != "videoseries" && youTubeVideoIDRe.MatchString(id)
		}
	}
	return false
}

func parseSLTsFromOutline(content string) []string {
	var slts []string
	lines := strings.Split(content, "\n")
	inSLTSection := false

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)

		// Look for ## SLTs or ## SLT heading (case-insensitive, exact match per format guide)
		lower := strings.ToLower(trimmed)
		if lower == "## slts" || lower == "## slt" {
			inSLTSection = true
			continue
		}

		// Stop at next heading
		if inSLTSection && strings.HasPrefix(trimmed, "#") {
			break
		}

		// Parse numbered list items
		if inSLTSection {
			if matches := sltLineRe.FindStringSubmatch(trimmed); len(matches) > 1 {
				slts = append(slts, matches[1])
			}
		}
	}

	return slts
}

func extractLessonNumber(path string) int {
	base := filepath.Base(path)
	if matches := lessonNumRe.FindStringSubmatch(base); len(matches) > 1 {
		num, _ := strconv.Atoi(matches[1])
		return num
	}
	return 0
}

// markdownToTiptap converts Markdown to Tiptap JSON using goldmark.
// The manifest maps local image filenames (e.g. "diagram.png") to their original CDN URLs.
// Manifest URLs are resolved via string replacement before parsing, so the AST converter
// only ever sees fully-qualified URLs.
func markdownToTiptap(md string, manifest map[string]string) (map[string]interface{}, error) {
	// Pre-process: replace local asset paths with original CDN URLs from manifest
	md = resolveManifestPaths(md, manifest)

	// Create goldmark parser with GFM extensions
	gm := goldmark.New(
		goldmark.WithExtensions(extension.GFM),
		goldmark.WithParserOptions(
			parser.WithAutoHeadingID(),
		),
	)

	reader := text.NewReader([]byte(md))
	doc := gm.Parser().Parse(reader)

	// Convert AST to Tiptap
	content := convertNode(doc, []byte(md))

	return map[string]interface{}{
		"type":    "doc",
		"content": content,
	}, nil
}

// resolveManifestPaths replaces local asset references with original CDN URLs.
// e.g. "assets/diagram.png" → "https://cdn.andamio.io/images/abc/diagram.png"
func resolveManifestPaths(md string, manifest map[string]string) string {
	if len(manifest) == 0 {
		return md
	}
	for filename, url := range manifest {
		md = strings.ReplaceAll(md, "assets/"+filename, url)
	}
	return md
}

func convertNode(n ast.Node, source []byte) []interface{} {
	var result []interface{}

	for child := n.FirstChild(); child != nil; child = child.NextSibling() {
		node := convertSingleNode(child, source)
		if node != nil {
			result = append(result, node)
		}
	}

	return result
}

func convertSingleNode(n ast.Node, source []byte) map[string]interface{} {
	switch node := n.(type) {
	case *ast.Paragraph:
		// Check for solo-image paragraph → imageBlock (matches app behavior)
		if node.ChildCount() == 1 {
			if img, ok := node.FirstChild().(*ast.Image); ok {
				src := string(img.Destination)
				alt := string(img.Text(source))
				if strings.HasPrefix(src, "http://") || strings.HasPrefix(src, "https://") {
					return imageBlockNode(src, alt)
				}
				// Unresolved local image — placeholder
				if alt == "" {
					alt = "[image]"
				}
				return map[string]interface{}{
					"type": "paragraph",
					"content": []interface{}{
						map[string]interface{}{
							"type": "text",
							"text": fmt.Sprintf("[Image: %s]", alt),
						},
					},
				}
			}
		}

		content := convertInlineContent(node, source)
		if len(content) == 0 {
			return nil
		}
		return map[string]interface{}{
			"type":    "paragraph",
			"content": content,
		}

	case *ast.TextBlock:
		// TextBlock is used inside tight list items (no blank lines between items).
		// Treat the same as a paragraph so bullet text isn't silently dropped.
		content := convertInlineContent(node, source)
		if len(content) == 0 {
			return nil
		}
		return map[string]interface{}{
			"type":    "paragraph",
			"content": content,
		}

	case *ast.Heading:
		content := convertInlineContent(node, source)
		return map[string]interface{}{
			"type": "heading",
			"attrs": map[string]interface{}{
				"level": node.Level,
			},
			"content": content,
		}

	case *ast.List:
		listType := "bulletList"
		if node.IsOrdered() {
			listType = "orderedList"
		}
		items := convertNode(node, source)
		return map[string]interface{}{
			"type":    listType,
			"content": items,
		}

	case *ast.ListItem:
		// List items contain paragraphs and possibly nested lists
		content := convertNode(node, source)
		return map[string]interface{}{
			"type":    "listItem",
			"content": content,
		}

	case *ast.FencedCodeBlock:
		var code strings.Builder
		lines := node.Lines()
		for i := 0; i < lines.Len(); i++ {
			line := lines.At(i)
			code.Write(line.Value(source))
		}
		lang := string(node.Language(source))
		return map[string]interface{}{
			"type": "codeBlock",
			"attrs": map[string]interface{}{
				"language": lang,
			},
			"content": []interface{}{
				map[string]interface{}{
					"type": "text",
					"text": strings.TrimSuffix(code.String(), "\n"),
				},
			},
		}

	case *ast.CodeBlock:
		var code strings.Builder
		lines := node.Lines()
		for i := 0; i < lines.Len(); i++ {
			line := lines.At(i)
			code.Write(line.Value(source))
		}
		return map[string]interface{}{
			"type":  "codeBlock",
			"attrs": map[string]interface{}{},
			"content": []interface{}{
				map[string]interface{}{
					"type": "text",
					"text": strings.TrimSuffix(code.String(), "\n"),
				},
			},
		}

	case *ast.Blockquote:
		content := convertNode(node, source)
		return map[string]interface{}{
			"type":    "blockquote",
			"content": content,
		}

	case *ast.ThematicBreak:
		return map[string]interface{}{
			"type": "horizontalRule",
		}

	case *extast.Table:
		var rows []interface{}
		rowIndex := 0
		for row := node.FirstChild(); row != nil; row = row.NextSibling() {
			if _, ok := row.(*extast.TableRow); !ok {
				if _, ok := row.(*extast.TableHeader); !ok {
					continue
				}
			}
			var cells []interface{}
			for cell := row.FirstChild(); cell != nil; cell = cell.NextSibling() {
				tc, ok := cell.(*extast.TableCell)
				if !ok {
					continue
				}
				cellType := "tableCell"
				if rowIndex == 0 {
					cellType = "tableHeader"
				}
				content := convertInlineContent(tc, source)
				if content == nil {
					content = []interface{}{}
				}
				cellNode := map[string]interface{}{
					"type": cellType,
					"content": []interface{}{
						map[string]interface{}{
							"type":    "paragraph",
							"content": content,
						},
					},
				}
				if tc.Alignment != extast.AlignNone {
					align := "left"
					switch tc.Alignment {
					case extast.AlignCenter:
						align = "center"
					case extast.AlignRight:
						align = "right"
					}
					cellNode["attrs"] = map[string]interface{}{
						"textAlign": align,
					}
				}
				cells = append(cells, cellNode)
			}
			rows = append(rows, map[string]interface{}{
				"type":    "tableRow",
				"content": cells,
			})
			rowIndex++
		}
		return map[string]interface{}{
			"type":    "table",
			"content": rows,
		}

	case *ast.Image:
		src := string(node.Destination)
		alt := string(node.Text(source))

		// Block-level image → imageBlock (matches app behavior)
		if strings.HasPrefix(src, "http://") || strings.HasPrefix(src, "https://") {
			return imageBlockNode(src, alt)
		}

		// Unresolved local image — placeholder
		if alt == "" {
			alt = "[image]"
		}
		return map[string]interface{}{
			"type": "paragraph",
			"content": []interface{}{
				map[string]interface{}{
					"type": "text",
					"text": fmt.Sprintf("[Image: %s]", alt),
				},
			},
		}

	default:
		// For unhandled block nodes, try to convert children
		if n.HasChildren() {
			content := convertNode(n, source)
			if len(content) > 0 {
				if m, ok := content[0].(map[string]interface{}); ok {
					return m
				}
			}
		}
	}

	return nil
}

func convertInlineContent(n ast.Node, source []byte) []interface{} {
	var result []interface{}

	for child := n.FirstChild(); child != nil; child = child.NextSibling() {
		nodes := convertInlineNode(child, source)
		result = append(result, nodes...)
	}

	return result
}

func convertInlineNode(n ast.Node, source []byte) []interface{} {
	switch node := n.(type) {
	case *ast.Text:
		text := string(node.Segment.Value(source))
		if text == "" {
			return nil
		}
		result := map[string]interface{}{
			"type": "text",
			"text": text,
		}
		// Handle soft line breaks
		if node.SoftLineBreak() {
			result["text"] = text + " "
		}
		return []interface{}{result}

	case *ast.String:
		text := string(node.Value)
		if text == "" {
			return nil
		}
		return []interface{}{
			map[string]interface{}{
				"type": "text",
				"text": text,
			},
		}

	case *ast.CodeSpan:
		text := string(node.Text(source))
		return []interface{}{
			map[string]interface{}{
				"type": "text",
				"text": text,
				"marks": []interface{}{
					map[string]interface{}{"type": "code"},
				},
			},
		}

	case *ast.Emphasis:
		// Collect child text with marks
		var children []interface{}
		for child := node.FirstChild(); child != nil; child = child.NextSibling() {
			nodes := convertInlineNode(child, source)
			children = append(children, nodes...)
		}

		// Apply emphasis mark (level 1 = italic, level 2 = bold)
		markType := "italic"
		if node.Level == 2 {
			markType = "bold"
		}

		for _, c := range children {
			if m, ok := c.(map[string]interface{}); ok {
				marks, _ := m["marks"].([]interface{})
				marks = append(marks, map[string]interface{}{"type": markType})
				m["marks"] = marks
			}
		}

		return children

	case *extast.Strikethrough:
		// Collect child text with strike mark
		var children []interface{}
		for child := node.FirstChild(); child != nil; child = child.NextSibling() {
			nodes := convertInlineNode(child, source)
			children = append(children, nodes...)
		}

		// Apply strike mark
		for _, c := range children {
			if m, ok := c.(map[string]interface{}); ok {
				marks, _ := m["marks"].([]interface{})
				marks = append(marks, map[string]interface{}{"type": "strike"})
				m["marks"] = marks
			}
		}

		return children

	case *ast.Link:
		// Collect child text
		var textContent string
		for child := node.FirstChild(); child != nil; child = child.NextSibling() {
			if t, ok := child.(*ast.Text); ok {
				textContent += string(t.Segment.Value(source))
			}
		}

		href := string(node.Destination)
		return []interface{}{
			map[string]interface{}{
				"type": "text",
				"text": textContent,
				"marks": []interface{}{
					map[string]interface{}{
						"type": "link",
						"attrs": map[string]interface{}{
							"href": href,
						},
					},
				},
			},
		}

	case *ast.AutoLink:
		href := string(node.URL(source))
		return []interface{}{
			map[string]interface{}{
				"type": "text",
				"text": href,
				"marks": []interface{}{
					map[string]interface{}{
						"type": "link",
						"attrs": map[string]interface{}{
							"href": href,
						},
					},
				},
			},
		}

	case *ast.Image:
		src := string(node.Destination)
		alt := string(node.Text(source))

		// Inline image with resolved URL → imageBlock
		if strings.HasPrefix(src, "http://") || strings.HasPrefix(src, "https://") {
			return []interface{}{imageBlockNode(src, alt)}
		}

		// Unresolved local image — placeholder text
		return []interface{}{
			map[string]interface{}{
				"type": "text",
				"text": fmt.Sprintf("[Image: %s]", alt),
			},
		}

	case *ast.RawHTML:
		// Skip raw HTML
		return nil

	default:
		// For unknown inline nodes, try to get text content
		if n.HasChildren() {
			var result []interface{}
			for child := n.FirstChild(); child != nil; child = child.NextSibling() {
				nodes := convertInlineNode(child, source)
				result = append(result, nodes...)
			}
			return result
		}
	}

	return nil
}

// ExistingModuleData holds the current state of the module from the API
type ExistingModuleData struct {
	Status       string
	SLTCount     int                            // number of existing SLTs
	Lessons      map[int]map[string]interface{} // slt_index → lesson fields
	Introduction map[string]interface{}
	Assignment   map[string]interface{}
}

// fetchExistingModule gets the current module state from the teacher endpoint.
// This is used to merge existing metadata (titles, descriptions, image_url, video_url)
// with the new content being imported.
func fetchExistingModule(ctx context.Context, c *client.Client, courseID, moduleCode string) (*ExistingModuleData, error) {
	var resp map[string]interface{}
	reqBody := map[string]string{"course_id": courseID}
	if err := c.Post(ctx, "/api/v2/course/teacher/course-modules/list", reqBody, &resp); err != nil {
		return nil, fmt.Errorf("failed to fetch module: %w", err)
	}

	modules, ok := resp["data"].([]interface{})
	if !ok {
		return nil, fmt.Errorf("unexpected response format")
	}

	for _, m := range modules {
		mod, ok := m.(map[string]interface{})
		if !ok {
			continue
		}
		content, ok := mod["content"].(map[string]interface{})
		if !ok {
			continue
		}
		code, ok := content["course_module_code"].(string)
		if !ok || code != moduleCode {
			continue
		}

		existing := &ExistingModuleData{
			Lessons: make(map[int]map[string]interface{}),
		}

		if status, ok := content["module_status"].(string); ok {
			existing.Status = status
		}

		// Extract existing SLT count and lesson metadata keyed by slt_index
		if slts, ok := content["slts"].([]interface{}); ok {
			existing.SLTCount = len(slts)
			for i, slt := range slts {
				sltMap, ok := slt.(map[string]interface{})
				if !ok {
					continue
				}
				if lesson, ok := sltMap["lesson"].(map[string]interface{}); ok {
					existing.Lessons[i+1] = lesson
				}
			}
		}

		// Extract existing introduction metadata
		if intro, ok := content["introduction"].(map[string]interface{}); ok {
			existing.Introduction = intro
		}

		// Extract existing assignment metadata
		if assign, ok := content["assignment"].(map[string]interface{}); ok {
			existing.Assignment = assign
		}

		return existing, nil
	}

	// A module with content comes from db-api, so a found module is complete
	// even when Andamioscan was down. Not found on a degraded list depends on
	// WHICH backend was missing: with db-api down the module may exist with
	// content the list could not show; with only Andamioscan down the db list
	// is complete and authoritative, so absent means absent (and --create
	// must keep working through an Andamioscan outage).
	if warning := metaWarning(resp); warning != "" && warningHidesDBContent(warning) {
		return nil, fmt.Errorf("%w: %s (module '%s' in course '%s' may exist but was not returned)", errDegradedRead, warning, moduleCode, courseID)
	}
	return nil, fmt.Errorf("%w: '%s' in course '%s'", errModuleNotFound, moduleCode, courseID)
}

// warningHidesDBContent reports whether a merged-read meta.warning means the
// db-api side — the only source of module content — was unavailable. Only the
// on-chain-only warning ("On-chain state not available, ...") leaves the db
// list authoritative. Anything else, including the off-chain warnings ("Off-chain
// content not available, ...", formerly "DB API unavailable, ...") and text
// this CLI does not recognise, is treated as hiding content, the conservative
// reading.
func warningHidesDBContent(warning string) bool {
	return !strings.HasPrefix(strings.ToLower(strings.TrimSpace(warning)), "on-chain state not available")
}

func updateModuleContent(ctx context.Context, c *client.Client, courseID string, data *ImportData, existing *ExistingModuleData, sltsLocked bool, dryRun bool, showPayload bool) (map[string]interface{}, error) {
	isJSON := output.GetFormat() == output.FormatJSON

	// sltCount is how many SLTs the module holds once this import is applied.
	// With SLTs unlocked the local outline replaces the module's SLTs, so a
	// lesson for an SLT this import adds is sent in the same request: the API
	// applies SLTs before lessons.
	sltCount := existing.SLTCount
	if !sltsLocked && len(data.SLTs) > 0 {
		sltCount = len(data.SLTs)
	}

	// Build local lessons indexed by SLT number
	localByIndex := map[int]map[string]interface{}{}
	for _, lesson := range data.Lessons {
		// Warn and skip lessons beyond SLT count
		if existing.SLTCount > 0 && lesson.Index > sltCount {
			if !isJSON {
				fmt.Fprintf(os.Stderr, "  Warning: lesson-%d.md references SLT %d but module only has %d SLTs — skipping\n", lesson.Index, lesson.Index, sltCount)
			}
			continue
		}

		l := map[string]interface{}{
			"slt_index":    lesson.Index,
			"content_json": lesson.TiptapJSON,
		}

		// Use H1-extracted title; fall back to existing title
		if lesson.Title != "" {
			l["title"] = lesson.Title
		} else if existingLesson, ok := existing.Lessons[lesson.Index]; ok {
			if v, ok := existingLesson["title"].(string); ok && v != "" {
				l["title"] = v
			}
		}

		// Preserve existing metadata not in markdown files
		if existingLesson, ok := existing.Lessons[lesson.Index]; ok {
			for _, field := range []string{"description", "image_url", "video_url"} {
				if v, ok := existingLesson[field]; ok && v != nil && v != "" {
					l[field] = v
				}
			}
		}

		// Frontmatter video_url wins over the preserved value; empty clears it.
		if lesson.VideoURLSet {
			existingVideo, _ := existing.Lessons[lesson.Index]["video_url"].(string)
			delete(l, "video_url")
			if lesson.VideoURL != "" {
				l["video_url"] = lesson.VideoURL
			}
			if !isJSON && lesson.VideoURL != existingVideo {
				if lesson.VideoURL != "" {
					fmt.Fprintf(os.Stderr, "  lesson-%d.md: video set to %s\n", lesson.Index, lesson.VideoURL)
				} else {
					fmt.Fprintf(os.Stderr, "  lesson-%d.md: video cleared\n", lesson.Index)
				}
			}
		}

		localByIndex[lesson.Index] = l
	}

	// Merge: local files take precedence, existing API lessons fill gaps.
	// This prevents the replace-all semantic from deleting lessons that have no local file.
	// When SLTCount is 0 (new module), use local lessons directly without merge.
	var lessons []map[string]interface{}
	if existing.SLTCount == 0 {
		for _, l := range localByIndex {
			lessons = append(lessons, l)
		}
	}
	for i := 1; existing.SLTCount > 0 && i <= sltCount; i++ {
		if local, ok := localByIndex[i]; ok {
			lessons = append(lessons, local)
		} else if existingLesson, ok := existing.Lessons[i]; ok {
			// Preserve existing lesson from API (no local file for this SLT)
			preserved := map[string]interface{}{"slt_index": i}
			for _, field := range []string{"title", "content_json", "description", "image_url", "video_url"} {
				if v, ok := existingLesson[field]; ok && v != nil {
					preserved[field] = v
				}
			}
			lessons = append(lessons, preserved)
			if !isJSON {
				fmt.Fprintf(os.Stderr, "  Preserved existing lesson for SLT %d (no local file)\n", i)
			}
		}
	}

	payload := map[string]interface{}{
		"course_id":          courseID,
		"course_module_code": data.ModuleCode,
		"title":              data.Title,
	}

	// Only include lessons if there are any to send (omitting = preserve existing per API contract)
	if len(lessons) > 0 {
		payload["lessons"] = lessons
	}

	// Only include SLTs if they're not locked (module is in DRAFT status)
	if !sltsLocked {
		slts := make([]map[string]interface{}, len(data.SLTs))
		for i, sltText := range data.SLTs {
			slt := map[string]interface{}{
				"slt_text": sltText,
			}
			// Include slt_index only for an SLT the module already has.
			// Omitting slt_index triggers creation (API contract); the API
			// ignores an slt_index with no SLT behind it, so sending one for
			// an added SLT drops it.
			if i < existing.SLTCount {
				slt["slt_index"] = i + 1
			}
			slts[i] = slt
		}
		payload["slts"] = slts
	}

	// Compute and include SLT hash when SLTs exist
	if len(data.SLTs) > 0 {
		sltHash := cardano.ComputeSltHash(data.SLTs)
		if !isJSON {
			fmt.Fprintf(os.Stderr, "  Computed SLT hash: %s\n", sltHash)
		}
		if !sltsLocked {
			payload["slt_hash"] = sltHash
		}
	}

	// Build introduction — H1 title from file, preserve existing metadata
	if data.Introduction != nil {
		intro := map[string]interface{}{
			"content_json": data.Introduction.TiptapJSON,
		}
		if data.Introduction.Title != "" {
			intro["title"] = data.Introduction.Title
		} else if existing.Introduction != nil {
			if v, ok := existing.Introduction["title"].(string); ok && v != "" {
				intro["title"] = v
			}
		}
		if existing.Introduction != nil {
			for _, field := range []string{"description", "image_url", "video_url"} {
				if v, ok := existing.Introduction[field]; ok && v != nil && v != "" {
					intro[field] = v
				}
			}
		}
		payload["introduction"] = intro
	}

	// Build assignment — H1 title from file, preserve existing metadata. A quiz
	// assignment carries its file bytes as content_json (RawJSON) instead of a
	// converted Tiptap document.
	if data.Assignment != nil {
		var contentJSON interface{} = data.Assignment.TiptapJSON
		if data.Assignment.RawJSON != nil {
			contentJSON = data.Assignment.RawJSON
		}
		assign := map[string]interface{}{
			"content_json": contentJSON,
		}
		if data.Assignment.Title != "" {
			assign["title"] = data.Assignment.Title
		} else if existing.Assignment != nil {
			if v, ok := existing.Assignment["title"].(string); ok && v != "" {
				assign["title"] = v
			}
		}
		// A quiz file carries no title. db-api stores Title as a plain
		// string, so omitting it here would silently publish an untitled
		// assignment; refuse, as import-assignment does (R5).
		if _, ok := assign["title"]; !ok && data.Assignment.RawJSON != nil {
			return nil, fmt.Errorf("title required for a module with no existing assignment: assignment.quiz.json carries no title. Publish it first with 'andamio course import-assignment %s %s assignment.quiz.json --title <title>', then import the directory", courseID, data.ModuleCode)
		}
		if existing.Assignment != nil {
			for _, field := range []string{"description", "image_url", "video_url"} {
				if v, ok := existing.Assignment[field]; ok && v != nil && v != "" {
					assign[field] = v
				}
			}
		}
		payload["assignment"] = assign
	}

	// Dry-run: return the payload envelope. In text mode, the handler
	// renders the summary first; the full JSON payload is printed only
	// when the caller passes --show-payload. Keeps stderr/stdout noise
	// proportional to what's useful by default (closes #61).
	if dryRun {
		payloadJSON, err := json.MarshalIndent(payload, "", "  ")
		if err != nil {
			return nil, fmt.Errorf("failed to marshal payload: %w", err)
		}
		if showPayload && output.GetFormat() != output.FormatJSON {
			fmt.Fprintln(os.Stderr, "Dry-run payload (not sent):")
			fmt.Fprintln(os.Stderr, string(payloadJSON))
		}
		return map[string]interface{}{
			"dry_run": true,
			"payload": payload,
			"changes": map[string]interface{}{},
		}, nil
	}

	var resp map[string]interface{}
	if err := c.Post(ctx, "/api/v2/course/teacher/course-module/update", payload, &resp); err != nil {
		return nil, fmt.Errorf("failed to update module: %w", err)
	}

	return resp, nil
}

// uploadImage uploads a single image file to the app's /api/upload endpoint.
// Returns the public CDN URL on success.
func uploadImage(cfg *config.Config, filePath string) (string, error) {
	// Derive app URL from API URL via the shared helper, which handles both
	// host shapes (preprod's `.api.` subdomain and mainnet's bare `//api.`).
	// A plain `.api.` replace no-ops on mainnet and 404s the upload (issue #117).
	uploadURL := appURLFromBase(cfg.BaseURL) + "/api/upload"

	// Read file
	fileData, err := os.ReadFile(filePath)
	if err != nil {
		return "", fmt.Errorf("failed to read %s: %w", filepath.Base(filePath), err)
	}

	// 5MB limit (matches app validation)
	if len(fileData) > 5*1024*1024 {
		return "", fmt.Errorf("%s exceeds 5MB limit (%d bytes)", filepath.Base(filePath), len(fileData))
	}

	// Determine MIME type from extension
	mimeType := ""
	switch strings.ToLower(filepath.Ext(filePath)) {
	case ".png":
		mimeType = "image/png"
	case ".jpg", ".jpeg":
		mimeType = "image/jpeg"
	case ".gif":
		mimeType = "image/gif"
	case ".webp":
		mimeType = "image/webp"
	default:
		return "", fmt.Errorf("%s: unsupported image type (allowed: PNG, JPG, GIF, WebP)", filepath.Base(filePath))
	}

	// Build multipart form with correct Content-Type
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	partHeader := make(textproto.MIMEHeader)
	safeName := strings.ReplaceAll(filepath.Base(filePath), `"`, `_`)
	partHeader.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="%s"`, safeName))
	partHeader.Set("Content-Type", mimeType)
	part, err := writer.CreatePart(partHeader)
	if err != nil {
		return "", err
	}
	if _, err := part.Write(fileData); err != nil {
		return "", err
	}
	writer.Close()

	// Send request
	req, err := http.NewRequest("POST", uploadURL, &buf)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+cfg.UserJWT)

	httpClient := &http.Client{Timeout: 30 * time.Second}
	resp, err := httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("upload request failed: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("upload failed (%d): %s", resp.StatusCode, string(body))
	}

	var result struct {
		URL         string `json:"url"`
		Key         string `json:"key"`
		Size        int    `json:"size"`
		ContentType string `json:"contentType"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return "", fmt.Errorf("failed to parse upload response: %w", err)
	}

	return result.URL, nil
}

// uploadNewImages uploads images not in the manifest and adds their URLs to the manifest.
// Returns the number of images successfully uploaded.
func uploadNewImages(cfg *config.Config, assetsDir string, newImages []string, manifest map[string]string) (int, []string) {
	var uploaded int
	var failed []string

	for _, filename := range newImages {
		filePath := filepath.Join(assetsDir, filename)
		url, err := uploadImage(cfg, filePath)
		if err != nil {
			failed = append(failed, fmt.Sprintf("%s: %v", filename, err))
			continue
		}
		manifest[filename] = url
		uploaded++
	}

	return uploaded, failed
}
