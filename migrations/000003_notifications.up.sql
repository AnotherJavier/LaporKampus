-- 000003_notifications: notifikasi in-app + index relay outbox.
--
-- notifications.outbox_id sengaja TIDAK diberi FOREIGN KEY ke ticket_outbox:
-- baris outbox lama boleh dibersihkan, sedangkan riwayat notifikasi user
-- harus tetap ada. Idempotency key adalah (outbox_id, user_id) karena satu
-- event dapat menghasilkan notifikasi untuk beberapa penerima.

CREATE TABLE IF NOT EXISTS notifications (
    id         BIGSERIAL    PRIMARY KEY,
    outbox_id  BIGINT       NOT NULL,
    user_id    INTEGER      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    ticket_id  INTEGER      REFERENCES tickets (id) ON DELETE CASCADE,
    type       VARCHAR(40)  NOT NULL,
    title      VARCHAR(200) NOT NULL,
    body       TEXT         NOT NULL,
    read_at    TIMESTAMPTZ,
    created_at TIMESTAMPTZ  NOT NULL DEFAULT NOW(),

    CONSTRAINT notifications_outbox_user_unique UNIQUE (outbox_id, user_id)
);

CREATE INDEX IF NOT EXISTS notifications_user_created_idx
    ON notifications (user_id, created_at DESC, id DESC);

-- Partial index membuat hitung unread tetap murah saat riwayat membesar.
CREATE INDEX IF NOT EXISTS notifications_user_unread_idx
    ON notifications (user_id) WHERE read_at IS NULL;

-- Relay mengambil baris siap kirim dengan FOR UPDATE SKIP LOCKED.
CREATE INDEX IF NOT EXISTS ticket_outbox_relay_idx
    ON ticket_outbox (available_at, id) WHERE processed_at IS NULL;
