# HTTP 与 Presentation 层代码范式

> 继续开发时沿用目标模块现有技术栈；以下框架要求不构成换栈指令。

## 目录
- [1. HTTP 层整体结构（`internal/presentation/httpapi`）](#1-http-层整体结构internalpresentationhttpapi)
- [2. 路由装配与 DI（`server.go` & `do.go`）](#2-路由装配与-diservergo--dogo)
- [3. 统一请求扫描与校验（`request.go`）](#3-统一请求扫描与校验requestgo)
- [4. 统一下行响应信封（`response.go`）](#4-统一下行响应信封responsego)
- [5. 业务错误码与 `panic(apiError)` + `recoverer` 机制（`errors.go` & `middleware.go`）](#5-业务错误码与-panicapierror--recoverer-机制errorsgo--middlewarego)
- [6. Controller 编写范式（`*_controller.go`）](#6-controller-编写范式_controllergo)
- [7. 领域事件异步观察者（`internal/presentation/observer`）](#7-领域事件异步观察者internalpresentationobserver)

---

## 1. HTTP 层整体结构（`internal/presentation/httpapi`）

`httpapi` 包只承担 HTTP 协议适配职责：解析 HTTP 入参、读取/签发 Cookie、提取访问者上下文、调用 `app/handler`、输出标准 JSON 信封或抛出 `apiError`。包内文件按职责固定拆分：

- `do.go`：暴露 `httpapi.Providers`，用 `do.Lazy(do.InvokeStruct[*xxxController])` 注册所有私有 Controller。
- `server.go`：对外仅暴露 `NewHandler(injector do.Injector) http.Handler`，内部使用 `chi.NewRouter()` 挂载中间件与路由组。
- `middleware.go`：全局 `recoverer`（注入请求日志上下文 + 捕获 `apiError`/未知 panic 转为标准 JSON 响应）。
- `request.go`：统一请求解码与 `validator/v10` 校验（`scanRequest` / `mustScanRequest`）。
- `response.go`：统一 JSON 下行信封 `apiResponse` 与函数式选项 `sendResponse(w, ...)`。
- `errors.go`：`apiError` 值类型定义与包级预置错误码表（`errBadRequest`、`errUnauthorized` 等）。
- `<module>_controller.go`：按业务模块划分的私有 Controller（如 `authController`）。

---

## 2. 路由装配与 DI（`server.go` & `do.go`）

- Controller 类型自身保持包内私有（小写首字母，如 `authController`），避免外部包绕过 `http.Handler` 直接耦合 Controller。
- 中间件挂载顺序：**最外层必须是 `recoverer`**（确保后续认证中间件和路由抛出的 `panic(apiError)` 都能被捕获并序列化为 JSON，同时把 `@request` 字段注入 `logger` 上下文），其次是全局软认证中间件（如 `ac.Authorize`），需强制登录的路由放进 `router.Group` 并挂载 `ac.DenyAnonymous`。
- Controller 的路由方法**统一采用返回 `http.HandlerFunc` 闭包的工厂方法形式**（如 `router.Post("/session", ac.LoginWithEmail())` 而非直接传递 `func(w, r)` 方法值），将单个接口的私有数据结构和一次性初始化收敛在闭包外层（详见第 6.3 节）。

```go
// internal/presentation/httpapi/do.go
var Providers = do.Package(
	do.Lazy(do.InvokeStruct[*authController]),
)
```

```go
// internal/presentation/httpapi/server.go
func NewHandler(injector do.Injector) http.Handler {
	return newRouter(do.MustInvoke[*authController](injector))
}

func newRouter(ac *authController) chi.Router {
	router := chi.NewRouter()

	router.Use(recoverer)
	router.Use(ac.Authorize)

	router.Post(`/session`, ac.LoginWithEmail())
	router.Post(`/register`, ac.Register())
	router.Delete(`/session`, ac.Logout())

	router.Group(func(router chi.Router) {
		router.Use(ac.DenyAnonymous)

		router.Get(`/session`, ac.MyIdentity())
		router.Put(`/my/password`, ac.ChangePassword())
	})

	return router
}
```

---

## 3. 统一请求扫描与校验（`request.go`）

所有 HTTP 入参解析统一走 `mustScanRequest(&req, r)`，不要在各个 Controller 方法里手写 `json.NewDecoder` 或 `r.URL.Query().Get(...)`：

- **标签统一用 `json`**：`gorilla/schema` 初始化时已设置 `requestDecoder.SetAliasTag("json")` 和 `IgnoreUnknownKeys(true)`，因此同一份结构体用 `json:"field_name"` 即可同时兼容：
  - `GET` / `DELETE`：自动解码 URL Query String；
  - `POST` / `PUT` / `PATCH`：根据 `Content-Type` 自动解码 `application/json`、`application/x-www-form-urlencoded` 或 `multipart/form-data`。
- **双重校验**：解码无误后自动执行 `validatePayload(payload)`：
  1. 若结构体实现了 `Validate() error` 接口，先执行自定义校验；
  2. 再执行 `validator.v10`（启用 `WithRequiredStructEnabled()`）校验 `validate:"..."` 标签。
- **失败即中止**：任何解码或校验失败，`mustScanRequest` 直接 `panic(errBadRequest.WrapError(err))`，由 `recoverer` 统一返回 HTTP `400` 与 `errno: 40000`。
- **校验最终命令**：直接扫描 Handler 参数时先注入可信字段，`mustScanRequest` 已调用 `Validate()`，无需重复。若扫描的是 DTO，转换并补齐最终命令后，在 `Handle` 前执行 `if err := args.Validate(); err != nil { panic(errBadRequest.WrapError(err)) }`。
- **路径参数**：使用 `chi.URLParam(r, "site")` 读取。

---

## 4. 统一下行响应信封（`response.go`）

除明确设计为空响应体的状态变更接口（如 `PUT /my/password` 仅返回 `200` 无 body）外，所有返回 JSON 的接口统一调用 `sendResponse(w, options...)`，固定输出 `{errno, error, data}` 三字段结构：

```json
{
  "errno": 0,
  "error": "",
  "data": {}
}
```

- `Data` 为 `nil` 时自动填充空对象 `{}`（`struct{}{}`），保证前端反序列化时 `data` 恒为 JSON Object（除非显式传入数组或结构体）。
- 常用选项组合：
  - 默认 200 空数据：`sendResponse(w)`
  - 201 创建成功无额外数据：`sendResponse(w, withStatusCode(http.StatusCreated))`
  - 返回业务对象或临时键值：`sendResponse(w, withData(visitor))` 或 `sendResponse(w, withData(mapAny{"account": account}))`
  - 错误响应（在 `recoverer` 内部自动调用）：`sendResponse(w, withError(v))`

---

## 5. 业务错误码与 `panic(apiError)` + `recoverer` 机制（`errors.go` & `middleware.go`）

本仓库在 `httpapi` 包**内部**采用受控的 `panic(apiError)` + `recoverer` 模式来消除标准 `http.HandlerFunc` 中繁琐的错误处理样板代码。

### 错误映射与末端日志

1. 仅在 `httpapi` 内用 `panic(apiError)` 终止请求。业务层和仓储返回 `error`。
2. 有下层错误时，用 `panic(errXxx.WrapError(err))` 保留原因。没有下层错误的协议拒绝可直接抛出模板。旧接口可能直接抛出业务错误模板，不要假定已有日志或为局部改动重写接口。
3. `recoverer` 只在 `errors.Unwrap(v) != nil` 时记录原因：5xx 记 Error，4xx 记 Debug；未知 panic 记录堆栈并返回通用 500。软认证降级时在吸收故障处记录，正常的缺失或过期不当作系统故障。

```go
// internal/presentation/httpapi/errors.go
var (
	errBadRequest        = newAPIError(40000, "上行参数不符合要求", http.StatusBadRequest)
	errUnauthorized      = newAPIError(40001, "账号验证失败", http.StatusUnauthorized)
	errEmailRegistered   = newAPIError(40002, "Email已经被注册", http.StatusConflict)
	errWrongPassword     = newAPIError(40003, "密码验证错误", http.StatusNotAcceptable)
	errOauthNotSupport   = newAPIError(40004, "不支持的oauth服务", http.StatusNotFound)
	errInvalidOauthToken = newAPIError(40005, "oauth凭证无效", http.StatusNotAcceptable)

	errUnexpectedException = newAPIError(50000, "服务器端未知错误", http.StatusInternalServerError)
)
```

新增业务错误时：
1. 先在 `domain/errors.go` 定义领域哨兵错误 `ErrXxx`；
2. 在 `httpapi/errors.go` 按 `4xxxx` 段递增分配 `errno`、可读文案与匹配的 HTTP StatusCode；
3. 依据用例用 `errors.Is` 匹配并映射，未知故障用 `errUnexpectedException.WrapError(err)`。登录时账号不存在与密码错误共用 `errUnauthorized`，避免暴露账号是否存在；修改密码时旧密码错误用 `errWrongPassword`。

---

## 6. Controller 编写范式（`*_controller.go`）

### 6.1 结构体字段注入
- Controller 的字段可以是私有字段，并标注 `` `do:""` ``（`samber/do/v2` 的 `do.InvokeStruct` 支持注入同包结构体带 `` `do:""` `` 标签的字段；若启用了 `revive` linter，在结构体首尾包裹 `// revive:disable:struct-tag` 与 `// revive:enable:struct-tag`）。
- Controller **只注入 `*handler.XxxHandler`**（以及纯协议客户端如 `oauth.Clients`），不注入 `adapter.*Repository` 或 `app/internal/service`。

### 6.2 认证上下文传递（软识别 + 硬拦截分离）
- `Authorize`（全局中间件）：尝试从 Cookie 解码凭证并调用 `c.authorize.Handle`；成功则写入 `context.WithValue(r.Context(), visitorKey, account)`（遇到续期顺便写回新 Cookie）；若凭证损坏或验证出错，只打日志（过期除外），**不阻断请求**，作为匿名访问继续流转。
- `DenyAnonymous`（受保护路由组中间件）：调用 `mustVisitorFromCtx(r.Context())`，无身份立即 `panic(errUnauthorized)`。

### 6.3 返回 `http.HandlerFunc` 闭包的高内聚范式（Mat Ryer 风格）

所有 HTTP 路由处理器方法签名统一为 `func (c *xxxController) ActionName() http.HandlerFunc`（而非 `func (c *xxxController) ActionName(w http.ResponseWriter, r *http.Request)`）：

1. **私有类型局部化（零包级命名污染）**：仅属于当前接口的请求结构体（`type request struct { ... }`）、响应 DTO（`type response struct { ... }`）及辅助局部类型，**直接在 `return func(w, r)` 之前的闭包构造阶段（或闭包内）声明**，不暴露到 `httpapi` 包作用域，彻底消除 `loginWithOauthRequest`、`loginWithOauthResponse` 这类冗长的包级前缀命名，也防止被其他接口误复用耦合。
2. **一次性初始化在构造期完成**：该接口独有的正则表达式编译、模板解析、只读配置预计算、`sync.Once` 等初始化逻辑，放在外层工厂函数体（`return func(w, r)` 之上）执行——在路由挂载（`newRouter`）时只运行一次，请求期直接通过闭包捕获只读变量，兼顾启动期暴露错误、运行期零重复开销与代码高内聚。
3. **参数类型复用边界**：
   - 若 HTTP 上行参数与 `app/handler` 命令结构体完全一致，直接实例化 `handler.Xxx{}` 传给 `mustScanRequest`；
   - 若包含仅属于 HTTP 协议层的入参/出参结构（或不经过 `app/handler` 的纯协议接口），在闭包构造阶段声明局部 `type request struct` / `type response struct`。

```go
type authController struct {
	// revive:disable:struct-tag
	clients        oauth.Clients                  `do:""`
	register       *handler.RegisterHandler       `do:""`
	changePassword *handler.ChangePasswordHandler `do:""`
	// revive:enable:struct-tag
}

// 模板 1：闭包构造阶段声明接口私有类型与一次性初始化逻辑（高内聚，不污染包作用域）
func (c *authController) LoginWithOauth() http.HandlerFunc {
	// 1) 仅当前接口使用的私有请求/响应类型，与处理逻辑紧邻内聚
	type request struct {
		RedirectURI string `json:"redirect_uri" validate:"http_url"`
	}
	type response struct {
		NextURL string `json:"next_url"`
	}
	// 2) 若有接口专属的预编译正则、静态配置转换等一次性初始化，也在此处完成

	return func(w http.ResponseWriter, r *http.Request) {
		client, ok := c.clients[chi.URLParam(r, "site")]
		if !ok {
			panic(errOauthNotSupport)
		}

		var req request
		mustScanRequest(&req, r)

		sendResponse(w, withData(response{
			NextURL: client.AuthorizeURL(req.RedirectURI).String(),
		}))
	}
}

// 模板 2：直接复用 app/handler 参数结构体的公开写接口
func (c *authController) Register() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		req := handler.Register{}
		mustScanRequest(&req, r)

		_, token, err := c.register.Handle(r.Context(), req)
		if err != nil {
			if errors.Is(err, domain.ErrEmailRegistered) {
				panic(errEmailRegistered.WrapError(err))
			}
			panic(errUnexpectedException.WrapError(err))
		}

		c.writeSessionToken(token, w)
		sendResponse(w, withStatusCode(http.StatusCreated))
	}
}

// 模板 3：需登录接口（先从 ctx 注入受信任字段到 req，再 mustScanRequest 填充客户端字段）
func (c *authController) ChangePassword() http.HandlerFunc {
	return func(_ http.ResponseWriter, r *http.Request) {
		req := handler.ChangePassword{
			Account: mustVisitorFromCtx(r.Context()), // ChangePassword.Account 带有 json:"-"
		}
		mustScanRequest(&req, r)

		if err := c.changePassword.Handle(r.Context(), req); err != nil {
			if errors.Is(err, domain.ErrWrongPassword) {
				panic(errWrongPassword.WrapError(err))
			}
			panic(errUnexpectedException.WrapError(err))
		}
	}
}
```

---

## 7. 领域事件异步观察者（`internal/presentation/observer`）

进程内异步事件消费者归属于表现层/驱动层（与 HTTP、定时任务、MQ Consumer 同级），用于订阅 `app/event.Stream` 并触发副作用：

- `observer.go` 提供包级 `Start(ctx context.Context)` 与 `Stop()`（内部调用 `event.CloseStream()`），由 `bootstrap.App` 在服务启动与关闭时统一管理。
- 每个观察者按领域职责拆文件（如 `account.go` 中的 `emailNotifier`），通过 `events.Filter(...)` 过滤关心的具体事件值类型（如 `event.Register`），再用 `ForEach` 配合 `rxgo.WithContext(ctx)` 和 `rxgo.WithBufferedChannel(10)` 消费：

```go
type emailNotifier struct{}

func (o *emailNotifier) Subscribe(ctx context.Context, events rxgo.Observable) rxgo.Disposed {
	log := logger.FromContext(ctx).With("scope", "observer.emailNotifier")
	log.Info("start")

	return events.
		Filter(func(item any) bool {
			_, ok := item.(event.Register)
			return ok
		}).
		ForEach(
			func(item any) {
				ev := item.(event.Register)
				log.Info("send email to new user", "email", ev.Account.Email)
			},
			func(err error) {
				log.Error("handle event", "error", err)
			},
			func() {
				log.Warn("complete")
			},
			rxgo.WithContext(ctx),
			rxgo.WithBufferedChannel(10),
		)
}
```
