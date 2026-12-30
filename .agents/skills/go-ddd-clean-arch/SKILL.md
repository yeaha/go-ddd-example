---
name: go-ddd-clean-arch
description: "Go DDD 与 Clean Architecture 服务端开发及代码评审规范。新建或扩展采用该架构的 Go 服务时使用，包括目录与依赖设计、领域建模、业务用例与内部服务、Repository 和 UnitOfWork、事务与事件、HTTP 接口、异步订阅、数据库迁移、依赖注入及分层测试。即使仅修改其中一层，也应加载本技能并按需读取对应参考文档。"
---

# Go DDD 与 Clean Architecture

## 适用范围

- **新建服务**：按下述团队技术栈选型，只创建当前用例需要的层。
- **旧服务彻底重写**：仅在明确要求整体重写时，对重写范围按新服务规范实施；保留约定的外部契约，不扩大到同仓其他服务。
- **已有服务继续开发**（新增功能、模块、仓储、修复、局部重构）：默认沿用目标模块的技术栈和目录。先读 `go.mod`、相邻实现和测试，以实际调用为准。已有 GORM 就继续用 GORM，不另引 `joyparty/entity`，也不改造存量仓储。
- 以上选择优先于参考中的框架要求。继续开发时，ORM、迁移、测试、路由和 DI 均遵循现有约定；仅对明确指定的部分换栈。确无先例时才按需采用团队选型。设计和委派时传递所选模式及技术栈，分层、参数校验与事务隔离仍须遵守。
- Go 片段省略导入和辅助实现。示例中的业务模型、接口路径、错误码和数据库方言仅用于说明模式；先核对目标服务的契约、依赖版本与实际入口，再适配并编译验证。

## 设计和委派前确认（仅新建、彻底重写）

先列出测试包、仓储构造签名和迁移路径，再写方案或分工。每个子任务附相关参考路径、下列适用约束及验收证据。与明确项目限制冲突时列出冲突和范围，不静默降级。

- 目标服务全部 Go 测试用 Ginkgo v2 + Gomega，包含存量黑盒、工具和迁移测试。每包一个 suite；普通 TestXxx 用例为零。
- 数据库集成测试和接口测试需要外部数据库、Redis 等服务时，由 Go 测试代码用 `github.com/ory/dockertest/v3` 或同类库启动并回收测试容器。设计时列出所需服务及初始化、隔离和清理方式。
- 每个业务数据库仓储用 joyparty/entity 实际读写，接收 entity.DB，配合 goqu；UoW 用 entity.TransactionX。仅 sqlx 或仅声明依赖不合格。
- internal/migrate/migrate.go 嵌入 scripts/*.sql，用 Goose Provider；首份 scripts/0001_init.sql，首行 `-- +goose Up`。独立交付 DDL 不另维护副本。

## 按需加载

开发或评审前按实际改动和调用链选择下表中的参考。跨层就读多项；只改一层不走完整建项流程。

| 涉及的工作 | 参考 |
| --- | --- |
| 实体、值对象、业务校验、状态计算、哨兵错误 | [Domain](references/domain-layer.md) |
| 端口、Handler、内部 Service、事务编排、事件发布、App DI | [App](references/app-layer.md) |
| 路由、身份、请求校验、响应、错误码、异步订阅 | [HTTP 与表现层](references/http-and-presentation.md) |
| 仓储、行映射、缓存、事务实现、Infra DI | [Infra](references/infra-layer.md) |
| SQL 演进、连接、启动上下文、组装与关停 | [数据库迁移与 Bootstrap](references/database-migrate.md) |
| 单测、数据库集成测试、接口测试与 E2E、测试容器、验证命令 | [分层测试](references/testing.md) |

## 依赖与职责

```text
cmd/server → internal/bootstrap → {option, migrate, infra, app, presentation}
presentation/{httpapi,observer} → app/{handler,event} → domain
app/handler → app/internal/service → app/adapter → domain
infra → app/adapter（实现端口）
```

- `internal/domain` 只维护业务数据和不变量，不依赖外层。实体、聚合根和值对象尽量实现 `Validate() error`，用代码显式固定数据完整性约束。`app/adapter` 定义存储等端口，使多个领域包不必反向导入仓储。
- 表现层经 `app/handler` 执行业务。一用例一 Handler，互不调用；同模型简单 CRUD 可同文件。调用方先执行参数结构体的 `Validate() error`，通过后才调用 `Handle`；共享流程或内聚机制放在 `app/internal/service`，由 Go 的 `internal` 边界隔离。
- `infra` 实现端口并转换行模型和底层错误。事务只用回调提供的仓储，隔离共享缓存，提交成功后才发布事件。
- `bootstrap` 作为组合根连接各层并管理生命周期。无业务语义的通用组件放入 `pkg/` 下的具名子包。

## 错误与日志

能补充动作、对象或失败阶段时用 `fmt.Errorf("动作, %w", err)`；纯透传及首次产生的领域哨兵可直接返回。调用方用 `errors.Is` / `errors.As`，不依赖错误字符串。

中间层不对继续返回的错误重复记日志。HTTP 由 `recoverer`、进程启动由 `main`、事件投递与消费由各自出口记录；确实吞掉故障做降级时，在降级点记录。不要记录密码、凭证或完整请求体。

## 新服务默认技术栈

- **依赖注入**：`github.com/samber/do/v2`（各层暴露 `var Providers = do.Package(...)`，结构体字段使用 `` `do:""` `` 标签配合 `do.Lazy(do.InvokeStruct[*T])` 注入）。
- **HTTP 与校验**：`github.com/go-chi/chi/v5`（路由）、`github.com/gorilla/schema`（Query/Form 解码，复用 `json` tag）、`github.com/go-playground/validator/v10`（参数校验）。
- **数据库与 ORM（必用）**：`github.com/jmoiron/sqlx`、`github.com/joyparty/entity`（泛型仓储、二级缓存与 `TransactionX`）、`github.com/doug-martin/goqu/v9`（SQL 构造）、`github.com/jackc/pgtype`（空值安全列映射）。
- **数据库迁移**：`github.com/pressly/goose/v3` + 标准库 `embed.FS`。
- **事件流与本地缓存**：`github.com/reactivex/rxgo/v2`（进程内响应式事件流）、`github.com/patrickmn/go-cache`。
- **配置与日志**：`github.com/BurntSushi/toml`、标准库 `log/slog`（封装于 `pkg/logger`，通过 `context.Context` 传递请求级字段）。
- **测试套件**：`github.com/onsi/ginkgo/v2`（通过 `go.mod` `tool` 指令管理 CLI）、`github.com/onsi/gomega`、`github.com/gavv/httpexpect/v2`（REST 接口测试优先搭配 Ginkgo 使用）。

## 开发与验收

1. 明确行为、兼容性和失败条件，先找可复用实现。按需求选做：新增迁移 → 领域规则 → 端口及实现 → 用例 → 协议与订阅。
2. 核对受影响的调用方、事务仓储、Provider、错误映射与测试；不为未涉及的层生成占位代码。
3. 先跑相关包，再按实际 Makefile 跑全量及 E2E（无目标时用 `go test -count=1 ./...`）。继续开发按现有约定验证变更，不把不同选型判为缺陷。新建或彻底重写另验收：逐包报 suite/普通用例数，逐仓储列 ORM 调用和 SQL 例外，列迁移文件及启动/测试入口。检查 DI、分层和回滚。未通过或未验证不得声称合规。

## 代码评审

1. 沿变更的调用链核对依赖方向、业务职责、事务与缓存、事件时序、错误传递、DI 注册及测试覆盖；仅凭命名或目录不能认定缺陷。
2. 区分功能缺陷、团队规范偏差和可选改进，按影响排序。每项给出文件位置、触发条件、可观察后果、最小修复与验证方式。仅评审时不修改代码。
