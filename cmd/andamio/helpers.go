package main

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Andamio-Platform/andamio-cli/internal/apierr"
	"github.com/Andamio-Platform/andamio-cli/internal/client"
	"github.com/Andamio-Platform/andamio-cli/internal/config"
	"github.com/Andamio-Platform/andamio-cli/internal/output"
	"github.com/spf13/cobra"
)

// registerOrUpdate posts payload to registerPath. When the record already
// exists (409), it posts the same fields, minus idKey and the register-only
// tx_hash, to updatePath as {idKey: id, "data": {...}} and reports
// updated=true. With no fields besides idKey there is nothing to update, and
// the 409 is returned as it came.
func registerOrUpdate(ctx context.Context, c *client.Client, registerPath, updatePath, idKey string, payload map[string]interface{}, resp *map[string]interface{}) (updated bool, err error) {
	err = c.Post(ctx, registerPath, payload, resp)
	var conflict *apierr.ConflictError
	if err == nil || !errors.As(err, &conflict) {
		return false, err
	}
	data := map[string]interface{}{}
	for k, v := range payload {
		if k != idKey && k != "tx_hash" {
			data[k] = v
		}
	}
	if len(data) == 0 {
		return false, err
	}
	update := map[string]interface{}{idKey: payload[idKey], "data": data}
	if err := c.Post(ctx, updatePath, update, resp); err != nil {
		return false, fmt.Errorf("already registered, and the update failed: %w", err)
	}
	return true, nil
}

// jwtAuthPreRunE is a shared PersistentPreRunE that chains with root (for --output flag)
// and checks for JWT authentication. Used by all role-based parent commands.
func jwtAuthPreRunE(cmd *cobra.Command, args []string) error {
	if err := rootCmd.PersistentPreRunE(cmd, args); err != nil {
		return err
	}
	// cmd is the command cobra resolved, not the one that owns this hook. When
	// the two differ, a real subcommand is running and needs credentials. When
	// cmd is a guard-owned group, the only thing about to happen is a help dump
	// or an unknown-subcommand error — see guardUnknownSubcommands for why the
	// hook reaches these invocations at all. Gating them on auth would mean
	// `andamio teacher` refusing to list its own subcommands to a caller who
	// has not logged in yet, and `andamio teacher assignmnts` reporting the
	// login state instead of the typo.
	if isGuardedGroup(cmd) {
		return nil
	}
	return requireUserAuth()
}

// requireUserAuth loads config and returns a typed AuthError (exit 3, kind
// "auth") when no user JWT is stored — or when the stored JWT is locally
// known to be expired. The expired case fails fast client-side instead of
// burning a round trip on a request the gateway will 401 (issue #134), and
// its message names the expiry time plus the correct recovery action: a
// stored session points at `user login`; an env-sourced one points at
// ANDAMIO_JWT, because a fresh login would be shadowed by the env var on the
// next Load. Undecodable tokens are not failed here (fail open — the gateway
// stays the authority, and non-JWT test fixtures keep working); they behave
// exactly as before this check existed.
//
// Shared by jwtAuthPreRunE and the hand-rolled PreRunEs on course
// export/import/import-all/create-module and tx build/register/run — the
// missing-JWT message must stay identical across all of them.
func requireUserAuth() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if !cfg.HasUserAuth() {
		return &apierr.AuthError{Message: "not authenticated. Run 'andamio user login' first"}
	}
	if exp, ok := config.TokenExpiry(cfg.UserJWT); ok && config.ExpiredAt(exp, time.Now()) {
		return expiredAuthError("session", exp, cfg.UserJWTRecoveryHint())
	}
	return nil
}

// expiredAuthError builds the exit-3 / kind-auth error for a locally-expired
// token. Shared by the user-slot fail-fast above and the dev-slot gate in
// devKeysClient so the message shape cannot drift between the two.
func expiredAuthError(what string, exp time.Time, hint string) *apierr.AuthError {
	return &apierr.AuthError{Message: fmt.Sprintf(
		"%s expired at %s. %s", what, exp.Local().Format(time.RFC1123), hint)}
}

// withTierLimitRemedy appends a CLI-authored remedy line to a tier-limit
// error in every output mode except JSON, where the "error" value stays the
// gateway's message (scripts branch on kind). It lives at the command layer
// because only the command knows which remedy applies. Wraps with %w so
// apierr.Kind (and exit 7) still resolve.
func withTierLimitRemedy(err error, remedy string) error {
	var tl *apierr.TierLimitError
	if !errors.As(err, &tl) || output.GetFormat() == output.FormatJSON {
		return err
	}
	return fmt.Errorf("%w\n%s", err, remedy)
}

// getJSON is a helper for simple GET endpoints that return JSON
func getJSON(ctx context.Context, path string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	c := client.New(cfg)
	// Decode into interface{}, not map[string]interface{}: the gateway returns a
	// bare JSON array for some endpoints (/api/v2/tx/pending returns [] when
	// nothing is pending). A map target makes those a hard unmarshal failure —
	// exit 1 with a Go-internals message — which violates the failure contract's
	// rule that an empty result is exit 0 with an empty collection. The output
	// layer already handles top-level arrays (printAsCSV switches on
	// []interface{}); only this decode target blocked them.
	var result interface{}
	if err := c.Get(ctx, path, &result); err != nil {
		return err
	}

	warnMetaWarning(result)
	return output.PrintJSON(result)
}

// metaWarning returns the gateway's meta.warning from a decoded envelope, or
// "" when absent. Merged read endpoints set it (with a 206) when one backend
// was unavailable and the response is degraded — e.g. "DB API unavailable,
// showing on-chain data only".
func metaWarning(v interface{}) string {
	m, ok := v.(map[string]interface{})
	if !ok {
		return ""
	}
	meta, ok := m["meta"].(map[string]interface{})
	if !ok {
		return ""
	}
	w, _ := meta["warning"].(string)
	return strings.TrimSpace(w)
}

// warnMetaWarning prints the gateway's meta.warning to stderr in every mode
// except JSON, where the envelope (meta included) passes through on stdout
// and scripts read it there. Progress-to-stderr rule: never on stdout.
func warnMetaWarning(v interface{}) {
	if w := metaWarning(v); w != "" && output.GetFormat() != output.FormatJSON {
		fmt.Fprintf(os.Stderr, "warning: %s\n", w)
	}
}

// getJSONWithHint wraps getJSON and replaces NotFoundError messages with a contextual hint.
func getJSONWithHint(ctx context.Context, path, notFoundHint string) error {
	err := getJSON(ctx, path)
	if err != nil {
		var notFound *apierr.NotFoundError
		if errors.As(err, &notFound) {
			return &apierr.NotFoundError{Message: notFoundHint}
		}
		return err
	}
	return nil
}

// truncateUTF8 truncates a string to maxRunes runes, appending "..." if truncated.
func truncateUTF8(s string, maxRunes int) string {
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxRunes-3]) + "..."
}

// padRunes right-pads s with spaces to width runes (not bytes). Go's fmt width
// specifier counts bytes, so multi-byte content like "—" (3 bytes, 1 rune)
// would underpad visible columns with %-Ns. Use this when a dynamic-width
// column may contain non-ASCII content and the next column must stay aligned.
func padRunes(s string, width int) string {
	n := utf8.RuneCountInString(s)
	if n >= width {
		return s
	}
	return s + strings.Repeat(" ", width-n)
}

// printList fetches a list endpoint and prints using PrintList.
//
// An empty result is a success, not an error: JSON mode emits {"data": []} and
// the command exits 0. That is deliberate and load-bearing. "Nothing found",
// "could not reach the service" and "not permitted" are three different
// outcomes that a caller has to act on differently, and collapsing the first
// into an error would put it back on the same footing as the other two.
// Exit codes 0 / 5 / 3 and kinds ""/unreachable/auth keep them apart — see the
// exit-code contract in main.go.
//
// The human-readable empty message goes to stderr so stdout stays parseable.
func printList(ctx context.Context, path, emptyMsg, titleKey, idKey string, usePost bool) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	c := client.New(cfg)
	var response map[string]interface{}
	var reqErr error
	if usePost {
		reqErr = c.Post(ctx, path, nil, &response)
	} else {
		reqErr = c.Get(ctx, path, &response)
	}
	if reqErr != nil {
		return reqErr
	}
	warnMetaWarning(response)

	data, ok := response["data"].([]interface{})
	if !ok || len(data) == 0 {
		if output.GetFormat() == output.FormatJSON {
			empty := map[string]interface{}{"data": []interface{}{}}
			if meta, ok := response["meta"]; ok {
				empty["meta"] = meta
			}
			return output.PrintJSON(empty)
		} else {
			fmt.Fprintln(os.Stderr, emptyMsg)
		}
		return nil
	}

	items := make([]map[string]interface{}, 0, len(data))
	for _, item := range data {
		if m, ok := item.(map[string]interface{}); ok {
			items = append(items, m)
		}
	}

	// Non-empty lists emit a bare array in JSON mode (todos/038 records the
	// envelope inconsistency; changing the shape is its own breaking change).
	// There is no slot for meta.warning in that shape, and making the shape
	// depend on whether the gateway was degraded would be worse than losing
	// the warning from stdout — so a degraded list says so on stderr in JSON
	// mode too. Scripts that must detect degradation use `get` (envelope
	// passes through) or check stderr.
	if w := metaWarning(response); w != "" && output.GetFormat() == output.FormatJSON {
		fmt.Fprintf(os.Stderr, "warning: %s\n", w)
	}
	return output.PrintList(items, titleKey, idKey)
}

// printListPost fetches a POST list endpoint with a payload and prints using PrintList.
// Use this for role-based list endpoints that require a body (e.g., project-id filter).
func printListPost(ctx context.Context, path string, payload interface{}, emptyMsg, titleKey, idKey string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	c := client.New(cfg)
	var response map[string]interface{}
	if err := c.Post(ctx, path, payload, &response); err != nil {
		return err
	}
	warnMetaWarning(response)

	if output.GetFormat() == output.FormatJSON {
		return output.PrintJSON(response)
	}

	data, ok := response["data"].([]interface{})
	if !ok || len(data) == 0 {
		fmt.Fprintln(os.Stderr, emptyMsg)
		return nil
	}

	items := make([]map[string]interface{}, 0, len(data))
	for _, item := range data {
		if m, ok := item.(map[string]interface{}); ok {
			items = append(items, m)
		}
	}

	return output.PrintList(items, titleKey, idKey)
}

// isHex returns true if s is a valid hex-encoded string (even length, all hex chars).
func isHex(s string) bool {
	if len(s) == 0 || len(s)%2 != 0 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

// hexEncodeAssetName hex-encodes an asset name if it is not already hex.
// Empty strings are passed through unchanged.
func hexEncodeAssetName(name string) string {
	if name == "" || isHex(name) {
		return name
	}
	return hex.EncodeToString([]byte(name))
}

// hexDecodeAssetName attempts to decode a hex-encoded asset name to UTF-8.
// Returns the original string if decoding fails or produces non-UTF-8.
func hexDecodeAssetName(name string) string {
	if name == "" {
		return name
	}
	decoded, err := hex.DecodeString(name)
	if err != nil {
		return name
	}
	s := string(decoded)
	if !utf8.ValidString(s) {
		return name
	}
	return s
}

// normalizeForHashing normalizes a value for deterministic hashing.
// Primary purpose: trims whitespace from strings to match @andamio/core
// computeCommitmentHash. Go's json.Marshal already sorts map keys alphabetically;
// this function adds string trimming and recursive normalization.
//
// NOT DEAD CODE, despite having no production caller since 1.0. Evidence
// submission moved to the Andamio app when the learner and contributor surface
// was removed (issue #129), which retired this function's only command-side
// consumer. It is deliberately retained because
// commitment_hash_parity_test.go pins it against a hand-verified
// @andamio/core vector — a cross-repo contract that took real work to
// establish and that would have to be rebuilt from scratch if evidence
// hashing returns to the CLI (learner support is scoped out of 1.0, not ruled
// out). Deleting this means deleting that guarantee; do it deliberately or
// not at all.
func normalizeForHashing(v interface{}) interface{} {
	if v == nil {
		return nil
	}
	switch val := v.(type) {
	case string:
		return strings.TrimSpace(val)
	case map[string]interface{}:
		sorted := make(map[string]interface{}, len(val))
		for k, child := range val {
			sorted[k] = normalizeForHashing(child)
		}
		return sorted
	case []interface{}:
		out := make([]interface{}, len(val))
		for i, child := range val {
			out[i] = normalizeForHashing(child)
		}
		return out
	default:
		return v // numbers, booleans
	}
}
