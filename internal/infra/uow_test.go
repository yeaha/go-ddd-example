package infra

import (
	"context"
	"errors"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"ddd-example/internal/app/adapter"
	"ddd-example/internal/domain"

	"github.com/google/uuid"
)

var _ = Describe("unitOfWork", func() {
	var (
		uow   adapter.UnitOfWork
		email string
	)

	BeforeEach(func() {
		uow = NewUnitOfWork(testDB)
		email = uuid.NewString() + "@test.com"

		// unitOfWork 自己提交事务，数据不受 spec 级事务回滚保护，这里主动清理
		DeferCleanup(func() {
			_, err := testDB.Exec(`DELETE FROM accounts WHERE email = ?`, email)
			Expect(err).NotTo(HaveOccurred(), "cleanup accounts")
			_, err = testDB.Exec(`DELETE FROM oauth_accounts WHERE vendor_uid = ?`, email)
			Expect(err).NotTo(HaveOccurred(), "cleanup oauth_accounts")
		})
	})

	newAccount := func() *domain.Account {
		GinkgoHelper()

		account := &domain.Account{ID: uuid.New()}
		Expect(account.SetEmail(email)).To(Succeed())
		Expect(account.SetPassword("abcdef")).To(Succeed())
		return account
	}

	It("提交事务内完成的多次仓储操作", func(ctx SpecContext) {
		account := newAccount()

		Expect(uow.Do(ctx, func(ctx context.Context, repos adapter.Repositories) error {
			Expect(repos.Accounts()).NotTo(BeNil())
			Expect(repos.Oauths()).NotTo(BeNil())

			if err := repos.Accounts().Create(ctx, account); err != nil {
				return err
			}
			return repos.Oauths().Bind(ctx, account.ID, "test", email)
		})).To(Succeed())

		// 事务外使用新的仓储实例读取，确认数据已经提交
		accounts := newAccountDBRepository(testDB)
		saved, err := accounts.FindByEmail(ctx, email)
		Expect(err).NotTo(HaveOccurred())
		Expect(saved.ID).To(Equal(account.ID))

		accountID, err := NewOauthRepository(testDB).Find(ctx, "test", email)
		Expect(err).NotTo(HaveOccurred())
		Expect(accountID).To(Equal(account.ID))
	}, specTimeout)

	It("fn返回错误时回滚事务内的全部写入", func(ctx SpecContext) {
		account := newAccount()
		sentinel := errors.New("business failed")

		err := uow.Do(ctx, func(ctx context.Context, repos adapter.Repositories) error {
			if err := repos.Accounts().Create(ctx, account); err != nil {
				return err
			}
			if err := repos.Oauths().Bind(ctx, account.ID, "test", email); err != nil {
				return err
			}
			return sentinel
		})
		Expect(err).To(MatchError(sentinel))

		accounts := newAccountDBRepository(testDB)
		_, err = accounts.FindByEmail(ctx, email)
		Expect(err).To(MatchError(domain.ErrAccountNotFound))

		_, err = NewOauthRepository(testDB).Find(ctx, "test", email)
		Expect(err).To(MatchError(domain.ErrAccountNotFound))
	}, specTimeout)
})
