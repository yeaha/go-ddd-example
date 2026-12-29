package service

import (
	"context"
	"errors"
	"fmt"

	"ddd-example/internal/app/adapter"
	"ddd-example/internal/domain"

	"github.com/google/uuid"
)

// AccountService 账号逻辑
type AccountService struct {
	Accounts adapter.AccountRepository `do:""`
}

// NewAccountService 构造函数
//
// 账号仓库由调用方注入：普通调用使用依赖注入提供的实现，
// 需要事务时使用 UnitOfWork 在事务内提供的同一套仓储。
func NewAccountService(accounts adapter.AccountRepository) *AccountService {
	return &AccountService{
		Accounts: accounts,
	}
}

// Authorize 验证
func (s *AccountService) Authorize(ctx context.Context, email, password string) (*domain.Account, error) {
	account, err := s.Accounts.FindByEmail(ctx, domain.NormalizeEmail(email))
	if err != nil {
		return nil, err
	} else if !account.ComparePassword(password) {
		return nil, domain.ErrWrongPassword
	}
	return account, nil
}

// Create 创建新账号
func (s *AccountService) Create(ctx context.Context, email, password string) (*domain.Account, error) {
	_, err := s.Accounts.FindByEmail(ctx, domain.NormalizeEmail(email))
	if errors.Is(err, domain.ErrAccountNotFound) {
		id, err := uuid.NewV7()
		if err != nil {
			return nil, fmt.Errorf("create account id, %w", err)
		}

		account := &domain.Account{ID: id}
		if err := account.SetEmail(email); err != nil {
			return nil, fmt.Errorf("set email, %w", err)
		} else if err := account.SetPassword(password); err != nil {
			return nil, fmt.Errorf("set password, %w", err)
		} else if err := s.Accounts.Create(ctx, account); err != nil {
			return nil, err
		}
		return account, nil
	} else if err != nil {
		return nil, fmt.Errorf("find user by email, %w", err)
	}
	return nil, domain.ErrEmailRegistered
}
