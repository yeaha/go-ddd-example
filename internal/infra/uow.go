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
		return fn(&repositories{
			accounts: newAccountDBRepository(db),
			oauths:   NewOauthRepository(db),
		})
	})
}

// repositories 事务内仓储集合
//
// 两个仓储都绑定到同一个事务句柄，保证事务内的可见性与原子回滚。
type repositories struct {
	accounts adapter.AccountRepository
	oauths   adapter.OauthRepository
}

// Accounts 账号信息存储
func (r *repositories) Accounts() adapter.AccountRepository { return r.accounts }

// Oauths 三方账号关联
func (r *repositories) Oauths() adapter.OauthRepository { return r.oauths }
