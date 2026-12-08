-- 000004_ticket_escalations: jejak eskalasi manual dan otomatis.
--
-- escalated_by NULL berarti sistem (pemantau SLA). assignee_id adalah
-- supervisor tujuan eskalasi pada saat baris dibuat; ON DELETE SET NULL
-- menjaga audit tetap ada bila akun dihapus.

CREATE TABLE IF NOT EXISTS ticket_escalations (
    id            BIGSERIAL   PRIMARY KEY,
    ticket_id     INTEGER     NOT NULL REFERENCES tickets (id) ON DELETE CASCADE,
    escalated_by  INTEGER     REFERENCES users (id) ON DELETE SET NULL,
    reason        VARCHAR(1000) NOT NULL,
    from_priority VARCHAR(10) NOT NULL
                  CHECK (from_priority IN ('LOW', 'NORMAL', 'HIGH', 'URGENT')),
    to_priority   VARCHAR(10) NOT NULL
                  CHECK (to_priority IN ('LOW', 'NORMAL', 'HIGH', 'URGENT')),
    assignee_id   INTEGER     REFERENCES users (id) ON DELETE SET NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS ticket_escalations_ticket_created_idx
    ON ticket_escalations (ticket_id, created_at DESC);
