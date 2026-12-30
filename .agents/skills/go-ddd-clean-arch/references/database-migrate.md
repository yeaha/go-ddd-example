# 数据库迁移与 Bootstrap 组装范式

> 继续开发时沿用目标模块现有技术栈；以下框架要求不构成换栈指令。

## 目录
- [1. 数据库迁移机制（`internal/migrate`）](#1-数据库迁移机制internalmigrate)
  - [1.1 `embed.FS` + `goose.NewProvider` 执行器](#11-embedfs--goosenewprovider-执行器)
  - [1.2 SQL 脚本命名与编写规范（`internal/migrate/scripts/`）](#12-sql-脚本命名与编写规范internalmigratescripts)
- [2. 数据库连接与 `bootstrap` 启动组装（`internal/bootstrap`）](#2-数据库连接与-bootstrap-启动组装internalbootstrap)
  - [2.1 进程级 `ctx` 的创建与全链路向下传递](#21-进程级-ctx-的创建与全链路向下传递)
  - [2.2 DSN 参数与 `db.Unsafe()` 约定](#22-dsn-参数与-dbunsafe-约定)
  - [2.3 启动迁移、DI 组装与优雅关停顺序](#23-启动迁移di-组装与优雅关停顺序)

---

## 1. 数据库迁移机制（`internal/migrate`）

项目采用**编译期嵌入 SQL 脚本 + 进程启动自动执行升级**的自包含迁移方式，不依赖外部容器预跑命令行工具，保证生产服务、`infra` 集成测试和 `e2e` 测试使用完全一致的建表演进路径。

### 1.1 `embed.FS` + `goose.NewProvider` 执行器

`internal/migrate/migrate.go` 使用 Go 标准库 `//go:embed scripts/*` 导出 `migrate.FS`，并通过 `goose/v3` 的无全局状态 API `goose.NewProvider`（而非修改包级全局 dialect 的旧式 `goose.Up`）执行迁移，支持并发测试安全调用：

```go
// FS 数据库迁移文件
//
//go:embed scripts/*
var FS embed.FS

// Execute 执行数据库升级
func Execute(ctx context.Context, db *sql.DB, dir fs.FS, path string) error {
	sub, err := fs.Sub(dir, path)
	if err != nil {
		return fmt.Errorf("read dir, %w", err)
	}

	provider, err := goose.NewProvider(goose.DialectSQLite3, db, sub)
	if err != nil {
		return fmt.Errorf("new provider, %w", err)
	}

	if _, err := provider.Up(ctx); err != nil {
		return fmt.Errorf("database migrate, %w", err)
	}
	return nil
}
```

> **设计要点**：`Execute` 接收抽象的 `db *sql.DB`（从 `*sqlx.DB` 取 `db.DB` 传入）和 `dir fs.FS, path string`，既支持生产代码传入 `(ctx, db.DB, migrate.FS, "scripts")`，也方便测试在需要时传入自定义的内存 `fstest.MapFS`。

### 1.2 SQL 脚本命名与编写规范（`internal/migrate/scripts/`）

唯一源：`internal/migrate/migrate.go` + `internal/migrate/scripts/0001_init.sql`。文件名匹配 `^[0-9]{4}_[a-z][a-z0-9_]*[.]sql$`，从 0001 顺增且不重号。禁止以 schema.sql 或自写拆句执行器替代。PostgreSQL 用 `goose.DialectPostgres`，不照搬 SQLite 方言。
独立 DDL 直接交付编号脚本或从同源生成；历史数据导出只含数据，不进入 scripts。生产、测试和初始化命令共用 Execute；验证空库升级、再次启动无重复执行、导入后可读。

1. **文件名格式**：`<4位零填充递增序号>_<模块或变更简述>.sql`，例如：
   - `0001_users.sql`
   - `0002_oauth.sql`
   - `0003_add_account_profile.sql`
   **严禁修改或重排已提交的历史迁移文件**；任何表结构演进（加表、加列、加索引）一律新建下一个序号的 `.sql` 文件。
2. **Goose 指令头**：文件首行必须声明 `-- +goose Up`（若包含含分号的复杂存储过程/触发器块，再包裹 `-- +goose StatementBegin` / `-- +goose StatementEnd`）。
3. **字段与表设计约定**（与 `infra` 层 `baseRow` / `pgtype` 对齐）：
   - 单主键实体表使用 `id character(36) primary key` 存放 UUID 字符串；
   - 复合主键关联表显式声明 `primary key (col_a, col_b)`（供 `entity.Upsert` 识别冲突目标）；
   - 审计时间戳统一命名为 `create_at int not null` 与 `update_at int not null`（存放 Unix 秒级时间戳）；
   - 低频查询、无需单独建索引的聚合内部附属属性（如盐值、偏好开关）可收纳到 `setting json` 列，对应 `infra` 中的 `pgtype.JSON`；
   - 建表与唯一索引尽量带上 `if not exists`（如 `create table if not exists ...`、`create unique index if not exists ...`）。

```sql
-- +goose Up

create table if not exists accounts (
	id character(36) primary key,
	email varchar(255) not null,
    password text not null,
	setting json,
	create_at int not null,
	update_at int not null
);
create unique index if not exists accounts_email_ukey on accounts(email);
```

---

## 2. 数据库连接与 `bootstrap` 启动组装（`internal/bootstrap`）

### 2.1 进程级 `ctx` 的创建与全链路向下传递

**本仓库现状**：`cmd/server/main.go` 与 E2E 都调用 `bootstrap.New(opt)`。当前构造函数用 `context.Background()` 执行迁移，`main` 在构造后才创建信号上下文传入 `app.Run(ctx)`，HTTP 服务没有设置 `BaseContext`。只扩展业务时保持既有签名。

**新服务目标**：在连接与迁移之前创建信号上下文。若明确要求迁移已有 API，同步更新构造函数、所有调用点及测试，不能只改一端。

```go
// 新服务的 run 函数片段（opt 已加载）
ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
defer stop()
app, err := bootstrap.New(ctx, opt)
if err != nil {
    return fmt.Errorf("initialize server, %w", err)
}
return app.Run(ctx)
```

构造期用 `PingContext(ctx)` 和 `migrate.Execute(ctx, ...)`；运行期将上下文传给 `observer.Start(ctx)` 和日志。若通过 `http.Server.BaseContext` 继承退出信号，请求也会立即取消；要求在途请求自然完成时，将请求生命周期与退出信号分离。关停使用独立且有超时的上下文。

### 2.2 DSN 参数与 `db.Unsafe()` 约定

1. **SQLite 生产 DSN 标准参数**（`getDBDSN`）：
   ```text
   <file>?mode=rwc&_timeout=5000&_journal=WAL&_sync=NORMAL&_encoding=UTF-8&_fk=1
   ```
   开启 WAL 日志模式、外键约束（`_fk=1`）和 5000ms 锁等待超时。
2. **迁移后切换 `db = db.Unsafe()`**：
   在 `migrate.Execute(...)` 执行完毕后、注入 DI 容器之前，调用 `db = db.Unsafe()`，使 `sqlx` 在表后续新增了尚未映射到旧结构体字段的列时不因冗余列报错，保持与 `joyparty/entity` 的兼容行为。

### 2.3 启动迁移、DI 组装与优雅关停顺序

以下是新服务的组装顺序：
1. 校验必填配置项（如 `DBDir`、`HTTP.Addr`）；
2. 调用 `database.NewDB(...)` 建立连接，并立刻挂载 `defer func() { if err != nil { _ = db.Close() } }()` 防止后续初始化失败泄漏连接；
3. 将进程级 `ctx` 传入 `migrate.Execute(ctx, db.DB, migrate.FS, "scripts")` 完成数据库自动升级，随后 `db = db.Unsafe()`；
4. 构造外部客户端（如 `oauth.Clients`）；
5. 构建 `do.Injector`：
   ```go
   injector := do.New(
       do.Eager(db),
       do.Eager(clients),
       infra.Providers,
       app.Providers,
       httpapi.Providers,
   )
   ```
6. 构造带明确超时参数（`ReadHeaderTimeout`、`ReadTimeout`、`WriteTimeout`、`IdleTimeout`）的 `*http.Server`，按第 2.1 节选择请求上下文，Handler 设为 `httpapi.NewHandler(injector)`。

**生命周期分离（方便 E2E 复用）**：
- `Start(ctx) (addr string, err error)`：先 `net.Listen("tcp", a.addr)` 并回写 `a.addr = l.Addr().String()`（使传入 `127.0.0.1:0` 随机端口时调用方能拿到真实监听地址），再启动 `observer.Start(ctx)`，最后在后台 goroutine 执行 `a.server.Serve(l)`。
- `Shutdown() error`：按相反顺序优雅回收——先派生独立超时上下文 `a.server.Shutdown(shutdownCtx)` 排空在途 HTTP 请求，再 `observer.Stop()` 关闭领域事件流，最后 `errors.Join(err, a.db.Close())` 关闭数据库连接。
