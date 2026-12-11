package adapter

import "context"

// Repositories 一次事务内可用的仓储集合
//
// 事务内需要用到的仓储都由 UnitOfWork 提供，业务层不再自行构造具体实现，
// 也不感知底层数据库类型。
type Repositories interface {
	Accounts() AccountRepository
	Oauths() OauthRepository
}

// UnitOfWork 事务边界
//
// 业务层通过它把多次仓储操作组合到一个事务内执行：fn 返回错误时整个事务回滚，
// fn 返回 nil 时提交。具体的事务实现（数据库驱动、连接池、保存点等）由基础设施层提供。
type UnitOfWork interface {
	Do(ctx context.Context, fn func(ctx context.Context, repos Repositories) error) error
}
