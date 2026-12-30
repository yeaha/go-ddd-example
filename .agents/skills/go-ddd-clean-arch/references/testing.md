# 各层测试代码范式

> 继续开发时沿用目标模块现有技术栈；以下框架要求不构成换栈指令。

## 目录
- [1. 全局测试工具链、分层分工与不重复原则](#1-全局测试工具链分层分工与不重复原则)
- [2. Ginkgo 套件入口与通用写法约定](#2-ginkgo-套件入口与通用写法约定)
- [3. Domain 领域层测试范式（纯单元测试）](#3-domain-领域层测试范式纯单元测试)
- [4. App 业务层测试范式（聚焦 Service 纯逻辑；E2E 已覆盖的 Handler 不再重复测）](#4-app-业务层测试范式聚焦-service-纯逻辑e2e-已覆盖的-handler-不再重复测)
- [5. HTTP 层单元测试范式（`httptest` + `DescribeTable`）](#5-http-层单元测试范式httptest--describetable)
- [6. Infra 层集成测试范式（事务内执行，确保零副作用零残留）](#6-infra-层集成测试范式事务内执行确保零副作用零残留)
  - [6.1 `infra_suite_test.go` 五项核心机制](#61-infra_suite_testgo-五项核心机制)
  - [6.2 数据库仓储测试（强制在 `beginTestTx()` 事务中执行）](#62-数据库仓储测试强制在-begintesttx-事务中执行)
  - [6.3 特例：`UnitOfWork` 自身测试（真实提交/回滚 + 强制 `DeferCleanup` 零残留）](#63-特例unitofwork-自身测试真实提交回滚--强制-defercleanup-零残留)
- [7. E2E 端到端测试范式（`test/e2e` 进程内真实服务 + `httpexpect`）](#7-e2e-端到端测试范式teste2e-进程内真实服务--httpexpect)

---

## 1. 全局测试工具链、分层分工与不重复原则

新建或彻底重写的服务统一使用 **Ginkgo v2**（BDD 测试框架，通过 `go.mod` 的 `tool github.com/onsi/ginkgo/v2/ginkgo` 托管版本）+ **Gomega**（断言库）。REST 接口测试优先在 Ginkgo 的 `It` 中用 `github.com/gavv/httpexpect/v2` 发请求并断言状态码及响应内容（见 §7.1），如 `newExpect().GET("/session").Expect().Status(http.StatusUnauthorized)`。协议组件单测仍可用 `httptest`。

彻底重写先枚举目标服务所有 `*_test.go`（包括 test/、CLI 和导出工具），逐包保留旧场景与断言。仅 `<pkg>_suite_test.go` 可有一个 `TestXxx(t *testing.T)`，只注册失败处理和 RunSpecs。测试逻辑用 `It` / `DescribeTable`；TestMain 初始化迁到套件钩子，辅助函数用 GinkgoHelper。
例：`TestExportImport` → `It("导出数据导入新库后可读", func() { ... })`；禁止在已有 suite 旁新增普通 TestXxx。仅生产禁止第三方依赖时验证产物依赖；若测试也受限，先明确授权范围。

### 各层测试边界与反冗余原则
- **Domain 层**：100% 纯单元测试，细致覆盖领域模型不变量与各种数据计算边界（edge cases）。
- **App 业务层**：优先测试可独立验证的 Service 逻辑和 E2E 难触达的编排分支。
- **HTTP 层**：仅针对通用协议组件（如 `scanRequest`）做表驱动单测，不为 Controller 接口重复造 Mock Handler 测试。
- **Infra 层**：针对真实数据库验证 SQL 读写、二级缓存命中与失效；**所有数据库仓储集成测试必须放在数据库事务（`beginTestTx()`）中执行并在用例结束时无条件回滚，配合缓存重置，确保测试执行前后无副作用、无数据残留**。
- **E2E 层**：除非用户明确要求，**E2E 测试主要覆盖 happy path 与常见业务/协议错误**（如基本参数校验失败、未登录、典型业务冲突），**不追求穷举细碎的 edge case**（细碎边界下沉到 Domain / Service / HTTP 基础组件单测中低成本验证）。

- **运行全部内部单测与 Infra 集成测试（多进程并发 + 全随机顺序）**：
  ```bash
  make test
  # 等价于: go tool ginkgo -r -p --randomize-all --randomize-suites --keep-going --no-color ./internal/
  ```
- **运行端到端黑盒 API 测试**：
  ```bash
  make test-e2e
  # 等价于: go tool ginkgo -r -p --randomize-all --randomize-suites --keep-going --timeout=2m --succinct --no-color ./test/e2e/
  ```
- **定向跑单个包**：`go tool ginkgo -p ./internal/infra/` 或 `go test ./internal/domain/...`。

> **并发与随机约束**：由于默认开启 `-p`（多进程并行）和 `--randomize-all`，**任何测试严禁依赖用例执行先后顺序，严禁共享未隔离的可变全局状态或固定唯一键（如跨进程写死同一个邮箱而不回滚）**。

---

## 2. Ginkgo 套件入口与通用写法约定

1. **同包白盒测试**：各层内部测试统一使用同包名（如 `package domain`、`package service`、`package infra`、`package httpapi`），以便直接覆盖未导出的核心编排细节（如 `encode/decode`、`scanRequest`、`newAccountDBRepository`）；只有 `test/e2e` 作为独立黑盒包 `package e2e`。
2. **Suite 引导文件**：每个含测试的包下放置一个 `<pkg>_suite_test.go`，点导入（dot-import）`ginkgo/v2` 与 `gomega`：
   ```go
   package domain

   import (
       "testing"

       . "github.com/onsi/ginkgo/v2"
       . "github.com/onsi/gomega"
   )

   func TestDomain(t *testing.T) {
       RegisterFailHandler(Fail)
       RunSpecs(t, "Domain Suite")
   }
   ```
3. **辅助函数必须标注 `GinkgoHelper()`**：所有在测试内封装的构造器或断言辅助函数（如 `newAccount`、`createAccount`、`beginTestTx`、`expectErrno`），第一行统一写 `GinkgoHelper()`，保证断言失败时报错行号指向调用处而非辅助函数内部。

---

## 3. Domain 领域层测试范式（纯单元测试）

领域层只有纯粹的领域模型与数据逻辑，跟 `Repository`、`App Service` 没有任何关系，因此 **`internal/domain/*_test.go` 全部都是纯粹的单元测试**——零 I/O、零数据库、零 Mock：

直接构造对象调用 `Validate()`，不只通过构造器或 Setter 间接测试。覆盖合法边界、每条约束的失败分支和跨字段冲突，断言具体领域错误及校验前后状态不变。

例如已有 `Account.SetEmail`：

```go
It("拒绝无效邮箱且不改动原值", func() {
    a := &Account{Email: "old@example.com"}
    Expect(a.SetEmail("not-an-email")).To(HaveOccurred())
    Expect(a.Email).To(Equal("old@example.com"))
})
```

---

## 4. App 业务层测试范式（聚焦 Service 纯逻辑；E2E 已覆盖的 Handler 不再重复测）

- 按分支而非按文件判断覆盖。已由 E2E 验证的常规编排不重复测；提交失败、回滚后是否发事件等难构造路径仍需定向测试。
- **聚焦 `internal/service` 内聚逻辑单测**：对于 `internal/service` 中内聚的纯逻辑/编解码/签名算法（如 `SessionTokenService` 的 `encode`/`decode` 往返与盐值篡改校验），在 `BeforeEach` 准备领域对象，使用 `JustBeforeEach` 分离“前置数据准备”与“被测动作执行”：
  ```go
  Describe("round-tripping a token", func() {
      var (
          payload string
          decoded SessionToken
          err     error
      )

      JustBeforeEach(func() {
          payload = service.encode(token, salt)
          decoded, err = service.decode(payload)
      })

      It("decodes back to the original token and re-encodes to the same payload", func() {
          Expect(err).NotTo(HaveOccurred())
          Expect(decoded).To(Equal(token))
          Expect(service.encode(decoded, salt)).To(Equal(payload))
      })
  })
  ```
- 需要控制失败路径时，给端口注入轻量 Stub，避免为业务单测导入整个 Infra。

---

## 5. HTTP 层单元测试范式（`httptest` + `DescribeTable`）

`internal/presentation/httpapi/*_test.go` 聚焦于**协议适配组件自身的多分支边界**（例如请求解码器 `scanRequest` 对各种 HTTP Method、Content-Type、非法类型与 `validator` 标签的矩阵处理，或自定义中间件逻辑），采用 `httptest.NewRequest` + Ginkgo `DescribeTable` 表驱动测试：

- HTTP 接口与业务用例串联后的端到端状态码、`errno`、Cookie 会话流转统一放在 `test/e2e` 验证，不在 `httpapi` 里重复造一套假 Handler Mock 测试。

```go
DescribeTable("scanning an http request into a payload",
	func(method, target, contentType, body string, want *scanRequestPayload, wantErr string) {
		payload := &scanRequestPayload{}
		err := scanRequest(payload, newRequest(method, target, contentType, body))

		if want != nil {
			Expect(err).NotTo(HaveOccurred())
			Expect(payload).To(Equal(want))
		} else {
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring(wantErr))
		}
	},
	Entry("ok - GET query", http.MethodGet, "/?page=1&name=alice", "", "", &scanRequestPayload{Page: 1, Name: "alice"}, ""),
	Entry("ok - POST json", http.MethodPost, "/", "application/json", `{"page":3,"name":"c"}`, &scanRequestPayload{Page: 3, Name: "c"}, ""),
	Entry("bad - POST missing content type", http.MethodPost, "/", "", `{"page":1}`, nil, "parse content-type"),
)
```

---

## 6. Infra 层集成测试范式（事务内执行，确保零副作用零残留）

`internal/infra` 测试直接连接执行过真实 `migrate.Execute` 的临时数据库，**绝不使用 SQL Mock**。

**核心铁律**：**数据库仓储（Repository）集成测试必须放在独立的数据库事务中执行，并在每个测试用例（Spec）结束时无论成功或失败一律自动回滚，确保执行前后对数据库零副作用、零数据残留**（即使多个 Spec 使用完全相同的固定常量如 `test@test.com`，在随机顺序和重复执行下也互不污染）。

### 6.1 `infra_suite_test.go` 五项核心机制

扩展 `infra` 测试时核对以下五项：

1. **`SynchronizedBeforeSuite` 一次迁移、多进程共享**：
   - 阶段 1（仅进程 1 执行）：`os.MkdirTemp` 创建临时目录，建立文件库并运行 `migrate.Execute(context.Background(), db.DB, migrate.FS, "scripts")`，关闭迁移连接后把 `dbPath` 广播给所有并行 Ginkgo 进程，并用 `DeferCleanup` 在所有进程结束后删除临时目录。
   - 阶段 2（所有进程执行）：各自打开指向该 `dbPath` 的 `testDB` 并在 `DeferCleanup` 中关闭。
2. **测试 DSN 追加 `_txlock=immediate`**：
   在生产 DSN 参数基础上追加 `&_txlock=immediate`，使多进程并发开启事务时在 `BEGIN` 阶段就排队获取写锁（走 `_timeout=5000` 等待），避免“先读后写”锁升级直接触发 `SQLITE_BUSY (database is locked)`。
3. **每个 Spec 重置 `entity.DefaultCacher`**：
   `joyparty/entity` 的内存二级缓存不受数据库事务回滚控制！必须在全局 `BeforeEach` 中重置 `entity.DefaultCacher = cache.NewMemoryCache()`，防止下一个 Spec 从缓存读到上一个已回滚 Spec 留下的脏数据。
4. **`beginTestTx()` 禁止绑定 `SpecContext`**：
   开启测试事务必须用无上下文的 `testDB.Beginx()`（而非 `BeginTxx(ctx, ...)`），并在 `DeferCleanup` 中 `Expect(tx.Rollback()).To(Succeed())`。若绑定了 Ginkgo 的 `SpecContext`，节点函数一返回 Ginkgo 就会取消 `ctx`，导致 `database/sql` 异步回滚并扰乱手动 `DeferCleanup` 断言。
5. **所有数据库 `It` 节点附带 `specTimeout`**：
   `const specTimeout = SpecTimeout(10 * time.Second)` 作为 `It(..., func(ctx SpecContext) { ... }, specTimeout)` 的装饰器传入，遇到锁死时快速暴露而非无限挂起。

### 6.2 数据库仓储测试（强制在 `beginTestTx()` 事务中执行）

编写任何 `*Repository` 集成测试时：
1. **禁止直接把全局 `*sqlx.DB`（`testDB`）传给仓储实例**：必须在 `BeforeEach` 中调用 `beginTestTx()` 开启 Spec 级事务，将返回的 `*sqlx.Tx`（满足 `entity.DB` 接口）注入仓储构造函数（如 `newAccountDBRepository(beginTestTx())`、`NewOauthRepository(beginTestTx())`）。
2. **自动回滚 + 缓存隔离双保险**：`beginTestTx()` 内部通过 `DeferCleanup(func() { Expect(tx.Rollback()).To(Succeed()) })` 保证 Spec 退出即彻底回滚数据库变更；同时配合套件级 `BeforeEach` 重置 `entity.DefaultCacher`，实现**存储层与内存缓存层双重的零副作用、零残留**。

组织层级采用 `Describe("方法名")` -> `When("存在 / 不存在条件")` -> `It("预期行为")`：

- **按仓储能力选择断言**（以下以支持缓存和唯一邮箱的账号仓储为例）：
  1. 写入后按业务唯一键（如 `FindByEmail`）与主键（`Find`）均能查回且字段完整；
  2. 主键连查结果一致；若要证明第二次确实命中缓存，增加可观察的缓存命中或 SQL 次数断言；
  3. **先预热主键缓存再 `Update`**，随后分别按新唯一键和按主键 `Find` 读取，确认缓存已被正确失效、不会读出旧值；
  4. 未命中时精确返回领域哨兵错误：`Expect(err).To(MatchError(domain.ErrAccountNotFound))`。

```go
var _ = Describe("accountDBRepository", func() {
	var repos adapter.AccountRepository

	BeforeEach(func() {
		repos = newAccountDBRepository(beginTestTx())
	})

	Describe("Find", func() {
		When("no account matches the id", func() {
			It("returns domain.ErrAccountNotFound", func(ctx SpecContext) {
				_, err := repos.Find(ctx, uuid.New())
				Expect(err).To(MatchError(domain.ErrAccountNotFound))
			}, specTimeout)
		})
	})
})
```

### 6.3 特例：`UnitOfWork` 自身测试（真实提交/回滚 + 强制 `DeferCleanup` 零残留）

唯有测试 `UnitOfWork` 组件自身的“事务提交/回滚机制”时，因被测对象内部自己管理事务边界（需要传入 `*sqlx.DB` 验证 Commit 真正生效），无法外包一层 `beginTestTx()`。为同样严守**执行前后无副作用无残留**原则，必须：
1. 使用每次随机生成的唯一标识（如 `email = uuid.NewString() + "@test.com"`）避免多进程冲突；
2. 在 `BeforeEach` 中注册 `DeferCleanup` 用 `testDB.Exec("DELETE FROM ...")` 主动清理本 Spec 提交的记录；
3. 同时编写**正常提交用例**（事务外新建仓储实例确认多表写入均已落盘）与**错误回滚用例**（闭包末尾返回哨兵错误，事务外查询确认前面已执行的多表写入全部回滚为 `ErrAccountNotFound`）。
4. **缓存回归**：在同一个 Spec 内，事务内 `Create` → 按主键 `Find` 确认可读 → 返回哨兵触发回滚。事务外不重置缓存，用新仓储按同一主键 `Find` 应得到 `domain.ErrAccountNotFound`。只查邮箱会绕过主键缓存。对更新另测回滚仍读旧值、提交后读到新值。

---

## 7. E2E 端到端测试范式（`test/e2e` 进程内真实服务 + `httpexpect`）

`test/e2e` 直接验证从 HTTP 协议层、`bootstrap` DI 组装、`app` 用例编排、`infra` 存储到数据库迁移的完整闭环。

### 7.1 `e2e_suite_test.go` 标准基建
1. **进程 1 启动单个共享 HTTP 服务**：
   - 在 `SynchronizedBeforeSuite` 阶段 1 中静默服务日志（`slog.NewTextHandler(io.Discard, nil)`），创建临时 `DBDir`，配置 `opt.HTTP.Addr = "127.0.0.1:0"`（内核分配空闲随机端口）；
   - 本仓库调用 `bootstrap.New(opt)` 再 `app.Start(ctx)`；若目标工程采用新服务签名，则用 `bootstrap.New(ctx, opt)`。`ctx` 的生命周期覆盖整个 Suite，不绑定短生命周期的初始化节点。用 `DeferCleanup` 关停应用并删除临时目录。
   - 将 `"http://" + addr` 广播到所有并行测试进程的 `baseURL`。
2. **每个 Spec 独立的客户端与 CookieJar（`newExpect()`）**：
   ```go
   func newExpect() *httpexpect.Expect {
       return httpexpect.WithConfig(httpexpect.Config{
           BaseURL:  baseURL,
           Reporter: GinkgoT(),
           Client: &http.Client{
               Jar:     httpexpect.NewCookieJar(), // 关键：每个客户端独立会话 Cookie，互不串号
               Timeout: 5 * time.Second,
           },
       })
   }
   ```
   - 在 `BeforeEach` 中 `e = newExpect()` 代表当前测试访客；
   - 当需要模拟“提前注册好账号，但当前访客尚未登录”时，用一次性客户端 `registerAccount(newExpect(), email, password)` 完成预置，再用当前未携带 Cookie 的 `e` 测登录或越权拦截。
3. **并行数据隔离**：由于所有 E2E 进程共享同一个运行中的服务与数据库，测试数据不走事务回滚，所有唯一字段（如邮箱、用户名）必须调用 `uniqueEmail()`（基于 `uuid.NewString()`）动态生成。

### 7.2 E2E 用例范围控制（Happy Path + 常见错误，克制 Edge Cases）

新增 HTTP 接口时，在 `test/e2e/<module>_test.go` 围绕以下核心场景保持精炼：
- **Happy Path（成功主路径）**：验证 HTTP 状态码（如 `200`/`201`）、`errno == 0`、`data` 核心字段及关键状态闭环（例如注册/登录后 `GET /session` 可获取身份，退出后会话失效，修改密码后新密码可登录而旧密码被拒）；
- **常见错误路径**（点到即止，验证链路打通即可）：
  - 典型参数错误（如缺少必填字段或明显格式错误返回 `400` / `40000`，挑选 1~2 个代表性 `Entry` 即可，无需在 E2E 穷举所有正则边界）；
  - 常见鉴权拦截（受 `DenyAnonymous` 保护的接口匿名访问返回 `401` / `40001`）；
   - 登录密码错误或账号不存在：`POST /session` → `401 / 40001`；修改密码时旧密码错误：`PUT /my/password` → `406 / 40003`。
   - 重复注册 `409 / 40002`，不支持的 OAuth 站点 `404 / 40004`。
