package infra

import (
	"context"

	"ddd-example/internal/app/adapter"

	"github.com/jmoiron/sqlx"
	"github.com/joyparty/entity"
	"github.com/samber/do/v2"
)

// unitOfWork 基于数据库事务的 UnitOfWork 实现
type unitOfWork struct {
	db *sqlx.DB
}

// UnitOfWorkProvider 事务边界提供者
func UnitOfWorkProvider(injector do.Injector) (adapter.UnitOfWork, error) {
	return NewUnitOfWork(do.MustInvoke[*sqlx.DB](injector)), nil
}

// NewUnitOfWork 构造函数
func NewUnitOfWork(db *sqlx.DB) adapter.UnitOfWork {
	return &unitOfWork{db: db}
}

// Do 在事务内执行fn，fn返回错误时回滚
func (u *unitOfWork) Do(ctx context.Context, fn func(ctx context.Context, repos adapter.Repositories) error) error {
	return entity.TransactionX(ctx, u.db, func(db entity.DB) error {
		return fn(ctx, &repositories{
			accounts: newAccountDBRepository(db),
			oauths:   &oauthDBRepository{db: db},
		})
	})
}

// repositories 绑定在同一个事务上的仓储集合
type repositories struct {
	accounts adapter.AccountRepository
	oauths   adapter.OauthRepository
}

func (r *repositories) Accounts() adapter.AccountRepository {
	return r.accounts
}

func (r *repositories) Oauths() adapter.OauthRepository {
	return r.oauths
}
