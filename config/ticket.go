package config

import "fmt"

// TicketConfig memuat parameter domain tiket (kuota beban kerja agen).
type TicketConfig struct {
	AgentMaxActiveTickets int
}

// LoadTicketConfig membaca AGENT_MAX_ACTIVE_TICKETS dari lingkungan.
// Nilai default 10; wajib > 0, bila tidak konfigurasi dianggap tidak valid.
// Pemanggil diharapkan sudah memanggil LoadEnv lebih dulu.
func LoadTicketConfig() (*TicketConfig, error) {
	cfg := &TicketConfig{
		AgentMaxActiveTickets: GetEnvInt("AGENT_MAX_ACTIVE_TICKETS", 10),
	}
	if cfg.AgentMaxActiveTickets <= 0 {
		return nil, fmt.Errorf("AGENT_MAX_ACTIVE_TICKETS harus positif, yang diberikan %d", cfg.AgentMaxActiveTickets)
	}
	return cfg, nil
}
