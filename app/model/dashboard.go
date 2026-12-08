package model

import "time"

// DashboardRange adalah rentang laporan yang sudah dinormalisasi service.
// Batas disimpan UTC; Timezone hanya dipakai untuk memotong hari kalender.
type DashboardRange struct {
	From     time.Time `json:"from"`
	To       time.Time `json:"to"`
	Timezone string    `json:"timezone"`
}

// DashboardFilter membatasi laporan. From/To wajib sudah diisi service;
// Priority dan CategoryID opsional.
type DashboardFilter struct {
	From       time.Time
	To         time.Time
	Priority   *TicketPriority
	CategoryID *int
}

// TicketStatusCounts adalah ringkasan jumlah tiket. Overdue menghitung tiket
// aktif (belum RESOLVED/CLOSED) dengan due_at sebelum waktu laporan.
type TicketStatusCounts struct {
	Total       int `json:"total"`
	Open        int `json:"open"`
	Assigned    int `json:"assigned"`
	InProgress  int `json:"in_progress"`
	WaitingUser int `json:"waiting_user"`
	Resolved    int `json:"resolved"`
	Closed      int `json:"closed"`
	Overdue     int `json:"overdue"`
}

// SLAStats memakai denominator tiket yang sudah selesai pada rentang laporan.
// CompliancePct = OnTime / Resolved * 100, dibulatkan dua desimal.
type SLAStats struct {
	Resolved      int     `json:"resolved"`
	OnTime        int     `json:"on_time"`
	Breached      int     `json:"breached"`
	CompliancePct float64 `json:"compliance_pct"`
}

// CSATStats adalah agregat review pada rentang laporan.
type CSATStats struct {
	Reviews int     `json:"reviews"`
	Average float64 `json:"average"`
}

// DashboardSummary adalah isi `data` untuk GET /dashboard/summary.
type DashboardSummary struct {
	Range   DashboardRange     `json:"range"`
	Tickets TicketStatusCounts `json:"tickets"`
	SLA     SLAStats           `json:"sla"`
	CSAT    CSATStats          `json:"csat"`
}

// AgentPerformance adalah satu baris laporan GET /dashboard/agents.
// AvgResolutionHours dihitung dari created_at sampai resolved_at.
type AgentPerformance struct {
	AgentID            int     `json:"agent_id"`
	Username           string  `json:"username"`
	Assigned           int     `json:"assigned"`
	Resolved           int     `json:"resolved"`
	OnTime             int     `json:"on_time"`
	Breached           int     `json:"breached"`
	CompliancePct      float64 `json:"compliance_pct"`
	AvgResolutionHours float64 `json:"avg_resolution_hours"`
}
