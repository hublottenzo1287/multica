package execenv

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/multica-ai/multica/server/internal/cli"
)

const codexSplitMarkerDir = "codex-dev-instructions"

// CodexSplitMarkerPath is the per-profile, per-workspace "this workspace once
// enabled the developer-instructions split" marker. It deliberately survives
// turning the feature off: after a rollback it is the only evidence that an
// existing thread was split-created and must not be resumed in file mode.
func CodexSplitMarkerPath(profile, workspaceID string) string {
	if strings.TrimSpace(workspaceID) == "" {
		return ""
	}
	dir, err := cli.ProfileDir(profile)
	if err != nil || strings.TrimSpace(dir) == "" {
		return ""
	}
	return filepath.Join(dir, codexSplitMarkerDir, "workspaces", sanitizePathSegment(workspaceID)+".json")
}

// CodexSplitEverEnabled reports whether the workspace ever enabled the split.
// Only os.ErrNotExist means "never enabled"; permission and I/O failures are
// returned as errors so callers fail closed instead of skipping the gate.
func CodexSplitEverEnabled(profile, workspaceID string) (bool, error) {
	path := CodexSplitMarkerPath(profile, workspaceID)
	if path == "" {
		return false, fmt.Errorf("codex split marker: no profile path")
	}
	_, err := os.Stat(path)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, os.ErrNotExist):
		return false, nil
	default:
		return false, fmt.Errorf("codex split marker stat %s: %w", path, err)
	}
}

// MarkCodexSplitEnabled creates the marker idempotently. A failure must block
// the run: without the marker a later rollback could not prove the thread was
// split-created.
func MarkCodexSplitEnabled(profile, workspaceID string) error {
	path := CodexSplitMarkerPath(profile, workspaceID)
	if path == "" {
		return fmt.Errorf("codex split marker: no profile path")
	}
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create codex split marker dir: %w", err)
	}
	body, err := json.Marshal(map[string]any{
		"schema":       1,
		"workspace_id": workspaceID,
		"enabled_at":   time.Now().UTC().Format(time.RFC3339),
	})
	if err != nil {
		return fmt.Errorf("encode codex split marker: %w", err)
	}
	return writeFileAtomic(path, body, 0o600)
}
