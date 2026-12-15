package storage

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/monitoring"
	sqlstore "github.com/yzgolden86/PivotFlow/internal/storage/sql"
)

// SyncManager 负责启动时从 MySQL 恢复数据到 SQLite
//
// 核心职责：
// - 启动时从 MySQL 恢复数据到 SQLite
// - 配置表全量恢复（~500 条数据，<1 秒）
// - logs 表按天数恢复 MySQL 快照（流式处理，避免内存溢出）
// - **无超时机制**：恢复失败直接返回错误，降级到纯 MySQL
//
// 设计原则：
// - KISS：简单的单向数据复制，无复杂一致性
// - Fail-Fast：恢复失败直接退出，不降级
type SyncManager struct {
	mysql                 *sqlstore.SQLStore
	sqlite                *sqlstore.SQLStore
	restoreMu             sync.Mutex
	recoveryStarted       atomic.Bool
	recoveryLogDays       atomic.Int64
	configurationRecovery monitoring.OperationMonitor
	logRecovery           monitoring.OperationMonitor
	traceRecovery         monitoring.OperationMonitor
}

// NewSyncManager 创建同步管理器
func NewSyncManager(mysql, sqlite *sqlstore.SQLStore) *SyncManager {
	return &SyncManager{
		mysql:  mysql,
		sqlite: sqlite,
	}
}

// RestoreOnStartup 启动时恢复数据（从 MySQL 恢复到 SQLite）
//
// logDays 参数：
//   - -1 = 全量恢复（慎用，启动慢）
//   - 0 = 仅恢复配置表，不恢复 logs
//   - 7 = 恢复配置表 + 最近 7 天 logs
func (sm *SyncManager) RestoreOnStartup(ctx context.Context, logDays int) error {
	sm.restoreMu.Lock()
	defer sm.restoreMu.Unlock()
	sm.recoveryStarted.Store(true)
	sm.recoveryLogDays.Store(int64(logDays))
	start := time.Now()

	// 第一步：恢复配置表（快速，<1 秒）
	configTables := []string{
		"system_settings",
		"channels",
		"hybrid_channel_tombstones",
		"channel_models",
		"channel_model_cooldowns",
		"api_keys",
		"auth_tokens",
		"system_access_tokens",
		"model_fingerprints",
		"fingerprint_test_results",
	}

	log.Printf("[INFO] 开始恢复配置表（共 %d 个表）...", len(configTables))
	finishConfigurations := sm.configurationRecovery.Begin()
	for _, table := range configTables {
		if err := sm.restoreTable(ctx, table); err != nil {
			finishConfigurations(err)
			return fmt.Errorf("恢复表 %s 失败: %w", table, err)
		}
	}
	finishConfigurations(nil)

	log.Printf("[INFO] 配置表恢复完成，耗时: %v", time.Since(start))

	// 第二步：恢复 logs 表（可选，按天数）
	// logDays: -1=全量, 0=不恢复, >0=恢复指定天数
	if logDays != 0 {
		logsStart := time.Now()
		finishLogs := sm.logRecovery.Begin()
		err := sm.restoreLogsSnapshot(ctx, logDays)
		finishLogs(err)
		if err != nil {
			// 日志恢复失败不阻止启动，仅警告
			log.Printf("[WARN] 日志恢复失败: %v（历史日志可能不完整）", err)
		} else {
			log.Printf("[INFO] 日志恢复完成，耗时: %v", time.Since(logsStart))
		}

		tracesStart := time.Now()
		finishTraces := sm.traceRecovery.Begin()
		err = sm.restoreRequestTracesSnapshot(ctx, logDays)
		finishTraces(err)
		if err != nil {
			log.Printf("[WARN] 请求历史恢复失败: %v（本地请求历史可能不完整）", err)
		} else {
			log.Printf("[INFO] 请求历史恢复完成，耗时: %v", time.Since(tracesStart))
		}
	}

	log.Printf("[INFO] 数据恢复完成，总耗时: %v", time.Since(start))
	return nil
}

// StartupRecoveryStats retains each phase's result; optional history failures
// are not overwritten by the successful completion of the overall startup.
func (sm *SyncManager) StartupRecoveryStats() model.StartupRecoveryStats {
	logDays := int(sm.recoveryLogDays.Load())
	return model.StartupRecoveryStats{
		Enabled: sm.recoveryStarted.Load(), HistoryEnabled: logDays != 0, LogDays: logDays,
		Configurations: sm.configurationRecovery.Snapshot(), Logs: sm.logRecovery.Snapshot(),
		RequestTraces: sm.traceRecovery.Snapshot(),
	}
}

// restoreTable 恢复单表（幂等，DELETE + INSERT）
// 配置表数据量限制：最多 10000 行，超过则报错（防止内存溢出）
//
// 关键设计：只恢复 SQLite 和 MySQL 都存在的列（交集），避免 schema 不一致时的列数不匹配错误。
// MySQL 可能有历史遗留列或新增列，SQLite 按最新 schema 创建，两者不一定完全一致。
func (sm *SyncManager) restoreTable(ctx context.Context, tableName string) error {
	const maxConfigRows = 10000 // 配置表最大行数限制

	// 1. 先检查行数，防止内存溢出
	var rowCount int64
	countQuery := fmt.Sprintf("SELECT COUNT(*) FROM %s", tableName) //nolint:gosec // G201: 表名来自代码硬编码
	if err := sm.mysql.QueryRowContext(ctx, countQuery).Scan(&rowCount); err != nil {
		return fmt.Errorf("统计行数失败: %w", err)
	}
	if rowCount > maxConfigRows {
		return fmt.Errorf("表 %s 行数 %d 超过限制 %d，请检查数据或使用分批恢复", tableName, rowCount, maxConfigRows)
	}

	// 2. 获取 SQLite 表的列（目标 schema）
	sqliteCols, err := sm.getTableColumns(ctx, sm.sqlite, tableName)
	if err != nil {
		return fmt.Errorf("获取 SQLite 表列失败: %w", err)
	}
	sqliteColSet := make(map[string]bool, len(sqliteCols))
	for _, col := range sqliteCols {
		sqliteColSet[col] = true
	}

	// 3. 获取 MySQL 表的列（源数据）
	mysqlCols, err := sm.getTableColumns(ctx, sm.mysql, tableName)
	if err != nil {
		return fmt.Errorf("获取 MySQL 表列失败: %w", err)
	}

	// 4. 计算交集列（只恢复两边都存在的列）
	var commonCols []string
	var mysqlColIndices []int // MySQL 结果集中这些列的索引
	for i, col := range mysqlCols {
		if sqliteColSet[col] {
			commonCols = append(commonCols, col)
			mysqlColIndices = append(mysqlColIndices, i)
		}
	}

	if len(commonCols) == 0 {
		return fmt.Errorf("表 %s 无共同列，无法恢复", tableName)
	}

	// 5. 从 MySQL 查询所有列（SELECT * 保持原逻辑）
	query := fmt.Sprintf("SELECT * FROM %s", tableName) //nolint:gosec // G201: 表名来自代码硬编码，非用户输入
	rows, err := sm.mysql.QueryContext(ctx, query)
	if err != nil {
		return fmt.Errorf("MySQL 查询失败: %w", err)
	}
	defer func() { _ = rows.Close() }()

	// 6. 读取数据，只提取交集列
	var records [][]any
	for rows.Next() {
		// 扫描 MySQL 所有列
		scanArgs := make([]any, len(mysqlCols))
		scanVals := make([]any, len(mysqlCols))
		for i := range scanVals {
			scanArgs[i] = &scanVals[i]
		}

		if err := rows.Scan(scanArgs...); err != nil {
			return fmt.Errorf("扫描行失败: %w", err)
		}

		// 只保留交集列的值
		// 注意：MySQL 驱动将 VARCHAR 扫描为 []byte，需要转换为 string
		// 否则 SQLite 驱动会将 []byte 绑定为 BLOB（类型亲和性问题）
		record := make([]any, len(commonCols))
		for i, idx := range mysqlColIndices {
			val := scanVals[idx]
			// NULL 和空字符串均表示无 OAuth 凭证；恢复时统一为空字符串，
			// 同时兼容已存在的 NOT NULL SQLite 副本。
			if commonCols[i] == "oauth_credential" && val == nil {
				record[i] = ""
				continue
			}
			// 将 []byte 转为 string（MySQL VARCHAR -> Go string）
			if b, ok := val.([]byte); ok {
				record[i] = string(b)
			} else {
				record[i] = val
			}
		}
		records = append(records, record)
	}

	if err := rows.Err(); err != nil {
		return fmt.Errorf("读取数据失败: %w", err)
	}

	// 7. 清空 + 插入必须在同一个事务里，保证原子性
	tx, err := sm.sqlite.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("开启事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	deleteQuery := fmt.Sprintf("DELETE FROM %s", tableName) //nolint:gosec // G201: 表名来自代码硬编码
	if _, err := tx.ExecContext(ctx, deleteQuery); err != nil {
		return fmt.Errorf("清空 SQLite 表失败: %w", err)
	}

	// 8. 批量插入 SQLite（显式指定列名）
	// 构建 INSERT 语句（显式列名）
	colNames := strings.Join(commonCols, ", ")
	placeholders := strings.Repeat("?,", len(commonCols))
	placeholders = placeholders[:len(placeholders)-1]                                                // 去掉末尾逗号
	insertQuery := fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", tableName, colNames, placeholders) //nolint:gosec // G201: 表名和列名来自代码，非用户输入

	stmt, err := tx.Prepare(insertQuery)
	if err != nil {
		return fmt.Errorf("准备插入语句失败: %w", err)
	}
	defer func() { _ = stmt.Close() }()

	for _, record := range records {
		if _, err := stmt.Exec(record...); err != nil {
			return fmt.Errorf("插入数据失败: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交事务失败: %w", err)
	}

	log.Printf("[INFO] 表 %s 恢复完成，共 %d 条记录（%d/%d 列）", tableName, len(records), len(commonCols), len(mysqlCols))
	return nil
}

// getTableColumns 获取表的列名列表
func (sm *SyncManager) getTableColumns(ctx context.Context, store *sqlstore.SQLStore, tableName string) ([]string, error) {
	// 使用 SELECT * LIMIT 0 获取列信息（跨数据库兼容）
	query := fmt.Sprintf("SELECT * FROM %s LIMIT 0", tableName) //nolint:gosec // G201: 表名来自代码硬编码
	rows, err := store.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	return rows.Columns()
}

// restoreLogsSnapshot 使用 MySQL 快照重建 SQLite 的日志时间窗口。
//
// 两个数据库独立分配 logs.id，跨库比较 MAX(id) 会同时造成漏行和重复。
// SQLite 是本地副本，恢复时复制 MySQL 的业务列但排除 id，由 SQLite 维护自己的本地主键。
// 删除与重建处于同一事务，任何错误都会保留旧快照。
func (sm *SyncManager) restoreLogsSnapshot(ctx context.Context, days int) error {
	var startTime int64
	if days < 0 {
		startTime = 0
		log.Print("[INFO] 准备全量恢复 logs 表快照...")
	} else {
		startTime = time.Now().AddDate(0, 0, -days).UnixMilli()
		log.Printf("[INFO] 准备恢复最近 %d 天的 logs 表快照...", days)
	}

	// 预先计算列映射。id 是每个数据库的本地主键，不属于复制契约。
	sqliteCols, err := sm.getTableColumns(ctx, sm.sqlite, "logs")
	if err != nil {
		return fmt.Errorf("获取 SQLite logs 表列失败: %w", err)
	}
	sqliteColSet := make(map[string]bool, len(sqliteCols))
	for _, col := range sqliteCols {
		sqliteColSet[col] = true
	}

	mysqlCols, err := sm.getTableColumns(ctx, sm.mysql, "logs")
	if err != nil {
		return fmt.Errorf("获取 MySQL logs 表列失败: %w", err)
	}

	// 计算交集列
	var commonCols []string
	var mysqlColIndices []int
	for i, col := range mysqlCols {
		if col != "id" && sqliteColSet[col] {
			commonCols = append(commonCols, col)
			mysqlColIndices = append(mysqlColIndices, i)
		}
	}

	if len(commonCols) == 0 {
		return fmt.Errorf("logs 表无共同列，无法恢复")
	}

	rows, err := sm.mysql.QueryContext(ctx, "SELECT * FROM logs WHERE time >= ?", startTime)
	if err != nil {
		return fmt.Errorf("查询 MySQL 日志快照失败: %w", err)
	}
	defer func() { _ = rows.Close() }()

	tx, err := sm.sqlite.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("开启 SQLite 日志恢复事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var pending int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM hybrid_replication_outbox WHERE lane='logs' AND acknowledged=0").Scan(&pending); err != nil {
		return fmt.Errorf("检查本地日志复制缺口失败: %w", err)
	}
	if pending > 0 {
		return fmt.Errorf("保留待复制的本地日志，跳过远端快照替换: %w", errHybridReplicationUnreplicated)
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM logs WHERE time >= ?", startTime); err != nil {
		return fmt.Errorf("清理 SQLite 日志窗口失败: %w", err)
	}

	colNames := strings.Join(commonCols, ", ")
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(commonCols)), ",")
	insertQuery := fmt.Sprintf("INSERT INTO logs (%s) VALUES (%s)", colNames, placeholders) //nolint:gosec // G201: 列名来自数据库 schema 交集
	stmt, err := tx.PrepareContext(ctx, insertQuery)
	if err != nil {
		return fmt.Errorf("准备 SQLite 日志恢复语句失败: %w", err)
	}
	defer func() { _ = stmt.Close() }()

	totalRestored := 0
	for rows.Next() {
		scanArgs := make([]any, len(mysqlCols))
		scanVals := make([]any, len(mysqlCols))
		for i := range scanVals {
			scanArgs[i] = &scanVals[i]
		}

		if err := rows.Scan(scanArgs...); err != nil {
			return fmt.Errorf("扫描 MySQL 日志失败: %w", err)
		}

		record := make([]any, len(commonCols))
		for i, idx := range mysqlColIndices {
			val := scanVals[idx]
			if b, ok := val.([]byte); ok {
				record[i] = string(b)
			} else {
				record[i] = val
			}
		}
		if _, err := stmt.ExecContext(ctx, record...); err != nil {
			return fmt.Errorf("插入 SQLite 日志快照失败: %w", err)
		}
		totalRestored++
		if totalRestored%50000 == 0 {
			log.Printf("[INFO] 已恢复 %d 条日志...", totalRestored)
		}
	}

	if err := rows.Err(); err != nil {
		return fmt.Errorf("读取 MySQL 日志快照失败: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交 SQLite 日志快照失败: %w", err)
	}

	log.Printf("[INFO] 日志快照恢复完成，共 %d 条（%d/%d 列，不复制 id）", totalRestored, len(commonCols), len(mysqlCols))
	return nil
}

// restoreRequestTracesSnapshot merges the primary request-history window into
// the local SQLite replica. Local-first traces may still be waiting for remote
// replication when startup recovery runs, so rows present only in SQLite must
// survive. Request summaries are immutable; duplicate IDs keep the local row
// and retention cleanup remains the only deletion path for this window.
func (sm *SyncManager) restoreRequestTracesSnapshot(ctx context.Context, days int) error {
	var startTime int64
	if days < 0 {
		startTime = 0
		log.Print("[INFO] 准备全量恢复 request_traces 表快照...")
	} else {
		startTime = time.Now().AddDate(0, 0, -days).UnixMilli()
		log.Printf("[INFO] 准备恢复最近 %d 天的 request_traces 表快照...", days)
	}

	sqliteCols, err := sm.getTableColumns(ctx, sm.sqlite, "request_traces")
	if err != nil {
		return fmt.Errorf("获取 SQLite request_traces 表列失败: %w", err)
	}
	sqliteColSet := make(map[string]bool, len(sqliteCols))
	for _, col := range sqliteCols {
		sqliteColSet[col] = true
	}

	mysqlCols, err := sm.getTableColumns(ctx, sm.mysql, "request_traces")
	if err != nil {
		return fmt.Errorf("获取主库 request_traces 表列失败: %w", err)
	}
	var commonCols []string
	var mysqlColIndices []int
	for i, col := range mysqlCols {
		if sqliteColSet[col] {
			commonCols = append(commonCols, col)
			mysqlColIndices = append(mysqlColIndices, i)
		}
	}
	if len(commonCols) == 0 {
		return fmt.Errorf("request_traces 表无共同列，无法恢复")
	}

	rows, err := sm.mysql.QueryContext(ctx, "SELECT * FROM request_traces WHERE started_at >= ?", startTime)
	if err != nil {
		return fmt.Errorf("查询主库请求历史快照失败: %w", err)
	}
	defer func() { _ = rows.Close() }()

	tx, err := sm.sqlite.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("开启 SQLite 请求历史恢复事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	colNames := strings.Join(commonCols, ", ")
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(commonCols)), ",")
	insertSQL := fmt.Sprintf(
		"INSERT INTO request_traces (%s) VALUES (%s) ON CONFLICT(request_id) DO NOTHING",
		colNames,
		placeholders,
	) //nolint:gosec // G201: columns come from database schema intersection
	stmt, err := tx.PrepareContext(ctx, insertSQL)
	if err != nil {
		return fmt.Errorf("准备 SQLite 请求历史恢复语句失败: %w", err)
	}
	defer func() { _ = stmt.Close() }()

	totalRestored := 0
	for rows.Next() {
		scanArgs := make([]any, len(mysqlCols))
		scanVals := make([]any, len(mysqlCols))
		for i := range scanVals {
			scanArgs[i] = &scanVals[i]
		}
		if err := rows.Scan(scanArgs...); err != nil {
			return fmt.Errorf("扫描主库请求历史失败: %w", err)
		}
		record := make([]any, len(commonCols))
		for i, idx := range mysqlColIndices {
			if b, ok := scanVals[idx].([]byte); ok {
				record[i] = string(b)
			} else {
				record[i] = scanVals[idx]
			}
		}
		if _, err := stmt.ExecContext(ctx, record...); err != nil {
			return fmt.Errorf("插入 SQLite 请求历史快照失败: %w", err)
		}
		totalRestored++
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("读取主库请求历史快照失败: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交 SQLite 请求历史快照失败: %w", err)
	}
	log.Printf("[INFO] 请求历史快照恢复完成，共 %d 条（%d/%d 列）", totalRestored, len(commonCols), len(mysqlCols))
	return nil
}
