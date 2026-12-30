# Infra 层代码范式（`internal/infra`）

> 继续开发时沿用目标模块现有技术栈；以下框架要求不构成换栈指令。

## 目录
- [1. Infra 层职责与全局约定](#1-infra-层职责与全局约定)
- [2. 基础行模型与 SQL 方言（`database.go`）](#2-基础行模型与-sql-方言databasego)
- [3. 单主键聚合仓储：`DomainObjectRepository` 范式（`account_repos.go`）](#3-单主键聚合仓储domainobjectrepository-范式account_reposgo)
- [4. 复合主键 / 关联表仓储：`entity.Upsert` + `GetRecord` 范式（`oauth_repos.go`）](#4-复合主键--关联表仓储entityupsert--getrecord-范式oauth_reposgo)
- [5. `UnitOfWork` 事务实现（`uow.go`）](#5-unitofwork-事务实现uowgo)
- [6. 缓存适配器实现（`memory_cache.go`）](#6-缓存适配器实现memory_cachego)
- [7. DI Provider 注册规范（`do.go`）](#7-di-provider-注册规范dogo)

---

## 1. Infra 层职责与全局约定

`internal/infra` 负责实现 `internal/app/adapter` 声明的所有持久化与外部技术端口：

1. 仓储接收 `entity.DB`，使 `*sqlx.DB` 与 `*sqlx.Tx` 可复用 SQL 和行映射。事务还需单独处理缓存，见第 5 节。
2. **行结构体（`*Row`）与领域对象物理隔离**：数据库表结构映射写在包内私有的 `xxxRow` 结构体上，使用 `jackc/pgtype` 类型处理 NULL 与 JSON 序列化，通过 `pkg/database` 辅助函数（`database.SetUUID`、`database.SetText`、`database.SetVarchar`、`database.SetTimestamptz`）赋值。
3. **错误边界**：未命中转为对应领域哨兵；区分第 3 节两种查询 API。其余故障保留错误链，在可补充字段或操作信息时用 `%w` 包装。
4. **预编译查询模板**：每个仓储文件顶部使用 `goqu.T((xxxRow{}).TableName())`、`sqlite().From(tableXxx).Prepared(true)` 和 `goqu.C("col_name")` 预定义表与字段表达式，查询统一生成参数化预编译 SQL（`Prepared(true)`），杜绝字符串拼接 SQL。

---

## 2. 基础行模型与 SQL 方言（`database.go`）

- `init()` 为 `entity.DefaultCacher` 配置默认内存二级缓存（`cache.NewMemoryCache()`）。
- `sqlite = sync.OnceValue(sqliteDialect)` 单例注册并获取开启了 `SupportsConflictUpdateWhere`、`SupportsReturn`、`SupportsWindowFunction` 的 `goqu` SQLite3 方言。
- 以单个 `UUID` 为主键的标准业务表行结构体统一嵌入 `baseRow`，自动获得：
  - `id`（`db:"id,primaryKey"`）、`create_at`（`db:"create_at,refuseUpdate"`）、`update_at`（`db:"update_at"`）；
  - `BeforeInsert`（校验主键已存在并自动写入 `create_at`/`update_at` Unix 秒级时间戳）；
  - `BeforeUpdate`（自动刷新 `update_at`）；
  - `GetID() uuid.UUID` 与 `SetID(uuid.UUID) error`。

```go
type baseRow struct {
	ID       pgtype.UUID `db:"id,primaryKey"`
	CreateAt int64       `db:"create_at,refuseUpdate"`
	UpdateAt int64       `db:"update_at"`
}
```

---

## 3. 单主键聚合仓储：`DomainObjectRepository` 范式（`account_repos.go`）

普通单主键聚合使用 `entity.DomainObjectRepository[ID, *domain.Entity, *entityRow]`；复合键见第 4 节。逐仓储追踪实际读写，如 `entity.GetRecord(ctx, &row, r.db, stmt)`、`r.base.Update(ctx, obj)`。禁止整个仓储只用 `sqlx.GetContext` / `ExecContext`。仅 ORM 无法表达的特定语句或第 5 节隔离需要可局部使用参数化 SQL，说明理由并测试。

`joyparty/entity v0.8.6` 的 `DomainObjectRepository.Create` 和 `Update` 会在行映射前调用模型的 `Validate() error`（若实现）。直接 SQL 等绕过该入口的写路径需在写入前确认已校验完整模型；不要把规则复制到行结构中。

### 3.1 行结构需实现的契约
- `TableName() string`：返回物理表名。
- `CacheOption() entity.CacheOption`（可选但推荐）：配置按主键缓存的 Key（如 `fmt.Sprintf("account:%s", row.GetID())`）与 `Expiration`，`Update` 时 `entity` 库会自动使该 Key 失效。
- `Set(ctx context.Context, d *domain.Entity) error`：将领域实体写入 `row`（注意指针接收者 `*xxxRow`）；多字段赋值错误可用 `errors.Join(...)` 合并返回；扩展元数据可收纳进 `pgtype.JSON` 列（如 `setting` JSON 列承载 `password_salt` 和 `session_salt`）。
- `ToDomainObject() (*domain.Entity, error)`：将 `row` 还原为领域实体。

### 3.2 仓储结构体与构造函数三件套
为兼顾 DI 容器注入、`UnitOfWork` 内部复用与跨包/同包测试，每个仓储统一提供：
1. `XxxRepositoryProvider(injector do.Injector) (adapter.XxxRepository, error)`：从容器取 `*sqlx.DB` 供 `infra.Providers` 注册。
2. `NewXxxRepository(db entity.DB) adapter.XxxRepository`：导出构造函数，接收任意 `entity.DB`。
3. `newXxxDBRepository(db entity.DB) *xxxDBRepository`：包内私有构造。

```go
var (
	tableAccounts  = goqu.T((accountRow{}).TableName())
	selectAccounts = sqlite().From(tableAccounts).Prepared(true)
	colEmail       = goqu.C("email")
)

type accountDBRepository struct {
	db   entity.DB
	base *entity.DomainObjectRepository[uuid.UUID, *domain.Account, *accountRow]
}

func AccountRepositoryProvider(injector do.Injector) (adapter.AccountRepository, error) {
	return newAccountDBRepository(do.MustInvoke[*sqlx.DB](injector)), nil
}

func NewAccountRepository(db entity.DB) adapter.AccountRepository {
	return newAccountDBRepository(db)
}

func newAccountDBRepository(db entity.DB) *accountDBRepository {
	return &accountDBRepository{
		db: db,
		base: entity.NewDomainObjectRepository(
			entity.NewRepository[uuid.UUID, *accountRow](db),
		),
	}
}

// Find 按主键查询（自动走 entity 二级缓存，未找到用 entity.IsNotFound 判定）
func (r *accountDBRepository) Find(ctx context.Context, accountID uuid.UUID) (*domain.Account, error) {
	a, err := r.base.Find(ctx, accountID)
	if entity.IsNotFound(err) {
		return nil, domain.ErrAccountNotFound
	} else if err != nil {
		return nil, err
	}
	return a, nil
}

// FindByEmail 按非主键索引查询（走 goqu + entity.GetRecord，未找到用 sql.ErrNoRows 判定）
func (r *accountDBRepository) FindByEmail(ctx context.Context, email string) (*domain.Account, error) {
	stmt := selectAccounts.Where(colEmail.Eq(email)).Limit(1)

	row := &accountRow{}
	if err := entity.GetRecord(ctx, row, r.db, stmt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.ErrAccountNotFound
		}
		return nil, err
	}
	return row.ToDomainObject()
}

func (r *accountDBRepository) Create(ctx context.Context, account *domain.Account) error {
	return r.base.Create(ctx, account)
}

func (r *accountDBRepository) Update(ctx context.Context, account *domain.Account) error {
	return r.base.Update(ctx, account)
}
```

> **注意区分两种 NotFound 判定**：
> - `r.base.Find(...)` 返回的未命中错误必须用 `entity.IsNotFound(err)` 检查；
> - `entity.GetRecord(...)` 返回的未命中错误必须用 `errors.Is(err, sql.ErrNoRows)` 检查。

---

## 4. 复合主键 / 关联表仓储：`entity.Upsert` + `GetRecord` 范式（`oauth_repos.go`）

当表使用复合主键（例如 `(account_id, vendor)`）或不直接对应单一聚合根时，无需强套 `baseRow` 和 `DomainObjectRepository`：
- 在行结构体上为所有主键列标注 `primaryKey`（如 `db:"account_id,primaryKey"`、`db:"vendor,primaryKey"`），为创建时间标注 `refuseUpdate`；
- 自行实现 `TableName()`、`BeforeInsert(context.Context) error` 和 `BeforeUpdate(context.Context) error` 维护时间戳；
- 写入时直接调用 `entity.Upsert(ctx, row, r.db)`（底层基于 `primaryKey` 标签生成冲突更新语句）；
- 查询单列或行时使用 `selectXxx.Select(colTarget).Where(...).Limit(1)` 配合 `entity.GetRecord(ctx, &dest, r.db, stmt)`。

```go
type oauthRow struct {
	AccountID pgtype.UUID `db:"account_id,primaryKey"`
	Vendor    pgtype.Text `db:"vendor,primaryKey"`
	VendorID  pgtype.Text `db:"vendor_uid"`
	CreateAt  pgtype.Int4 `db:"create_at,refuseUpdate"`
	UpdateAt  pgtype.Int4 `db:"update_at"`
}

func (r *oauthDBRepository) Bind(ctx context.Context, accountID uuid.UUID, vendor, vendorUID string) error {
	row := &oauthRow{}
	if err := row.SetID(oauthID{AccountID: accountID, Vendor: vendor}); err != nil {
		return fmt.Errorf("set oauth id: %w", err)
	} else if err := database.SetText(&row.VendorID, vendorUID); err != nil {
		return fmt.Errorf("set vendor_uid: %w", err)
	}
	return entity.Upsert(ctx, row, r.db)
}
```

---

## 5. `UnitOfWork` 事务实现（`uow.go`）

`unitOfWork` 借助 `entity.TransactionX(ctx, u.db, func(txDB entity.DB) error { ... })` 开启事务，并在回调内用同一个事务句柄 `txDB` 构造所有子仓储：

- 回调失败时回滚并保留错误链；回调成功后仍须检查提交错误。
- 每当新增一个需要在事务中使用的 `Repository`，除了在 `adapter.Repositories` 接口添加方法外，必须在 `unitOfWork.Do` 构造 `&repositories{...}` 时传入绑定了事务 `db` 的实例。

**事务与缓存隔离**：`joyparty/entity v0.8.6` 的 `Load` 对实现 `Cacheable` 的行先读缓存、未命中后回填；即使传入 `*sqlx.Tx` 也不会自动绕过。`TransactionX` 只回滚数据库。

- 对启用共享缓存的表，事务内读走同一 `tx` 的直接查询（例如 `entity.GetRecord`），不读写共享缓存。写路径同样检查库的自动失效行为；需要时采用无缓存行映射或直接 SQL。
- 记录事务修改的键，仅在 `TransactionX` 成功提交后失效；回滚丢弃待处理键。不要临时改进程级 `entity.DefaultCacher`。若要求强一致且无法处理并发回填，相关读取直接走数据库。
- 下例只展示事务句柄装配。当前 `newAccountDBRepository(db)` 仍可能使用共享缓存；新增事务内主键读取前先实现上述旁路并补 [回滚回归测试](testing.md)。

```go

type unitOfWork struct {
	db *sqlx.DB
}

func UnitOfWorkProvider(injector do.Injector) (adapter.UnitOfWork, error) {
	return NewUnitOfWork(do.MustInvoke[*sqlx.DB](injector)), nil
}

func NewUnitOfWork(db *sqlx.DB) adapter.UnitOfWork {
	return &unitOfWork{db: db}
}

func (u *unitOfWork) Do(ctx context.Context, fn func(ctx context.Context, repos adapter.Repositories) error) error {
	return entity.TransactionX(ctx, u.db, func(db entity.DB) error {
		return fn(ctx, &repositories{
			accounts: newAccountDBRepository(db),
			oauths:   &oauthDBRepository{db: db},
		})
	})
}
```

---

## 6. 缓存适配器实现（`memory_cache.go`）

实现 `adapter.Cacher` 接口（无论是 `patrickmn/go-cache` 本地缓存还是未来的 Redis 实现），**Key 不存在或已过期时统一返回 `domain.ErrMissingCache`**，使上层（如 `OauthTokenService`）无需感知底层缓存客户端类型即可统一做语义转换：

```go
func (mc *memoryCache) Get(_ context.Context, key string) ([]byte, error) {
	if v, ok := mc.values.Get(key); ok {
		return v.([]byte), nil
	}
	return nil, domain.ErrMissingCache
}
```

---

## 7. DI Provider 注册规范（`do.go`）

`internal/infra/do.go` 集中导出 `var Providers = do.Package(...)`：
- **关键细节**：`samber/do/v2` 按**精确的 Go 类型**索引依赖。因为 `app` 层通过 `` `do:""` `` 请求的是 `adapter.AccountRepository`、`adapter.UnitOfWork`、`adapter.Cacher` 等**接口类型**，所以 `infra` 的 Provider 函数返回值或 `do.Eager(...)` 入参静态类型**必须是 `adapter.Xxx` 接口类型**，而不是 `*accountDBRepository` 具体指针。

```go
var Providers = do.Package(
	do.Eager(NewMemoryCache()), // NewMemoryCache() 返回静态类型 adapter.Cacher

	do.Lazy(AccountRepositoryProvider), // 返回 (adapter.AccountRepository, error)
	do.Lazy(OauthRepositoryProvider),   // 返回 (adapter.OauthRepository, error)
	do.Lazy(UnitOfWorkProvider),        // 返回 (adapter.UnitOfWork, error)
)
```
