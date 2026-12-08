package service

import (
	"slices"
	"testing"
)

func TestNotificationRecipientsHilangkanDuplikatAktorDanTidakValid(t *testing.T) {
	// Aktor 7; 0 dan -3 tidak valid; 7 adalah aktor; 5 muncul dua kali.
	got := notificationRecipients(7, []int{5, 0, 7, -3}, []int{5, 9, 3})
	want := []int{5, 9, 3}
	if !slices.Equal(got, want) {
		t.Fatalf("penerima = %v, ingin %v", got, want)
	}
}

func TestNotificationRecipientsUrutanKelompokDipertahankan(t *testing.T) {
	// Urutan mengikuti kelompok, bukan nilai id.
	got := notificationRecipients(1, []int{20, 30}, []int{10})
	want := []int{20, 30, 10}
	if !slices.Equal(got, want) {
		t.Fatalf("penerima = %v, ingin %v", got, want)
	}
}

func TestNotificationRecipientsMembatasiPadaMaxRecipients(t *testing.T) {
	ids := make([]int, maxRecipients+5)
	for i := range ids {
		ids[i] = i + 1
	}
	got := notificationRecipients(0, ids)
	if len(got) != maxRecipients {
		t.Fatalf("penerima = %d, ingin %d", len(got), maxRecipients)
	}
	if got[maxRecipients-1] != maxRecipients {
		t.Fatalf("penerima terakhir = %d, ingin %d", got[maxRecipients-1], maxRecipients)
	}
}

func TestNotificationRecipientsSemuaTerverifikasiKosong(t *testing.T) {
	if got := notificationRecipients(4, []int{4, 0}); len(got) != 0 {
		t.Fatalf("penerima = %v, ingin kosong", got)
	}
	if got := notificationRecipients(4); len(got) != 0 {
		t.Fatalf("tanpa kelompok = %v, ingin kosong", got)
	}
}
