package unlock

import (
	"testing"
)

func TestWipeBytes(t *testing.T) {
	b := []byte("secret-pin-1234")
	wipeBytes(b)
	for i, v := range b {
		if v != 0 {
			t.Fatalf("byte %d not wiped: %d", i, v)
		}
	}
}

func TestManagerDisabledAndEmptyCredentialGuards(t *testing.T) {
	m := NewManager(nil)
	if err := m.SaveCredential("   "); err == nil {
		t.Fatalf("expected empty credential to be rejected")
	}
	// Disabled manager should silently no-op TriggerAutoUnlock.
	m.SetEnabled(false)
	if err := m.TriggerAutoUnlock("test"); err != nil {
		t.Fatalf("disabled trigger should return nil, got %v", err)
	}
}
