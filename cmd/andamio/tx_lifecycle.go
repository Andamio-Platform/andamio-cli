package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"sync"
	"time"

	"github.com/Andamio-Platform/andamio-cli/internal/apierr"
	"github.com/Andamio-Platform/andamio-cli/internal/cardano"
	"github.com/Andamio-Platform/andamio-cli/internal/client"
	"github.com/Andamio-Platform/andamio-cli/internal/config"
	"github.com/Andamio-Platform/andamio-cli/internal/output"
	"github.com/Andamio-Platform/andamio-cli/internal/submit"
)

// TxLifecycleParams contains the parameters for executeTxLifecycle.
type TxLifecycleParams struct {
	Endpoint   string
	Body       interface{}
	SkeyPath   string
	TxType     string
	InstanceID string
	Metadata   map[string]string
	NoWait     bool
	Timeout    time.Duration
	SubmitURL  string
	Headers    []string
	Warnings   []string // carried onto every RunResult printed, including failures
	// BeforeSubmit, when not nil, runs after signing and before submitting. Its
	// error stops the lifecycle with state "before_submit_failed" and nothing
	// submitted. Running after signing means it writes nothing when the build
	// or signing fails.
	BeforeSubmit func(ctx context.Context) error
}

// executeTxLifecycle runs the full Cardano transaction lifecycle:
// build -> sign -> submit -> register -> poll.
// It returns the RunResult with partial progress on any failure.
func executeTxLifecycle(ctx context.Context, c *client.Client, cfg *config.Config, params TxLifecycleParams) (*RunResult, error) {
	isJSON := output.GetFormat() == output.FormatJSON

	// Resolve submit URL: params > config > error
	submitURL := params.SubmitURL
	if submitURL == "" {
		submitURL = cfg.SubmitURL
	}
	if submitURL == "" {
		return nil, fmt.Errorf("no submit URL configured\n\nSet one with:\n  andamio config set-submit-url <url>\n\nOr pass --submit-url <url>")
	}
	if err := config.ValidateSubmitURL(submitURL); err != nil {
		return nil, err
	}

	// Merge config headers with flag headers (flag headers take precedence)
	mergedHeaders := mergeSubmitHeaders(cfg.SubmitHeaders, params.Headers)

	// Set up a derived context for this lifecycle, rooted in the caller's ctx.
	// Cancelling the parent (root SIGINT) or the tx-specific signal handler
	// below both propagate to the HTTP calls.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var mu sync.Mutex
	result := &RunResult{TxType: params.TxType, Warnings: params.Warnings}

	fail := func(state, msg string, origErr error) error {
		mu.Lock()
		result.State = state
		result.Error = origErr.Error()
		mu.Unlock()
		if isJSON {
			mu.Lock()
			_ = output.PrintJSON(result)
			mu.Unlock()
			return &apierr.ReportedError{Err: fmt.Errorf("%s: %w", msg, origErr)}
		}
		return fmt.Errorf("%s: %w", msg, origErr)
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt)
	defer signal.Stop(sigCh)
	go func() {
		<-sigCh
		mu.Lock()
		txHash := result.TxHash
		mu.Unlock()
		if txHash != "" {
			fmt.Fprintf(os.Stderr, "\nInterrupted. Transaction may have been submitted. Check: andamio tx status %s\n", txHash)
		}
		cancel()
		os.Exit(1)
	}()

	// --- Step 1: Build ---
	mu.Lock()
	result.Step = "build"
	mu.Unlock()
	if !isJSON {
		fmt.Fprintf(os.Stderr, "  Building transaction: POST %s\n", params.Endpoint)
	}

	var buildResp map[string]interface{}
	if err := c.Post(ctx, "/api"+params.Endpoint, params.Body, &buildResp); err != nil {
		return result, fail("build_failed", "build failed", err)
	}

	mu.Lock()
	result.BuildResponse = buildResp
	mu.Unlock()

	unsignedTx, ok := buildResp["unsigned_tx"].(string)
	if !ok || unsignedTx == "" {
		return result, fail("build_failed", "build failed", fmt.Errorf("response missing unsigned_tx field"))
	}

	if !isJSON {
		fmt.Fprintf(os.Stderr, "  \u2713 Built unsigned TX\n")
	}

	// --- Step 2: Sign ---
	mu.Lock()
	result.Step = "sign"
	mu.Unlock()

	signingKey, err := cardano.LoadSigningKey(params.SkeyPath)
	if err != nil {
		return result, fail("sign_failed", "sign failed", err)
	}

	signResult, err := cardano.SignTransaction(unsignedTx, signingKey)
	if err != nil {
		return result, fail("sign_failed", "sign failed", err)
	}

	mu.Lock()
	result.TxHash = signResult.TxHash
	mu.Unlock()
	if !isJSON {
		fmt.Fprintf(os.Stderr, "  \u2713 Signed with %s (tx: %s...)\n", params.SkeyPath, signResult.TxHash[:8])
	}

	if params.BeforeSubmit != nil {
		mu.Lock()
		result.Step = "before_submit"
		mu.Unlock()
		if err := params.BeforeSubmit(ctx); err != nil {
			return result, fail("before_submit_failed", "not submitted", err)
		}
	}

	// --- Step 3: Submit ---
	mu.Lock()
	result.Step = "submit"
	mu.Unlock()
	if !isJSON {
		fmt.Fprintf(os.Stderr, "  Submitting to %s\n", submitURL)
	}

	if _, err := submit.SubmitTransaction(submitURL, signResult.SignedTx, mergedHeaders); err != nil {
		if !isJSON {
			fmt.Fprintf(os.Stderr, "  TX hash: %s\n", signResult.TxHash)
		}
		return result, fail("submit_failed", "submit failed (tx may be in mempool)", err)
	}

	if !isJSON {
		fmt.Fprintf(os.Stderr, "  \u2713 Submitted to network\n")
	}

	// --- Step 4: Register ---
	mu.Lock()
	result.Step = "register"
	mu.Unlock()

	registerPayload := map[string]interface{}{
		"tx_hash": signResult.TxHash,
		"tx_type": params.TxType,
	}
	if params.InstanceID != "" {
		registerPayload["instance_id"] = params.InstanceID
	}

	// Copy a project transaction's own task_hash into the registration
	// metadata; see extractTaskHash.
	metadata := params.Metadata
	if _, hasTaskHash := metadata["task_hash"]; !hasTaskHash {
		if th := extractTaskHash(params.Body, params.TxType); th != "" {
			if metadata == nil {
				metadata = make(map[string]string)
			}
			metadata["task_hash"] = th
		}
	}
	if len(metadata) > 0 {
		registerPayload["metadata"] = metadata
	}

	var registerResp map[string]interface{}
	if err := c.Post(ctx, "/api/v2/tx/register", registerPayload, &registerResp); err != nil {
		if !isJSON {
			fmt.Fprintf(os.Stderr, "  Warning: registration failed but TX is on-chain.\n")
			fmt.Fprintf(os.Stderr, "  TX hash: %s\n", signResult.TxHash)
			fmt.Fprintf(os.Stderr, "  Recovery: andamio tx register --tx-hash %s --tx-type %s\n", signResult.TxHash, params.TxType)
		}
		return result, fail("register_failed", "register failed", err)
	}

	if !isJSON {
		fmt.Fprintf(os.Stderr, "  \u2713 Registered as %s\n", params.TxType)
	}

	// --- Step 5: Wait for confirmation ---
	if params.NoWait {
		mu.Lock()
		result.Step = "registered"
		result.State = "registered"
		mu.Unlock()
		if isJSON {
			return result, output.PrintJSON(result)
		}
		fmt.Fprintf(os.Stderr, "  TX hash: %s\n", signResult.TxHash)
		fmt.Fprintf(os.Stderr, "\nNext: andamio tx status %s\n", signResult.TxHash)
		return result, nil
	}

	mu.Lock()
	result.Step = "polling"
	mu.Unlock()
	if !isJSON {
		fmt.Fprintf(os.Stderr, "  \u23f3 Waiting for confirmation...\n")
	}

	finalState, err := pollTxStatus(ctx, c, signResult.TxHash, params.Timeout, isJSON)
	if err != nil {
		if !isJSON {
			fmt.Fprintf(os.Stderr, "  TX hash: %s\n", signResult.TxHash)
			if finalState == "failed" {
				fmt.Fprintf(os.Stderr, "\nTransaction confirmed on-chain but DB update failed.\n")
				fmt.Fprintf(os.Stderr, "The on-chain state is authoritative — the gateway will retry automatically.\n")
				fmt.Fprintf(os.Stderr, "\nDiagnostics:\n")
				fmt.Fprintf(os.Stderr, "  andamio tx status %s\n", signResult.TxHash)
				fmt.Fprintf(os.Stderr, "\nIf the state remains 'failed', re-register to retry:\n")
				fmt.Fprintf(os.Stderr, "  andamio tx register --tx-hash %s --tx-type %s\n", signResult.TxHash, params.TxType)
			} else {
				fmt.Fprintf(os.Stderr, "\nCheck later: andamio tx status %s\n", signResult.TxHash)
			}
		}
		return result, fail(finalState, "poll failed", err)
	}

	mu.Lock()
	result.State = finalState
	result.Step = "complete"
	mu.Unlock()

	if !isJSON {
		fmt.Fprintf(os.Stderr, "  \u2713 Confirmed on-chain\n")
		fmt.Fprintf(os.Stderr, "  \u2713 DB updated \u2014 complete!\n")
	}

	return result, nil
}

// extractTaskHash returns the task_hash a project transaction's request body
// names, for its registration metadata. Returns empty string if not applicable.
//
// The Andamio API reads a project transaction's task from the chain and
// ignores a task_hash in its metadata. API versions from before that read it
// from metadata for project_join, so the body's own task_hash is still copied:
// it is the task being committed to, never a guess.
//
// A project credential claim gets none. Its request body names no task, and
// the API no longer needs one. The CLI used to look one up from the
// contributor's commitments, taking the project's first ACCEPTED commitment,
// or any chain-only one, or failing those the project's first task; with
// commitment lists built from chain (accepted, rewarded and left rows
// included) that can be another task's hash. A caller on an API that still
// needs it passes --metadata task_hash=<hash>, which is never overwritten.
func extractTaskHash(body interface{}, txType string) string {
	m, ok := body.(map[string]interface{})
	if !ok {
		return ""
	}

	switch txType {
	case "project_join", "task_submit", "task_assess":
		if th, ok := m["task_hash"].(string); ok && th != "" {
			return th
		}
	}
	return ""
}
