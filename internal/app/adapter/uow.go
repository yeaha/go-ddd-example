package adapter

import "context"

// UnitOfWork 事务执行边界
type UnitOfWork interface {
	// Do 在同一个事务内执行 fn：
	//   - fn 返回 nil  -> 提交事务，Do 返回 nil
	//   - fn 返回错误  -> 回滚事务，Do 返回该错误（不吞掉、不替换）
	Do(ctx context.Context, fn func(repos Repositories) error) error
}

// Repositories 事务内可用的仓储集合
//
// 仅在 Do 的回调执行期间有效，回调返回后不得在事务外继续使用。
type Repositories interface {
	Accounts() AccountRepository
	Oauths() OauthRepository
}
