package service

import "testing"

func TestNewTicketService(t *testing.T) {
	svc := NewTicketService(nil, nil, nil, nil, nil, 10)
	if svc == nil {
		t.Fatal("NewTicketService mengembalikan nil")
	}
	if svc.agentMaxActive != 10 {
		t.Fatalf("agentMaxActive = %d, ingin 10", svc.agentMaxActive)
	}
	if svc.now == nil {
		t.Fatal("now harus terisi time.Now agar SLA dapat diuji")
	}
}
