package sql

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/yzgolden86/PivotFlow/internal/model"
)

func (s *SQLStore) GetAdminSessionState(ctx context.Context) (model.AdminSessionState, bool, error) {
	var state model.AdminSessionState
	err := s.QueryRowContext(ctx, `SELECT generation, password_hash FROM admin_session_state WHERE id = 1`).Scan(&state.Generation, &state.PasswordHash)
	if errors.Is(err, sql.ErrNoRows) {
		return state, false, nil
	}
	return state, err == nil, err
}

// CompareAndSwapAdminSessionState changes exactly one observed generation. Empty
// expected means absent, so simultaneous startup cannot overwrite a winner.
func (s *SQLStore) CompareAndSwapAdminSessionState(ctx context.Context, expected string, state model.AdminSessionState) (bool, error) {
	if len(state.Generation) != 64 || strings.TrimSpace(state.PasswordHash) == "" || len(state.PasswordHash) > 128 {
		return false, fmt.Errorf("invalid administrator session state")
	}
	query := `UPDATE admin_session_state SET generation = ?, password_hash = ? WHERE id = 1 AND ` + exactTextEqual(s.driverName, "generation")
	args := []any{state.Generation, state.PasswordHash, expected}
	if expected == "" {
		query = `INSERT INTO admin_session_state(id,generation,password_hash) VALUES(1,?,?)`
		if s.IsMySQL() {
			query += ` ON DUPLICATE KEY UPDATE id = id`
		} else {
			query += ` ON CONFLICT(id) DO NOTHING`
		}
		args = []any{state.Generation, state.PasswordHash}
	}
	result, err := s.ExecContext(ctx, query, args...)
	if err != nil {
		return false, err
	}
	rows, err := result.RowsAffected()
	// MySQL may count a no-op duplicate with clientFoundRows. Read-back cannot
	// make a different candidate a winner, even with that connection option.
	if expected == "" && s.IsMySQL() && err == nil && rows > 0 {
		current, exists, readErr := s.GetAdminSessionState(ctx)
		return exists && current == state, readErr
	}
	return rows > 0, err
}
