package store

import (
	"testing"
	"time"

	"github.com/onllm-dev/onwatch/v2/internal/api"
)

func accountForTest(t *testing.T, s *Store, id int64) ProviderAccount {
	t.Helper()
	account, err := s.GetProviderAccountByID(id)
	if err != nil || account == nil {
		t.Fatalf("account %d = %v, %v", id, account, err)
	}
	return *account
}

// Discovery runs every minute and cannot verify a login, so it must neither undo
// the "ok" a successful poll recorded nor touch the user's alias.
func TestCredentialHealthKeepsAliasAndConfirmedPoll(t *testing.T) {
	t.Parallel()
	s, err := New(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	account, err := s.CreateOrRestoreProviderAccount("antigravity", "work")
	if err != nil {
		t.Fatal(err)
	}
	set := func(state, path string) {
		t.Helper()
		if err := s.SetProviderAccountCredentialHealth(account.ID, state, path); err != nil {
			t.Fatal(err)
		}
	}
	want := func(state, path string) {
		t.Helper()
		got := accountForTest(t, s, account.ID)
		gotState, gotPath := ProviderAccountCredentialHealth(got)
		if gotState != state || gotPath != path || ProviderAccountAlias(got) != "Acme" {
			t.Fatalf("state=%q path=%q alias=%q, want %q %q Acme", gotState, gotPath, ProviderAccountAlias(got), state, path)
		}
	}

	// Metadata that is not JSON must not block the update.
	if err := s.UpdateProviderAccountMetadata(account.ID, "not json"); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateProviderAccountAlias("antigravity", account.ID, "Acme"); err != nil {
		t.Fatal(err)
	}
	set(AccountCredentialsUnverified, "/auth/work")
	want(AccountCredentialsUnverified, "/auth/work")
	set(AccountCredentialsOK, "")
	want(AccountCredentialsOK, "")
	set(AccountCredentialsUnverified, "/auth/work")
	want(AccountCredentialsOK, "")
	set(AccountCredentialsMissing, "/auth/work")
	want(AccountCredentialsMissing, "/auth/work")

	if err := s.SetProviderAccountCredentialHealth(9999, AccountCredentialsOK, ""); err == nil {
		t.Fatal("an unknown account must be an error")
	}
}

// A fresh install must not start with an Antigravity account nobody logged in to.
func TestFreshDatabaseHasNoAntigravityPlaceholder(t *testing.T) {
	t.Parallel()
	s, err := New(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	accounts, err := s.QueryProviderAccounts("antigravity")
	if err != nil {
		t.Fatal(err)
	}
	if len(accounts) != 0 {
		t.Fatalf("fresh accounts = %+v, want none", accounts)
	}
}

// Rows from before accounts existed still move to the default account.
func TestBackfillAssignsLegacyAntigravityRows(t *testing.T) {
	t.Parallel()
	s, err := New(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.db.Exec(`INSERT INTO antigravity_snapshots (captured_at, model_count, account_id) VALUES (?, 0, 0)`,
		time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	if err := s.migrateForkOverlaySchema(); err != nil {
		t.Fatal(err)
	}
	id, err := s.LookupDefaultProviderAccountID("antigravity")
	if err != nil || id == 0 {
		t.Fatalf("default account = %d, %v", id, err)
	}
	latest, err := s.QueryLatestAntigravity(id)
	if err != nil || latest == nil {
		t.Fatalf("legacy row not assigned: %v, %v", latest, err)
	}
}

func TestRetireEmptyAntigravityPlaceholderKeepsHistory(t *testing.T) {
	t.Parallel()
	for _, withData := range []bool{false, true} {
		s, err := New(":memory:")
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		def, err := s.EnsureDefaultProviderAccount("antigravity")
		if err != nil {
			t.Fatal(err)
		}
		if withData {
			if _, err := s.InsertAntigravitySnapshot(&api.AntigravitySnapshot{AccountID: def.ID, CapturedAt: time.Now().UTC()}); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.RetireEmptyAntigravityPlaceholder(def.ID); err != nil {
			t.Fatal(err)
		}
		if retired := accountForTest(t, s, def.ID).DeletedAt != nil; retired == withData {
			t.Fatalf("withData=%v: retired=%v", withData, retired)
		}
	}
}
