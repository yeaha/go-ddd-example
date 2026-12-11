package infra

import (
	"context"

	"ddd-example/internal/app/adapter"

	"github.com/jmoiron/sqlx"
	"github.com/joyparty/entity"
	"github.com/samber/do/v2"
)

// unitOfWork 基于 entity.TransactionX 的事务执行边界
type unitOfWork struct {
	db *sqlx.DB
}

// UnitOfWorkProvider 事务执行边界提供者
//
// 返回值类型必须是接口类型 adapter.UnitOfWork，do.InvokeStruct 按字段类型解析。
func UnitOfWorkProvider(injector do.Injector) (adapter.UnitOfWork, error) {
	return &unitOfWork{db: do.MustInvoke[*sqlx.DB](injector)}, nil
}

// Do 在同一个事务内执行 fn；回调返回 nil 提交，返回错误回滚。
func (u *unitOfWork) Do(ctx context.Context, fn func(repos adapter.Repositories) error) error {
	return entity.TransactionX(ctx, u.db, func(db entity.DB) error {
		return fn(&repositories{db: db})
	})
}

// repositories 事务内仓储工厂
//
// 只持有事务句柄，仓储实例在 Accounts/Oauths 被调用时才创建，
// 按需创建、按需使用；两者都绑定同一个事务句柄，
// 保证事务内的可见性与原子回滚。
type repositories struct {
	db entity.DB
}

// Accounts 账号信息存储
func (r *repositories) Accounts() adapter.AccountRepository {
	return newAccountDBRepository(r.db)
}

// Oauths 三方账号关联
func (r *repositories) Oauths() adapter.OauthRepository {
	return NewOauthRepository(r.db)
}
