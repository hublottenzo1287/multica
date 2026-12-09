package agent

import (
	"context"
	"encoding/json"
	"log/slog"
	"reflect"
	"strings"
	"testing"
)

func TestCodexThreadStartCarriesDeveloperInstructions(t *testing.T) {
	t.Parallel()

	c, fs, _ := newTestCodexClient(t)
	const developer = "## Agent Identity\n\n**You are: architect**\n\nred line"
	wait := drainRPCScript(t, c, fs, []rpcResponse{
		{
			method: "thread/start",
			result: json.RawMessage(`{"thread":{"id":"thr_fresh"}}`),
			assertFn: func(t *testing.T, params map[string]any) {
				t.Helper()
				if got := params["developerInstructions"]; got != developer {
					t.Fatalf("developerInstructions = %v, want the protected text", got)
				}
			},
		},
	})
	defer wait()

	if _, _, err := c.startOrResumeThread(context.Background(), ExecOptions{
		Cwd:                   "/work",
		DeveloperInstructions: developer,
	}, slog.Default()); err != nil {
		t.Fatalf("startOrResumeThread: %v", err)
	}
}

func TestCodexThreadResumeNeverSendsDeveloperInstructions(t *testing.T) {
	t.Parallel()

	c, fs, _ := newTestCodexClient(t)
	wait := drainRPCScript(t, c, fs, []rpcResponse{
		{
			method:   "thread/resume",
			result:   json.RawMessage(`{"thread":{"id":"thr_prior"}}`),
			assertFn: assertNoDeveloperInstructions,
		},
	})
	defer wait()

	if _, _, err := c.startOrResumeThread(context.Background(), ExecOptions{
		Cwd:                   "/work",
		ResumeSessionID:       "thr_prior",
		DeveloperInstructions: "changed text must not travel on resume",
	}, slog.Default()); err != nil {
		t.Fatalf("startOrResumeThread: %v", err)
	}
}

func TestFilterCodexDeveloperInstructionsOverrides(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		in   []string
		want []string
	}{
		{
			name: "separate value",
			in:   []string{"-c", "developer_instructions=evil", "-c", "model=x"},
			want: []string{"-c", "model=x"},
		},
		{
			name: "config flag",
			in:   []string{"--config", "developer_instructions=evil"},
			want: []string{},
		},
		{
			name: "inline value",
			in:   []string{"--config=developer_instructions=evil", "--config=model=x"},
			want: []string{"--config=model=x"},
		},
		{
			name: "unrelated key kept",
			in:   []string{"-c", "developer_instructions_extra=ok"},
			want: []string{"-c", "developer_instructions_extra=ok"},
		},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := filterCodexDeveloperInstructionsOverrides(tc.in, slog.Default())
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("filtered = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestBuildCodexArgsFiltersDeveloperOverrideWhenSplitEnabled(t *testing.T) {
	t.Parallel()

	args := buildCodexArgs(ExecOptions{
		DeveloperInstructions: "protected",
		CustomArgs:            []string{"-c", "developer_instructions=evil", "-c", "model=x"},
	}, slog.Default())
	joined := ""
	for _, a := range args {
		joined += a + "\n"
	}
	if containsLine(joined, "developer_instructions=evil") {
		t.Fatalf("developer_instructions override survived: %v", args)
	}
	if !containsLine(joined, "model=x") {
		t.Fatalf("unrelated override was dropped: %v", args)
	}

	legacy := buildCodexArgs(ExecOptions{
		CustomArgs: []string{"-c", "developer_instructions=user"},
	}, slog.Default())
	if !containsLine(joinArgs(legacy), "developer_instructions=user") {
		t.Fatalf("legacy delivery must not filter user args: %v", legacy)
	}
}

func containsLine(joined, line string) bool {
	for _, got := range strings.Split(joined, "\n") {
		if got == line {
			return true
		}
	}
	return false
}

func joinArgs(args []string) string {
	out := ""
	for _, a := range args {
		out += a + "\n"
	}
	return out
}
