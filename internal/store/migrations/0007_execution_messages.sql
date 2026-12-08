-- Migration 0007: messages the human queues for a running task.
--
-- A message is text for the agent, never an approval: no gate, no state machine row, no link to an approval.
-- The text cannot change after it is stored and a row is never deleted. States only move forward:
-- queued -> delivered -> acknowledged, or queued -> expired (the execution stopped first).
CREATE TABLE execution_messages (
  id              TEXT PRIMARY KEY,
  execution_id    TEXT NOT NULL REFERENCES executions(id),
  seq             INTEGER NOT NULL,
  body            TEXT NOT NULL CHECK (length(body) BETWEEN 1 AND 2000),
  state           TEXT NOT NULL DEFAULT 'queued' CHECK (state IN ('queued','delivered','acknowledged','expired')),
  created_at      TEXT NOT NULL,
  created_by      TEXT NOT NULL,
  delivered_at    TEXT,
  delivered_via   TEXT CHECK (delivered_via IN ('post_tool','stop','mcp')),
  acknowledged_at TEXT,
  UNIQUE (execution_id, seq),
  CHECK (state NOT IN ('delivered','acknowledged') OR (delivered_at IS NOT NULL AND delivered_via IS NOT NULL)),
  CHECK ((state = 'acknowledged') = (acknowledged_at IS NOT NULL))
);
CREATE INDEX execution_messages_open ON execution_messages(execution_id, state);

CREATE TRIGGER execution_messages_body_fixed BEFORE UPDATE OF body, execution_id, seq, created_at, created_by ON execution_messages
  BEGIN SELECT RAISE(ABORT, 'a queued message cannot be changed'); END;
CREATE TRIGGER execution_messages_forward_only BEFORE UPDATE OF state ON execution_messages
  WHEN NOT (
       (OLD.state = 'queued'    AND NEW.state IN ('delivered','expired'))
    OR (OLD.state = 'delivered' AND NEW.state = 'acknowledged'))
  BEGIN SELECT RAISE(ABORT, 'a message state only moves forward'); END;
CREATE TRIGGER execution_messages_no_delete BEFORE DELETE ON execution_messages
  BEGIN SELECT RAISE(ABORT, 'messages are kept'); END;
