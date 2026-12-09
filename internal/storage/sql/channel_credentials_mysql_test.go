package sql_test

import (
	"context"
	stdsql "database/sql"
	"database/sql/driver"
	"io"
	"strings"
	"testing"

	"github.com/yzgolden86/PivotFlow/internal/model"
	sqlstore "github.com/yzgolden86/PivotFlow/internal/storage/sql"
)

type r06IndependentModelDriver struct {
	writes      int
	matching    bool
	conditional bool
}

func (d *r06IndependentModelDriver) Open(string) (driver.Conn, error) {
	return &r06IndependentModelConn{d: d}, nil
}

type r06IndependentModelConnector struct{ d *r06IndependentModelDriver }

func (c *r06IndependentModelConnector) Connect(context.Context) (driver.Conn, error) {
	return c.d.Open("")
}
func (c *r06IndependentModelConnector) Driver() driver.Driver { return c.d }

type r06IndependentModelConn struct{ d *r06IndependentModelDriver }

func (c *r06IndependentModelConn) Prepare(string) (driver.Stmt, error) { return nil, driver.ErrSkip }
func (c *r06IndependentModelConn) Close() error                        { return nil }
func (c *r06IndependentModelConn) Begin() (driver.Tx, error)           { return &r06IndependentModelTx{}, nil }
func (c *r06IndependentModelConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return c.Begin()
}

type r06IndependentModelTx struct{}

func (*r06IndependentModelTx) Commit() error   { return nil }
func (*r06IndependentModelTx) Rollback() error { return nil }

type r06IndependentModelRows struct {
	cols   []string
	values [][]driver.Value
	pos    int
}

func (r *r06IndependentModelRows) Columns() []string { return r.cols }
func (r *r06IndependentModelRows) Close() error      { return nil }
func (r *r06IndependentModelRows) Next(v []driver.Value) error {
	if r.pos >= len(r.values) {
		return io.EOF
	}
	copy(v, r.values[r.pos])
	r.pos++
	return nil
}
func (c *r06IndependentModelConn) QueryContext(_ context.Context, q string, _ []driver.NamedValue) (driver.Rows, error) {
	if strings.Contains(q, "FROM channels") {
		if strings.Contains(q, "FOR UPDATE") && c.d.conditional && !c.d.matching {
			return &r06IndependentModelRows{cols: []string{"oauth_credential", "auth_type", "scheduled_check_model"}, values: [][]driver.Value{{"manual-new-credential", model.AuthTypeCodexOAuth, "a"}}}, nil
		}
		return &r06IndependentModelRows{cols: []string{"oauth_credential", "auth_type", "scheduled_check_model"}, values: [][]driver.Value{{"old-credential", model.AuthTypeCodexOAuth, "a"}}}, nil
	}
	if strings.Contains(q, "FROM channel_models") {
		return &r06IndependentModelRows{cols: []string{"model", "redirect_model", "disabled"}, values: [][]driver.Value{{"a", "", int64(0)}}}, nil
	}
	return nil, driver.ErrSkip
}
func (c *r06IndependentModelConn) ExecContext(_ context.Context, q string, _ []driver.NamedValue) (driver.Result, error) {
	// The initial SELECT saw the old credential; a manual replacement committed
	// before this conditional UPDATE, so the expected row no longer matches.
	if strings.Contains(q, "scheduled_check_model=scheduled_check_model") {
		c.d.conditional = true
		return driver.RowsAffected(0), nil
	}
	c.d.writes++
	return driver.RowsAffected(1), nil
}
func TestR06IndependentModelCASStopsAfterLostCredentialPredicate(t *testing.T) {
	for _, dialect := range []string{"mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			d := &r06IndependentModelDriver{}
			db := stdsql.OpenDB(&r06IndependentModelConnector{d: d})
			defer func() { _ = db.Close() }()
			st := sqlstore.NewSQLStore(db, dialect)
			previous := &model.Config{ID: 1, AuthType: model.AuthTypeCodexOAuth, OAuthCredential: "old-credential", ScheduledCheckModel: "a", ModelEntries: []model.ModelEntry{{Model: "a"}}}
			changed, err := st.CompareAndSwapOAuthModels(context.Background(), previous, []model.ModelEntry{{Model: "b"}}, "b")
			if err != nil {
				t.Fatal(err)
			}
			if changed || d.writes != 0 {
				t.Errorf("stale credential predicate failed but CAS published models: changed=%v subsequent-writes=%d", changed, d.writes)
			}
		})
	}
}

func TestR06ModelCASMySQLMatchingNoopStillPublishesWhenFoundRowsDisabled(t *testing.T) {
	d := &r06IndependentModelDriver{matching: true}
	db := stdsql.OpenDB(&r06IndependentModelConnector{d: d})
	defer func() { _ = db.Close() }()
	st := sqlstore.NewSQLStore(db, "mysql")
	previous := &model.Config{ID: 1, AuthType: model.AuthTypeCodexOAuth, OAuthCredential: "old-credential", ScheduledCheckModel: "a", ModelEntries: []model.ModelEntry{{Model: "a"}}}
	changed, err := st.CompareAndSwapOAuthModels(context.Background(), previous, []model.ModelEntry{{Model: "b"}}, "b")
	if err != nil || !changed || d.writes == 0 {
		t.Fatalf("matching no-op was treated as lost predicate: changed=%v writes=%d err=%v", changed, d.writes, err)
	}
}
