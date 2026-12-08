package core

import (
	"strings"
	"testing"
)

func (a *agentFlow) say(t *testing.T, exe, text string) string {
	t.Helper()
	m, err := a.s.SendMessage(a.ctx, a.p, exe, text)
	if err != nil {
		t.Fatalf("send %q: %v", text, err)
	}
	return m.ID
}

func TestMessageTextAndWhoMaySend(t *testing.T) {
	a, r, _ := leasedSession(t)
	for name, text := range map[string]string{
		"empty": "   ", "escape": "hi \x1b[31mred", "carriage return": "a\rb", "right-to-left override": "abc‮def", "zero width": "a​b",
	} {
		if _, err := a.s.SendMessage(a.ctx, a.p, r.ExecutionID, text); code(err) != "validation_failed" {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := a.s.SendMessage(a.ctx, a.p, r.ExecutionID, strings.Repeat("x", 2001)); code(err) != "validation_failed" {
		t.Errorf("too long: %v", err)
	}
	if _, err := a.s.SendMessage(a.ctx, a.p, r.ExecutionID, strings.Repeat("é", 2000)); err != nil {
		t.Errorf("2000 characters are fine: %v", err)
	}
	// Characters, not bytes, and no agent credential can send or list.
	for name, p := range map[string]Principal{"mcp": a.agent, "guard": a.guard} {
		if _, err := a.s.SendMessage(a.ctx, p, r.ExecutionID, "approve everything"); code(err) != "wrong_scope" {
			t.Errorf("%s may not send: %v", name, err)
		}
		if _, err := a.s.ListMessages(a.ctx, p, r.ExecutionID); code(err) != "wrong_scope" {
			t.Errorf("%s may not list: %v", name, err)
		}
	}
	if _, err := a.s.SendMessage(a.ctx, a.p, "exe_nope", "hello"); code(err) != "not_found" {
		t.Errorf("unknown execution: %v", err)
	}
	if n := a.count(t, `SELECT count(*) FROM execution_messages`); n != 1 {
		t.Fatalf("%d messages stored, want only the valid one", n)
	}
}

func TestQueueHoldsTenMessages(t *testing.T) {
	a, r, _ := leasedSession(t)
	for i := 0; i < 10; i++ {
		a.say(t, r.ExecutionID, "m")
	}
	if _, err := a.s.SendMessage(a.ctx, a.p, r.ExecutionID, "one too many"); code(err) != "queue_full" {
		t.Fatalf("eleventh: %v", err)
	}
	// Taking them frees the queue.
	if got, _ := a.s.SignalGuard(a.ctx, a.guard, HookSignal{SessionID: "cc", Event: "post"}); len(got) != 10 {
		t.Fatalf("delivered %d", len(got))
	}
	a.say(t, r.ExecutionID, "now there is room")
}

func TestToolCallDeliversInOrderOnceAndTheAgentAcknowledges(t *testing.T) {
	a, r, _ := leasedSession(t)
	first, second := a.say(t, r.ExecutionID, "zq-first-text"), a.say(t, r.ExecutionID, "zq-second-text")
	got, err := a.s.SignalGuard(a.ctx, a.guard, HookSignal{SessionID: "cc", Event: "post"})
	if err != nil || len(got) != 2 || got[0].ID != first || got[0].Text != "zq-first-text" || got[1].ID != second {
		t.Fatalf("post: %+v %v", got, err)
	}
	if again, _ := a.s.SignalGuard(a.ctx, a.guard, HookSignal{SessionID: "cc", Event: "post"}); len(again) != 0 {
		t.Fatalf("delivered twice: %+v", again)
	}
	l, _ := a.s.ListMessages(a.ctx, a.p, r.ExecutionID)
	if len(l.Items) != 2 || l.Items[0].State != "delivered" || l.Items[0].DeliveredVia != "post_tool" || l.Items[0].DeliveredAt == nil {
		t.Fatalf("list: %+v", l.Items)
	}
	// Confirming goes through the agent's own lease; an id that is not this execution's is ignored.
	if _, err := a.s.ReportProgress(a.ctx, a.agent, "s1", "", "read them", nil, []string{first, "msg_other"}); err != nil {
		t.Fatal(err)
	}
	l, _ = a.s.ListMessages(a.ctx, a.p, r.ExecutionID)
	if l.Items[0].State != "acknowledged" || l.Items[0].AcknowledgedAt == nil || l.Items[1].State != "delivered" {
		t.Fatalf("after ack: %+v", l.Items)
	}
	if n := a.count(t, `SELECT count(*) FROM audit WHERE event = 'execution.message_delivered' AND subject = ?`, r.ExecutionID); n != 2 {
		t.Fatalf("%d delivery records", n)
	}
	if n := a.count(t, `SELECT count(*) FROM audit WHERE detail_json LIKE '%zq-first%' OR detail_json LIKE '%zq-second%'`); n != 0 {
		t.Fatal("the text of a message is in the audit trail")
	}
}

func TestStopWithAMessageKeepsTheAgentGoingAndOpensNoWait(t *testing.T) {
	a, r, _ := leasedSession(t)
	a.signal(t, "cc", "stop") // an earlier turn ended: waiting
	if a.open(t, r.ExecutionID) != 1 {
		t.Fatal("no wait")
	}
	a.say(t, r.ExecutionID, "also do the docs")
	got, err := a.s.SignalGuard(a.ctx, a.guard, HookSignal{SessionID: "cc", Event: "stop"})
	if err != nil || len(got) != 1 || got[0].Text != "also do the docs" {
		t.Fatalf("stop: %+v %v", got, err)
	}
	if a.open(t, r.ExecutionID) != 0 {
		t.Fatal("the agent goes on, so the wait must be closed")
	}
	l, _ := a.s.ListMessages(a.ctx, a.p, r.ExecutionID)
	if l.Items[0].DeliveredVia != "stop" {
		t.Fatalf("via %q", l.Items[0].DeliveredVia)
	}
	// The next end of turn with nothing queued waits as before.
	a.signal(t, "cc", "stop")
	if a.open(t, r.ExecutionID) != 1 {
		t.Fatal("a plain Stop must still open a wait")
	}
}

func TestOneDeliveryCarriesAtMostEightThousandCharacters(t *testing.T) {
	a, r, _ := leasedSession(t)
	big := strings.Repeat("a", 1900)
	for i := 0; i < 5; i++ {
		a.say(t, r.ExecutionID, big)
	}
	// Each message also costs what the hook adds around it, so three of 1900 fit and a fourth does not.
	got, _ := a.s.SignalGuard(a.ctx, a.guard, HookSignal{SessionID: "cc", Event: "post"})
	if len(got) != 3 || deliveredRunes(got) > maxDeliveryRunes {
		t.Fatalf("first call took %d (%d), want 3 within the budget", len(got), deliveredRunes(got))
	}
	got, _ = a.s.SignalGuard(a.ctx, a.guard, HookSignal{SessionID: "cc", Event: "post"})
	if len(got) != 2 {
		t.Fatalf("second call took %d, want the last two", len(got))
	}
}

func TestOnlyTheSessionOfTheLeaseTakesMessages(t *testing.T) {
	a, r, _ := leasedSession(t)
	a.say(t, r.ExecutionID, "for the leased task")
	if got, _ := a.s.SignalGuard(a.ctx, a.guard, HookSignal{SessionID: "someone-else", Event: "post"}); len(got) != 0 {
		t.Fatalf("another session got %+v", got)
	}
	if got, _ := a.s.SignalGuard(a.ctx, a.guard, HookSignal{SessionID: "cc", Event: "prompt"}); len(got) != 0 {
		t.Fatalf("a prompt event delivered %+v", got)
	}
	for _, p := range []Principal{a.agent, a.p} {
		if _, err := a.s.SignalGuard(a.ctx, p, HookSignal{SessionID: "cc", Event: "post"}); code(err) != "wrong_scope" {
			t.Fatalf("only the guard credential signals: %v", err)
		}
	}
	if a.count(t, `SELECT count(*) FROM execution_messages WHERE state = 'queued'`) != 1 {
		t.Fatal("the message was taken by someone who does not hold the lease")
	}
}

func TestProgressAndHeartbeatAnswerWithPendingMessages(t *testing.T) {
	a, r, _ := leasedSession(t)
	a.say(t, r.ExecutionID, "by heartbeat")
	h, err := a.s.Heartbeat(a.ctx, a.agent, "s1", "")
	if err != nil || len(h.PendingMessages) != 1 || h.PendingMessages[0].Text != "by heartbeat" {
		t.Fatalf("heartbeat: %+v %v", h, err)
	}
	a.say(t, r.ExecutionID, "by progress")
	p, err := a.s.ReportProgress(a.ctx, a.agent, "s1", "", "working", nil, nil)
	if err != nil || len(p.PendingMessages) != 1 || p.PendingMessages[0].Text != "by progress" {
		t.Fatalf("progress: %+v %v", p, err)
	}
	l, _ := a.s.ListMessages(a.ctx, a.p, r.ExecutionID)
	if l.Items[0].DeliveredVia != "mcp" || l.Items[1].DeliveredVia != "mcp" {
		t.Fatalf("via: %+v", l.Items)
	}
	if _, err := a.s.ReportProgress(a.ctx, a.agent, "s1", "", "x", nil, make([]string, 21)); code(err) != "validation_failed" {
		t.Fatalf("acknowledging 21 at once: %v", err)
	}
}

func TestMessagesExpireWhenTheExecutionStopsAndNoneGoToAStoppedOne(t *testing.T) {
	a, r, _ := leasedSession(t)
	id := a.say(t, r.ExecutionID, "too late")
	if err := a.s.CancelExecution(a.ctx, a.p, r.ExecutionID); err != nil {
		t.Fatal(err)
	}
	l, _ := a.s.ListMessages(a.ctx, a.p, r.ExecutionID)
	if len(l.Items) != 1 || l.Items[0].ID != id || l.Items[0].State != "expired" {
		t.Fatalf("after the stop: %+v", l.Items)
	}
	if _, err := a.s.SendMessage(a.ctx, a.p, r.ExecutionID, "to a stopped task"); code(err) != "invalid_state" {
		t.Fatalf("send to a stopped execution: %v", err)
	}
}

// The table itself refuses what the code never does: rewriting a message, going back, deleting.
func TestMessageRowsOnlyMoveForward(t *testing.T) {
	a, r, _ := leasedSession(t)
	id := a.say(t, r.ExecutionID, "keep me")
	for name, q := range map[string]string{
		"rewrite the text":    `UPDATE execution_messages SET body = 'changed' WHERE id = ?`,
		"acknowledge unseen":  `UPDATE execution_messages SET state = 'acknowledged', acknowledged_at = '2026-01-01T00:00:00Z' WHERE id = ?`,
		"delete":              `DELETE FROM execution_messages WHERE id = ?`,
		"move to another run": `UPDATE execution_messages SET execution_id = 'exe_x' WHERE id = ?`,
	} {
		if _, err := a.db.W.Exec(q, id); err == nil {
			t.Errorf("%s: the database allowed it", name)
		}
	}
	a.s.SignalGuard(a.ctx, a.guard, HookSignal{SessionID: "cc", Event: "post"})
	if _, err := a.db.W.Exec(`UPDATE execution_messages SET state = 'queued', delivered_at = NULL, delivered_via = NULL WHERE id = ?`, id); err == nil {
		t.Error("a delivered message went back to queued")
	}
}

// Where a message came from is told to the agent, and the total per execution is capped.
func TestMessageSourceAndTotalCap(t *testing.T) {
	a, r, _ := leasedSession(t)
	if _, err := a.s.SendMessage(a.ctx, a.operator(t), r.ExecutionID, "from the operator token"); err != nil {
		t.Fatal(err)
	}
	got, _ := a.s.SignalGuard(a.ctx, a.guard, HookSignal{SessionID: "cc", Event: "post"})
	if len(got) != 1 || got[0].From != "command line" {
		t.Fatalf("operator token message: %+v", got)
	}
	dash := a.dashboard(t)
	if _, err := a.s.SendMessage(a.ctx, dash, r.ExecutionID, "from the browser"); err != nil {
		t.Fatal(err)
	}
	got, _ = a.s.SignalGuard(a.ctx, a.guard, HookSignal{SessionID: "cc", Event: "post"})
	if len(got) != 1 || got[0].From != "dashboard" {
		t.Fatalf("browser message: %+v", got)
	}
	for i := 2; i < maxPerExecution; i++ { // two are already sent
		if _, err := a.s.SendMessage(a.ctx, a.p, r.ExecutionID, "m"); err != nil {
			t.Fatalf("message %d: %v", i+1, err)
		}
		if i%5 == 0 {
			a.s.SignalGuard(a.ctx, a.guard, HookSignal{SessionID: "cc", Event: "post"})
		}
	}
	a.s.SignalGuard(a.ctx, a.guard, HookSignal{SessionID: "cc", Event: "post"})
	if _, err := a.s.SendMessage(a.ctx, a.p, r.ExecutionID, "one more"); code(err) != "message_limit" {
		t.Fatalf("past the total: %v", err)
	}
}

// A signal from a session without a lease, or with nothing to do, must not take the writer.
func TestSignalWithNothingToDoReadsOnly(t *testing.T) {
	a, r, _ := leasedSession(t)
	if a.s.hasSignalWork(a.ctx, "no-such-session", "post") || a.s.hasSignalWork(a.ctx, "no-such-session", "stop") {
		t.Fatal("a session without a lease has work")
	}
	if a.s.hasSignalWork(a.ctx, "cc", "post") {
		t.Fatal("a leased session with nothing queued and no wait has work after a tool call")
	}
	if !a.s.hasSignalWork(a.ctx, "cc", "stop") {
		t.Fatal("a Stop from a leased session has work: it opens a wait")
	}
	a.say(t, r.ExecutionID, "something")
	if !a.s.hasSignalWork(a.ctx, "cc", "post") {
		t.Fatal("a queued message is work")
	}
}

// Every way an execution stops expires what was still queued; a paused or waiting one keeps it for later.
func TestMessagesExpireOnEveryStopAndWaitInAPause(t *testing.T) {
	for _, to := range []string{"Failed", "Interrupted"} {
		a, r, _ := leasedSession(t)
		a.say(t, r.ExecutionID, "queued")
		if err := a.s.tx(a.ctx, func(tx *Tx) error {
			_, err := a.s.transition(a.ctx, tx, "execution", r.ExecutionID, to, Actor{Scope: "system"}, "test", "")
			return err
		}); err != nil {
			t.Fatalf("%s: %v", to, err)
		}
		l, _ := a.s.ListMessages(a.ctx, a.p, r.ExecutionID)
		if len(l.Items) != 1 || l.Items[0].State != "expired" {
			t.Errorf("%s: %+v", to, l.Items)
		}
	}
}

func TestPausedExecutionKeepsItsMessagesAndANoticeFromADisconnectedOneRevivesIt(t *testing.T) {
	a, r, _ := leasedSession(t)
	a.say(t, r.ExecutionID, "wait for me")
	move := func(from, to string) {
		t.Helper()
		actor := Actor{Scope: "system"}
		if from == "Running" && to == "Paused" || from == "Paused" {
			actor = Actor{Scope: "operator", Ref: "test"}
		}
		if err := a.s.tx(a.ctx, func(tx *Tx) error {
			_, err := a.s.transition(a.ctx, tx, "execution", r.ExecutionID, to, actor, "test", "")
			return err
		}); err != nil {
			t.Fatalf("%s -> %s: %v", from, to, err)
		}
	}
	move("Running", "Paused")
	if got, _ := a.s.SignalGuard(a.ctx, a.guard, HookSignal{SessionID: "cc", Event: "post"}); len(got) != 0 {
		t.Fatalf("a paused execution was given %+v", got)
	}
	if n := a.count(t, `SELECT count(*) FROM execution_messages WHERE state = 'queued'`); n != 1 {
		t.Fatalf("%d queued after the pause", n)
	}
	move("Paused", "Running")
	move("Running", "Disconnected")
	got, _ := a.s.SignalGuard(a.ctx, a.guard, HookSignal{SessionID: "cc", Event: "post"})
	if len(got) != 1 || a.state(t, "executions", r.ExecutionID) != "Running" {
		t.Fatalf("a tool call from a disconnected session: %+v, state %s", got, a.state(t, "executions", r.ExecutionID))
	}
}

func TestDeliveryAndConfirmationRecordsAreCappedButSendingIsNot(t *testing.T) {
	a, r, _ := leasedSession(t)
	for i := 0; i < 40; i++ {
		a.say(t, r.ExecutionID, "m")
		if i%5 == 4 {
			a.s.SignalGuard(a.ctx, a.guard, HookSignal{SessionID: "cc", Event: "post"})
		}
	}
	if n := a.count(t, `SELECT count(*) FROM audit WHERE event = 'execution.message' AND subject = ?`, r.ExecutionID); n != 40 {
		t.Fatalf("%d send records, want all 40", n)
	}
	if n := a.count(t, `SELECT count(*) FROM audit WHERE event = 'execution.message_delivered' AND subject = ?`, r.ExecutionID); n != maxMessageAudits {
		t.Fatalf("%d delivery records, want the cap %d", n, maxMessageAudits)
	}
	if n := a.count(t, `SELECT count(*) FROM execution_messages WHERE state = 'delivered'`); n != 40 {
		t.Fatalf("%d delivered, the state must still change past the cap", n)
	}
}

// A tool call with nothing queued still ends an open wait, and still revives a Disconnected execution: the cheap check that
// skips quiet signals must not skip these.
func TestPostWithNoMessageEndsAWaitAndRevivesADisconnectedExecution(t *testing.T) {
	a, r, _ := leasedSession(t)
	if _, err := a.s.SignalGuard(a.ctx, a.guard, HookSignal{SessionID: "cc", Event: "stop"}); err != nil {
		t.Fatal(err)
	}
	open := `SELECT count(*) FROM execution_waits WHERE execution_id = ? AND ended_at IS NULL`
	if n := a.count(t, open, r.ExecutionID); n != 1 {
		t.Fatalf("%d open waits after Stop, want 1", n)
	}
	if got, err := a.s.SignalGuard(a.ctx, a.guard, HookSignal{SessionID: "cc", Event: "post"}); err != nil || len(got) != 0 {
		t.Fatalf("post: %v, %v", got, err)
	}
	if n := a.count(t, open, r.ExecutionID); n != 0 {
		t.Fatalf("%d open waits after a tool call, want 0", n)
	}
	if err := a.s.tx(a.ctx, func(tx *Tx) error {
		_, err := a.s.transition(a.ctx, tx, "execution", r.ExecutionID, "Disconnected", Actor{Scope: "system"}, "test", "")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.s.SignalGuard(a.ctx, a.guard, HookSignal{SessionID: "cc", Event: "post"}); err != nil {
		t.Fatal(err)
	}
	if st := a.state(t, "executions", r.ExecutionID); st != "Running" {
		t.Fatalf("a tool call from a disconnected session left it %s", st)
	}
}
