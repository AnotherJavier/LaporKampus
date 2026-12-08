-- 000006_user_token_version: pencabutan access token saat role/status berubah.
--
-- Access token membawa klaim `ver`; middleware membandingkannya dengan nilai
-- ini. Menaikkan token_version (role berubah, user dinonaktifkan, password
-- direset) membuat seluruh access token lama ditolak tanpa menunggu TTL.
-- Refresh token tetap dicabut lewat refresh_tokens.revoked_at.

ALTER TABLE users
    ADD COLUMN IF NOT EXISTS token_version INTEGER NOT NULL DEFAULT 0;
