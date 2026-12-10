package daemon

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/multica-ai/multica/server/internal/daemon/execenv"
)

func protectedBriefFixture() execenv.TaskContextForEnv {
	return execenv.TaskContextForEnv{
		AgentID:           "agent-1",
		AgentName:         "系统架构师",
		AgentInstructions: "You are the architect.\n\n【生产红线】只认具名授权。",
		WorkspaceContext: "# LotteryQuant 工作区上下文\n\n导语。\n\n" +
			"## 硬约束（任何任务都不得突破）\n\n- 默认 paper。\n- 不得代签。\n\n" +
			"## 入口与监测\n\nx\n",
	}
}

func TestInjectCodexProtectedBriefSplit(t *testing.T) {
	t.Parallel()

	workDir := t.TempDir()
	ctx := protectedBriefFixture()
	pb, err := injectCodexProtectedBrief("codex", true, workDir, ctx, nil)
	if err != nil {
		t.Fatalf("injectCodexProtectedBrief: %v", err)
	}
	if pb.Mode != codexDeliveryDeveloper {
		t.Fatalf("mode = %q, want developer", pb.Mode)
	}
	if pb.Identity == "" || pb.HardConstraints == "" {
		t.Fatal("protected payload incomplete")
	}
	if strings.Contains(pb.Brief, "## Agent Identity") || strings.Contains(pb.Brief, "## 硬约束") {
		t.Fatal("brief still carries protected text")
	}
	data, err := os.ReadFile(filepath.Join(workDir, "AGENTS.md"))
	if err != nil {
		t.Fatalf("read AGENTS.md: %v", err)
	}
	if strings.Contains(string(data), "## Agent Identity") || strings.Contains(string(data), "## 硬约束") {
		t.Fatal("AGENTS.md still carries protected text")
	}
}

func TestInjectCodexProtectedBriefFallsBackToFile(t *testing.T) {
	t.Parallel()

	ctx := protectedBriefFixture()
	ctx.WorkspaceContext = "# LotteryQuant 工作区上下文\n\n## 入口与监测\n\nx"
	workDir := t.TempDir()
	pb, err := injectCodexProtectedBrief("codex", true, workDir, ctx, nil)
	if err != nil {
		t.Fatalf("fallback should succeed: %v", err)
	}
	if pb.Mode != codexDeliveryFile || pb.Identity != "" || pb.HardConstraints != "" {
		t.Fatalf("fallback result = %+v", pb)
	}
	data, err := os.ReadFile(filepath.Join(workDir, "AGENTS.md"))
	if err != nil {
		t.Fatalf("read AGENTS.md: %v", err)
	}
	if !strings.Contains(string(data), "## Agent Identity") {
		t.Fatal("full-file fallback lost the identity section")
	}
}

func TestInjectCodexProtectedBriefFallbackFailure(t *testing.T) {
	t.Parallel()

	workDir := t.TempDir()
	if err := os.Mkdir(filepath.Join(workDir, "AGENTS.md"), 0o755); err != nil {
		t.Fatalf("seed AGENTS.md directory: %v", err)
	}
	if _, err := injectCodexProtectedBrief("codex", true, workDir, protectedBriefFixture(), nil); err == nil {
		t.Fatal("expected fallback failure when AGENTS.md is not writable as a file")
	}
}

func TestCodexIdentityGate(t *testing.T) {
	t.Parallel()

	const prior, hash, mode = "thr_1", "sha", "developer"
	cases := []struct {
		name    string
		fp      execenv.CodexIdentityFingerprint
		err     error
		want    bool
		wantWhy string
	}{
		{name: "match", fp: execenv.CodexIdentityFingerprint{SessionID: prior, IdentitySHA256: hash, DeliveryMode: mode}},
		{name: "missing", err: fs.ErrNotExist, want: true, wantWhy: "fingerprint_missing"},
		{name: "read-error", err: fs.ErrPermission, want: true, wantWhy: "fingerprint_read_error"},
		{name: "session", fp: execenv.CodexIdentityFingerprint{SessionID: "other", IdentitySHA256: hash, DeliveryMode: mode}, want: true, wantWhy: "session_mismatch"},
		{name: "hash", fp: execenv.CodexIdentityFingerprint{SessionID: prior, IdentitySHA256: "other", DeliveryMode: mode}, want: true, wantWhy: "hash_mismatch"},
		{name: "mode", fp: execenv.CodexIdentityFingerprint{SessionID: prior, IdentitySHA256: hash, DeliveryMode: "file"}, want: true, wantWhy: "mode_mismatch"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fresh, reason := codexIdentityGate(tc.fp, tc.err, prior, hash, mode)
			if fresh != tc.want || reason != tc.wantWhy {
				t.Fatalf("gate = (%v,%q), want (%v,%q)", fresh, reason, tc.want, tc.wantWhy)
			}
		})
	}
}

func TestCodexDeveloperHashModes(t *testing.T) {
	t.Parallel()

	ctx := protectedBriefFixture()
	identity := execenv.AgentIdentitySegment(ctx)
	hard, err := execenv.HardConstraintsSegment(ctx)
	if err != nil {
		t.Fatalf("hard segment: %v", err)
	}
	if got, want := codexDeveloperHash(codexProtectedBrief{Mode: codexDeliveryDeveloper, Identity: identity, HardConstraints: hard}, ctx), execenv.CodexIdentityHash(identity+hard); got != want {
		t.Fatalf("developer hash = %s, want %s", got, want)
	}
	// Normal file mode (split ever enabled, section valid) hashes the same bytes.
	if got, want := codexDeveloperHash(codexProtectedBrief{Mode: codexDeliveryFile}, ctx), execenv.CodexIdentityHash(identity+hard); got != want {
		t.Fatalf("file hash = %s, want %s", got, want)
	}
	// Degraded file mode hashes identity + the whole Workspace Context.
	degraded := ctx
	degraded.WorkspaceContext = "# LotteryQuant 工作区上下文\n\n## 入口与监测\n\nx"
	if got, want := codexFileHash(degraded), execenv.CodexIdentityHash(execenv.AgentIdentitySegment(degraded)+execenv.WorkspaceContextSegment(degraded)); got != want {
		t.Fatalf("degraded hash = %s, want %s", got, want)
	}
}

func TestCodexSplitState(t *testing.T) {
	t.Setenv("MULTICA_TASK_CONFIG_ROOT", t.TempDir())

	d := &Daemon{cfg: Config{CodexDeveloperInstructionsWorkspaces: map[string]bool{"ws-1": true}}}
	requested, relevant, err := d.codexSplitState("codex", "ws-1")
	if err != nil || !requested || !relevant {
		t.Fatalf("allowlisted: requested=%v relevant=%v err=%v", requested, relevant, err)
	}
	requested, relevant, err = d.codexSplitState("codex", "ws-2")
	if err != nil || requested || relevant {
		t.Fatalf("unknown workspace: requested=%v relevant=%v err=%v", requested, relevant, err)
	}
	if requested, relevant, err = d.codexSplitState("claude", "ws-1"); err != nil || requested || relevant {
		t.Fatalf("non-codex: requested=%v relevant=%v err=%v", requested, relevant, err)
	}
}

func TestCodexWarmHashIncludesDeveloperText(t *testing.T) {
	t.Parallel()

	if codexWarmHash("brief", "") == codexWarmHash("brief", "developer") {
		t.Fatal("warm hash ignores the developer message")
	}
}
