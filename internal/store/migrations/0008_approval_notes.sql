-- Migration 0008: a note the human writes when approving a phase, kept for the agent that continues.
--
-- A note is text for the agent, never an approval: no gate, no state machine row. It is written in the same transaction as the
-- approval that carries it, one per approval. The text cannot change after it is stored and a row is never deleted. States only
-- move forward: queued -> delivered -> acknowledged, or queued -> expired (the workflow it belonged to was replaced).
CREATE TABLE approval_notes (
  id              TEXT PRIMARY KEY,
  approval_id     TEXT NOT NULL UNIQUE REFERENCES approvals(id),
  project_id      TEXT NOT NULL REFERENCES projects(id),
  phase_id        TEXT NOT NULL REFERENCES phases(id),
  body            TEXT NOT NULL CHECK (length(body) BETWEEN 1 AND 2000),
  state           TEXT NOT NULL DEFAULT 'queued' CHECK (state IN ('queued','delivered','acknowledged','expired')),
  created_at      TEXT NOT NULL,
  delivered_at    TEXT,
  delivered_exe   TEXT REFERENCES executions(id),
  acknowledged_at TEXT,
  CHECK (state NOT IN ('delivered','acknowledged') OR (delivered_at IS NOT NULL AND delivered_exe IS NOT NULL)),
  CHECK ((state = 'acknowledged') = (acknowledged_at IS NOT NULL))
);
CREATE INDEX approval_notes_open ON approval_notes(project_id, state, created_at);

CREATE TRIGGER approval_notes_fixed BEFORE UPDATE OF body, approval_id, project_id, phase_id, created_at ON approval_notes
  BEGIN SELECT RAISE(ABORT, 'a note cannot be changed'); END;
CREATE TRIGGER approval_notes_forward_only BEFORE UPDATE OF state ON approval_notes
  WHEN NOT (
       (OLD.state = 'queued'    AND NEW.state IN ('delivered','expired'))
    OR (OLD.state = 'delivered' AND NEW.state = 'acknowledged'))
  BEGIN SELECT RAISE(ABORT, 'a note state only moves forward'); END;
CREATE TRIGGER approval_notes_no_delete BEFORE DELETE ON approval_notes
  BEGIN SELECT RAISE(ABORT, 'notes are kept'); END;
