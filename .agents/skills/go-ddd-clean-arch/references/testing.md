# 各层测试代码范式

> 继续开发时沿用目标模块现有技术栈；以下框架要求不构成换栈指令。

## 目录
- [1. 全局测试工具链、分层分工与不重复原则](#1-全局测试工具链分层分工与不重复原则)
  - [外部依赖与测试容器](#外部依赖与测试容器)
- [2. Ginkgo 套件入口与通用写法约定](#2-ginkgo-套件入口与通用写法约定)
- [3. Domain 领域层测试范式（纯单元测试）](#3-domain-领域层测试范式纯单元测试)
- [4. App 业务层测试范式（聚焦 Service 纯逻辑；E2E 已覆盖的 Handler 不再重复测）](#4-app-业务层测试范式聚焦-service-纯逻辑e2e-已覆盖的-handler-不再重复测)
- [5. HTTP 层单元测试范式（`httptest` + `DescribeTable`）](#5-http-层单元测试范式httptest--describetable)
- [6. Infra 层集成测试范式（事务内执行，确保零副作用零残留）](#6-infra-层集成测试范式事务内执行确保零副作用零残留)
  - [6.1 测试库初始化与资源隔离](#61-测试库初始化与资源隔离)
  - [6.2 仓储测试的事务边界](#62-仓储测试的事务边界)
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
- **Infra 层**：用真实数据库验证读写，按需覆盖缓存命中与失效。每个仓储用例独立开事务并回滚；验证真实提交的场景见 §6.3。
- **E2E 层**：除非用户明确要求，**E2E 测试主要覆盖 happy path 与常见业务/协议错误**（如基本参数校验失败、未登录、典型业务冲突），**不追求穷举细碎的 edge case**（细碎边界下沉到 Domain / Service / HTTP 基础组件单测中低成本验证）。

### 执行与并行验证

先查目标服务的测试脚本和 CI 配置，确认包路径、构建标签和 E2E 入口。若项目定义了 `make test`、`make test-e2e`，按实际目标执行；否则在模块目录运行 `go test -count=1 ./...`，另跑需要专门参数的套件。

使用 Go 工具链管理 Ginkgo CLI 时，可用 `go tool ginkgo -r -p --randomize-all --randomize-suites ./internal/` 验证并行与随机顺序（替换为实际测试目录）。用例之间不依赖执行顺序，不共享未隔离的可变状态或唯一键。

### 外部依赖与测试容器

数据库集成测试和接口测试（含 E2E）需要 PostgreSQL、MySQL、Redis 等独立服务时，由 Go 测试套件用 `github.com/ory/dockertest/v3` 或项目已有的同类库启动临时容器。不要要求开发者或 CI 预先启动服务、手工建库或提供共享实例的连接串。纯单测不启容器；项目本身使用 SQLite 或进程内缓存时，直接创建临时库或独立缓存实例。

1. **按需启动**：只启动本套件用到的服务，固定与目标服务兼容的镜像版本，使用动态映射端口和测试专用凭证。每个容器创建成功后立即注册清理，即使后续初始化失败也能回收。
2. **等待就绪并初始化**：用实际客户端限时重试数据库 `PingContext` 或 Redis `PING`，不靠固定休眠。把容器返回的地址和凭证注入测试配置，复用项目迁移入口建表，按需准备初始数据；应用启动已执行迁移时不重复执行。
3. **隔离并行用例**：Ginkgo 并行共享容器时，由 `SynchronizedBeforeSuite` 的进程 1 负责启动；仓储测试向各进程分发连接信息，接口测试由进程 1 启动应用后只分发 `baseURL`。数据库按 §6、§7 隔离；Redis 按用例使用唯一键前缀，只清理本用例的键，避免清空共享实例。
4. **逆序回收**：用 `DeferCleanup` 等套件钩子先关应用和客户端，所有进程使用结束后由创建方销毁容器。启动、就绪或清理失败时报告具体原因，不静默跳过或回退到开发库。

**验收**：在有可用容器运行时和所需镜像（或可拉取镜像）、未预启动数据库或 Redis 的环境中，直接运行项目测试命令。确认连续运行不互相污染，结束后无本次测试遗留的容器。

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
以邮箱赋值为例：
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

使用与目标服务相同的数据库引擎和迁移入口验证真实读写，不用 SQL Mock 或其他数据库替代。

### 6.1 测试库初始化与资源隔离

1. **准备测试库**：按 §1 为外部数据库启动容器，从映射地址构造测试连接串；嵌入式数据库按套件创建独立临时库。只在测试环境中注入这些连接信息。
2. **迁移与连接**：每个独立测试库初始化一次。并行共享时先完成迁移，再让各进程建立自己的连接池；关闭所有连接后再销毁测试库。
3. **隔离缓存**：数据库回滚不会清除缓存。使用进程内缓存时为各用例提供独立实例；使用 Redis 时隔离键空间。验证回滚后的缓存行为时，保留同一用例内的缓存状态。
4. **限制等待时间**：为数据库操作和用例设置超时。按所用驱动处理锁竞争，例如使用 `go-sqlite3` 共享临时文件库且存在读写锁升级冲突时，可配置 `_txlock=immediate` 和有界锁等待。

### 6.2 仓储测试的事务边界

每个 Spec 开启独立事务，将事务句柄而非连接池传给仓储，立即注册清理，无论成功或失败都回滚。确认所有受测读写均使用该事务。

例如使用 Ginkgo 和 sqlx 时，可在 `BeforeEach` 中调用 `beginTestTx()`：用 `testDB.Beginx()` 开启事务，注册 `DeferCleanup(func() { Expect(tx.Rollback()).To(Succeed()) })` 并返回 `*sqlx.Tx`。不要把跨节点的事务绑定到 `BeforeEach` 的短生命周期 `SpecContext`，否则可能提前回滚。下面的 `specTimeout` 表示套件设置的 `SpecTimeout`。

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

测试 `UnitOfWork` 的提交和回滚时，让被测组件自行管理事务，不再套一层测试事务：
1. 每次生成唯一标识，避免并行冲突；
2. 提前注册 `DeferCleanup`，按标识清理该用例提交的记录；
3. 同时编写**正常提交用例**（事务外新建仓储实例确认多表写入均已落盘）与**错误回滚用例**（闭包末尾返回哨兵错误，事务外查询确认前面已执行的多表写入全部回滚为 `ErrAccountNotFound`）。
4. **启用主键缓存时**：在同一个 Spec 内，事务内 `Create` → 按主键 `Find` 确认可读 → 返回哨兵触发回滚。事务外不重置缓存，用新仓储按同一主键 `Find` 应得到 `domain.ErrAccountNotFound`。只查邮箱会绕过主键缓存。对更新另测回滚仍读旧值、提交后读到新值。

---

## 7. E2E 端到端测试范式（`test/e2e` 进程内真实服务 + `httpexpect`）

`test/e2e` 直接验证从 HTTP 协议层、`bootstrap` DI 组装、`app` 用例编排、`infra` 存储到数据库迁移的完整闭环。

### 7.1 `e2e_suite_test.go` 标准基建
1. **启动测试服务**：
   - 按 §1 准备依赖，在构造应用前注入测试配置。调用目标服务实际提供的启动入口，监听本地随机端口（如 `127.0.0.1:0`），从实际监听地址构造 `baseURL`。
   - 应用上下文覆盖整个套件，不绑定短生命周期的初始化节点。注册清理时确保先停应用，再释放依赖。并行共享服务时由进程 1 启动并分发 `baseURL`。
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
3. **并行数据隔离**：通过 HTTP 发出的请求通常使用应用自己的事务。共享测试库时，为每个用例生成独立的业务标识（例如带随机后缀的邮箱），不要依赖测试进程中的事务回滚。

### 7.2 E2E 用例范围控制（Happy Path + 常见错误，克制 Edge Cases）

按实际接口契约断言状态码、响应体与业务结果。以下以使用 `errno` 和 Cookie 的账号服务为例：
- **Happy Path（成功主路径）**：验证 HTTP 状态码（如 `200`/`201`）、`errno == 0`、`data` 核心字段及关键状态闭环（例如注册/登录后 `GET /session` 可获取身份，退出后会话失效，修改密码后新密码可登录而旧密码被拒）；
- **常见错误路径**（点到即止，验证链路打通即可）：
  - 典型参数错误（如缺少必填字段或明显格式错误返回 `400` / `40000`，挑选 1~2 个代表性 `Entry` 即可，无需在 E2E 穷举所有正则边界）；
  - 常见鉴权拦截（受 `DenyAnonymous` 保护的接口匿名访问返回 `401` / `40001`）；
  - 登录密码错误或账号不存在：`POST /session` → `401 / 40001`；修改密码时旧密码错误：`PUT /my/password` → `406 / 40003`。
  - 重复注册 `409 / 40002`，不支持的 OAuth 站点 `404 / 40004`。
