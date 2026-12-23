package web

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/onllm-dev/onwatch/v2/internal/api"
	"github.com/onllm-dev/onwatch/v2/internal/config"
	"github.com/onllm-dev/onwatch/v2/internal/store"
	"github.com/onllm-dev/onwatch/v2/internal/tracker"
)

// Every Antigravity panel must describe the selected account. The default
// account is idle and "work" burns quota, so a mix-up shows up as a zero rate.
func TestAntigravityPanelsFollowTheSelectedAccount(t *testing.T) {
	t.Parallel()
	s, err := store.New(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	idle, err := s.EnsureDefaultProviderAccount("antigravity")
	if err != nil {
		t.Fatal(err)
	}
	work, err := s.CreateOrRestoreProviderAccount("antigravity", "work")
	if err != nil {
		t.Fatal(err)
	}
	const model = "claude-4-5-sonnet"
	now := time.Now().UTC()
	reset := now.Add(3 * time.Hour)
	for _, account := range []struct {
		id               int64
		remaining, delta float64
	}{{idle.ID, 1, 0}, {work.ID, 0.4, 0.6}} {
		if _, err := s.InsertAntigravitySnapshot(&api.AntigravitySnapshot{
			AccountID: account.id, CapturedAt: now, Source: api.AntigravitySourceIDE,
			Models: []api.AntigravityModelQuota{{
				ModelID: model, Label: "Claude Sonnet", RemainingFraction: account.remaining,
				RemainingPercent: account.remaining * 100, ResetTime: &reset, TimeUntilReset: 3 * time.Hour,
			}},
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.CreateAntigravityCycle(model, now.Add(-2*time.Hour), &reset, account.id); err != nil {
			t.Fatal(err)
		}
		if err := s.UpdateAntigravityCycle(model, account.delta, account.delta, account.id); err != nil {
			t.Fatal(err)
		}
	}
	h := NewHandler(s, nil, slog.Default(), nil, createTestConfigWithAntigravity())
	h.SetAntigravityTracker(tracker.NewAntigravityTracker(s, slog.Default()))

	get := func(serve http.HandlerFunc, path string, status int) string {
		t.Helper()
		rr := httptest.NewRecorder()
		serve(rr, httptest.NewRequest(http.MethodGet, path, nil))
		if rr.Code != status {
			t.Fatalf("GET %s = %d, want %d: %s", path, rr.Code, status, rr.Body.String())
		}
		return rr.Body.String()
	}
	for _, tc := range []struct {
		name  string
		id    int64
		burns bool
	}{{"default", idle.ID, false}, {"work", work.ID, true}} {
		query := "?provider=antigravity&account=" + itoa(tc.id)

		insights := get(h.Insights, "/api/insights"+query, http.StatusOK)
		if got := strings.Contains(insights, "Current Burn"); got != tc.burns {
			t.Errorf("%s insights burn = %v, want %v: %s", tc.name, got, tc.burns, insights)
		}

		var summary map[string]map[string]interface{}
		if err := json.Unmarshal([]byte(get(h.Summary, "/api/summary"+query, http.StatusOK)), &summary); err != nil {
			t.Fatal(err)
		}
		if rate := summary["antigravity_claude_gpt"]["currentRate"].(float64); (rate > 0) != tc.burns {
			t.Errorf("%s summary rate = %v, burning = %v", tc.name, rate, tc.burns)
		}

		for _, raw := range currentResponse(t, h, "/api/current"+query)["quotas"].([]interface{}) {
			quota := raw.(map[string]interface{})
			if quota["modelId"] != "antigravity_claude_gpt" {
				continue
			}
			if rate := quota["currentRate"].(float64); (rate > 0) != tc.burns {
				t.Errorf("%s current rate = %v, burning = %v", tc.name, rate, tc.burns)
			}
		}
	}
	get(h.Insights, "/api/insights?provider=antigravity&account=99999", http.StatusBadRequest)
}

// A hidden account must be dropped before its payload is built.
func TestHiddenAccountIsNeverBuilt(t *testing.T) {
	t.Parallel()
	s, err := store.New(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	shown, err := s.CreateOrRestoreProviderAccount("antigravity", "work")
	if err != nil {
		t.Fatal(err)
	}
	hidden, err := s.CreateOrRestoreProviderAccount("antigravity", "personal")
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(s, nil, slog.Default(), nil, createTestConfigWithAntigravity())
	var built []int64
	response := map[string]interface{}{}
	h.attachAntigravityCurrent(response,
		map[string]interface{}{"antigravity:" + itoa(hidden.ID): map[string]interface{}{"polling": false}},
		func(id int64) map[string]interface{} { built = append(built, id); return map[string]interface{}{} })
	if len(built) != 1 || built[0] != shown.ID {
		t.Fatalf("built accounts = %v, want only %d", built, shown.ID)
	}
	if _, ok := response["antigravity"]; !ok {
		t.Fatalf("visible account missing: %v", response)
	}
}

// Home reads freshness from snapshotAt only, so a provider without it is shown
// as failing however recently it polled.
func TestAlibabaAndZenmuxExposeSnapshotAt(t *testing.T) {
	t.Parallel()
	s, err := store.New(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	h := NewHandler(s, nil, slog.Default(), nil, &config.Config{PollInterval: time.Minute})
	accountID := h.defaultAlibabaAccountID()
	builders := map[string]func() map[string]interface{}{
		"alibaba": func() map[string]interface{} { return h.buildAlibabaCurrent(accountID) },
		"zenmux":  func() map[string]interface{} { return h.buildZenmuxCurrent(t.Context()) },
	}
	for name, build := range builders {
		if got, ok := build()["snapshotAt"]; ok {
			t.Errorf("%s snapshotAt = %v before any poll, want absent", name, got)
		}
	}
	captured := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	if _, err := s.InsertAlibabaSnapshot(&api.AlibabaSnapshot{CapturedAt: captured}, accountID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.InsertZenmuxSnapshot(&api.ZenmuxSnapshot{CapturedAt: captured}); err != nil {
		t.Fatal(err)
	}
	for name, build := range builders {
		if got := build()["snapshotAt"]; got != captured.Format(time.RFC3339) {
			t.Errorf("%s snapshotAt = %v, want %s", name, got, captured.Format(time.RFC3339))
		}
	}
}

func TestAPIIntegrationsCurrentCountsView(t *testing.T) {
	t.Parallel()
	s, err := store.New(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, line := range []string{
		`{"ts":"2026-04-03T12:00:00Z","integration":"notes","provider":"anthropic","model":"a","prompt_tokens":10,"completion_tokens":5}`,
		`{"ts":"2026-04-03T12:02:00Z","integration":"notes","provider":"mistral","model":"b","prompt_tokens":4,"completion_tokens":1}`,
		`{"ts":"2026-04-03T12:05:00Z","integration":"report","provider":"openai","model":"c","prompt_tokens":3,"completion_tokens":2}`,
	} {
		insertAPIIntegrationEventForTest(t, s, line, "/tmp/api-integrations/events.jsonl")
	}
	h := NewHandler(s, nil, slog.Default(), nil, &config.Config{})
	rr := httptest.NewRecorder()
	h.APIIntegrationsCurrent(rr, httptest.NewRequest(http.MethodGet, "/api/api-integrations/current?view=counts", nil))
	want := `{"notes":{"integration":"notes","requestCount":2},"report":{"integration":"report","requestCount":1}}`
	if rr.Code != http.StatusOK || strings.TrimSpace(rr.Body.String()) != want {
		t.Fatalf("counts = %d %s, want %s", rr.Code, rr.Body.String(), want)
	}
}
