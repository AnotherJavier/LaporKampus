-- 000005_dashboard_indexes: index agregasi laporan SLA.
--
-- Kepatuhan memakai resolved_at sebagai batas rentang dan pembanding due_at.
-- Overdue memakai tiket aktif dengan due_at lampau. Ketiga query ini yang
-- menentukan bentuk index; jangan menambah index tanpa query yang terukur.

CREATE INDEX IF NOT EXISTS tickets_resolved_at_idx
    ON tickets (resolved_at) WHERE resolved_at IS NOT NULL;

CREATE INDEX IF NOT EXISTS tickets_active_due_idx
    ON tickets (due_at) WHERE status NOT IN ('RESOLVED', 'CLOSED');

CREATE INDEX IF NOT EXISTS tickets_assignee_resolved_idx
    ON tickets (assignee_id, resolved_at) WHERE resolved_at IS NOT NULL;
