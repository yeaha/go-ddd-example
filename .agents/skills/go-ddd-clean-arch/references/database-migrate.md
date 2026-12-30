# 数据库迁移与 Bootstrap 组装范式

> 继续开发时沿用目标模块现有技术栈；以下框架要求不构成换栈指令。

## 目录
- [1. 数据库迁移机制（`internal/migrate`）](#1-数据库迁移机制internalmigrate)
  - [1.1 `embed.FS` + `goose.NewProvider` 执行器](#11-embedfs--goosenewprovider-执行器)
  - [1.2 SQL 脚本命名与编写规范（`internal/migrate/scripts/`）](#12-sql-脚本命名与编写规范internalmigratescripts)
- [2. 数据库连接与 `bootstrap` 启动组装（`internal/bootstrap`）](#2-数据库连接与-bootstrap-启动组装internalbootstrap)
  - [2.1 进程级 `ctx` 的创建与全链路向下传递](#21-进程级-ctx-的创建与全链路向下传递)
  - [2.2 连接参数与行映射](#22-连接参数与行映射)
  - [2.3 启动迁移、DI 组装与优雅关停顺序](#23-启动迁移di-组装与优雅关停顺序)

---

## 1. 数据库迁移机制（`internal/migrate`）

将 SQL 脚本嵌入二进制，生产启动、仓储集成测试和接口测试共用同一套迁移。方言与驱动按目标数据库选择。

### 1.1 `embed.FS` + `goose.NewProvider` 执行器

在 `internal/migrate/migrate.go` 中通过 `//go:embed scripts/*` 导出 `migrate.FS`，用 `goose.NewProvider` 避免修改全局方言。示例以 PostgreSQL 演示单一数据库的选型，使用其他数据库时替换方言和对应的 SQL。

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

	provider, err := goose.NewProvider(goose.DialectPostgres, db, sub)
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

唯一源：`internal/migrate/migrate.go` + `internal/migrate/scripts/0001_init.sql`。文件名匹配 `^[0-9]{4}_[a-z][a-z0-9_]*[.]sql$`，从 0001 顺增且不重号。禁止以 schema.sql 或自写拆句执行器替代。
独立 DDL 直接交付编号脚本或从同源生成；历史数据导出只含数据，不进入 scripts。生产、测试和初始化命令共用 Execute；验证空库升级、再次启动无重复执行、导入后可读。

1. **文件名格式**：`<4位零填充递增序号>_<模块或变更简述>.sql`，例如：
   - `0001_init.sql`
   - `0002_oauth.sql`
   - `0003_add_account_profile.sql`
   **严禁修改或重排已提交的历史迁移文件**；任何表结构演进（加表、加列、加索引）一律新建下一个序号的 `.sql` 文件。
2. **Goose 指令头**：文件首行必须声明 `-- +goose Up`（若包含含分号的复杂存储过程/触发器块，再包裹 `-- +goose StatementBegin` / `-- +goose StatementEnd`）。
3. **字段与表设计**：按实际方言、索引需求与行映射能力选择列类型。以下为账号表设计示例：
   - UUID 可使用数据库原生类型或与驱动兼容的字符串列；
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

**已有服务**：先核对进程入口、应用构造函数和 E2E 的调用方式，确认连接、迁移、请求与后台任务分别继承哪个上下文。局部扩展保持已有启动签名。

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

### 2.2 连接参数与行映射

- 按驱动和部署环境选择连接参数。外部数据库使用目标服务的连接配置，嵌入式文件库再考虑路径、锁等待和日志模式。
- `sqlx` 查询优先明确列名并维护行映射。仅当确需兼容额外列时才使用 `db.Unsafe()`，避免掩盖列名错误。核对生产与测试连接的扫描策略，新增列后验证旧数据仍可读取。

### 2.3 启动迁移、DI 组装与优雅关停顺序

以下是新服务的组装顺序：
1. 校验必填配置项（如数据库连接信息、HTTP 监听地址）；
2. 建立数据库连接，注册初始化失败时的关闭逻辑；
3. 将进程级 `ctx` 传入 `migrate.Execute(ctx, db.DB, migrate.FS, "scripts")` 完成数据库升级；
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
