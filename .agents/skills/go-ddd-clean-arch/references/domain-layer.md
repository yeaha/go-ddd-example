# Domain 领域层代码范式（`internal/domain`）

## 模型与校验

- 只依赖标准库和通用值类型（如 `uuid.UUID`）。实体不使用 `db`、`validate`、`do` 标签；持久化、协议校验和依赖注入由外层负责。
- 能由当前状态和入参判定的规则由实体或值对象维护。先计算并校验，再变更状态；失败时保留原值。跨用例的同一规范化逻辑只写一次。
- 敏感字段（密码摘要、盐、凭证）标记 `json:"-"`。新服务使用成熟的密码哈希库；设置和校验使用相同输入策略，不静默裁剪密码。已有凭证格式的迁移单独设计。

## 用 `Validate() error` 显式表达数据完整性

新建或修改实体、聚合根和值对象时，优先实现 `Validate() error`。把必填项、取值范围、跨字段关系和子对象约束写成可执行的规则。没有实际约束时可省略，不写恒返回 `nil` 的占位方法。

- `Validate` 只检查当前状态，不修改接收者，不做 I/O。唯一性等依赖外部状态的检查由用例协调，不能用 HTTP 参数校验替代模型校验。
- 构造完成、业务变更准备生效时检查完整状态，失败不提交变更。分步赋值时复用字段检查；不要要求尚未组装完的对象提前满足所有约束。
- 用领域错误表达具体失败原因。下面的值对象规定数量下限为正，且上限不得小于下限。

```go
type QuantityRange struct {
    Min, Max int
}

var (
    ErrInvalidMinimum = errors.New("minimum must be positive")
    ErrInvalidRange   = errors.New("maximum is below minimum")
)

func (r QuantityRange) Validate() error {
    if r.Min < 1 {
        return ErrInvalidMinimum
    }
    if r.Max < r.Min {
        return ErrInvalidRange
    }
    return nil
}
```

## 字段赋值与规范化

以下示例沿用本项目的邮箱大小写策略和已有的 `emailRegexp`。`ErrInvalidEmail` 是示例新增的领域错误，不假定目标包已经定义它。

```go
// errors.go
var ErrInvalidEmail = errors.New("invalid email")

// account.go
func NormalizeEmail(email string) string {
    return strings.TrimSpace(strings.ToLower(email))
}

func (a *Account) SetEmail(email string) error {
    email = NormalizeEmail(email)
    if !emailRegexp.MatchString(email) {
        return ErrInvalidEmail
    }
    a.Email = email
    return nil
}
```

## 错误与测试

需要上层识别的业务失败在 `errors.go` 定义稳定的 `ErrXxx`。例如仓储未命中翻译为 `domain.ErrAccountNotFound`，表现层根据具体用例映射为协议错误。

直接构造实体，验证规范化、合法边界、失败时原值不变和敏感字段不被序列化。只做内存单测，不需要数据库、DI 或 Mock。套件写法见 [分层测试](testing.md)。
