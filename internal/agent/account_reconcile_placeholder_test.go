package agent

import (
	"log/slog"
	"testing"

	"github.com/onllm-dev/onwatch/v2/internal/store"
)

// The empty "default" account goes away once a named login exists, and stays
// while it is the only account.
func TestReconcileRetiresEmptyDefaultNextToNamedLogin(t *testing.T) {
	t.Parallel()
	s, err := store.New(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.EnsureDefaultProviderAccount("antigravity"); err != nil {
		t.Fatal(err)
	}
	names := func() []string {
		t.Helper()
		accounts, err := s.QueryActiveProviderAccounts("antigravity")
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, account := range accounts {
			out = append(out, account.Name)
		}
		return out
	}

	reconcileAccountRemovals(s, "antigravity", map[string]bool{}, map[string]*accountSession{}, slog.Default())
	if got := names(); len(got) != 1 {
		t.Fatalf("accounts without any login = %v, want the default kept", got)
	}
	if _, err := s.CreateOrRestoreProviderAccount("antigravity", "work"); err != nil {
		t.Fatal(err)
	}
	reconcileAccountRemovals(s, "antigravity", map[string]bool{"work": true}, map[string]*accountSession{}, slog.Default())
	if got := names(); len(got) != 1 || got[0] != "work" {
		t.Fatalf("accounts = %v, want only work", got)
	}
}
