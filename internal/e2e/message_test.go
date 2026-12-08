//go:build e2e

package e2e

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"testing"
)

// hookOutput runs an installed hook the way Claude Code does and returns its exit code and what it printed.
func (i *inst) hookOutput(command string, ev map[string]any) (int, string) {
	b, _ := json.Marshal(ev)
	cmd := exec.Command("/bin/sh", "-c", command)
	cmd.Env = i.env
	cmd.Stdin = strings.NewReader(string(b))
	out, err := cmd.Output()
	if ee, ok := err.(*exec.ExitError); ok {
		return ee.ExitCode(), string(out)
	}
	if err != nil {
		i.t.Fatal(err)
	}
	return 0, string(out)
}

// A message the human queues reaches the agent of a running task through the hooks connect installed: after a tool
// call as added context, at the end of a turn as the reason the turn goes on, and through the agent's own MCP calls.
// None of it approves anything.
func TestMessageReachesTheAgentThroughTheInstalledHooks(t *testing.T) {
	t.Parallel()
	i := newInst(t)
	p, a := i.planned("say")
	task, _ := a.claim()
	exe, _ := i.execOf(task)
	session := "sess-" + p.id
	pre := p.installedHook(t)
	if code, _ := i.runHook(pre, map[string]any{"session_id": session, "cwd": p.dir, "hook_event_name": "PreToolUse",
		"tool_name": "mcp__waves__waves_claim_task", "tool_use_id": fmt.Sprintf("toolu_%s_%d", p.id, a.tool), "tool_input": map[string]any{}}); code != 0 {
		t.Fatalf("bind the session: exit %d", code)
	}
	approved := i.count(`SELECT count(*) FROM approvals WHERE state = 'approved'`)
	post, stop := p.installedSignal(t, "PostToolUse"), p.installedSignal(t, "Stop")
	ev := func(name string) map[string]any {
		return map[string]any{"session_id": session, "cwd": p.dir, "hook_event_name": name}
	}

	// Nothing queued: the hooks print nothing and exit 0.
	if code, out := i.hookOutput(post, ev("PostToolUse")); code != 0 || out != "" {
		t.Fatalf("empty queue, post: exit %d, printed %q", code, out)
	}

	// The CLI queues a message; the next tool call carries it, once.
	out, code := i.run("", "execution", "say", exe, "use", "the", "v2", "endpoint")
	if code != 0 || !strings.Contains(out, "not an approval") {
		t.Fatalf("waves execution say: exit %d: %s", code, out)
	}
	code, printed := i.hookOutput(post, ev("PostToolUse"))
	var got struct {
		H struct {
			Event   string `json:"hookEventName"`
			Context string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(printed), &got); code != 0 || err != nil || got.H.Event != "PostToolUse" || !strings.Contains(got.H.Context, "use the v2 endpoint") || !strings.Contains(got.H.Context, "not an approval") {
		t.Fatalf("post hook: exit %d, %v, %q", code, err, printed)
	}
	if code, again := i.hookOutput(post, ev("PostToolUse")); code != 0 || again != "" {
		t.Fatalf("a delivered message came again: %q", again)
	}

	// At the end of a turn a queued message keeps the turn going and opens no wait.
	var m struct {
		ID string `json:"id"`
	}
	p.dash.must("POST", "/executions/"+exe+"/messages", map[string]string{"text": "and update the docs"}, &m)
	code, printed = i.hookOutput(stop, ev("Stop"))
	var blk struct {
		Decision string `json:"decision"`
		Reason   string `json:"reason"`
	}
	if err := json.Unmarshal([]byte(printed), &blk); code != 0 || err != nil || blk.Decision != "block" || !strings.Contains(blk.Reason, "and update the docs") {
		t.Fatalf("stop hook: exit %d, %v, %q", code, err, printed)
	}
	if w := i.waitingSince(task); w != "running|" {
		t.Fatalf("a turn that went on must not wait: %q", w)
	}
	if code, plain := i.hookOutput(stop, ev("Stop")); code != 0 || plain != "" {
		t.Fatalf("a plain Stop printed %q", plain)
	}
	if w := i.waitingSince(task); !strings.HasPrefix(w, "running|20") {
		t.Fatalf("a plain Stop must wait as before: %q", w)
	}

	// The agent's own calls: progress answers with the queue, and acknowledged confirms what it read.
	var q struct {
		ID string `json:"id"`
	}
	p.dash.must("POST", "/executions/"+exe+"/messages", map[string]string{"text": "by progress"}, &q)
	var prog struct {
		Pending []struct {
			ID   string `json:"id"`
			Text string `json:"text"`
		} `json:"pending_messages"`
	}
	a.must("waves_report_progress", map[string]any{"message": "working", "acknowledged": []string{m.ID}}, &prog)
	if len(prog.Pending) != 1 || prog.Pending[0].ID != q.ID || prog.Pending[0].Text != "by progress" {
		t.Fatalf("progress answered %+v", prog)
	}
	var list struct {
		Items []struct {
			ID           string `json:"id"`
			State        string `json:"state"`
			DeliveredVia string `json:"delivered_via"`
		} `json:"items"`
	}
	p.dash.must("GET", "/executions/"+exe+"/messages", nil, &list)
	states := map[string]string{}
	for _, x := range list.Items {
		states[x.ID] = x.State + "/" + x.DeliveredVia
	}
	if states[m.ID] != "acknowledged/stop" || states[q.ID] != "delivered/mcp" || len(list.Items) != 3 {
		t.Fatalf("states: %v", states)
	}

	// A stopped task takes no more, and none of this approved anything.
	p.dash.must("POST", "/executions/"+exe+"/cancel", nil, nil)
	if st, code := p.dash.call("POST", "/executions/"+exe+"/messages", map[string]string{"text": "late"}, nil, nil); st != 409 || code != "invalid_state" {
		t.Fatalf("message to a cancelled execution: %d %s", st, code)
	}
	if n := i.count(`SELECT count(*) FROM approvals WHERE state = 'approved'`); n != approved {
		t.Fatalf("approvals went from %d to %d", approved, n)
	}
}
