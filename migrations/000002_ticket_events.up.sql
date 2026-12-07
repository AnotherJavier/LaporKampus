-- Riwayat perubahan status tiket (FR-14). from_status NULL = event pembuatan.
CREATE TABLE IF NOT EXISTS ticket_events (
    id          BIGSERIAL    PRIMARY KEY,
    ticket_id   INTEGER      NOT NULL REFERENCES tickets (id) ON DELETE CASCADE,
    actor_id    INTEGER      NOT NULL REFERENCES users (id),
    from_status VARCHAR(20)  CHECK (from_status IN ('OPEN', 'ASSIGNED', 'IN_PROGRESS',
                                                    'WAITING_USER', 'RESOLVED', 'CLOSED')),
    to_status   VARCHAR(20)  NOT NULL
                             CHECK (to_status IN ('OPEN', 'ASSIGNED', 'IN_PROGRESS',
                                                  'WAITING_USER', 'RESOLVED', 'CLOSED')),
    created_at  TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS ticket_events_ticket_created_idx
    ON ticket_events (ticket_id, created_at);

-- Kode tiket berurutan: TKT-00000001, TKT-00000002, ...
CREATE SEQUENCE IF NOT EXISTS ticket_code_seq;

ALTER TABLE tickets
    ALTER COLUMN code
    SET DEFAULT ('TKT-' || lpad(nextval('ticket_code_seq')::text, 8, '0'));

-- Kuota agen hanya menghitung tiket yang masih aktif.
CREATE INDEX IF NOT EXISTS tickets_active_assignee_idx
    ON tickets (assignee_id)
    WHERE status NOT IN ('RESOLVED', 'CLOSED');
