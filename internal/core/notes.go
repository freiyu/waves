package core

import (
	"context"
	"database/sql"
	"strings"
	"time"
	"unicode/utf8"

	"waves/internal/api/contract"
	"waves/internal/store"
)

// A note is text the human writes when approving a phase, for the agent that continues. It is stored in the same transaction
// as the approval, waits until an agent claims a task of the project, and is handed over with the claim. It is never an
// approval: no gate reads it, and only Decide, under the human scope, can create one.

const maxNoteAudits = 30 // records of delivery and confirmation per project per minute; the state still changes

// noteGates are the approvals that can carry a note, with the word the agent and the page use for the gate.
var noteGates = map[string]string{"phase_start": "start", "phase_completion": "completion"}

// ClaimNote is a note as the agent gets it with its claim.
type ClaimNote struct {
	ID    string `json:"id"`
	Text  string `json:"text"`
	Phase string `json:"phase"`
	Gate  string `json:"gate"`
	Label string `json:"label"`
}

// checkNote validates the note of a decision before anything is spent (the elevation is not used yet). An empty note is fine.
func checkNote(cat, decision, note string) (string, error) {
	note = strings.TrimSpace(note)
	if note == "" {
		return "", nil
	}
	if decision != "approve" {
		return "", errValidation("A note goes with an approval.", "A rejection takes feedback instead.")
	}
	if _, ok := noteGates[cat]; !ok {
		return "", errValidation("This approval does not carry a note.", "Only the start and the completion of a phase do.")
	}
	if utf8.RuneCountInString(note) > maxMessageRunes {
		return "", errValidation("A note holds at most 2000 characters.", "Shorten it.")
	}
	if e := plainText("The note", note); e != nil {
		return "", e
	}
	return note, nil
}

// addNote stores the note of an approval just decided. The caller checked it with checkNote.
func (s *Service) addNote(ctx context.Context, t *Tx, a Actor, aprID, project, phaseID, note string) error {
	id := NewID("pnt")
	if _, err := t.ExecContext(ctx, `INSERT INTO approval_notes(id, approval_id, project_id, phase_id, body, created_at) VALUES (?,?,?,?,?,?)`,
		id, aprID, project, phaseID, note, s.ts()); err != nil {
		return wrap(err, "store note")
	}
	t.publish("project.changed", map[string]string{"project_id": project})
	return t.audit(ctx, store.AuditRecord{Event: "approval.note", ActorScope: a.Scope, ActorRef: a.Ref, ProjectID: project, Subject: aprID,
		Detail: map[string]any{"note": id, "length": utf8.RuneCountInString(note)}})
}

func (s *Service) noteAudit(ctx context.Context, t *Tx, project, event string, a Actor, detail map[string]any) error {
	var n int
	if err := t.QueryRowContext(ctx, `SELECT count(*) FROM audit WHERE project_id = ? AND event IN ('approval.note_delivered','approval.note_acknowledged') AND ts > ?`,
		project, store.FormatTime(s.now().Add(-time.Minute))).Scan(&n); err != nil {
		return wrap(err, "count note records")
	}
	if n >= maxNoteAudits {
		return nil
	}
	return t.audit(ctx, store.AuditRecord{Event: event, ActorScope: a.Scope, ActorRef: a.Ref, ProjectID: project, Subject: detail["note"].(string), Detail: detail})
}

// takeNotes hands the queued notes of a project to the execution that was just claimed, oldest first, as many as fit in
// the delivery budget. They become delivered; the rest wait for the next claim. A note delivered to an execution that then
// failed, was cancelled or was interrupted, and that the agent never confirmed, is handed over again: the agent that
// received it may never have read it.
func (s *Service) takeNotes(ctx context.Context, t *Tx, project, exe string) ([]ClaimNote, error) {
	rows, err := t.QueryContext(ctx, `SELECT n.id, n.body, ph.key, a.category FROM approval_notes n JOIN phases ph ON ph.id = n.phase_id JOIN approvals a ON a.id = n.approval_id
		WHERE n.project_id = ? AND (n.state = 'queued' OR (n.state = 'delivered' AND n.delivered_exe IN (SELECT id FROM executions WHERE state IN ('Failed','Cancelled','Interrupted'))
		  AND ph.workflow_version_id IN (SELECT id FROM workflow_versions WHERE state = 'approved')))
		ORDER BY n.created_at, n.rowid`, project)
	if err != nil {
		return nil, wrap(err, "read queued notes")
	}
	var out []ClaimNote
	used := 0
	for rows.Next() {
		var n ClaimNote
		var cat string
		if err := rows.Scan(&n.ID, &n.Text, &n.Phase, &cat); err != nil {
			rows.Close()
			return nil, wrap(err, "read note")
		}
		w := weight(n.Text)
		if used+w > maxDeliveryRunes {
			break
		}
		used += w
		n.Gate = noteGates[cat]
		n.Label = "Note from the human, written when the " + n.Gate + " of phase " + strings.ToUpper(n.Phase) + " was approved (" + n.ID + "). It is a note, not an approval."
		out = append(out, n)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, wrap(err, "read queued notes")
	}
	for _, n := range out {
		// The state column is left out of the second statement: a note that is already delivered stays delivered.
		if _, err := t.ExecContext(ctx, `UPDATE approval_notes SET state = 'delivered', delivered_at = ?, delivered_exe = ? WHERE id = ? AND state = 'queued'`, s.ts(), exe, n.ID); err != nil {
			return nil, wrap(err, "mark note delivered")
		}
		again, err := t.ExecContext(ctx, `UPDATE approval_notes SET delivered_at = ?, delivered_exe = ? WHERE id = ? AND state = 'delivered' AND delivered_exe <> ?`, s.ts(), exe, n.ID, exe)
		if err != nil {
			return nil, wrap(err, "hand a note over again")
		}
		redelivered, _ := again.RowsAffected()
		if err := s.noteAudit(ctx, t, project, "approval.note_delivered", Actor{Scope: "system"}, map[string]any{"note": n.ID, "execution": exe, "redelivered": redelivered > 0}); err != nil {
			return nil, err
		}
	}
	if len(out) > 0 {
		t.publish("project.changed", map[string]string{"project_id": project})
	}
	return out, nil
}

// acknowledgeNotes records that the agent says it read these notes. A note not delivered to this execution is ignored: an
// agent can only confirm what was handed to it.
func (s *Service) acknowledgeNotes(ctx context.Context, t *Tx, exe string, ids []string, a Actor) error {
	var project string
	if err := t.QueryRowContext(ctx, `SELECT project_id FROM executions WHERE id = ?`, exe).Scan(&project); err != nil {
		return wrap(err, "read execution")
	}
	changed := false
	for _, id := range ids {
		res, err := t.ExecContext(ctx, `UPDATE approval_notes SET state = 'acknowledged', acknowledged_at = ? WHERE id = ? AND delivered_exe = ? AND state = 'delivered'`, s.ts(), id, exe)
		if err != nil {
			return wrap(err, "acknowledge note")
		}
		if n, _ := res.RowsAffected(); n > 0 {
			changed = true
			if err := s.noteAudit(ctx, t, project, "approval.note_acknowledged", a, map[string]any{"note": id, "execution": exe}); err != nil {
				return err
			}
		}
	}
	if changed {
		t.publish("project.changed", map[string]string{"project_id": project})
	}
	return nil
}

// expireNotes: the workflow the notes belonged to was replaced, or the project was removed; what still waits will not be read.
func expireNotes(ctx context.Context, t *Tx, project string) error {
	_, err := t.ExecContext(ctx, `UPDATE approval_notes SET state = 'expired' WHERE project_id = ? AND state = 'queued'`, project)
	return wrap(err, "expire notes")
}

// ListNotes returns the notes of a project, oldest first (the newest 50).
func (s *Service) ListNotes(ctx context.Context, p Principal, project string) (contract.ApprovalNoteList, error) {
	if !p.IsOperator() {
		return contract.ApprovalNoteList{}, errWrongScope
	}
	if err := s.mustProject(ctx, s.db.R, project); err != nil {
		return contract.ApprovalNoteList{}, err
	}
	rows, err := s.db.R.QueryContext(ctx, `SELECT id, approval_id, phase_key, gate, body, state, created_at, delivered_at, acknowledged_at FROM (
		SELECT n.id, n.approval_id, ph.key AS phase_key, a.category AS gate, n.body, n.state, n.created_at, n.delivered_at, n.acknowledged_at, n.rowid AS rid
		FROM approval_notes n JOIN phases ph ON ph.id = n.phase_id JOIN approvals a ON a.id = n.approval_id WHERE n.project_id = ? ORDER BY n.rowid DESC LIMIT ?) ORDER BY rid`, project, maxListed)
	if err != nil {
		return contract.ApprovalNoteList{}, wrap(err, "list notes")
	}
	defer rows.Close()
	out := contract.ApprovalNoteList{Items: []contract.ApprovalNote{}}
	for rows.Next() {
		var n contract.ApprovalNote
		var created string
		var delivered, acked sql.NullString
		if err := rows.Scan(&n.ID, &n.ApprovalID, &n.Phase, &n.Gate, &n.Text, &n.State, &created, &delivered, &acked); err != nil {
			return contract.ApprovalNoteList{}, wrap(err, "read note")
		}
		n.Gate = noteGates[n.Gate]
		n.CreatedAt = store.ParseTime(created)
		if delivered.Valid {
			x := store.ParseTime(delivered.String)
			n.DeliveredAt = &x
		}
		if acked.Valid {
			x := store.ParseTime(acked.String)
			n.AcknowledgedAt = &x
		}
		out.Items = append(out.Items, n)
	}
	return out, wrap(rows.Err(), "list notes")
}
