//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The note the human writes when approving a phase waits in the queue (no agent is active), is handed to the agent that
// claims the next task and shows in its delivered context, and the agent's confirmation is recorded. Nothing in it
// approves anything: the next phase still waits for its own human approval.
func TestApprovalNoteReachesTheAgentAtItsNextClaim(t *testing.T) {
	t.Parallel()
	i := newInst(t)
	p, a := i.planned("note")
	a.claim()
	os.WriteFile(filepath.Join(p.dir, "hello.txt"), []byte("hello\n"), 0o600)
	a.must("waves_submit_result", map[string]any{"summary": "wrote hello.txt", "status": "completed"}, nil)
	waitFor(t, 15*time.Second, "review", func() bool { _, st := i.phase(p.id, "p1"); return st == "Awaiting Phase Review" })
	comp := p.pending("phase_completion")
	approved := i.count(`SELECT count(*) FROM approvals WHERE state = 'approved'`)
	p.dash.mustDecide(comp, "approve", map[string]string{"note": "  Keep the tidy-up small.  "})
	if n := i.count(`SELECT count(*) FROM approval_notes WHERE state = 'queued' AND body = 'Keep the tidy-up small.'`); n != 1 {
		t.Fatalf("the note was not queued (%d)", n)
	}
	// The note approved nothing but the one decision: the next phase start still waits for the human.
	if got := i.count(`SELECT count(*) FROM approvals WHERE state = 'approved'`); got != approved+1 {
		t.Fatalf("%d approvals decided, want %d", got, approved+1)
	}
	if _, st := i.phase(p.id, "p2"); st != "Awaiting Approval" {
		t.Fatalf("phase 2 is %s: the note must not open it", st)
	}
	p.dash.mustDecide(p.pending("phase_start"), "approve", nil)

	var c struct {
		LeaseToken string `json:"lease_token"`
		Notes      []struct {
			ID, Text, Label string
		} `json:"notes_from_human"`
	}
	var l struct {
		Tasks []struct {
			ID string `json:"task_id"`
		} `json:"tasks"`
	}
	a.must("waves_list_available_tasks", map[string]any{}, &l)
	a.must("waves_claim_task", map[string]any{"task_id": l.Tasks[0].ID}, &c)
	if len(c.Notes) != 1 || c.Notes[0].Text != "Keep the tidy-up small." || !strings.Contains(c.Notes[0].Label, "not an approval") {
		t.Fatalf("claim notes: %+v", c.Notes)
	}
	var ctx struct {
		Sections []struct{ Title, Content string } `json:"sections"`
	}
	a.must("waves_get_task_context", map[string]any{}, &ctx)
	seen := false
	for _, s := range ctx.Sections {
		seen = seen || (s.Title == "Notes from the human" && strings.Contains(s.Content, "Keep the tidy-up small."))
	}
	if !seen {
		t.Fatalf("the delivered context has no notes section: %+v", ctx.Sections)
	}
	if n := i.count(`SELECT count(*) FROM approval_notes WHERE state = 'delivered'`); n != 1 {
		t.Fatalf("%d notes delivered", n)
	}
	a.must("waves_report_progress", map[string]any{"message": "read the note", "acknowledged": []string{c.Notes[0].ID}}, nil)
	if n := i.count(`SELECT count(*) FROM approval_notes WHERE state = 'acknowledged'`); n != 1 {
		t.Fatalf("%d notes confirmed", n)
	}
	if n := i.count(`SELECT count(*) FROM audit WHERE detail_json LIKE '%Keep the tidy-up%'`); n != 0 {
		t.Fatal("the note text is in the audit trail")
	}
}
