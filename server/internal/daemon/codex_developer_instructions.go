package daemon

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"strings"

	"github.com/multica-ai/multica/server/internal/daemon/execenv"
	"github.com/multica-ai/multica/server/pkg/agent"
)

const (
	codexDeliveryDeveloper = "developer"
	codexDeliveryFile      = "file"
)

// codexProtectedBrief is the result of one injection attempt. Mode is the
// delivery actually written: "developer" only when both protected segments
// were produced and the brief was stripped; "file" when the complete baseline
// brief went to AGENTS.md.
type codexProtectedBrief struct {
	Brief           string
	Identity        string
	HardConstraints string
	Mode            string
}

// injectCodexProtectedBrief is the only place that decides split vs file. It
// never returns a partial developer payload: any error, empty identity, or
// missing hard-constraints segment re-injects the complete brief to AGENTS.md
// and returns Mode=file. A fallback failure is returned to the caller, which
// must block the run.
func injectCodexProtectedBrief(provider string, split bool, workDir string, ctx execenv.TaskContextForEnv, log *slog.Logger) (codexProtectedBrief, error) {
	if !split {
		brief, err := execenv.InjectRuntimeConfig(workDir, provider, ctx)
		return codexProtectedBrief{Brief: brief, Mode: codexDeliveryFile}, err
	}
	brief, identity, hard, err := execenv.InjectRuntimeConfigSplit(workDir, provider, ctx)
	incomplete := err == nil && (strings.TrimSpace(identity) == "" || strings.TrimSpace(hard) == "")
	if err == nil && !incomplete {
		return codexProtectedBrief{
			Brief:           brief,
			Identity:        identity,
			HardConstraints: hard,
			Mode:            codexDeliveryDeveloper,
		}, nil
	}
	if log != nil {
		log.Warn("codex: split injection incomplete; falling back to AGENTS.md delivery",
			"error", err,
			"identity_empty", strings.TrimSpace(identity) == "",
			"hard_constraints_missing", strings.TrimSpace(hard) == "",
		)
	}
	full, fallbackErr := execenv.InjectRuntimeConfig(workDir, provider, ctx)
	if fallbackErr != nil {
		return codexProtectedBrief{}, fmt.Errorf("codex: split fallback failed: %w", fallbackErr)
	}
	return codexProtectedBrief{Brief: full, Mode: codexDeliveryFile}, nil
}

// codexSplitState decides whether this run should attempt the split and whether
// the fingerprint gate/persist applies. A marker read or write failure blocks
// the run: treating it as "never enabled" could resume a split-created thread
// after rollback with the old developer message still attached.
func (d *Daemon) codexSplitState(provider, workspaceID string) (requested, relevant bool, err error) {
	if provider != "codex" {
		return false, false, nil
	}
	requested = d.cfg.CodexDeveloperInstructionsWorkspaces[workspaceID]
	if requested {
		if err := execenv.MarkCodexSplitEnabled(d.cfg.Profile, workspaceID); err != nil {
			return true, false, fmt.Errorf("codex: split marker write failed: %w", err)
		}
		return true, true, nil
	}
	ever, err := execenv.CodexSplitEverEnabled(d.cfg.Profile, workspaceID)
	if err != nil {
		return false, false, fmt.Errorf("codex: split marker read failed: %w", err)
	}
	return false, ever, nil
}

// codexDeveloperHash covers exactly the bytes the model sees as stable
// protected text. In developer mode that is identity + hard constraints; in
// file mode it is identity + hard constraints (the same bytes, re-read from the
// workspace text), and in the degraded state identity + the whole Workspace
// Context.
func codexDeveloperHash(pb codexProtectedBrief, ctx execenv.TaskContextForEnv) string {
	if pb.Mode == codexDeliveryDeveloper {
		return execenv.CodexIdentityHash(pb.Identity + pb.HardConstraints)
	}
	return codexFileHash(ctx)
}

// codexFileHash is the file-mode fingerprint for the degraded state only
// (HasHardConstraintsSection == false): identity + the whole Workspace Context.
// The normal file mode (feature off after having been on) uses identity + hard
// constraints, which is what codexDeveloperHash selects when the section is
// valid.
func codexFileHash(ctx execenv.TaskContextForEnv) string {
	if execenv.HasHardConstraintsSection(ctx.WorkspaceContext) {
		if hard, err := execenv.HardConstraintsSegment(ctx); err == nil {
			return execenv.CodexIdentityHash(execenv.AgentIdentitySegment(ctx) + hard)
		}
	}
	return execenv.CodexIdentityHash(execenv.AgentIdentitySegment(ctx) + execenv.WorkspaceContextSegment(ctx))
}

// codexIdentityGate returns fresh=true when the prior thread must not be
// resumed. A missing or unreadable fingerprint is as unsafe as a mismatch: in
// both cases the daemon cannot prove which developer text the thread carries.
func codexIdentityGate(fp execenv.CodexIdentityFingerprint, readErr error, priorSessionID, developerHash, deliveryMode string) (fresh bool, reason string) {
	if readErr != nil {
		if errors.Is(readErr, fs.ErrNotExist) {
			return true, "fingerprint_missing"
		}
		return true, "fingerprint_read_error"
	}
	switch {
	case fp.SessionID != priorSessionID:
		return true, "session_mismatch"
	case fp.IdentitySHA256 != developerHash:
		return true, "hash_mismatch"
	case fp.DeliveryMode != deliveryMode:
		return true, "mode_mismatch"
	}
	return false, ""
}

// codexWarmHash keeps the warm-pool key tied to every byte the thread carries.
// Without the developer text two runs with different identities would share a
// warm process keyed only by the now-smaller on-disk brief.
func codexWarmHash(runtimeBrief, developerInstructions string) string {
	if developerInstructions == "" {
		return agent.HashWarmBrief(runtimeBrief)
	}
	return agent.HashWarmBrief(runtimeBrief + "\x00" + developerInstructions)
}
