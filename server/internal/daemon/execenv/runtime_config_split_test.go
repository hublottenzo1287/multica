package execenv

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func splitFixtureContext() TaskContextForEnv {
	return TaskContextForEnv{
		AgentID:           "agent-1",
		AgentName:         "系统架构师",
		AgentInstructions: "You are the architect.\n\n【生产红线】只认具名授权。",
		WorkspaceContext: "# LotteryQuant 工作区上下文\n\n导语。\n\n" +
			"## 硬约束（任何任务都不得突破）\n\n- 默认 paper。\n- 不得代签。\n\n" +
			"## 入场与监测\n\n入场线。\n\n## 界面\n\nAnt Design 5。\n\n## 文档指针\n\n见 docs。\n",
	}
}

func TestHardConstraintsRangeBounds(t *testing.T) {
	t.Parallel()

	body := "intro\n\n## 硬约束（任何任务都不得突破）\n\n- a\n- b\n\n## 入场与监测\n\nx"
	start, end, err := hardConstraintsRange(body)
	if err != nil {
		t.Fatalf("hardConstraintsRange: %v", err)
	}
	got := body[start:end]
	want := "## 硬约束（任何任务都不得突破）\n\n- a\n- b\n\n"
	if got != want {
		t.Fatalf("segment = %q, want %q", got, want)
	}

	atStart := "## 硬约束（任何任务都不得突破）\n\n- a\n\n## 入场与监测\n\nx"
	start, end, err = hardConstraintsRange(atStart)
	if err != nil || start != 0 || atStart[start:end] != "## 硬约束（任何任务都不得突破）\n\n- a\n\n" {
		t.Fatalf("start-of-body: start=%d end=%d err=%v", start, end, err)
	}

	toEOF := "## 硬约束（任何任务都不得突破）\n\n- a\n- b\n"
	start, end, err = hardConstraintsRange(toEOF)
	if err != nil || start != 0 || end != len(toEOF) {
		t.Fatalf("to-EOF: start=%d end=%d err=%v", start, end, err)
	}

	for name, input := range map[string]string{
		"missing":   "## 入场与监测\n\nx",
		"renamed":   "## 硬约束\n\n- a",
		"duplicate": "## 硬约束（任何任务都不得突破）\n\n- a\n\n## 硬约束（任何任务都不得突破）\n\n- b",
		"blank":     "## 硬约束（任何任务都不得突破）\n\n",
	} {
		if _, _, err := hardConstraintsRange(input); !errors.Is(err, errHardConstraintsMalformed) {
			t.Errorf("%s: err = %v, want errHardConstraintsMalformed", name, err)
		}
		if HasHardConstraintsSection(input) {
			t.Errorf("%s: HasHardConstraintsSection = true, want false", name)
		}
	}
}

func TestBuildMetaSkillContentSlimSplit(t *testing.T) {
	t.Parallel()

	ctx := splitFixtureContext()
	full := buildMetaSkillContentSlim("codex", ctx)
	brief, identity, hard, err := buildMetaSkillContentSlimSplit("codex", ctx)
	if err != nil {
		t.Fatalf("buildMetaSkillContentSlimSplit: %v", err)
	}
	if len(brief)+len(identity)+len(hard) != len(full) {
		t.Fatalf("byte accounting: %d+%d+%d != %d", len(brief), len(identity), len(hard), len(full))
	}
	if strings.Contains(brief, "## Agent Identity") || strings.Contains(brief, hardConstraintsHeadingText) {
		t.Fatal("brief still carries a protected heading")
	}
	if !strings.Contains(brief, "## Workspace Context") || !strings.Contains(brief, "## 入场与监测") || !strings.Contains(brief, "## 文档指针") {
		t.Fatal("brief lost a workspace subsection it must keep")
	}
	if hard != "## 硬约束（任何任务都不得突破）\n\n- 默认 paper。\n- 不得代签。\n\n" {
		t.Fatalf("hard segment = %q", hard)
	}
	if !strings.HasSuffix(identity, "\n\n") || !strings.HasPrefix(identity, "## Agent Identity\n\n**You are: 系统架构师**") {
		t.Fatalf("identity segment = %q", identity)
	}
	reconstructed := strings.Replace(full, hard, "", 1)
	reconstructed = strings.Replace(reconstructed, identity, "", 1)
	if reconstructed != brief {
		t.Fatal("brief is not the baseline with the two protected segments removed")
	}
}

func TestInjectRuntimeConfigSplitWritesStrippedBrief(t *testing.T) {
	t.Parallel()

	workDir := t.TempDir()
	ctx := splitFixtureContext()
	brief, identity, hard, err := InjectRuntimeConfigSplit(workDir, "codex", ctx)
	if err != nil {
		t.Fatalf("InjectRuntimeConfigSplit: %v", err)
	}
	if identity == "" || hard == "" {
		t.Fatal("protected segments are empty")
	}
	data, err := os.ReadFile(filepath.Join(workDir, "AGENTS.md"))
	if err != nil {
		t.Fatalf("read AGENTS.md: %v", err)
	}
	content := string(data)
	if !strings.Contains(content, "<!-- END MULTICA-RUNTIME -->") {
		t.Fatal("AGENTS.md lost the end marker")
	}
	if strings.Contains(content, "## Agent Identity") || strings.Contains(content, hardConstraintsHeadingText) {
		t.Fatal("AGENTS.md still carries protected text")
	}
	if !strings.Contains(content, strings.TrimRight(brief, "\n")) {
		t.Fatal("AGENTS.md does not contain the returned brief")
	}
}

func TestCodexIdentityFingerprintRoundTrip(t *testing.T) {
	t.Setenv("CODEX_HOME", t.TempDir())
	t.Setenv("MULTICA_TASK_CONFIG_ROOT", t.TempDir())

	ctx := TaskContextForEnv{IssueID: "11111111-1111-1111-1111-111111111111", AgentID: "agent-1"}
	if _, err := ReadCodexIdentityFingerprint("", ctx); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing fingerprint err = %v, want os.ErrNotExist", err)
	}
	want := CodexIdentityFingerprint{SessionID: "thr_1", IdentitySHA256: "abc", DeliveryMode: "developer"}
	if err := WriteCodexIdentityFingerprint("", ctx, want); err != nil {
		t.Fatalf("write: %v", err)
	}
	got, err := ReadCodexIdentityFingerprint("", ctx)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if got.Schema != 1 || got.SessionID != want.SessionID || got.IdentitySHA256 != want.IdentitySHA256 || got.DeliveryMode != want.DeliveryMode {
		t.Fatalf("round trip = %+v, want %+v", got, want)
	}
}

func TestCodexSplitMarker(t *testing.T) {
	t.Setenv("MULTICA_TASK_CONFIG_ROOT", t.TempDir())

	ever, err := CodexSplitEverEnabled("", "ws-1")
	if err != nil || ever {
		t.Fatalf("fresh marker: ever=%v err=%v", ever, err)
	}
	if err := MarkCodexSplitEnabled("", "ws-1"); err != nil {
		t.Fatalf("mark: %v", err)
	}
	if ever, err := CodexSplitEverEnabled("", "ws-1"); err != nil || !ever {
		t.Fatalf("after mark: ever=%v err=%v", ever, err)
	}
	if err := MarkCodexSplitEnabled("", "ws-1"); err != nil {
		t.Fatalf("idempotent mark: %v", err)
	}
}
