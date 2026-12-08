//go:build e2e

package e2e

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"waves/internal/api/contract"
)

// The happy path end to end: plan, approve, claim, result, validation,
// phase review and completion, all through the real binary.
func TestHappyPathThroughTheBinary(t *testing.T) {
	t.Parallel()
	i := newInst(t)
	p, a := i.planned("happy")
	_, st := i.phase(p.id, "p1")
	if st != "Ready for Execution" {
		t.Fatalf("phase 1 is %q", st)
	}
	task, _ := a.claim()
	if s := i.taskState(task); s != "In Progress" {
		t.Fatalf("task is %s after claim", s)
	}
	a.must("waves_get_task_context", map[string]any{}, nil)
	a.must("waves_heartbeat", map[string]any{}, nil)
	os.WriteFile(filepath.Join(p.dir, "hello.txt"), []byte("hello\n"), 0o600)
	a.must("waves_submit_result", map[string]any{"summary": "wrote hello.txt", "status": "completed"}, nil)
	if s := i.taskState(task); s != "Done" { // no approval per task: the human decides at the end of the phase
		t.Fatalf("task is %s after its result, want Done", s)
	}
	waitFor(t, 10*time.Second, "phase review", func() bool { _, st := i.phase(p.id, "p1"); return st == "Awaiting Phase Review" })
	p.dash.mustDecide(p.pending("phase_completion"), "approve", nil)
	if _, st := i.phase(p.id, "p1"); st != "Completed" {
		t.Fatalf("phase 1 is %s", st)
	}
	if _, st := i.phase(p.id, "p2"); st != "Awaiting Approval" {
		t.Fatalf("phase 2 is %s, want its start gate", st)
	}
}

// The official CLI path works on a terminal and records how it was approved
// (AH-3, AH-7). The phase key must be typed.
func TestCLIApprovalOnATerminal(t *testing.T) {
	t.Parallel()
	i := newInst(t)
	p, phase, apr := i.gateTarget("cli")
	var d contract.ApprovalDetail
	p.dash.must("GET", "/approvals/"+apr, nil, &d)
	key := strings.Fields(d.Subject)[0]
	if out, err := i.tty([]string{"approval", "review", apr}, "approve\nwrong-key\n"); err == nil || !strings.Contains(out, "did not match") {
		t.Fatalf("wrong phase key: %v %s", err, out)
	}
	out, err := i.tty([]string{"approval", "review", apr}, "approve\n"+key+"\nuse the small handler\n"+testPass+"\n")
	if err != nil || !strings.Contains(out, "Recorded: approve.") {
		t.Fatalf("CLI approve: %v\n%s", err, out)
	}
	if st := i.str(`SELECT state FROM phases WHERE id = ?`, phase); st != "Ready for Execution" {
		t.Fatalf("phase is %s", st)
	}
	if n := i.count(`SELECT count(*) FROM approvals WHERE id = ? AND decided_by_scope = 'human' AND stepup_method = 'passphrase' AND tty = 1 AND client = 'cli' AND source_addr IS NOT NULL`, apr); n != 1 {
		t.Fatal("approval lacks its AH-7 detail")
	}
	// The optional note typed before the passphrase waits for the agent that continues.
	if n := i.count(`SELECT count(*) FROM approval_notes WHERE approval_id = ? AND state = 'queued' AND body = 'use the small handler'`, apr); n != 1 {
		t.Fatal("the note typed in the CLI review was not queued")
	}
}

// The dashboard on the real service: Playwright drives a browser against
// this instance (web/e2e-real). Needs node and the Playwright browsers.
func TestDashboardOnTheRealService(t *testing.T) {
	if _, err := exec.LookPath("npx"); err != nil {
		t.Skip("npx not on PATH")
	}
	i := newInst(t)
	i.setLimit(3)
	gp, _, gate := i.gateTarget("gate")
	// A phase waiting for its review, so the dashboard's review page is walked on real data too.
	rp, ra := i.planned("inreview")
	ra.claim()
	os.WriteFile(filepath.Join(rp.dir, "hello.txt"), []byte("hello\n"), 0o600)
	ra.must("waves_submit_result", map[string]any{"summary": "wrote hello.txt", "status": "completed"}, nil)
	waitFor(t, 10*time.Second, "phase review", func() bool { _, st := i.phase(rp.id, "p1"); return st == "Awaiting Phase Review" })
	// A workflow waiting for its approval.
	wp := i.newProject("review")
	wp.dash.must("POST", "/projects/"+wp.id+"/requirements", map[string]string{"kind": "text", "text": "x"}, nil)
	wp.dash.must("POST", "/projects/"+wp.id+"/planning-requests", nil, nil)
	wa := wp.agent(i)
	var req struct {
		ID string `json:"planning_request_id"`
	}
	wa.must("waves_get_planning_request", map[string]any{}, &req)
	var prop map[string]any
	json.Unmarshal([]byte(sampleProposal), &prop)
	wa.must("waves_submit_workflow_proposal", map[string]any{"planning_request_id": req.ID, "proposal": prop}, nil)
	var d contract.ProjectDetail
	wp.dash.must("GET", "/projects/"+wp.id, nil, &d)
	wp.dash.must("POST", "/workflow-versions/"+d.Planning.LatestProposal.WorkflowVersionID+"/submit", nil, nil)
	// An interrupted execution, then (after the restart) a blocked task.
	_, ia := i.planned("interrupted")
	itask, _ := ia.claim()
	i.kill9()
	i.start()
	_, ba := i.planned("blocked")
	ba.claim()
	ba.must("waves_report_blocker", map[string]any{"reason": "rate limited"}, nil)
	// A harness that stopped and waits for the human (the Stop hook), and a project marked as a fork of another.
	xp, xa := i.planned("waiting")
	xa.claim()
	xs := "sess-" + xp.id
	i.runHook(xp.installedHook(t), map[string]any{"session_id": xs, "cwd": xp.dir, "hook_event_name": "PreToolUse", "tool_name": "mcp__waves__waves_claim_task",
		"tool_use_id": fmt.Sprintf("toolu_%s_%d", xp.id, xa.tool), "tool_input": map[string]any{}})
	i.runHook(xp.installedSignal(t, "Stop"), map[string]any{"session_id": xs, "cwd": xp.dir, "hook_event_name": "Stop"})
	cp := i.newProject("toconnect")
	rp.dash.must("PATCH", "/projects/"+rp.id, map[string]string{"fork_of": xp.id}, nil)
	iexe, _ := i.execOf(itask)
	// A running execution that the live spec cancels and retries while the dashboard is open.
	lp, la := i.planned("live")
	ltask, _ := la.claim()
	lexe, _ := i.execOf(ltask)
	ids, _ := json.Marshal(map[string]string{"live": lexe, "liveTask": ltask, "liveProject": lp.id, "gate": gate, "gateProject": gp.id, "workflow": wp.pending("workflow"), "workflowProject": wp.id, "interrupted": iexe, "fork": rp.id, "origin": xp.id, "connect": cp.id})
	cmd := exec.Command("npx", "playwright", "test", "-c", "playwright.real.config.ts")
	cmd.Dir = "../../web"
	cmd.Env = append(os.Environ(), "WAVES_URL="+i.url(""), "WAVES_OPERATOR_TOKEN="+i.op, "WAVES_PASS="+testPass, "WAVES_IDS="+string(ids))
	out, err := cmd.CombinedOutput()
	t.Logf("playwright:\n%s", out)
	if err != nil {
		t.Fatalf("playwright: %v", err)
	}
	if n := i.count(`SELECT count(*) FROM executions WHERE task_id = ?`, itask); n != 1 {
		t.Fatalf("%d executions after the human's retry: something started on its own", n)
	}
}
