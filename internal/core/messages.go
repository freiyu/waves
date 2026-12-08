package core

import (
	"context"
	"database/sql"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"waves/internal/api/contract"
	"waves/internal/store"
)

// A message is text the human queues for the agent of a running task. It reaches the agent only through the hooks
// Waves installs (after a tool call, and at the end of a turn) or the MCP calls the agent makes itself. It is never an
// approval: no row of it names an approval, and nothing the agent does with it moves a gate.

const (
	maxMessageRunes = 2000 // one message
	maxQueuedPer    = 10   // queued messages per execution
	// maxDeliveryRunes is how much one hook call carries. Claude Code caps a hook's added context at 10,000 characters.
	maxDeliveryRunes = 8000
	maxMessageAudits = 30 // audit records of delivery and confirmation per execution per minute; the state still changes, only the record is skipped
	maxListed        = 50
	maxAcknowledge   = 20  // ids accepted in one waves_report_progress
	maxPerExecution  = 200 // messages ever queued for one execution, so a loop cannot fill the database
	// messageOverhead is what the hook adds around each message (label and id), counted against the delivery budget.
	messageOverhead = 140
)

// weight is what one message costs in a delivery.
func weight(text string) int { return utf8.RuneCountInString(text) + messageOverhead }

// messageClosed are the execution states that can no longer receive a message: the agent finished or was stopped.
var messageClosed = map[string]bool{"Completed": true, "Failed": true, "Cancelled": true, "Interrupted": true}

func (s *Service) messageAudit(ctx context.Context, t *Tx, project, exe, event string, a Actor, detail map[string]any) error {
	// A message the human sends is always recorded (the queue limits already bound it); the machine's records of
	// delivery and confirmation are capped per minute, so a loop cannot grow the chain. The state still changes.
	if event != "execution.message" {
		var n int
		if err := t.QueryRowContext(ctx, `SELECT count(*) FROM audit WHERE subject = ? AND event IN ('execution.message_delivered','execution.message_acknowledged') AND ts > ?`,
			exe, store.FormatTime(s.now().Add(-time.Minute))).Scan(&n); err != nil {
			return wrap(err, "count message records")
		}
		if n >= maxMessageAudits {
			return nil
		}
	}
	return t.audit(ctx, store.AuditRecord{Event: event, ActorScope: a.Scope, ActorRef: a.Ref, ProjectID: project, Subject: exe, Detail: detail})
}

// SendMessage queues text for the agent of an execution that has not stopped. Only the dashboard and the CLI
// (operator scope) can send; no agent credential can, and there is no MCP tool for it.
func (s *Service) SendMessage(ctx context.Context, p Principal, exe, text string) (contract.ExecutionMessage, error) {
	if !p.IsOperator() {
		return contract.ExecutionMessage{}, errWrongScope
	}
	text = strings.TrimSpace(text)
	switch n := utf8.RuneCountInString(text); {
	case n == 0:
		return contract.ExecutionMessage{}, errValidation("A message needs some text.", "")
	case n > maxMessageRunes:
		return contract.ExecutionMessage{}, errValidation("A message holds at most 2000 characters.", "Shorten it or send it in parts.")
	}
	if e := plainText("The message", text); e != nil {
		return contract.ExecutionMessage{}, e
	}
	var out contract.ExecutionMessage
	err := s.tx(ctx, func(t *Tx) error {
		var state, project string
		if err := t.QueryRowContext(ctx, `SELECT state, project_id FROM executions WHERE id = ?`, exe).Scan(&state, &project); err != nil {
			if err == sql.ErrNoRows {
				return errNotFound("execution", "Open the Executions list.")
			}
			return wrap(err, "read execution")
		}
		if messageClosed[state] {
			return errInvalidState("This execution is "+strings.ToLower(state)+"; it can no longer receive a message.", "Messages go to a running task.")
		}
		var queued, seq int
		if err := t.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE state = 'queued'), COALESCE(max(seq), 0) FROM execution_messages WHERE execution_id = ?`, exe).Scan(&queued, &seq); err != nil {
			return wrap(err, "count messages")
		}
		if seq >= maxPerExecution {
			return fail(http.StatusConflict, "message_limit", "This task has had 200 messages already.", "Cancel it and retry the task, or tell the agent another way.")
		}
		if queued >= maxQueuedPer {
			return fail(http.StatusConflict, "queue_full", "Ten messages already wait for this task.", "Wait until the agent has taken them.")
		}
		now := s.now()
		a := actorOf(p)
		out = contract.ExecutionMessage{ID: NewID("msg"), Seq: seq + 1, Text: text, State: "queued", CreatedBy: a.Ref, CreatedAt: now}
		if _, err := t.ExecContext(ctx, `INSERT INTO execution_messages(id, execution_id, seq, body, created_at, created_by) VALUES (?,?,?,?,?,?)`,
			out.ID, exe, out.Seq, text, store.FormatTime(now), a.Ref); err != nil {
			return wrap(err, "queue message")
		}
		t.publish("execution.changed", map[string]string{"execution_id": exe})
		return s.messageAudit(ctx, t, project, exe, "execution.message", a, map[string]any{"message": out.ID, "seq": out.Seq, "length": utf8.RuneCountInString(text)})
	})
	return out, err
}

// ListMessages returns the newest messages of an execution, oldest first.
func (s *Service) ListMessages(ctx context.Context, p Principal, exe string) (contract.ExecutionMessageList, error) {
	if !p.IsOperator() {
		return contract.ExecutionMessageList{}, errWrongScope
	}
	var one string
	if err := s.db.R.QueryRowContext(ctx, `SELECT id FROM executions WHERE id = ?`, exe).Scan(&one); err != nil {
		return contract.ExecutionMessageList{}, errNotFound("execution", "Open the Executions list.")
	}
	rows, err := s.db.R.QueryContext(ctx, `SELECT id, seq, body, state, created_by, created_at, delivered_at, COALESCE(delivered_via,''), acknowledged_at
		FROM (SELECT * FROM execution_messages WHERE execution_id = ? ORDER BY seq DESC LIMIT ?) ORDER BY seq`, exe, maxListed)
	if err != nil {
		return contract.ExecutionMessageList{}, wrap(err, "list messages")
	}
	defer rows.Close()
	out := contract.ExecutionMessageList{Items: []contract.ExecutionMessage{}}
	for rows.Next() {
		var m contract.ExecutionMessage
		var created string
		var delivered, acked sql.NullString
		if err := rows.Scan(&m.ID, &m.Seq, &m.Text, &m.State, &m.CreatedBy, &created, &delivered, &m.DeliveredVia, &acked); err != nil {
			return out, wrap(err, "read message")
		}
		m.CreatedAt = store.ParseTime(created)
		if delivered.Valid {
			d := store.ParseTime(delivered.String)
			m.DeliveredAt = &d
		}
		if acked.Valid {
			d := store.ParseTime(acked.String)
			m.AcknowledgedAt = &d
		}
		out.Items = append(out.Items, m)
	}
	return out, rows.Err()
}

// takeQueued hands the queued messages of an execution to the agent, oldest first, as many as fit in the budget. They
// become delivered; the rest wait for the next call. A budget that is used up delivers nothing.
func (s *Service) takeQueued(ctx context.Context, t *Tx, exe, via string, budget int) ([]contract.PendingMessage, error) {
	if budget <= 0 {
		return nil, nil
	}
	rows, err := t.QueryContext(ctx, `SELECT id, body, created_by FROM execution_messages WHERE execution_id = ? AND state = 'queued' ORDER BY seq`, exe)
	if err != nil {
		return nil, wrap(err, "read queued messages")
	}
	var out []contract.PendingMessage
	used := 0
	for rows.Next() {
		var m contract.PendingMessage
		var by string
		if err := rows.Scan(&m.ID, &m.Text, &by); err != nil {
			rows.Close()
			return nil, wrap(err, "read message")
		}
		m.From = "command line"
		if strings.HasPrefix(by, "session:") {
			m.From = "dashboard"
		}
		n := weight(m.Text)
		if used+n > budget {
			break
		}
		out = append(out, m)
		used += n
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, wrap(err, "read queued messages")
	}
	if len(out) == 0 {
		return nil, nil
	}
	var project string
	if err := t.QueryRowContext(ctx, `SELECT project_id FROM executions WHERE id = ?`, exe).Scan(&project); err != nil {
		return nil, wrap(err, "read execution")
	}
	for _, m := range out {
		if _, err := t.ExecContext(ctx, `UPDATE execution_messages SET state = 'delivered', delivered_at = ?, delivered_via = ? WHERE id = ? AND state = 'queued'`, s.ts(), via, m.ID); err != nil {
			return nil, wrap(err, "mark delivered")
		}
		if err := s.messageAudit(ctx, t, project, exe, "execution.message_delivered", Actor{Scope: "system"}, map[string]any{"message": m.ID, "via": via}); err != nil {
			return nil, err
		}
	}
	t.publish("execution.changed", map[string]string{"execution_id": exe})
	return out, nil
}

// acknowledge records that the agent says it read these messages. Ids of another execution, or not delivered, are
// ignored: an agent can only confirm what was delivered to it.
func (s *Service) acknowledge(ctx context.Context, t *Tx, exe string, ids []string, a Actor) error {
	if len(ids) > maxAcknowledge {
		return errValidation("At most 20 messages can be acknowledged at once.", "")
	}
	var project string
	if err := t.QueryRowContext(ctx, `SELECT project_id FROM executions WHERE id = ?`, exe).Scan(&project); err != nil {
		return wrap(err, "read execution")
	}
	changed := false
	for _, id := range ids {
		res, err := t.ExecContext(ctx, `UPDATE execution_messages SET state = 'acknowledged', acknowledged_at = ? WHERE id = ? AND execution_id = ? AND state = 'delivered'`, s.ts(), id, exe)
		if err != nil {
			return wrap(err, "acknowledge message")
		}
		if n, _ := res.RowsAffected(); n > 0 {
			changed = true
			if err := s.messageAudit(ctx, t, project, exe, "execution.message_acknowledged", a, map[string]any{"message": id}); err != nil {
				return err
			}
		}
	}
	if changed {
		t.publish("execution.changed", map[string]string{"execution_id": exe})
	}
	return nil
}

// expireMessages: an execution that stopped will not read what still waits.
func expireMessages(ctx context.Context, t *Tx, exe string) error {
	_, err := t.ExecContext(ctx, `UPDATE execution_messages SET state = 'expired' WHERE execution_id = ? AND state = 'queued'`, exe)
	return wrap(err, "expire messages")
}
