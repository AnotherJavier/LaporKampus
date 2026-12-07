DROP INDEX IF EXISTS tickets_active_assignee_idx;

ALTER TABLE tickets
    ALTER COLUMN code DROP DEFAULT;

DROP SEQUENCE IF EXISTS ticket_code_seq;

DROP TABLE IF EXISTS ticket_events;
