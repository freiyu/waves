-- Migration 0006: sessions know their device and when they were last used; pairing links carry a device name.
--
-- Columns only: no state machine, no transition row and no trigger changes. `via` says which listener
-- the session was made on, so turning LAN access off can end exactly the sessions that came from it.
ALTER TABLE sessions ADD COLUMN ref TEXT;
ALTER TABLE sessions ADD COLUMN device TEXT NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN via TEXT NOT NULL DEFAULT 'loopback' CHECK (via IN ('loopback','lan'));
ALTER TABLE sessions ADD COLUMN last_seen_at TEXT;
UPDATE sessions SET ref = lower(hex(randomblob(8))) WHERE ref IS NULL;
CREATE UNIQUE INDEX sessions_ref ON sessions(ref);
ALTER TABLE login_links ADD COLUMN device TEXT NOT NULL DEFAULT '';
