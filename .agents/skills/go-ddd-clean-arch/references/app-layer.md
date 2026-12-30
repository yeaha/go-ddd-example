# App 业务层代码范式（`internal/app`）

> 继续开发时沿用目标模块现有技术栈；以下框架要求不构成换栈指令。

## 目录
- [1. 业务层内部结构与职责边界](#1-业务层内部结构与职责边界)
- [2. Adapter：技术隔离与依赖反转（`internal/app/adapter`）](#2-adapter技术隔离与依赖反转internalappadapter)
  - [2.1 Repository 与外部组件接口](#21-repository-与外部组件接口)
  - [2.2 `UnitOfWork` 事务边界](#22-unitofwork-事务边界)
- [3. Handler：业务层唯一对外入口（`internal/app/handler`）](#3-handler业务层唯一对外入口internalapphandler)
  - [3.1 单一职责与唯一 `Handle` 方法规范](#31-单一职责与唯一-handle-方法规范)
  - [3.2 范式 A：常规 Handler](#32-范式-a常规-handler)
  - [3.3 范式 B：带 `UnitOfWork` 事务与事件后置发布的 Handler](#33-范式-b带-unitofwork-事务与事件后置发布的-handler)
- [4. Service：高内聚与可复用的内部服务（`internal/app/internal/service`）](#4-service高内聚与可复用的内部服务internalappinternalservice)
  - [4.1 设计目的与 `internal` 可见性隔离](#41-设计目的与-internal-可见性隔离)
  - [4.2 DI 注入与事务内构造双模式](#42-di-注入与事务内构造双模式)
- [5. Event：业务/领域事件发布（`internal/app/event`）](#5-event业务领域事件发布internalappevent)
- [6. 依赖注入注册（`internal/app/do.go`）](#6-依赖注入注册internalappdogo)

---

## 1. 业务层内部结构与职责边界

从表现层的 `handler.Handle` 跟踪用例。先区分纯领域计算、跨用例步骤和真正的外部 I/O，再选择下述端口、服务和事件；不为转发一次调用额外建层。

---

## 2. Adapter：技术隔离与依赖反转（`internal/app/adapter`）

业务层绝不直接导入 `sqlx`、`go-cache`、`entity` 等技术库，一切外部存储与基础设施能力均在独立的 `internal/app/adapter` package 中抽象为接口。

### 2.1 Repository 与外部组件接口

- 所有涉及 I/O 的接口方法首参均为 `ctx context.Context`。
- 方法签名只使用 Go 基础类型、`uuid.UUID`、`time.Duration` 或 `domain` 模型，不暴露任何底层驱动类型或数据表行结构。

```go
// internal/app/adapter/repository.go
type AccountRepository interface {
	Find(ctx context.Context, accountID uuid.UUID) (*domain.Account, error)
	FindByEmail(ctx context.Context, email string) (*domain.Account, error)
	Create(ctx context.Context, account *domain.Account) error
	Update(ctx context.Context, account *domain.Account) error
}

type OauthRepository interface {
	Bind(ctx context.Context, accountID uuid.UUID, vendor, vendorUID string) error
	Find(ctx context.Context, vendor, vendorUID string) (uuid.UUID, error)
}
```

```go
// internal/app/adapter/cache.go
type Cacher interface {
	Put(ctx context.Context, key string, value []byte, ttl time.Duration) error
	Get(ctx context.Context, key string) (value []byte, err error)
	Delete(ctx context.Context, key string) error
}
```

### 2.2 `UnitOfWork` 事务边界

当一次业务操作需要跨多个仓储在同一个事务内原子提交或回滚时，通过 `adapter.UnitOfWork` 编排，使业务层无需感知事务句柄（`*sqlx.Tx`）：
- `Repositories` 汇集一次事务内可用的全部仓储；新增需参与事务的仓储时，同步扩展该接口与 `infra` 层的 `unitOfWork`。
- `Do` 的回调 `fn` 返回错误时整体回滚，返回 `nil` 时提交。

```go
// internal/app/adapter/uow.go
type Repositories interface {
	Accounts() AccountRepository
	Oauths() OauthRepository
}

type UnitOfWork interface {
	Do(ctx context.Context, fn func(ctx context.Context, repos Repositories) error) error
}
```

---

## 3. Handler：业务层唯一对外入口（`internal/app/handler`）

### 3.1 单一职责与唯一 `Handle` 方法规范

1. **单一职责（一用例一 Handler，不要求一文件）**：
   - 同一领域模型的简单 CRUD 可同文件，如 `repo_crud.go` 中的 `GetRepoHandler` 和 `ListReposHandler`。各自保留独立类型和 `Handle`；不要合成多方法的 `RepoHandler`。涉及跨仓储事务、事件或复杂编排的用例单独拆文件。
2. **原则上只暴露唯一的公开方法 `Handle`**：
   - 方法名固定为 `Handle`，签名为 `Handle(ctx context.Context, args <Cmd>) (<Result>, error)`（若入参仅为单个基础类型或领域对象，如 `payload string` 或 `account *domain.Account`，可直接作为第二参数传入）。
   - 辅助拆分的子步骤一律定义为包内私有方法（小写开头，如 `findAccount`、`handle`）。
3. **用例边界**：例如注册后需要登录时，复用 `SessionTokenService.Generate` 而不是调用登录 Handler，避免嵌套事务和重复发事件。
4. **参数结构体约定**：
   - 与 Handler 同文件定义同名命令结构体（去掉 `Handler` 后缀，如 `ChangePassword`、`VerifyOauth`）。
   - 参数结构体将必填、范围和跨字段完整性检查封装为 `Validate() error`，不修改参数、不做 I/O。HTTP、MCP、定时任务等入口组装完整参数后先校验，失败不得调用 `Handle`。依赖外部状态的判断留在用例，领域不变量由领域模型维护。
   - 允许携带 `json` 与 `validate` 标签供表现层直接扫描入参；但由表现层从认证上下文/路由构造注入、**禁止客户端从请求体传入**的字段（如 `Account *domain.Account`、`Client oauth.Client`、`Query url.Values`）必须标注 `json:"-"`。
5. **依赖声明**：用带 `do:""` 标签的导出字段注入 `adapter.*` 接口或 `*service.*`。

### 3.2 范式 A：常规 Handler

```go
// ChangePassword 替换密码参数
type ChangePassword struct {
	Account     *domain.Account `json:"-"` // 由表现层认证上下文注入
	NewPassword string          `json:"new_password"`
	OldPassword string          `json:"old_password"`
}

func (a ChangePassword) Validate() error {
	if a.Account == nil || a.OldPassword == "" || a.NewPassword == "" {
		return errors.New("修改密码参数不完整")
	}
	return nil
}

// ChangePasswordHandler 替换密码用例（对外仅暴露 Handle）
type ChangePasswordHandler struct {
	Accounts adapter.AccountRepository `do:""`
}

func (h *ChangePasswordHandler) Handle(ctx context.Context, args ChangePassword) error {
	account := args.Account
	if !account.ComparePassword(args.OldPassword) {
		return fmt.Errorf("compare old password, %w", domain.ErrWrongPassword)
	} else if err := account.SetPassword(args.NewPassword); err != nil {
		return fmt.Errorf("set new password, %w", err)
	} else if err := h.Accounts.Update(ctx, account); err != nil {
		return fmt.Errorf("save account, %w", err)
	}
	return nil
}
```

### 3.3 范式 B：带 `UnitOfWork` 事务与事件后置发布的 Handler

- **事务内只用事务绑定的仓储**：在 `h.UoW.Do` 回调内部，所有仓储都必须从回调参数 `repos` 获取；若要调用 `internal/service`，使用 `service.NewXxxService(repos.Xxx())` 传入事务仓储构造临时实例。
- **事务提交后再发布事件**：在事务回调内仅用切片暂存待发事件（`var events []any`），等 `h.UoW.Do(...)` 成功返回 `nil` 后再调用 `event.Publish(events...)`，避免事务回滚但事件已发出的不一致。
- 事务句柄不隔离进程缓存。涉及主键读写时，核对 [Infra 事务与缓存](infra-layer.md)；回滚需验证数据库和缓存。以下 `h.handle` 只接收事务依赖，负责创建或验证账号、绑定身份并返回待发事件。

```go
type RegisterWithOauthHandler struct {
	UoW        adapter.UnitOfWork           `do:""`
	Session    *service.SessionTokenService `do:""`
	OauthToken *service.OauthTokenService   `do:""`
}

func (h *RegisterWithOauthHandler) Handle(ctx context.Context, args RegisterWithOauth) (account *domain.Account, sessionToken string, err error) {
	vendorUser, err := h.OauthToken.Retrieve(ctx, args.OauthToken)
	if err != nil {
		return nil, "", fmt.Errorf("retrieve vendor account from cache, %w", err)
	}

	var events []any
	if err = h.UoW.Do(ctx, func(ctx context.Context, repos adapter.Repositories) (err error) {
		account, events, err = h.handle(
			ctx, args, vendorUser,
			service.NewAccountService(repos.Accounts()),
			repos.Oauths(),
		)
		return err
	}); err != nil {
		return nil, "", err
	}

	event.Publish(events...)

	sessionToken, err = h.Session.Generate(ctx, account)
	if err != nil {
		return nil, "", fmt.Errorf("generate session token, %w", err)
	}
	event.Publish(event.Login{Account: account})
	return account, sessionToken, nil
}
```

---

## 4. Service：高内聚与可复用的内部服务（`internal/app/internal/service`）

### 4.1 设计目的与 `internal` 可见性隔离

`service` 不是每个 Handler 都要套一层的透传壳，仅在满足以下任一目的时引入：
1. **高内聚**：围绕某个独立业务机制的一组紧密关联操作与内部数据结构，聚合成一个 Service 比散落在各 Handler 更清晰（例如 `SessionTokenService` 内聚了会话凭证生成、续期、吊销、验签解析及 `SessionToken` 过期/续期策略；`OauthTokenService` 内聚了三方临时凭证的序列化存取与缓存错误转换）。
2. **可复用**：被多个 `Handler` 或其他 `Service` 共同调用的业务子流程（例如 `AccountService` 的 `Authorize` 与 `Create` 同时被邮箱登录/注册和 OAuth 绑定/注册复用）。

由 `internal/app/do.go` 注册；只有 Handler 和其他内部服务调用。`app/internal` 的编译期保护范围是 `app` 目录树，子包之间的职责仍靠评审约束。

### 4.2 DI 注入与事务内构造双模式

- 常规场景：字段声明为导出接口并带 `` `do:""` ``（如 `Accounts adapter.AccountRepository`、`Cache adapter.Cacher`，或组合其他 `*service.XxxService`），由 DI 容器自动注入。
- 事务场景：若该 Service 需要在 `UnitOfWork.Do` 内部被调用，提供显式构造函数 `NewXxxService(repos...) *XxxService` 接收事务绑定的仓储：

```go
type AccountService struct {
	Accounts adapter.AccountRepository `do:""`
}

func NewAccountService(accounts adapter.AccountRepository) *AccountService {
	return &AccountService{Accounts: accounts}
}

func (s *AccountService) Authorize(ctx context.Context, email, password string) (*domain.Account, error) {
	account, err := s.Accounts.FindByEmail(ctx, domain.NormalizeEmail(email))
	if err != nil {
		return nil, err
	} else if !account.ComparePassword(password) {
		return nil, domain.ErrWrongPassword
	}
	return account, nil
}
```

---

## 5. Event：业务/领域事件发布（`internal/app/event`）

- `types.go` 定义值类型事件结构体（如 `event.Register{Account: account}`、`event.Login{Account: account}`）。
- `stream.go` 基于 `pkg/events` 维护进程内事件流，对 `handler` 提供 `event.Publish(events ...any)`，对 `presentation/observer` 暴露 `event.Stream` 供异步订阅副作用（如发邮件）。
- 进程内事件不保证持久投递。通知或会话生成在提交后失败，不能声称数据库已回滚；只有会话生成成功才发送登录事件。

---

## 6. 依赖注入注册（`internal/app/do.go`）

所有 `service` 与 `handler` 统一在 `internal/app/do.go` 中通过 `do.Lazy(do.InvokeStruct[*T])` 注册到 `app.Providers`：

```go
var Providers = do.Package(
	do.Lazy(do.InvokeStruct[*service.AccountService]),
	do.Lazy(do.InvokeStruct[*service.OauthTokenService]),
	do.Lazy(do.InvokeStruct[*service.SessionTokenService]),

	do.Lazy(do.InvokeStruct[*handler.AuthorizeHandler]),
	do.Lazy(do.InvokeStruct[*handler.ChangePasswordHandler]),
	do.Lazy(do.InvokeStruct[*handler.LoginWithEmailHandler]),
	do.Lazy(do.InvokeStruct[*handler.LogoutHandler]),
	do.Lazy(do.InvokeStruct[*handler.RegisterHandler]),
	do.Lazy(do.InvokeStruct[*handler.RegisterWithOauthHandler]),
	do.Lazy(do.InvokeStruct[*handler.VerifyOauthHandler]),
)
```
