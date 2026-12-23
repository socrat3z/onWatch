package store

import (
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/onllm-dev/onwatch/v2/internal/api"
)

// AntigravityResetCycle represents an Antigravity quota reset cycle.
type AntigravityResetCycle struct {
	ID         int64
	AccountID  int64
	ModelID    string
	CycleStart time.Time
	CycleEnd   *time.Time
	ResetTime  *time.Time
	PeakUsage  float64
	TotalDelta float64
}

// AntigravityUsagePoint is a lightweight time+remaining pair for rate/series computation.
type AntigravityUsagePoint struct {
	CapturedAt        time.Time
	RemainingFraction float64
}

// InsertAntigravitySnapshot inserts an Antigravity snapshot with its model quotas.
func (s *Store) InsertAntigravitySnapshot(snapshot *api.AntigravitySnapshot) (int64, error) {
	if snapshot.AccountID == 0 {
		accountID, err := s.defaultProviderAccountID("antigravity")
		if err != nil {
			return 0, err
		}
		snapshot.AccountID = accountID
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback()

	source := snapshot.Source
	if source == "" {
		source = "unknown"
	}
	result, err := tx.Exec(
		`INSERT INTO antigravity_snapshots (account_id, captured_at, email, plan_name, prompt_credits, monthly_credits, raw_json, model_count, source)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		snapshot.AccountID,
		snapshot.CapturedAt.UTC().Format(time.RFC3339Nano),
		snapshot.Email,
		snapshot.PlanName,
		snapshot.PromptCredits,
		snapshot.MonthlyCredits,
		snapshot.RawJSON,
		len(snapshot.Models),
		source,
	)
	if err != nil {
		return 0, fmt.Errorf("failed to insert antigravity snapshot: %w", err)
	}

	snapshotID, err := result.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("failed to get snapshot ID: %w", err)
	}

	for _, m := range snapshot.Models {
		var resetTimeVal interface{}
		if m.ResetTime != nil {
			resetTimeVal = m.ResetTime.UTC().Format(time.RFC3339Nano)
		}

		exhausted := 0
		if m.IsExhausted {
			exhausted = 1
		}

		_, err := tx.Exec(
			`INSERT INTO antigravity_model_values (snapshot_id, model_id, label, remaining_fraction, remaining_percent, is_exhausted, reset_time)
			VALUES (?, ?, ?, ?, ?, ?, ?)`,
			snapshotID, m.ModelID, m.Label, m.RemainingFraction, m.RemainingPercent, exhausted, resetTimeVal,
		)
		if err != nil {
			return 0, fmt.Errorf("failed to insert antigravity model value %s: %w", m.ModelID, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("failed to commit: %w", err)
	}

	return snapshotID, nil
}

// QueryLatestAntigravity returns the most recent Antigravity snapshot with models.
func (s *Store) QueryLatestAntigravity(accountIDs ...int64) (*api.AntigravitySnapshot, error) {
	var snapshot api.AntigravitySnapshot
	var capturedAt string
	var email, planName, source sql.NullString
	var promptCredits sql.NullFloat64
	var monthlyCredits sql.NullInt64

	accountID, err := s.scopedProviderAccountID("antigravity", accountIDs)
	if err != nil {
		return nil, err
	}
	err = s.db.QueryRow(
		`SELECT id, account_id, captured_at, email, plan_name, prompt_credits, monthly_credits, model_count, source FROM antigravity_snapshots WHERE account_id = ? ORDER BY captured_at DESC LIMIT 1`,
		accountID,
	).Scan(&snapshot.ID, &snapshot.AccountID, &capturedAt, &email, &planName, &promptCredits, &monthlyCredits, new(int), &source)

	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to query latest antigravity: %w", err)
	}

	snapshot.CapturedAt, _ = time.Parse(time.RFC3339Nano, capturedAt)
	snapshot.CapturedAt = snapshot.CapturedAt.UTC()
	if source.Valid {
		snapshot.Source = source.String
	}
	if email.Valid {
		snapshot.Email = email.String
	}
	if planName.Valid {
		snapshot.PlanName = planName.String
	}
	if promptCredits.Valid {
		snapshot.PromptCredits = promptCredits.Float64
	}
	if monthlyCredits.Valid {
		snapshot.MonthlyCredits = int(monthlyCredits.Int64)
	}

	// Load model values
	rows, err := s.db.Query(
		`SELECT model_id, label, remaining_fraction, remaining_percent, is_exhausted, reset_time
		FROM antigravity_model_values WHERE snapshot_id = ? ORDER BY model_id`,
		snapshot.ID,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to query antigravity model values: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var m api.AntigravityModelQuota
		var exhausted int
		var resetTime sql.NullString
		if err := rows.Scan(&m.ModelID, &m.Label, &m.RemainingFraction, &m.RemainingPercent, &exhausted, &resetTime); err != nil {
			return nil, fmt.Errorf("failed to scan antigravity model value: %w", err)
		}
		m.IsExhausted = exhausted == 1
		if resetTime.Valid && resetTime.String != "" {
			t, _ := time.Parse(time.RFC3339Nano, resetTime.String)
			t = t.UTC()
			m.ResetTime = &t
			m.TimeUntilReset = time.Until(t)
			if m.TimeUntilReset < 0 {
				m.TimeUntilReset = 0
			}
		}
		snapshot.Models = append(snapshot.Models, m)
	}

	return &snapshot, rows.Err()
}

// QueryAntigravityRange returns the provider default account's Antigravity
// snapshots within a time range. It resolves an account rather than accepting
// the absence of one, so no exported query can run without an account
// predicate. Callers that mean a specific account use
// QueryAntigravityRangeForAccount.
func (s *Store) QueryAntigravityRange(start, end time.Time, limit ...int) ([]*api.AntigravitySnapshot, error) {
	accountID, err := s.defaultProviderAccountID("antigravity")
	if err != nil {
		return nil, err
	}
	return s.queryAntigravityRange(accountID, start, end, limit...)
}

// queryAntigravityRange applies the account filter inside the LIMIT so a limited
// range spends its budget on one account instead of sharing it across all of them.
func (s *Store) queryAntigravityRange(accountID int64, start, end time.Time, limit ...int) ([]*api.AntigravitySnapshot, error) {
	const cols = `id, account_id, captured_at, email, plan_name, prompt_credits, monthly_credits, model_count`
	where := `WHERE captured_at BETWEEN ? AND ?`
	args := []interface{}{start.Format(time.RFC3339Nano), end.Format(time.RFC3339Nano)}
	if accountID > 0 {
		where += ` AND account_id = ?`
		args = append(args, accountID)
	}
	// Order by ASC for chronological chart display (oldest to newest, left to right)
	query := `SELECT ` + cols + ` FROM antigravity_snapshots ` + where + ` ORDER BY captured_at ASC`
	if len(limit) > 0 && limit[0] > 0 {
		query = `SELECT ` + cols + `
			FROM (
				SELECT ` + cols + `
				FROM antigravity_snapshots ` + where + `
				ORDER BY captured_at DESC
				LIMIT ?
			) recent
			ORDER BY captured_at ASC`
		args = append(args, limit[0])
	}

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query antigravity range: %w", err)
	}
	snapshots, err := scanAntigravitySnapshotRows(rows)
	if err != nil {
		return nil, err
	}
	if err := s.attachAntigravityModels(snapshots); err != nil {
		return nil, err
	}
	return snapshots, nil
}

// QueryAntigravityRangeSampled returns at most about 200 snapshots spread evenly
// across the range (first and last always kept), with their model values. Chart
// callers downsample anyway; sampling in SQL avoids loading every poll of a
// 30-day range and its per-model rows into memory.
func (s *Store) QueryAntigravityRangeSampled(start, end time.Time, accountIDs ...int64) ([]*api.AntigravitySnapshot, error) {
	accountID, err := s.scopedProviderAccountID("antigravity", accountIDs)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query(
		windowChartQueryWhere("antigravity_snapshots", "id, account_id, captured_at, email, plan_name, prompt_credits, monthly_credits, model_count", "account_id = ?"),
		start.Format(time.RFC3339Nano), end.Format(time.RFC3339Nano), accountID,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to query sampled antigravity range: %w", err)
	}
	snapshots, err := scanAntigravitySnapshotRows(rows)
	if err != nil {
		return nil, err
	}
	if err := s.attachAntigravityModels(snapshots); err != nil {
		return nil, err
	}
	return snapshots, nil
}

// QueryAntigravityRangeStats returns the poll count and the first and last
// capture times in a range without loading any snapshot rows.
func (s *Store) QueryAntigravityRangeStats(start, end time.Time, accountIDs ...int64) (count int, first, last time.Time, err error) {
	accountID, err := s.scopedProviderAccountID("antigravity", accountIDs)
	if err != nil {
		return 0, time.Time{}, time.Time{}, err
	}
	var firstRaw, lastRaw sql.NullString
	err = s.db.QueryRow(
		`SELECT COUNT(*), MIN(captured_at), MAX(captured_at) FROM antigravity_snapshots WHERE captured_at BETWEEN ? AND ? AND account_id = ?`,
		start.Format(time.RFC3339Nano), end.Format(time.RFC3339Nano), accountID,
	).Scan(&count, &firstRaw, &lastRaw)
	if err != nil {
		return 0, time.Time{}, time.Time{}, fmt.Errorf("failed to query antigravity range stats: %w", err)
	}
	if firstRaw.Valid {
		first, _ = time.Parse(time.RFC3339Nano, firstRaw.String)
	}
	if lastRaw.Valid {
		last, _ = time.Parse(time.RFC3339Nano, lastRaw.String)
	}
	return count, first, last, nil
}

func scanAntigravitySnapshotRows(rows *sql.Rows) ([]*api.AntigravitySnapshot, error) {
	defer rows.Close()
	var snapshots []*api.AntigravitySnapshot
	for rows.Next() {
		var snap api.AntigravitySnapshot
		var capturedAt string
		var email, planName sql.NullString
		var promptCredits sql.NullFloat64
		var monthlyCredits sql.NullInt64

		if err := rows.Scan(&snap.ID, &snap.AccountID, &capturedAt, &email, &planName, &promptCredits, &monthlyCredits, new(int)); err != nil {
			return nil, fmt.Errorf("failed to scan antigravity snapshot: %w", err)
		}
		snap.CapturedAt, _ = time.Parse(time.RFC3339Nano, capturedAt)
		if email.Valid {
			snap.Email = email.String
		}
		if planName.Valid {
			snap.PlanName = planName.String
		}
		if promptCredits.Valid {
			snap.PromptCredits = promptCredits.Float64
		}
		if monthlyCredits.Valid {
			snap.MonthlyCredits = int(monthlyCredits.Int64)
		}
		snapshots = append(snapshots, &snap)
	}
	return snapshots, rows.Err()
}

// antigravityModelBatch bounds the IN list per query, well under SQLite's
// variable limit.
const antigravityModelBatch = 400

// attachAntigravityModels loads model values for the snapshots in batches of
// IN-list queries instead of one query per snapshot.
func (s *Store) attachAntigravityModels(snapshots []*api.AntigravitySnapshot) error {
	byID := make(map[int64]*api.AntigravitySnapshot, len(snapshots))
	for _, snap := range snapshots {
		byID[snap.ID] = snap
	}
	for offset := 0; offset < len(snapshots); offset += antigravityModelBatch {
		batch := snapshots[offset:min(offset+antigravityModelBatch, len(snapshots))]
		args := make([]interface{}, len(batch))
		for i, snap := range batch {
			args[i] = snap.ID
		}
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(batch)), ",")
		mRows, err := s.db.Query(
			`SELECT snapshot_id, model_id, label, remaining_fraction, remaining_percent, is_exhausted, reset_time
			FROM antigravity_model_values WHERE snapshot_id IN (`+placeholders+`) ORDER BY snapshot_id, model_id`,
			args...,
		)
		if err != nil {
			return fmt.Errorf("failed to query antigravity model values: %w", err)
		}
		for mRows.Next() {
			var snapshotID int64
			var m api.AntigravityModelQuota
			var exhausted int
			var resetTime sql.NullString
			if err := mRows.Scan(&snapshotID, &m.ModelID, &m.Label, &m.RemainingFraction, &m.RemainingPercent, &exhausted, &resetTime); err != nil {
				mRows.Close()
				return fmt.Errorf("failed to scan antigravity model value: %w", err)
			}
			m.IsExhausted = exhausted == 1
			if resetTime.Valid && resetTime.String != "" {
				t, _ := time.Parse(time.RFC3339Nano, resetTime.String)
				t = t.UTC()
			m.ResetTime = &t
			}
			if snap := byID[snapshotID]; snap != nil {
				snap.Models = append(snap.Models, m)
			}
		}
		err = mRows.Err()
		mRows.Close()
		if err != nil {
			return fmt.Errorf("failed reading antigravity model values: %w", err)
		}
	}
	return nil
}

// QueryAntigravityRangeForAccount filters history to one account. Model values
// continue to join through their parent snapshot, so no quota data can cross
// an account boundary.
func (s *Store) QueryAntigravityRangeForAccount(accountID int64, start, end time.Time, limit ...int) ([]*api.AntigravitySnapshot, error) {
	accountID, err := s.scopedProviderAccountID("antigravity", []int64{accountID})
	if err != nil {
		return nil, err
	}
	return s.queryAntigravityRange(accountID, start, end, limit...)
}

// CreateAntigravityCycle creates a new Antigravity reset cycle.
func (s *Store) CreateAntigravityCycle(modelID string, cycleStart time.Time, resetTime *time.Time, accountIDs ...int64) (int64, error) {
	accountID, err := s.scopedProviderAccountID("antigravity", accountIDs)
	if err != nil {
		return 0, err
	}
	var resetTimeVal interface{}
	if resetTime != nil {
		resetTimeVal = resetTime.Format(time.RFC3339Nano)
	}

	result, err := s.db.Exec(
		`INSERT INTO antigravity_reset_cycles (account_id, model_id, cycle_start, reset_time) VALUES (?, ?, ?, ?)`,
		accountID, modelID, cycleStart.Format(time.RFC3339Nano), resetTimeVal,
	)
	if err != nil {
		return 0, fmt.Errorf("failed to create antigravity cycle: %w", err)
	}

	id, err := result.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("failed to get cycle ID: %w", err)
	}
	return id, nil
}

// CloseAntigravityCycle closes an Antigravity reset cycle with final stats.
func (s *Store) CloseAntigravityCycle(modelID string, cycleEnd time.Time, peakUsage, totalDelta float64, accountIDs ...int64) error {
	accountID, err := s.scopedProviderAccountID("antigravity", accountIDs)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(
		`UPDATE antigravity_reset_cycles SET cycle_end = ?, peak_usage = ?, total_delta = ?
		WHERE account_id = ? AND model_id = ? AND cycle_end IS NULL`,
		cycleEnd.Format(time.RFC3339Nano), peakUsage, totalDelta, accountID, modelID,
	)
	if err != nil {
		return fmt.Errorf("failed to close antigravity cycle: %w", err)
	}
	return nil
}

// UpdateAntigravityCycle updates the peak and delta for an active Antigravity cycle.
func (s *Store) UpdateAntigravityCycle(modelID string, peakUsage, totalDelta float64, accountIDs ...int64) error {
	accountID, err := s.scopedProviderAccountID("antigravity", accountIDs)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(
		`UPDATE antigravity_reset_cycles SET peak_usage = ?, total_delta = ?
		WHERE account_id = ? AND model_id = ? AND cycle_end IS NULL`,
		peakUsage, totalDelta, accountID, modelID,
	)
	if err != nil {
		return fmt.Errorf("failed to update antigravity cycle: %w", err)
	}
	return nil
}

// QueryActiveAntigravityCycle returns the active cycle for an Antigravity model.
func (s *Store) QueryActiveAntigravityCycle(modelID string, accountIDs ...int64) (*AntigravityResetCycle, error) {
	accountID, err := s.scopedProviderAccountID("antigravity", accountIDs)
	if err != nil {
		return nil, err
	}
	var cycle AntigravityResetCycle
	var cycleStart string
	var cycleEnd, resetTime sql.NullString

	err = s.db.QueryRow(
		`SELECT id, account_id, model_id, cycle_start, cycle_end, reset_time, peak_usage, total_delta
		FROM antigravity_reset_cycles
		WHERE account_id = ? AND model_id = ? AND cycle_end IS NULL
		ORDER BY cycle_start DESC, id DESC
		LIMIT 1`,
		accountID, modelID,
	).Scan(&cycle.ID, &cycle.AccountID, &cycle.ModelID, &cycleStart, &cycleEnd, &resetTime, &cycle.PeakUsage, &cycle.TotalDelta)

	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to query active antigravity cycle: %w", err)
	}

	cycle.CycleStart, _ = time.Parse(time.RFC3339Nano, cycleStart)
	if cycleEnd.Valid {
		t, _ := time.Parse(time.RFC3339Nano, cycleEnd.String)
		cycle.CycleEnd = &t
	}
	if resetTime.Valid {
		t, _ := time.Parse(time.RFC3339Nano, resetTime.String)
		cycle.ResetTime = &t
	}

	return &cycle, nil
}

// QueryAntigravityCycleHistory returns the provider default account's completed
// cycles for a model. Like QueryAntigravityRange it always applies an account
// predicate; QueryAntigravityCycleHistoryForAccount selects a different account.
func (s *Store) QueryAntigravityCycleHistory(modelID string, limit ...int) ([]*AntigravityResetCycle, error) {
	accountID, err := s.defaultProviderAccountID("antigravity")
	if err != nil {
		return nil, err
	}
	return s.queryAntigravityCycleHistory(accountID, modelID, limit...)
}

// queryAntigravityCycleHistory filters by account in SQL so the LIMIT bounds one
// account's history rather than being consumed by other accounts' cycles.
func (s *Store) queryAntigravityCycleHistory(accountID int64, modelID string, limit ...int) ([]*AntigravityResetCycle, error) {
	query := `SELECT id, account_id, model_id, cycle_start, cycle_end, reset_time, peak_usage, total_delta
		FROM antigravity_reset_cycles WHERE model_id = ? AND cycle_end IS NOT NULL`
	args := []interface{}{modelID}
	if accountID > 0 {
		query += ` AND account_id = ?`
		args = append(args, accountID)
	}
	query += ` ORDER BY cycle_start DESC`
	if len(limit) > 0 && limit[0] > 0 {
		query += ` LIMIT ?`
		args = append(args, limit[0])
	}

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query antigravity cycles: %w", err)
	}
	defer rows.Close()

	var cycles []*AntigravityResetCycle
	for rows.Next() {
		var cycle AntigravityResetCycle
		var cycleStart, cycleEnd string
		var resetTime sql.NullString

		if err := rows.Scan(&cycle.ID, &cycle.AccountID, &cycle.ModelID, &cycleStart, &cycleEnd, &resetTime,
			&cycle.PeakUsage, &cycle.TotalDelta); err != nil {
			return nil, fmt.Errorf("failed to scan antigravity cycle: %w", err)
		}

		cycle.CycleStart, _ = time.Parse(time.RFC3339Nano, cycleStart)
		t, _ := time.Parse(time.RFC3339Nano, cycleEnd)
		cycle.CycleEnd = &t
		if resetTime.Valid {
			rt, _ := time.Parse(time.RFC3339Nano, resetTime.String)
			cycle.ResetTime = &rt
		}

		cycles = append(cycles, &cycle)
	}

	return cycles, rows.Err()
}
func (s *Store) QueryAntigravityCycleHistoryForAccount(accountID int64, modelID string, limit ...int) ([]*AntigravityResetCycle, error) {
	accountID, err := s.scopedProviderAccountID("antigravity", []int64{accountID})
	if err != nil {
		return nil, err
	}
	return s.queryAntigravityCycleHistory(accountID, modelID, limit...)
}

// QueryAntigravityUsageSeries returns per-model usage points since a given time.
func (s *Store) QueryAntigravityUsageSeries(modelID string, since time.Time) ([]AntigravityUsagePoint, error) {
	rows, err := s.db.Query(
		`SELECT s.captured_at, mv.remaining_fraction
		FROM antigravity_model_values mv
		JOIN antigravity_snapshots s ON s.id = mv.snapshot_id
		WHERE mv.model_id = ? AND s.captured_at >= ?
		ORDER BY s.captured_at ASC`,
		modelID, since.UTC().Format(time.RFC3339Nano),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to query antigravity usage series: %w", err)
	}
	defer rows.Close()

	var points []AntigravityUsagePoint
	for rows.Next() {
		var capturedAt string
		var pt AntigravityUsagePoint
		if err := rows.Scan(&capturedAt, &pt.RemainingFraction); err != nil {
			return nil, fmt.Errorf("failed to scan antigravity usage point: %w", err)
		}
		pt.CapturedAt, _ = time.Parse(time.RFC3339Nano, capturedAt)
		points = append(points, pt)
	}

	return points, rows.Err()
}

// QueryAntigravityHistory returns Antigravity snapshots within a time range (alias for QueryAntigravityRange).
func (s *Store) QueryAntigravityHistory(start, end time.Time) ([]*api.AntigravitySnapshot, error) {
	return s.QueryAntigravityRange(start, end)
}

// QueryAllAntigravityModelIDs returns all distinct model IDs from Antigravity model values.
func (s *Store) QueryAllAntigravityModelIDs() ([]string, error) {
	rows, err := s.db.Query(
		skipScanDistinctSQL("antigravity_model_values", "model_id"),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to query antigravity model IDs: %w", err)
	}
	defer rows.Close()

	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("failed to scan antigravity model ID: %w", err)
		}
		ids = append(ids, id)
	}

	return ids, rows.Err()
}

// QueryAntigravityCycleOverview returns cycle overview rows for canonical Antigravity quota groups.
func (s *Store) QueryAntigravityCycleOverview(groupBy string, limit int, accountIDs ...int64) ([]CycleOverviewRow, error) {
	accountID, err := s.scopedProviderAccountID("antigravity", accountIDs)
	if err != nil {
		return nil, err
	}
	if groupBy == "" {
		groupBy = api.AntigravityQuotaGroupClaudeGPT
	}
	groupBy = api.NormalizeAntigravityQuotaGroup(groupBy)

	if !isAntigravityQuotaGroup(groupBy) {
		return nil, fmt.Errorf("invalid antigravity group: %s", groupBy)
	}

	groupModelIDs, err := s.QueryAntigravityModelIDsForGroup(groupBy, accountID)
	if err != nil {
		return nil, fmt.Errorf("failed to query model IDs for group %s: %w", groupBy, err)
	}
	if len(groupModelIDs) == 0 {
		return nil, nil
	}

	// Group cycles by start time (truncated to minute) instead of cycle ID
	// This ensures cycles from different models that reset together are merged
	cycleByStartTime := map[string]CycleOverviewRow{}
	const antigravityGroupedActiveKey = "active"
	var groupedActive *CycleOverviewRow

	for _, modelID := range groupModelIDs {
		active, err := s.QueryActiveAntigravityCycle(modelID, accountID)
		if err != nil {
			return nil, fmt.Errorf("failed to query active cycle for model %s: %w", modelID, err)
		}
		if active != nil {
			if groupedActive == nil {
				groupedActive = &CycleOverviewRow{
					CycleID:    -1,
					QuotaType:  groupBy,
					CycleStart: active.CycleStart,
					CycleEnd:   nil,
					PeakValue:  active.PeakUsage * 100,
					TotalDelta: active.TotalDelta * 100,
					PeakTime:   active.CycleStart,
				}
			} else {
				if active.CycleStart.Before(groupedActive.CycleStart) {
					groupedActive.CycleStart = active.CycleStart
				}
				if active.PeakUsage*100 > groupedActive.PeakValue {
					groupedActive.PeakValue = active.PeakUsage * 100
				}
				groupedActive.TotalDelta += active.TotalDelta * 100
			}
		}

		cycles, err := s.QueryAntigravityCycleHistoryForAccount(accountID, modelID, limit)
		if err != nil {
			return nil, fmt.Errorf("failed to query cycle history for model %s: %w", modelID, err)
		}
		for _, cycle := range cycles {
			// Use start time truncated to minute as the grouping key
			startKey := cycle.CycleStart.Truncate(time.Minute).Format(time.RFC3339)
			existing, ok := cycleByStartTime[startKey]
			if !ok {
				existing = CycleOverviewRow{
					CycleID:    cycle.ID, // Use first cycle's ID as representative
					QuotaType:  groupBy,
					CycleStart: cycle.CycleStart,
					CycleEnd:   cycle.CycleEnd,
					PeakValue:  cycle.PeakUsage * 100,
					TotalDelta: cycle.TotalDelta * 100,
					PeakTime:   cycle.CycleStart,
				}
			} else {
				// Merge: take earliest start, latest end, max peak, sum deltas
				if cycle.CycleStart.Before(existing.CycleStart) {
					existing.CycleStart = cycle.CycleStart
				}
				if cycle.CycleEnd != nil {
					if existing.CycleEnd == nil || cycle.CycleEnd.After(*existing.CycleEnd) {
						existing.CycleEnd = cycle.CycleEnd
					}
				}
				if cycle.PeakUsage*100 > existing.PeakValue {
					existing.PeakValue = cycle.PeakUsage * 100
				}
				existing.TotalDelta += cycle.TotalDelta * 100
			}
			cycleByStartTime[startKey] = existing
		}
	}

	if groupedActive != nil {
		cycleByStartTime[antigravityGroupedActiveKey] = *groupedActive
	}

	if len(cycleByStartTime) == 0 {
		return nil, nil
	}

	rows := make([]CycleOverviewRow, 0, len(cycleByStartTime))
	for _, row := range cycleByStartTime {
		rows = append(rows, row)
	}

	sort.Slice(rows, func(i, j int) bool {
		if rows[i].CycleEnd == nil && rows[j].CycleEnd != nil {
			return true
		}
		if rows[i].CycleEnd != nil && rows[j].CycleEnd == nil {
			return false
		}
		return rows[i].CycleStart.After(rows[j].CycleStart)
	})

	if limit > 0 && len(rows) > limit {
		rows = rows[:limit]
	}

	// Looked up after the limit: each row costs its own snapshot queries.
	for i := range rows {
		referenceTime := rows[i].CycleStart
		if rows[i].CycleEnd != nil {
			referenceTime = *rows[i].CycleEnd
		}
		crossQuotas, err := s.getAntigravityGroupedCrossQuotasAt(referenceTime, accountID)
		if err != nil {
			return nil, fmt.Errorf("failed to build grouped cross quotas: %w", err)
		}
		rows[i].CrossQuotas = crossQuotas
	}

	return rows, nil
}

func (s *Store) QueryAntigravityModelIDsForGroup(groupKey string, accountIDs ...int64) ([]string, error) {
	accountID, err := s.scopedProviderAccountID("antigravity", accountIDs)
	if err != nil {
		return nil, err
	}
	groupKey = api.NormalizeAntigravityQuotaGroup(groupKey)
	// Upstream's skip-scan over antigravity_model_values cannot see account_id,
	// so the fork keeps the join that scopes model IDs to one account.
	rows, err := s.db.Query(
		`SELECT DISTINCT mv.model_id, mv.label
		 FROM antigravity_model_values mv
		 JOIN antigravity_snapshots s ON s.id = mv.snapshot_id
		 WHERE s.account_id = ? AND mv.model_id != ''
		 ORDER BY mv.model_id`,
		accountID,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to query antigravity model IDs by group: %w", err)
	}
	defer rows.Close()

	var ids []string
	for rows.Next() {
		var modelID, label string
		if err := rows.Scan(&modelID, &label); err != nil {
			return nil, fmt.Errorf("failed to scan antigravity model row: %w", err)
		}
		if api.AntigravityQuotaGroupForModel(modelID, label) == groupKey {
			ids = append(ids, modelID)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed reading antigravity model rows: %w", err)
	}
	return ids, nil
}

func (s *Store) QueryAntigravitySnapshotAtOrBefore(t time.Time, accountIDs ...int64) (*api.AntigravitySnapshot, error) {
	accountID, err := s.scopedProviderAccountID("antigravity", accountIDs)
	if err != nil {
		return nil, err
	}
	var snapshot api.AntigravitySnapshot
	var capturedAt string
	var email, planName sql.NullString
	var promptCredits sql.NullFloat64
	var monthlyCredits sql.NullInt64

	err = s.db.QueryRow(
		`SELECT id, account_id, captured_at, email, plan_name, prompt_credits, monthly_credits, model_count
		 FROM antigravity_snapshots
		 WHERE account_id = ? AND captured_at <= ?
		 ORDER BY captured_at DESC
		 LIMIT 1`,
		accountID,
		t.Format(time.RFC3339Nano),
	).Scan(&snapshot.ID, &snapshot.AccountID, &capturedAt, &email, &planName, &promptCredits, &monthlyCredits, new(int))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to query antigravity snapshot at or before time: %w", err)
	}

	snapshot.CapturedAt, _ = time.Parse(time.RFC3339Nano, capturedAt)
	snapshot.CapturedAt = snapshot.CapturedAt.UTC()
	if email.Valid {
		snapshot.Email = email.String
	}
	if planName.Valid {
		snapshot.PlanName = planName.String
	}
	if promptCredits.Valid {
		snapshot.PromptCredits = promptCredits.Float64
	}
	if monthlyCredits.Valid {
		snapshot.MonthlyCredits = int(monthlyCredits.Int64)
	}

	rows, err := s.db.Query(
		`SELECT model_id, label, remaining_fraction, remaining_percent, is_exhausted, reset_time
		 FROM antigravity_model_values
		 WHERE snapshot_id = ?
		 ORDER BY model_id`,
		snapshot.ID,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to query model values for snapshot %d: %w", snapshot.ID, err)
	}
	defer rows.Close()

	for rows.Next() {
		var m api.AntigravityModelQuota
		var exhausted int
		var resetTime sql.NullString
		if err := rows.Scan(&m.ModelID, &m.Label, &m.RemainingFraction, &m.RemainingPercent, &exhausted, &resetTime); err != nil {
			return nil, fmt.Errorf("failed to scan antigravity model value: %w", err)
		}
		m.IsExhausted = exhausted == 1
		if resetTime.Valid && resetTime.String != "" {
			if parsed, err := time.Parse(time.RFC3339Nano, resetTime.String); err == nil {
				m.ResetTime = &parsed
			}
		}
		snapshot.Models = append(snapshot.Models, m)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed reading model values for snapshot %d: %w", snapshot.ID, err)
	}

	return &snapshot, nil
}

func (s *Store) getAntigravityGroupedCrossQuotasAt(referenceTime time.Time, accountIDs ...int64) ([]CrossQuotaEntry, error) {
	snapshot, err := s.QueryAntigravitySnapshotAtOrBefore(referenceTime, accountIDs...)
	if err != nil {
		return nil, err
	}
	if snapshot == nil {
		snapshot, err = s.QueryLatestAntigravity(accountIDs...)
		if err != nil {
			return nil, err
		}
	}

	var grouped []api.AntigravityGroupedQuota
	if snapshot != nil {
		grouped = api.GroupAntigravityModelsByLogicalQuota(snapshot.Models)
	} else {
		grouped = api.GroupAntigravityModelsByLogicalQuota(nil)
	}

	if len(grouped) == 0 {
		grouped = api.GroupAntigravityModelsByLogicalQuota(nil)
	}

	startPercents := map[string]float64{}
	startSnapshot, err := s.QueryAntigravitySnapshotAtOrBefore(referenceTime.Add(-time.Second), accountIDs...)
	if err == nil && startSnapshot != nil {
		startGroups := api.GroupAntigravityModelsByLogicalQuota(startSnapshot.Models)
		for _, g := range startGroups {
			startPercents[g.GroupKey] = g.UsagePercent
		}
	}

	entries := make([]CrossQuotaEntry, 0, len(grouped))
	for _, g := range grouped {
		start := startPercents[g.GroupKey]
		entries = append(entries, CrossQuotaEntry{
			Name:         g.GroupKey,
			Value:        g.UsagePercent,
			Limit:        100,
			Percent:      g.UsagePercent,
			StartPercent: start,
			Delta:        g.UsagePercent - start,
		})
	}

	return entries, nil
}

func isAntigravityQuotaGroup(groupKey string) bool {
	switch api.NormalizeAntigravityQuotaGroup(groupKey) {
	case api.AntigravityQuotaGroupClaudeGPT, api.AntigravityQuotaGroupGemini:
		return true
	default:
		return false
	}
}
