// Package collector 实现 OTel HTTP 接收 + 本地 SQLite 持久化。
//
// 设计要点（见 design.md）：
//   - OTel only metrics：logs / traces 由 forwarder 处理，本地永不落盘
//   - SQLite WAL：单写多读，ccl stats 与 daemon 并发安全
//   - 异步写入队列：HTTP handler 不阻塞于慢盘；10k 上限触发背压（丢最旧）
package collector

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"cc-launcher/internal/telemetry/labelkeys"

	_ "modernc.org/sqlite"
)

// ErrNoDatabase 表示 telemetry db 文件不存在。
var ErrNoDatabase = errors.New("telemetry db 不存在")

// Session 是单个 Claude Code 会话的元数据。
// 一行写入 sessions 表；metrics 通过 session_id 外键到该行。
//
// Provider / Cwd / ProviderEndpoint 是「launch 上下文」——ccl 启动 cc 时写进
// 子进程环境的 OTEL_RESOURCE_ATTRIBUTES，随 OTLP payload 的 resource attrs
// 送回（见 internal/launchctx）。没有走 ccl 启动的会话这三个字段为空。
type Session struct {
	ID               string
	StartedAt        time.Time
	EndedAt          *time.Time // 可空
	Provider         string
	Cwd              string
	ProviderEndpoint string
	Model            string
}

// CwdResolver 按 session id 反查工作目录（best-effort）。
//
// 由 cmd 层注入 internal/sessiondir 的实现；nil 表示不做 enrich
// （既有测试的纯度：没有 resolver 就没有额外的文件 IO）。
type CwdResolver interface {
	ResolveCwd(sessionID string) string
}

// Metric 是 OTel 数据点的领域对象。
// 一个 NumberDataPoint 对应一行 metrics 表。
type Metric struct {
	SessionID  string
	Name       string
	Value      float64
	Labels     map[string]string
	CapturedAt time.Time
}

// Store 是 SQLite 写入端。daemon 持有，ccl stats 不会复用（ccl stats 直接打开 db）。
type Store struct {
	db   *sql.DB
	path string

	// resolver 是可选的 cwd 反查器（session-cwd-enrichment）。
	// nil = 不 enrich（写 session 行时不做额外文件 IO）。
	resolver CwdResolver

	queue   chan metricWrite
	dropped atomic.Uint64 // 累计因背压丢弃的条目数

	closed    chan struct{}
	closeOnce sync.Once
	wg        sync.WaitGroup
}

// metricWrite 是写入队列里的载荷。
type metricWrite struct {
	kind string        // "session" / "metric" / "flush"
	data []byte        // JSON-encoded Session or Metric
	done chan struct{} // 仅 kind == "flush"：worker 消费到该条目后 close
}

// writeQueueSize 是写入队列容量。超过则丢最旧。
const writeQueueSize = 10000

// openStoreOptions 控制 Open 的可选行为。
type openStoreOptions struct {
	now      func() time.Time
	resolver CwdResolver
}

// OpenStoreOption 配置 OpenStore 的可选参数。
type OpenStoreOption func(*openStoreOptions)

// WithClock 注入时钟（测试用）。
func WithClock(now func() time.Time) OpenStoreOption {
	return func(o *openStoreOptions) { o.now = now }
}

// WithCwdResolver 注入 cwd 反查器。
//
// 注入后，写 session 行时若该 session 的 cwd 为空，会用 resolver 反查
// Claude Code 的会话记录补上（session-cwd-enrichment）。nil = 不 enrich。
func WithCwdResolver(r CwdResolver) OpenStoreOption {
	return func(o *openStoreOptions) { o.resolver = r }
}

// OpenStore 打开（或创建）SQLite 文件，启用 WAL，启动 worker。
//
// 幂等：
//   - 文件不存在 → 自动创建 + 建表
//   - 文件已存在   → 直接打开（schema 已有）
//
// caller 持有返回的 *Store，结束时调 Close()。
func OpenStore(path string, opts ...OpenStoreOption) (*Store, error) {
	o := openStoreOptions{now: time.Now}
	for _, opt := range opts {
		opt(&o)
	}

	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return nil, fmt.Errorf("建 db 目录失败: %w", err)
	}

	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}

	// 单连接即可——WAL 模式下读不阻塞单写。
	db.SetMaxOpenConns(1)

	if _, err := db.Exec("PRAGMA journal_mode=WAL"); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("启用 WAL 失败: %w", err)
	}
	if _, err := db.Exec("PRAGMA synchronous=NORMAL"); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("设置 synchronous 失败: %w", err)
	}

	if err := createSchema(db); err != nil {
		_ = db.Close()
		return nil, err
	}

	if err := migrateStore(db); err != nil {
		_ = db.Close()
		return nil, err
	}

	// labels 白名单迁移（telemetry-db-compaction §D4）：**失败不致命**——db 保持
	// 旧格式时功能照常（只是没瘦身），绝不能因为一次迁移失败就让 ccl 起不来。
	//
	// 它跑在 worker 启动之前（下面才 go s.worker()），所以此刻没有任何并发
	// 写入者 → 迁移期间不会被 metric 写入挤占唯一那条写连接。
	if err := migrateLabelsToWhitelist(db, path); err != nil {
		log.Printf("collector: labels 白名单迁移失败（db 保持旧格式，功能不受影响，下次启动重试）: %v", err)
	}

	s := &Store{
		db:       db,
		path:     path,
		resolver: o.resolver,
		queue:    make(chan metricWrite, writeQueueSize),
		closed:   make(chan struct{}),
	}

	s.wg.Add(1)
	go s.worker()

	return s, nil
}

// Path 返回 db 文件路径（测试 / debug 用）。
func (s *Store) Path() string { return s.path }

// createSchema 幂等建表 + 索引。schema 是稳定契约：列变更需要迁移。
//
// sessions.provider_endpoint 由 schemaVersion=2 的迁移补齐（老库走 ALTER TABLE
// ADD COLUMN）；这里也带上该列，让**新建**库直接命中目标 schema。
func createSchema(db *sql.DB) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS sessions (
			id TEXT PRIMARY KEY,
			started_at INTEGER NOT NULL,
			ended_at INTEGER,
			provider TEXT NOT NULL DEFAULT '',
			provider_endpoint TEXT NOT NULL DEFAULT '',
			cwd TEXT NOT NULL DEFAULT '',
			model TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE TABLE IF NOT EXISTS metrics (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			session_id TEXT NOT NULL,
			name TEXT NOT NULL,
			value REAL NOT NULL,
			labels TEXT NOT NULL DEFAULT '{}',
			captured_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_metrics_session_time
			ON metrics(session_id, captured_at)`,
		`CREATE INDEX IF NOT EXISTS idx_sessions_cwd_time
			ON sessions(cwd, started_at)`,
	}
	for _, q := range stmts {
		if _, err := db.Exec(q); err != nil {
			return fmt.Errorf("建表失败 (%s): %w", q, err)
		}
	}
	return nil
}

// schemaVersion 是 db 的迁移版本号（存 SQLite PRAGMA user_version）。
//
//	1 = 回填历史 sessions.started_at（design Decision 3）
//	2 = sessions 表新增 provider_endpoint 列（web-usage-stats-ui §D15 / Migration Plan）
const schemaVersion = 2

// labelsWhitelistVersion 是"labels 已收敛到白名单"的 user_version 标记。
//
// 与 schemaVersion 分开是刻意的：schemaVersion 管的是**结构**迁移（v1 回填
// started_at、v2 加 provider_endpoint 列），失败必须致命（schema 坏了，得让
// 人知道）；labels 迁移失败**不该**让 ccl 完全不能用（db 保持旧格式时功能照常，
// 只是没瘦身）——所以它有自己的版本标记与自己的错误通道。
//
// user_version 是单一字段，但两段迁移不冲突：migrateStore 只在 v<2 时写
// user_version=2（v>=2 直接返回、不写）→ labels 迁移永远能读到 2 或更小的值
// → 执行迁移 → 自己升到 3。
const labelsWhitelistVersion = 3

// migrateLabelsToWhitelist 把存量 metrics 行的 labels 收敛到白名单。
//
// **与 migrateStore 分开是刻意的**（telemetry-db-compaction §D4）：migrateStore
// 的错误契约是"失败 = OpenStore 返回 error = daemon 起不来"。labels 迁移失败
// 不该连累 ccl 完全不能用——db 保持旧格式时功能照常（只是没瘦身）。所以这里
// 失败只返回 error，由调用方（OpenStore）记日志后继续启动。
//
// 幂等：user_version >= 3 直接跳过；失败时不升版本 → 下次启动自动重试。
func migrateLabelsToWhitelist(db *sql.DB, dbPath string) error {
	var v int
	if err := db.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return fmt.Errorf("读 user_version 失败: %w", err)
	}
	if v >= labelsWhitelistVersion {
		return nil
	}

	// 1. 备份：WAL 模式下直接复制主文件会静默丢数据（见 backupBeforeMigration）。
	if err := backupBeforeMigration(db, dbPath); err != nil {
		return fmt.Errorf("备份迁移前 db 失败: %w", err)
	}

	// 2. 单条 UPDATE 收敛 labels。
	//
	// 逐行 UPDATE 在 10 万行上是秒级（实测 5 万行：读 122ms + 更新 813ms），
	// 且发生在监听端口之前 → 遥测推送全丢、还会撞 probe.go 的 3s 就绪预算。
	// 单条 UPDATE + json_each 是亚秒级。
	//
	// json_group_object 无行时返回 '{}' → 全被过滤掉的老行会变成空对象。
	// json_valid 兜住畸形 JSON（json_each 遇到非法 JSON 会直接报错）——那种行
	// 的 labels 会变成 '{}'（丢掉全部 label，但它是本来就读不出来的坏数据）。
	q := fmt.Sprintf(`
		UPDATE metrics SET labels = (
			SELECT json_group_object(key, value)
			FROM json_each(CASE WHEN json_valid(labels) THEN labels ELSE '{}' END)
			WHERE key IN (%s)
		)`, labelkeys.SQLList())
	if _, err := db.Exec(q); err != nil {
		return fmt.Errorf("重写 metrics.labels 失败: %w", err)
	}

	// 3. 升版本（PRAGMA 不支持参数占位符；版本号是包内常量 int，非外部输入）。
	if _, err := db.Exec(fmt.Sprintf("PRAGMA user_version = %d", labelsWhitelistVersion)); err != nil {
		return fmt.Errorf("写 user_version 失败: %w", err)
	}
	return nil
}

// backupBeforeMigration 用 VACUUM INTO 造一份迁移前的一致快照。
//
// 为什么不用文件复制：db 是 WAL 模式（OpenStore 里每次连接都开 WAL），最近提交
// 的事务还在 -wal 里 → 只复制主文件会**静默丢数据**（实测 5001 行只剩 5000 行，
// 且没有任何报错）。VACUUM INTO 给出事务一致快照，还自带压缩。
//
// 为什么"已备份过就不再来一份"：迁移失败时不升 user_version → 下次启动会重试
// → 每次都写一份几十 MB 的备份会把磁盘撑爆。
func backupBeforeMigration(db *sql.DB, dbPath string) error {
	backupDir := filepath.Join(filepath.Dir(dbPath), "backups")
	if err := os.MkdirAll(backupDir, 0700); err != nil {
		return fmt.Errorf("建备份目录失败: %w", err)
	}
	entries, err := os.ReadDir(backupDir)
	if err != nil {
		return fmt.Errorf("读备份目录失败: %w", err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "telemetry.db.pre-compact") {
			return nil // 已有快照 → 不重复备份
		}
	}
	target := filepath.Join(backupDir, "telemetry.db.pre-compact-"+time.Now().Format("20060102-150405"))
	// VACUUM INTO 的目标是 SQL 表达式——用字面量（部分驱动对 VACUUM INTO 的
	// 参数绑定支持不稳）。路径来自本机状态，单引号按 SQL 规则翻倍。
	q := fmt.Sprintf("VACUUM INTO '%s'", strings.ReplaceAll(target, "'", "''"))
	if _, err := db.Exec(q); err != nil {
		return fmt.Errorf("VACUUM INTO 备份失败: %w", err)
	}
	return nil
}

// migrateStore 按 PRAGMA user_version 驱动一次性数据迁移。
//
// 幂等：user_version >= schemaVersion 直接跳过；回填语句本身也可重复执行。
// 新建 db（无任何 session 行）同样走一遍回填——空表上是无害的 no-op。
func migrateStore(db *sql.DB) error {
	var v int
	if err := db.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return fmt.Errorf("读 user_version 失败: %w", err)
	}
	if v >= schemaVersion {
		return nil
	}
	if v < 1 {
		if err := backfillSessionStartTimes(db); err != nil {
			return fmt.Errorf("回填 sessions.started_at 失败: %w", err)
		}
	}
	if v < 2 {
		if err := addProviderEndpointColumn(db); err != nil {
			return fmt.Errorf("新增 sessions.provider_endpoint 失败: %w", err)
		}
	}
	// PRAGMA 不支持参数占位符；schemaVersion 是包内常量 int，非外部输入。
	if _, err := db.Exec(fmt.Sprintf("PRAGMA user_version = %d", schemaVersion)); err != nil {
		return fmt.Errorf("写 user_version 失败: %w", err)
	}
	return nil
}

// addProviderEndpointColumn 给 sessions 表补上 provider_endpoint 列。
//
// 幂等：先查列是否已存在，存在则直接返回（新建库由 createSchema 建好了该列，
// 老库没有 → ALTER TABLE ADD COLUMN 补齐）。
//
// 只加列，不动其它列、不删行、不丢数据（spec/telemetry-storage §"the provider
// endpoint column is added by an explicit migration"）。
func addProviderEndpointColumn(db *sql.DB) error {
	has, err := columnExists(db, "sessions", "provider_endpoint")
	if err != nil {
		return err
	}
	if has {
		return nil
	}
	_, err = db.Exec(`ALTER TABLE sessions ADD COLUMN provider_endpoint TEXT NOT NULL DEFAULT ''`)
	return err
}

// columnExists 报告表里是否已有该列。
func columnExists(db *sql.DB, table, column string) (bool, error) {
	// PRAGMA 不支持参数占位符；table 是包内常量，非外部输入。
	rows, err := db.Query(fmt.Sprintf("PRAGMA table_info(%s)", table))
	if err != nil {
		return false, fmt.Errorf("读 table_info 失败: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			cid        int
			name       string
			ctype      string
			notNull    int
			dflt       sql.NullString
			primaryKey int
		)
		if err := rows.Scan(&cid, &name, &ctype, &notNull, &dflt, &primaryKey); err != nil {
			return false, fmt.Errorf("scan table_info 失败: %w", err)
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}

// backfillSessionStartTimes 修正被污染的历史 sessions.started_at。
//
// 旧版本把 started_at 写成"最后一次 OTLP export 到达 daemon 的时刻"，且每次
// export 都覆盖它。这里用 metrics 表里一直是准的 captured_at 还原真实起始：
//
//	claude_code.session.count 的 MIN(captured_at)   ← session 创建时刻的权威观测
//	回退:该 session 全部 metric 的 MIN(captured_at)   ← 最早的活动时刻
//
// 没有任何 metric 的 session 行：COALESCE 两项都是 NULL，WHERE 条件不匹配
// → 原样保留（不写 NULL、不删行）。
func backfillSessionStartTimes(db *sql.DB) error {
	const q = `
UPDATE sessions SET started_at = COALESCE(
    (SELECT MIN(m.captured_at) FROM metrics m
      WHERE m.session_id = sessions.id AND m.name = 'claude_code.session.count'),
    (SELECT MIN(m.captured_at) FROM metrics m
      WHERE m.session_id = sessions.id)
)
WHERE started_at <> COALESCE(
    (SELECT MIN(m.captured_at) FROM metrics m
      WHERE m.session_id = sessions.id AND m.name = 'claude_code.session.count'),
    (SELECT MIN(m.captured_at) FROM metrics m
      WHERE m.session_id = sessions.id)
)`
	_, err := db.Exec(q)
	return err
}

// WriteSession 把 Session 入队（非阻塞；超 10k 丢最旧）。
//
// session 由 caller 保证 ID 非空。重复 ID 走 ON CONFLICT DO UPDATE 语义：
// started_at 取 MIN(现有, 新值)（只降不升），其余列被新值覆盖。
func (s *Store) WriteSession(sess Session) error {
	if sess.ID == "" {
		return errors.New("session.id 不能为空")
	}
	if sess.StartedAt.IsZero() {
		sess.StartedAt = time.Now()
	}
	return s.enqueue(metricWrite{kind: "session", data: mustJSON(sess)})
}

// WriteMetric 把 Metric 入队（非阻塞；超 10k 丢最旧）。
//
// SessionID 可为空——孤立 metric 仍可聚合。
func (s *Store) WriteMetric(m Metric) error {
	if m.Name == "" {
		return errors.New("metric.name 不能为空")
	}
	if m.CapturedAt.IsZero() {
		m.CapturedAt = time.Now()
	}
	// **落库前按白名单裁剪 labels**（telemetry-db-compaction §D1/D2）。
	//
	// 为什么裁在**入队前**而不是 insertMetric 里：入队前裁，队列里存的就是
	// 精简后的 JSON → 队列内存占用也跟着降。裁在 store 层（而不是 parser 层）
	// 是因为 parser.go:160 的 meta.model = mp.Labels["model"] 依赖**合并后**
	// 的 labels——parser 层裁会把 model 提取到 sessions 表这一条链打断。
	//
	// ccl.cwd / ccl.provider 取自 resAttrs（parser.go:165-172），不受影响。
	m.Labels = filterLabels(m.Labels)
	return s.enqueue(metricWrite{kind: "metric", data: mustJSON(m)})
}

// filterLabels 只保留白名单里的 key，其余（主机级/会话级常量）一律丢弃。
//
// 返回**空 map 而不是 nil**：nil 会被 json.Marshal 序列化成 "null"，而 labels
// 字段的契约是 JSON 对象（schema 里是 TEXT NOT NULL DEFAULT '{}'）。
func filterLabels(in map[string]string) map[string]string {
	out := make(map[string]string, len(labelkeys.Stored))
	for k, v := range in {
		if labelkeys.Contains(k) {
			out[k] = v
		}
	}
	return out
}

// Dropped 返回累计因背压丢弃的条目数。
func (s *Store) Dropped() uint64 { return s.dropped.Load() }

// enqueue 把载荷塞进队列；若已满，丢最旧再入队。
func (s *Store) enqueue(w metricWrite) error {
	select {
	case <-s.closed:
		return errors.New("store 已关闭")
	default:
	}
	// 非阻塞入队：满则丢最旧。
	for {
		select {
		case s.queue <- w:
			return nil
		default:
			// 队列满：尝试丢一个最旧的。
			select {
			case <-s.queue:
				s.dropped.Add(1)
			default:
				// 极端竞争：另一个 worker 已 drain，直接入队。
				s.queue <- w
				return nil
			}
		}
	}
}

// worker 单线程消费队列，写 SQLite。
func (s *Store) worker() {
	defer s.wg.Done()
	for w := range s.queue {
		if err := s.writeOne(w); err != nil {
			log.Printf("collector: store 写入失败: %v", err)
		}
	}
}

func (s *Store) writeOne(w metricWrite) error {
	switch w.kind {
	case "session":
		var sess Session
		if err := json.Unmarshal(w.data, &sess); err != nil {
			return err
		}
		return s.insertSession(sess)
	case "metric":
		var m Metric
		if err := json.Unmarshal(w.data, &m); err != nil {
			return err
		}
		return s.insertMetric(m)
	case "flush":
		// 哨兵：worker 消费到它说明前面的写入都已落盘。
		if w.done != nil {
			close(w.done)
		}
		return nil
	default:
		return fmt.Errorf("未知 kind %q", w.kind)
	}
}

// Flush 等待队列中已入队的写入全部落盘。
//
// 用于「写完 session 行后立刻回填 / 立刻查」的时序（测试、显式回填）。
// ctx 超时或 store 已关闭时返回 error。
func (s *Store) Flush(ctx context.Context) error {
	done := make(chan struct{})
	if err := s.enqueue(metricWrite{kind: "flush", done: done}); err != nil {
		return err
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Store) insertSession(sess Session) error {
	var endedAt *int64
	if sess.EndedAt != nil {
		t := sess.EndedAt.UnixMilli()
		endedAt = &t
	}
	// cwd 兜底补采集（session-cwd-enrichment）：payload 没带 ccl.cwd 时，
	// 用 session id 反查 Claude Code 的会话记录。
	//   - 反查失败 → 留空（不报错，不影响写 session 行）
	//   - 反查成功 → 写入；后续带 ccl.cwd 的 export 会覆盖它（launch 上下文优先）
	if sess.Cwd == "" && s.resolver != nil {
		if cwd := s.resolver.ResolveCwd(sess.ID); cwd != "" {
			sess.Cwd = cwd
		}
	}
	// ON CONFLICT DO UPDATE（而非 INSERT OR REPLACE）：
	//   - started_at 只降不升（MIN(现有, 新值)）——后续 export batch 的
	//     captured_at 更大，绝不能把 session 起始时刻往前推。
	//   - provider / cwd / provider_endpoint：**空值不覆盖非空**——后续不带
	//     ccl.* 的 export 不能把已知维度抹掉（spec/session-context-attrs
	//     §"session rows persist the launch context"）。
	//   - model：**同样空值不覆盖非空**（与上面三个维度同款）。
	//
	//     为什么 model 也要保护（session-model-not-erased change）：Claude Code
	//     上报的 metric 里有一批**不带 model 属性**（active_time.total /
	//     code_edit_tool.decision / commit.count / session.count），它们在会话
	//     进行中持续上报、时间上**晚于**带 model 的 token.usage。此前 model 用的是
	//     无条件覆盖 → 后续那批把已知模型名抹成空 → 看板显示"未知"、按模型聚合
	//     时词元落进空桶、`--model` 精确筛选也筛不到。
	//
	//     非空值仍然覆盖是**对的**：模型会变（用户中途换模型），所以"最后一个
	//     非空值胜出"比"第一个"更贴近事实。
	//   - ended_at：保持"后续 batch 覆盖"语义（**目前恒空** —— parser 从不设
	//     EndedAt，两边都是空，覆盖不覆盖没有区别）。
	_, err := s.db.Exec(
		`INSERT INTO sessions
			(id, started_at, ended_at, provider, provider_endpoint, cwd, model)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			started_at = MIN(sessions.started_at, excluded.started_at),
			ended_at   = excluded.ended_at,
			provider   = CASE WHEN excluded.provider <> '' THEN excluded.provider ELSE sessions.provider END,
			provider_endpoint = CASE WHEN excluded.provider_endpoint <> '' THEN excluded.provider_endpoint ELSE sessions.provider_endpoint END,
			cwd        = CASE WHEN excluded.cwd <> '' THEN excluded.cwd ELSE sessions.cwd END,
			model      = CASE WHEN excluded.model <> '' THEN excluded.model ELSE sessions.model END`,
		sess.ID,
		sess.StartedAt.UnixMilli(),
		endedAt,
		sess.Provider,
		sess.ProviderEndpoint,
		sess.Cwd,
		sess.Model,
	)
	return err
}

func (s *Store) insertMetric(m Metric) error {
	labelsJSON, err := json.Marshal(m.Labels)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(
		`INSERT INTO metrics
			(session_id, name, value, labels, captured_at)
			VALUES (?, ?, ?, ?, ?)`,
		m.SessionID,
		m.Name,
		m.Value,
		string(labelsJSON),
		m.CapturedAt.UnixMilli(),
	)
	return err
}

// PruneOlderThan 删除 cutoff 之前**产生**的数据。
//
// 剪枝按 metrics.captured_at 判年龄，**不**按 sessions.started_at（telemetry-db-
// compaction §D3）：一个 91 天前开始、但今天仍在产生 metric 的 session，它的
// "今天"的 metrics 必须保留——否则它今天的 token 会从 ccl stats 与看板消失，
// 而 stats-query spec 要求"a session started before the window still appears"
// （窗口按消费时刻算）。看板最大窗口正好是 90 天，与保留期完全重合。
//
// 删除顺序：
//  1. metrics WHERE captured_at < cutoff —— **含孤儿行**（没有对应 session 的
//     metric：schema 没有外键，WriteMetric 允许 session_id 为空 → 任何"按
//     session 选 metrics"的谓词都碰不到它们 → 永远清不掉）
//  2. sessions WHERE started_at < cutoff AND 该 session 已无 metric 残留
//
// 第 2 条必须用 NOT EXISTS 而不是 NOT IN：schema 没有外键，metrics.session_id
// 可以是空串 → NOT IN (subquery) 遇到 NULL/空值会返回 UNKNOWN → 整个谓词恒
// false → 什么都删不掉。
//
// **剪枝不做 VACUUM**：删除产生的空闲页会被后续写入复用 → 文件不再涨（但不
// 缩）。把空闲页还给文件系统是 ccl serve --compact 的职责（VACUUM 需要独占
// 访问，且在 WAL 模式下还必须配 checkpoint 才真正生效）。
func (s *Store) PruneOlderThan(cutoff time.Time) (sessionsRemoved, metricsRemoved int64, err error) {
	cutoffMs := cutoff.UnixMilli()

	res, err := s.db.Exec(`DELETE FROM metrics WHERE captured_at < ?`, cutoffMs)
	if err != nil {
		return 0, 0, fmt.Errorf("删除过期 metrics 失败: %w", err)
	}
	metricsRemoved, _ = res.RowsAffected()

	res, err = s.db.Exec(`
		DELETE FROM sessions
		WHERE started_at < ?
		  AND NOT EXISTS (SELECT 1 FROM metrics m WHERE m.session_id = sessions.id)`,
		cutoffMs)
	if err != nil {
		return 0, metricsRemoved, fmt.Errorf("删除过期 sessions 失败: %w", err)
	}
	sessionsRemoved, _ = res.RowsAffected()
	return sessionsRemoved, metricsRemoved, nil
}

// BackfillCwd 回填 sessions.cwd 为空的行（session-cwd-enrichment）。
//
// limit <= 0 表示不限量（`ccl serve --backfill` 的显式回填）；limit > 0 表示
// 本次最多处理多少行（daemon 启动时的有界回填，默认 500）。
//
// 返回 (resolved, failed)：resolved = 成功补上的行数，failed = 查不到的行数。
// 无 resolver（未注入）时两者都是 0。
func (s *Store) BackfillCwd(limit int) (resolved int, failed int, err error) {
	return backfillCwdDB(s.db, s.resolver, limit)
}

// BackfillModels 对当前 db 做一次模型名回填（见 backfillModelsDB）。
//
// 与 BackfillCwd 同款：幂等、只补空行、不改 schema。
func (s *Store) BackfillModels(limit int) (resolved int, failed int, err error) {
	return backfillModelsDB(s.db, limit)
}

// BackfillCwdInFile 对 db 文件做一次 cwd 回填。
//
// 供**独立进程**（`ccl serve --backfill`）使用：直接打开 db 文件读写，
// 不需要 daemon 参与。WAL 模式下与 daemon 的写入并发安全。
func BackfillCwdInFile(dbPath string, resolver CwdResolver, limit int) (resolved int, failed int, err error) {
	if resolver == nil {
		return 0, 0, nil
	}
	if _, err := os.Stat(dbPath); err != nil {
		if os.IsNotExist(err) {
			return 0, 0, fmt.Errorf("%w: %s", ErrNoDatabase, dbPath)
		}
		return 0, 0, err
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return 0, 0, fmt.Errorf("open db: %w", err)
	}
	defer db.Close()
	if _, err := db.Exec("PRAGMA busy_timeout = 3000"); err != nil {
		return 0, 0, fmt.Errorf("设置 busy_timeout 失败: %w", err)
	}
	return backfillCwdDB(db, resolver, limit)
}

// backfillCwdDB 是回填的核心：只处理 cwd 为空的行。
//
// 幂等由**数据驱动**：不动非空行，也不消耗任何一次性标记（PRAGMA
// user_version 之类）——跑第二次结果与第一次一致，且之后新建的空 cwd 行
// 仍可被后续回填补上（spec/telemetry-storage §"session rows are repaired in
// place without a schema change"）。
func backfillCwdDB(db *sql.DB, resolver CwdResolver, limit int) (resolved int, failed int, err error) {
	if resolver == nil {
		return 0, 0, nil
	}

	// 取出候选行（cwd 为空）。limit > 0 时加 LIMIT。
	query := `SELECT id FROM sessions WHERE cwd = '' ORDER BY started_at`
	args := []any{}
	if limit > 0 {
		query += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := db.Query(query, args...)
	if err != nil {
		return 0, 0, fmt.Errorf("查询待回填 session 失败: %w", err)
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, 0, fmt.Errorf("scan 待回填 session 失败: %w", err)
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 0, 0, fmt.Errorf("rows: %w", err)
	}

	for _, id := range ids {
		cwd := resolver.ResolveCwd(id)
		if cwd == "" {
			failed++
			continue
		}
		// WHERE 里再带一次 cwd='' —— 防止并发写入期间把已补上的值覆盖掉。
		res, err := db.Exec(`UPDATE sessions SET cwd = ? WHERE id = ? AND cwd = ''`, cwd, id)
		if err != nil {
			return resolved, failed, fmt.Errorf("回填 cwd 失败: %w", err)
		}
		if n, _ := res.RowsAffected(); n > 0 {
			resolved++
		} else {
			// 已被其它路径补上 → 不算成功（幂等收敛）。
			failed++
		}
	}
	return resolved, failed, nil
}

// BackfillModelsInFile 对指定 db 文件做**模型名回填**：把 model 为空的 session 行
// 用它自己 metrics 里观测到的模型名补上。
//
// 与 BackfillCwdInFile 同款：
//   - **不限量**（limit <= 0 时不设上限；调用方传 0 = 全量）
//   - **幂等**：只处理 model = '' 的行，不消耗任何一次性标记 → 跑两次结果一致，
//     之后新建的空 model 行仍可被后续回填补上
//   - **不改 schema**
//
// 为什么需要它：Claude Code 上报的一批 metric 不带 model 属性（active_time.total
// 等），在 model 列为空值不覆盖非空之前，它们会把已知模型名抹成空（见
// session-model-not-erased change）。修好写入层只保证**将来**不再被抹，已经写
// 坏的行要靠这个回填补回来。
func BackfillModelsInFile(dbPath string, limit int) (resolved int, failed int, err error) {
	if _, err := os.Stat(dbPath); err != nil {
		if os.IsNotExist(err) {
			return 0, 0, fmt.Errorf("%w: %s", ErrNoDatabase, dbPath)
		}
		return 0, 0, err
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return 0, 0, fmt.Errorf("open db: %w", err)
	}
	defer db.Close()
	if _, err := db.Exec("PRAGMA busy_timeout = 3000"); err != nil {
		return 0, 0, fmt.Errorf("设置 busy_timeout 失败: %w", err)
	}
	return backfillModelsDB(db, limit)
}

// backfillModelsDB 是模型名回填的核心：只处理 model 为空的行。
//
// 幂等由**数据驱动**：不动非空行，也不消耗任何一次性标记（PRAGMA
// user_version 之类）——跑第二次结果与第一次一致。
func backfillModelsDB(db *sql.DB, limit int) (resolved int, failed int, err error) {
	// 候选行（model 为空）。limit > 0 时加 LIMIT。
	query := `SELECT id FROM sessions WHERE model = '' ORDER BY started_at`
	args := []any{}
	if limit > 0 {
		query += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := db.Query(query, args...)
	if err != nil {
		return 0, 0, fmt.Errorf("查询待回填 session 失败: %w", err)
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, 0, fmt.Errorf("scan 待回填 session 失败: %w", err)
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 0, 0, fmt.Errorf("rows: %w", err)
	}

	for _, id := range ids {
		model, err := observedModel(db, id)
		if err != nil {
			return resolved, failed, err
		}
		if model == "" {
			// 这个 session 的遥测里根本没有 model 标签（只有 session.count 之类）
			// → 模型对它不可观测，**不编造**，保持空。
			failed++
			continue
		}
		// WHERE 里再带一次 model='' —— 防止并发写入期间把已补上的值覆盖掉。
		res, err := db.Exec(`UPDATE sessions SET model = ? WHERE id = ? AND model = ''`, model, id)
		if err != nil {
			return resolved, failed, fmt.Errorf("回填 model 失败: %w", err)
		}
		if n, _ := res.RowsAffected(); n > 0 {
			resolved++
		} else {
			// 已被其它路径补上 → 不算成功（幂等收敛）。
			failed++
		}
	}
	return resolved, failed, nil
}

// observedModel 取该 session **最近一条**带 model 标签的 metric 里的模型名。
//
// 为什么取最近一条：与写入层修好后的语义一致（后到的非空值胜出 —— 模型会变，
// 用户中途换模型是常事）→ 回填的结果和"当初没被抹"应该一致。
//
// 查不到（该 session 的 metrics 里没有 model 键）→ 返回空串，不报错：模型对
// 这个 session 不可观测。
func observedModel(db *sql.DB, sessionID string) (string, error) {
	var model string
	err := db.QueryRow(`SELECT json_extract(labels, '$.model') FROM metrics
	                    WHERE session_id = ? AND json_extract(labels, '$.model') IS NOT NULL
	                    ORDER BY captured_at DESC LIMIT 1`, sessionID).Scan(&model)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil
		}
		return "", fmt.Errorf("查 session %q 的模型名失败: %w", sessionID, err)
	}
	return model, nil
}

// Close 停止接收，等队列清空，做 WAL checkpoint，关闭 db。
//
// 超时由 ctx 控制；返回 context.DeadlineExceeded 时调用方应升级到 SIGKILL。
// 关后 enqueue 永远返回 error。
func (s *Store) Close(ctx context.Context) error {
	var closeErr error
	s.closeOnce.Do(func() {
		close(s.closed)
		close(s.queue)
		// 等 worker 把队列里剩余条目写完。
		done := make(chan struct{})
		go func() {
			s.wg.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-ctx.Done():
			closeErr = ctx.Err()
		}

		// WAL checkpoint（即使超时也尽量做一次；不强制）。
		if _, err := s.db.Exec("PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
			log.Printf("collector: WAL checkpoint 失败: %v", err)
		}
		if err := s.db.Close(); err != nil && closeErr == nil {
			closeErr = err
		}
	})
	return closeErr
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		// Session / Metric 都是内部结构，可控；不该走到这里。
		panic(fmt.Sprintf("mustJSON: %v", err))
	}
	return b
}
