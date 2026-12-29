---
name: go-ddd-clean-arch
description: "Go DDD 与 Clean Architecture 服务端开发及代码评审规范。新建或扩展采用该架构的 Go 服务时使用，包括目录与依赖设计、领域建模、业务用例与内部服务、Repository 和 UnitOfWork、事务与事件、HTTP 接口、异步订阅、数据库迁移、依赖注入及分层测试。即使仅修改其中一层，也应加载本技能并按需读取对应参考文档。"
---

# Go DDD 与 Clean Architecture

## 适用范围

- **已有服务**：先读 `go.mod`、相邻实现和测试，确认真实签名、协议及验证命令。沿用现有技术栈和目录；局部需求不顺带迁移框架、启动 API 或历史数据。发现规范偏差时说明影响，另列迁移建议。
- **新建服务**：按下述团队约定选型，只创建当前用例需要的层。参考中的账号、SQLite 和 OAuth 是示例，不是必建模块。
- 文档中的 Go 代码默认是模式片段，省略导入、辅助函数与无关字段。按目标模块路径和锁定版本实现，编译验证，不把示例视为现成文件。

## 按需加载

开发或评审前按实际改动和调用链选择下表中的参考。跨层就读多项；只改一层不走完整建项流程。

| 涉及的工作 | 参考 |
| --- | --- |
| 实体、值对象、业务校验、状态计算、哨兵错误 | [Domain](references/domain-layer.md) |
| 端口、Handler、内部 Service、事务编排、事件发布、App DI | [App](references/app-layer.md) |
| 路由、身份、请求校验、响应、错误码、异步订阅 | [HTTP 与表现层](references/http-and-presentation.md) |
| 仓储、行映射、缓存、事务实现、Infra DI | [Infra](references/infra-layer.md) |
| SQL 演进、连接、启动上下文、组装与关停 | [数据库迁移与 Bootstrap](references/database-migrate.md) |
| 单测、仓储集成测试、E2E、验证命令 | [分层测试](references/testing.md) |

## 依赖与职责

```text
cmd/server → internal/bootstrap → {option, migrate, infra, app, presentation}
presentation/{httpapi,observer} → app/{handler,event} → domain
app/handler → app/internal/service → app/adapter → domain
infra → app/adapter（实现端口）
```

- `internal/domain` 只维护业务数据和不变量，不依赖外层。实体、聚合根和值对象尽量实现 `Validate() error`，用代码显式固定数据完整性约束。`app/adapter` 定义存储等端口，使多个领域包不必反向导入仓储。
- 表现层经 `app/handler` 执行业务。一个用例一个 `Handle`，Handler 不互调；共享流程或内聚机制放在 `app/internal/service`，由 Go 的 `internal` 边界隔离。
- `infra` 实现端口并转换行模型和底层错误。事务只用回调提供的仓储，隔离共享缓存，提交成功后才发布事件。
- `bootstrap` 作为组合根连接各层并管理生命周期。无业务语义的通用组件放入 `pkg/` 下的具名子包。

## 错误与日志

能补充动作、对象或失败阶段时用 `fmt.Errorf("动作, %w", err)`；纯透传及首次产生的领域哨兵可直接返回。调用方用 `errors.Is` / `errors.As`，不依赖错误字符串。

中间层不对继续返回的错误重复记日志。HTTP 由 `recoverer`、进程启动由 `main`、事件投递与消费由各自出口记录；确实吞掉故障做降级时，在降级点记录。不要记录密码、凭证或完整请求体。

## 新服务默认技术栈

- **依赖注入**：`github.com/samber/do/v2`（各层暴露 `var Providers = do.Package(...)`，结构体字段使用 `` `do:""` `` 标签配合 `do.Lazy(do.InvokeStruct[*T])` 注入）。
- **HTTP 与校验**：`github.com/go-chi/chi/v5`（路由）、`github.com/gorilla/schema`（Query/Form 解码，复用 `json` tag）、`github.com/go-playground/validator/v10`（参数校验）。
- **数据库与 ORM 辅助**：`github.com/jmoiron/sqlx`、`github.com/joyparty/entity`（泛型仓储、二级缓存与 `TransactionX`）、`github.com/doug-martin/goqu/v9`（SQL 构造）、`github.com/jackc/pgtype`（空值安全列映射）。
- **数据库迁移**：`github.com/pressly/goose/v3` + 标准库 `embed.FS`。
- **事件流与本地缓存**：`github.com/reactivex/rxgo/v2`（进程内响应式事件流）、`github.com/patrickmn/go-cache`。
- **配置与日志**：`github.com/BurntSushi/toml`、标准库 `log/slog`（封装于 `pkg/logger`，通过 `context.Context` 传递请求级字段）。
- **测试套件**：`github.com/onsi/ginkgo/v2`（通过 `go.mod` `tool` 指令管理 CLI）、`github.com/onsi/gomega`、`github.com/gavv/httpexpect/v2`（E2E HTTP 断言）。

## 开发与验收

1. 明确行为、兼容性和失败条件，先找可复用实现。按需求选做：新增迁移 → 领域规则 → 端口及实现 → 用例 → 协议与订阅。
2. 核对受影响的调用方、事务仓储、Provider、错误映射与测试；不为未涉及的层生成占位代码。
3. 先跑相关包测试；完整特性在本仓库运行 `make test && make test-e2e`。交付时说明实际结果、未验证项和剩余风险。

## 代码评审

1. 沿变更的调用链核对依赖方向、业务职责、事务与缓存、事件时序、错误传递、DI 注册及测试覆盖；仅凭命名或目录不能认定缺陷。
2. 区分功能缺陷、团队规范偏差和可选改进，按影响排序。每项给出文件位置、触发条件、可观察后果、最小修复与验证方式。仅评审时不修改代码。
