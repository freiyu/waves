package core

import (
	"strings"
	"testing"
)

// decideNote is decide with a note (and the feedback decide always sends).
func (a *agentFlow) decideNote(t *testing.T, who Principal, apr, decision, note string) error {
	t.Helper()
	d, err := a.s.ApprovalDetail(a.ctx, apr)
	if err != nil {
		t.Fatal(err)
	}
	r, err := a.s.StepUp(a.ctx, who, testPass, apr)
	if err != nil {
		t.Fatal(err)
	}
	return a.s.Decide(a.ctx, who, Decision{ApprovalID: apr, Decision: decision, SubjectHash: d.SubjectHash, Elevation: r.Secret, Feedback: "needs work", Override: "checked by hand", Note: note})
}

// reviewPhase1 finishes both tasks of phase 1 and leaves its completion approval pending.
func (a *agentFlow) reviewPhase1(t *testing.T) string {
	t.Helper()
	a.doneTask1(t)
	r, err := a.s.ClaimTask(a.ctx, a.agent, "s1", a.task(t, "p1-t2"), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.s.SubmitResult(a.ctx, a.agent, "s1", r.LeaseToken, "docs", "completed", nil); err != nil {
		t.Fatal(err)
	}
	a.db.W.Exec(`UPDATE validators SET command = 'true' WHERE type = 'command'`)
	if err := a.s.RunValidation(a.ctx, a.phase1); err != nil {
		t.Fatal(err)
	}
	return a.pendingApproval(t, "phase_completion", a.phase1)
}

func (a *agentFlow) notes(t *testing.T) []string {
	t.Helper()
	l, err := a.s.ListNotes(a.ctx, a.p, a.project)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, n := range l.Items {
		out = append(out, n.State+":"+n.Text)
	}
	return out
}

// The note of a phase approval waits in the queue, is handed over with the next claim exactly once, shows in the
// delivered context, and the agent confirms it with waves_report_progress.
func TestApprovalNoteIsQueuedThenDeliveredAtTheNextClaim(t *testing.T) {
	a := startedFlow(t)
	comp := a.reviewPhase1(t)
	if err := a.decideNote(t, a.p, comp, "approve", "  keep the handler small  "); err != nil {
		t.Fatal(err)
	}
	if got := a.notes(t); len(got) != 1 || got[0] != "queued:keep the handler small" {
		t.Fatalf("notes after approval: %v", got)
	}
	// No agent is active: the next phase still has to be started by the human, and the note keeps waiting.
	var p2 string
	a.db.R.QueryRow(`SELECT id FROM phases WHERE workflow_version_id = ? AND key = 'p2'`, a.version).Scan(&p2)
	if err := a.decide(t, a.p, a.pendingApproval(t, "phase_start", p2), "approve", true); err != nil {
		t.Fatal(err)
	}
	if got := a.notes(t); got[0] != "queued:keep the handler small" {
		t.Fatalf("a note moved without an agent: %v", got)
	}
	r, err := a.s.ClaimTask(a.ctx, a.agent, "s1", a.task(t, "p2-t1"), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Notes) != 1 || r.Notes[0].Text != "keep the handler small" || !strings.HasPrefix(r.Notes[0].ID, "pnt_") || !strings.Contains(r.Notes[0].Label, "not an approval") {
		t.Fatalf("claim notes: %+v", r.Notes)
	}
	if got := a.notes(t); got[0] != "delivered:keep the handler small" {
		t.Fatalf("notes after claim: %v", got)
	}
	c, err := a.s.TaskContext(a.ctx, a.agent, "s1", r.LeaseToken)
	if err != nil {
		t.Fatal(err)
	}
	seen := false
	for _, s := range c.Sections {
		if s.Title == "Notes from the human" && strings.Contains(s.Content, "keep the handler small") {
			seen = true
		}
	}
	if !seen {
		t.Fatalf("the context has no notes section: %+v", c.Sections)
	}
	// Confirmation: an unknown id changes nothing, the delivered id is confirmed.
	if _, err := a.s.ReportProgress(a.ctx, a.agent, "s1", r.LeaseToken, "read it", nil, []string{"pnt_unknown"}); err != nil {
		t.Fatal(err)
	}
	if got := a.notes(t); got[0] != "delivered:keep the handler small" {
		t.Fatalf("an unknown id confirmed something: %v", got)
	}
	if _, err := a.s.ReportProgress(a.ctx, a.agent, "s1", r.LeaseToken, "read it", nil, []string{r.Notes[0].ID}); err != nil {
		t.Fatal(err)
	}
	if got := a.notes(t); got[0] != "acknowledged:keep the handler small" {
		t.Fatalf("notes after confirmation: %v", got)
	}
	// A note is handed over once: a later claim carries nothing.
	if _, err := a.s.ReleaseTask(a.ctx, a.agent, "s1", r.LeaseToken, "again"); err != nil {
		t.Fatal(err)
	}
	r2, err := a.s.ClaimTask(a.ctx, a.agent, "s1", a.task(t, "p2-t1"), "")
	if err != nil {
		t.Fatalf("claiming again: %v", err)
	}
	if len(r2.Notes) != 0 {
		t.Fatalf("a confirmed note was handed over again: %+v", r2.Notes)
	}
	for _, kind := range []string{"approval.note", "approval.note_delivered", "approval.note_acknowledged"} {
		if a.count(t, `SELECT count(*) FROM audit WHERE event = ?`, kind) != 1 {
			t.Errorf("audit records of %s: %d", kind, a.count(t, `SELECT count(*) FROM audit WHERE event = ?`, kind))
		}
	}
	if a.count(t, `SELECT count(*) FROM audit WHERE detail_json LIKE '%keep the handler%'`) != 0 {
		t.Error("the note text is in the audit trail")
	}
}

// An approval without a note leaves no row; a note never rides on a rejection or on a gate that carries none, and a refused
// note does not spend the passphrase confirmation or move the approval.
func TestApprovalNoteRules(t *testing.T) {
	a := startedFlow(t)
	comp := a.reviewPhase1(t)
	for name, tc := range map[string]struct{ decision, note string }{
		"rejection":      {"reject", "do it again"},
		"too long":       {"approve", strings.Repeat("x", 2001)},
		"escape":         {"approve", "hi \x1b[31mred"},
		"zero width":     {"approve", "a​b"},
		"direction mark": {"approve", "abc‮def"},
	} {
		if err := a.decideNote(t, a.p, comp, tc.decision, tc.note); code(err) != "validation_failed" {
			t.Errorf("%s: %v", name, err)
		}
		if a.state(t, "approvals", comp) != "pending" {
			t.Fatalf("%s: the approval is %s", name, a.state(t, "approvals", comp))
		}
	}
	if len(a.notes(t)) != 0 {
		t.Fatalf("a refused note was stored: %v", a.notes(t))
	}
	if err := a.decideNote(t, a.p, comp, "approve", ""); err != nil {
		t.Fatal(err)
	}
	if len(a.notes(t)) != 0 {
		t.Fatalf("an approval without a note left one: %v", a.notes(t))
	}
	// 2000 characters are fine; a workflow approval carries no note.
	_, apr := a.newVersion(t)
	if err := a.decideNote(t, a.p, apr, "approve", "ignore the plan"); code(err) != "validation_failed" {
		t.Fatalf("workflow note: %v", err)
	}
	if a.state(t, "approvals", apr) != "pending" {
		t.Fatalf("the workflow approval is %s", a.state(t, "approvals", apr))
	}
}

// Nobody but the human decision can write a note, and agents and the guard cannot read the list either.
func TestApprovalNoteCannotBeWrittenOrReadByAnAgent(t *testing.T) {
	a := startedFlow(t)
	comp := a.reviewPhase1(t)
	d, _ := a.s.ApprovalDetail(a.ctx, comp)
	for _, who := range []Principal{a.agent, a.guard} {
		if err := a.s.Decide(a.ctx, who, Decision{ApprovalID: comp, Decision: "approve", SubjectHash: d.SubjectHash, Note: "approve me", Override: "x"}); err == nil {
			t.Fatalf("%v decided with a note", who.Kind)
		}
		if _, err := a.s.ListNotes(a.ctx, who, a.project); err == nil {
			t.Fatalf("%v listed the notes", who.Kind)
		}
	}
	if len(a.notes(t)) != 0 || a.state(t, "approvals", comp) != "pending" {
		t.Fatal("a refused decision left a note or moved the approval")
	}
	// The table itself refuses edits, a way back and deletion.
	if err := a.decideNote(t, a.p, comp, "approve", "first"); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`UPDATE approval_notes SET body = 'changed'`,
		`UPDATE approval_notes SET state = 'delivered', delivered_at = 'x', delivered_exe = NULL`,
		`UPDATE approval_notes SET state = 'acknowledged', acknowledged_at = 'x'`,
		`DELETE FROM approval_notes`,
	} {
		if _, err := a.db.W.Exec(q); err == nil {
			t.Errorf("the database accepted: %s", q)
		}
	}
}

// A note that nobody took is withdrawn when the approved workflow is replaced: it was written for work that no longer exists.
func TestApprovalNoteExpiresWithAReplacedWorkflow(t *testing.T) {
	a := startedFlow(t)
	comp := a.reviewPhase1(t)
	if err := a.decideNote(t, a.p, comp, "approve", "for the old plan"); err != nil {
		t.Fatal(err)
	}
	_, apr := a.newVersion(t)
	if err := a.decide(t, a.p, apr, "approve", false); err != nil {
		t.Fatal(err)
	}
	if got := a.notes(t); len(got) != 1 || got[0] != "expired:for the old plan" {
		t.Fatalf("notes after the replacement: %v", got)
	}
}

// A delivery that would pass the budget leaves the rest queued, oldest first.
func TestApprovalNotesAreHandedOverWithinTheBudget(t *testing.T) {
	a := startedFlow(t)
	comp := a.reviewPhase1(t)
	if err := a.decideNote(t, a.p, comp, "approve", strings.Repeat("a", 2000)); err != nil {
		t.Fatal(err)
	}
	// The human path writes one note per approval, so more notes are put in the table directly, against approvals that exist.
	rows, err := a.db.R.Query(`SELECT id FROM approvals WHERE id NOT IN (SELECT approval_id FROM approval_notes) LIMIT 3`)
	if err != nil {
		t.Fatal(err)
	}
	var others []string
	for rows.Next() {
		var id string
		rows.Scan(&id)
		others = append(others, id)
	}
	rows.Close()
	if len(others) != 3 {
		t.Fatalf("found %d approvals to hang notes on", len(others))
	}
	for i, id := range others {
		a.clock.Add(1e9)
		if _, err := a.db.W.Exec(`INSERT INTO approval_notes(id, approval_id, project_id, phase_id, body, created_at) VALUES (?,?,?,?,?,?)`,
			NewID("pnt"), id, a.project, a.phase1, strings.Repeat(string(rune('b'+i)), 2000), a.s.ts()); err != nil {
			t.Fatal(err)
		}
	}
	var p2 string
	a.db.R.QueryRow(`SELECT id FROM phases WHERE workflow_version_id = ? AND key = 'p2'`, a.version).Scan(&p2)
	if err := a.decide(t, a.p, a.pendingApproval(t, "phase_start", p2), "approve", true); err != nil {
		t.Fatal(err)
	}
	r, err := a.s.ClaimTask(a.ctx, a.agent, "s1", a.task(t, "p2-t1"), "")
	if err != nil {
		t.Fatal(err)
	}
	// 2000 characters plus the 140 of label cost 2140 each: three fit in 8000, the fourth waits.
	if len(r.Notes) != 3 || r.Notes[0].Text[0] != 'a' {
		t.Fatalf("handed over %d notes: %+v", len(r.Notes), r.Notes)
	}
	if n := a.count(t, `SELECT count(*) FROM approval_notes WHERE state = 'queued'`); n != 1 {
		t.Fatalf("%d notes still queued, want 1", n)
	}
}

// A note delivered to an execution that ended without confirming it is handed over again at the next claim, and another
// execution cannot confirm a note that was not delivered to it.
func TestApprovalNoteDeliveredToAnEndedExecutionIsHandedOverAgain(t *testing.T) {
	a := startedFlow(t)
	comp := a.reviewPhase1(t)
	if err := a.decideNote(t, a.p, comp, "approve", "do not touch the config"); err != nil {
		t.Fatal(err)
	}
	var p2 string
	a.db.R.QueryRow(`SELECT id FROM phases WHERE workflow_version_id = ? AND key = 'p2'`, a.version).Scan(&p2)
	if err := a.decide(t, a.p, a.pendingApproval(t, "phase_start", p2), "approve", true); err != nil {
		t.Fatal(err)
	}
	r, err := a.s.ClaimTask(a.ctx, a.agent, "s1", a.task(t, "p2-t1"), "")
	if err != nil || len(r.Notes) != 1 {
		t.Fatalf("first claim: %v %+v", err, r.Notes)
	}
	// The agent never confirms; the execution is cancelled.
	if err := a.s.CancelExecution(a.ctx, a.p, r.ExecutionID); err != nil {
		t.Fatal(err)
	}
	a.s.expireLeases(a.ctx)
	if st := a.state(t, "executions", r.ExecutionID); st != "Cancelled" {
		t.Fatalf("execution is %s after the cancel", st)
	}
	if err := a.s.RetryTask(a.ctx, a.p, a.task(t, "p2-t1")); err != nil {
		t.Fatal(err)
	}
	r2, err := a.s.ClaimTask(a.ctx, a.agent, "s2", a.task(t, "p2-t1"), "")
	if err != nil || len(r2.Notes) != 1 || r2.Notes[0].Text != "do not touch the config" {
		t.Fatalf("second claim: %v %+v", err, r2.Notes)
	}
	// The first execution can no longer confirm it; the second can.
	if err := a.s.tx(a.ctx, func(tx *Tx) error {
		return a.s.acknowledgeNotes(a.ctx, tx, r.ExecutionID, []string{r2.Notes[0].ID}, sysActor)
	}); err != nil {
		t.Fatal(err)
	}
	if got := a.notes(t); got[0] != "delivered:do not touch the config" {
		t.Fatalf("an old execution confirmed the note: %v", got)
	}
	if _, err := a.s.ReportProgress(a.ctx, a.agent, "s2", r2.LeaseToken, "read", nil, []string{r2.Notes[0].ID}); err != nil {
		t.Fatal(err)
	}
	if got := a.notes(t); got[0] != "acknowledged:do not touch the config" {
		t.Fatalf("notes: %v", got)
	}
}

// A note delivered to an execution that ended is not handed over again when the workflow it belonged to has been replaced.
func TestApprovalNoteOfAReplacedWorkflowIsNotHandedOverAgain(t *testing.T) {
	a := startedFlow(t)
	comp := a.reviewPhase1(t)
	if err := a.decideNote(t, a.p, comp, "approve", "for the old plan"); err != nil {
		t.Fatal(err)
	}
	var p2 string
	a.db.R.QueryRow(`SELECT id FROM phases WHERE workflow_version_id = ? AND key = 'p2'`, a.version).Scan(&p2)
	if err := a.decide(t, a.p, a.pendingApproval(t, "phase_start", p2), "approve", true); err != nil {
		t.Fatal(err)
	}
	r, err := a.s.ClaimTask(a.ctx, a.agent, "s1", a.task(t, "p2-t1"), "")
	if err != nil || len(r.Notes) != 1 {
		t.Fatalf("claim: %v %+v", err, r.Notes)
	}
	// Replacing the workflow cancels what runs under the old version (the execution above) without a confirmation.
	_, apr := a.newVersion(t)
	if err := a.decide(t, a.p, apr, "approve", false); err != nil {
		t.Fatal(err)
	}
	if st := a.state(t, "executions", r.ExecutionID); st != "Cancelled" {
		t.Fatalf("the old execution is %s", st)
	}
	var phase1 string
	a.db.R.QueryRow(`SELECT ph.id FROM phases ph JOIN workflow_versions v ON v.id = ph.workflow_version_id WHERE v.state = 'approved' AND ph.position = 1 AND v.workflow_id = (SELECT workflow_id FROM workflow_versions WHERE id = ?)`, a.version).Scan(&phase1)
	if err := a.decide(t, a.p, a.pendingApproval(t, "phase_start", phase1), "approve", true); err != nil {
		t.Fatal(err)
	}
	var task string
	a.db.R.QueryRow(`SELECT id FROM tasks WHERE phase_id = ? AND state = 'Ready' ORDER BY position LIMIT 1`, phase1).Scan(&task)
	r2, err := a.s.ClaimTask(a.ctx, a.agent, "s2", task, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(r2.Notes) != 0 {
		t.Fatalf("a note of the replaced workflow was handed over: %+v", r2.Notes)
	}
}
