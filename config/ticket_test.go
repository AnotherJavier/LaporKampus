package config

import (
	"os"
	"testing"
)

const ticketEnvKey = "AGENT_MAX_ACTIVE_TICKETS"

// setTicketEnv menerapkan env untuk satu kasus lalu memulihkannya, sehingga
// kasus tanpa override benar-benar melihat nilai bawaan.
func setTicketEnv(t *testing.T, value string, set bool) {
	t.Helper()
	prev, had := os.LookupEnv(ticketEnvKey)
	t.Cleanup(func() {
		if had {
			_ = os.Setenv(ticketEnvKey, prev)
		} else {
			_ = os.Unsetenv(ticketEnvKey)
		}
	})
	if set {
		if err := os.Setenv(ticketEnvKey, value); err != nil {
			t.Fatalf("os.Setenv(%q) gagal: %v", ticketEnvKey, err)
		}
	} else if err := os.Unsetenv(ticketEnvKey); err != nil {
		t.Fatalf("os.Unsetenv(%q) gagal: %v", ticketEnvKey, err)
	}
}

func TestLoadTicketConfig(t *testing.T) {
	cases := []struct {
		name    string
		value   string
		set     bool
		wantErr bool
		want    int
	}{
		{name: "tanpa env memakai default", set: false, want: 10},
		{name: "nilai valid dibaca", value: "25", set: true, want: 25},
		{name: "nilai nol ditolak", value: "0", set: true, wantErr: true},
		{name: "nilai negatif ditolak", value: "-3", set: true, wantErr: true},
		{name: "bukan angka memakai default", value: "sepuluh", set: true, want: 10},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setTicketEnv(t, tc.value, tc.set)

			cfg, err := LoadTicketConfig()
			if tc.wantErr {
				if err == nil {
					t.Fatal("LoadTicketConfig = nil error, ingin error")
				}
				if cfg != nil {
					t.Errorf("cfg = %+v, ingin nil saat error", *cfg)
				}
				return
			}
			if err != nil {
				t.Fatalf("LoadTicketConfig gagal: %v", err)
			}
			if cfg.AgentMaxActiveTickets != tc.want {
				t.Errorf("AgentMaxActiveTickets = %d, ingin %d", cfg.AgentMaxActiveTickets, tc.want)
			}
		})
	}
}
