package infra

import (
	"errors"
	"fmt"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"ddd-example/internal/app/adapter"
	"ddd-example/internal/domain"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/samber/do/v2"
)

var _ = Describe("unitOfWork", func() {
	var (
		uow       *unitOfWork
		email     string
		vendor    string
		vendorUID string
	)

	BeforeEach(func() {
		// 直接以 testDB 为基础库，不能用 beginTestTx() 包一层，
		// 否则验证的是外层事务的回滚，无法验证 UoW 自身的提交行为。
		uow = &unitOfWork{db: testDB}
		email = fmt.Sprintf("uow-%s@test.com", uuid.NewString())
		vendor = "uow-vendor"
		vendorUID = uuid.NewString()
	})

	// newAccount 构造待创建账号
	newAccount := func() *domain.Account {
		GinkgoHelper()

		account := &domain.Account{ID: uuid.New()}
		Expect(account.SetEmail(email)).To(Succeed())
		Expect(account.SetPassword("abcdef")).To(Succeed())
		return account
	}

	// baseAccounts 绑定基础库（非事务）的账号仓库，用于验证提交/回滚结果
	baseAccounts := func() adapter.AccountRepository {
		return newAccountDBRepository(testDB)
	}

	It("commits the changes when the callback returns nil", func(ctx SpecContext) {
		var accountID uuid.UUID

		Expect(uow.Do(ctx, func(repos adapter.Repositories) error {
			account := newAccount()
			accountID = account.ID
			return repos.Accounts().Create(ctx, account)
		})).To(Succeed())

		account, err := baseAccounts().FindByEmail(ctx, email)
		Expect(err).NotTo(HaveOccurred())
		Expect(account).NotTo(BeNil())
		Expect(account.ID).To(Equal(accountID))
		Expect(account.Email).To(Equal(email))
	}, specTimeout)

	It("rolls back the changes and returns the callback error", func(ctx SpecContext) {
		sentinel := errors.New("rollback on purpose")
		var accountID uuid.UUID

		err := uow.Do(ctx, func(repos adapter.Repositories) error {
			account := newAccount()
			accountID = account.ID
			if err := repos.Accounts().Create(ctx, account); err != nil {
				return err
			} else if err := repos.Oauths().Bind(ctx, account.ID, vendor, vendorUID); err != nil {
				return err
			}
			return sentinel
		})
		Expect(errors.Is(err, sentinel)).To(BeTrue(), "callback error should be returned as is, got %v", err)

		_, err = baseAccounts().FindByEmail(ctx, email)
		Expect(err).To(MatchError(domain.ErrAccountNotFound), "account should be rolled back")

		_, err = NewOauthRepository(testDB).Find(ctx, vendor, vendorUID)
		Expect(err).To(MatchError(domain.ErrAccountNotFound), "oauth binding should be rolled back")
		Expect(accountID).NotTo(Equal(uuid.Nil))
	}, specTimeout)

	It("binds both repositories to the same transaction", func(ctx SpecContext) {
		// 仓储是事务内的按需工厂：每次 Accounts()/Oauths() 都基于同一个事务句柄新建实例，
		// 因此本 spec 里多次调用 Accounts() 仍必须看到同一事务内的写入。
		var accountID uuid.UUID

		Expect(uow.Do(ctx, func(repos adapter.Repositories) error {
			account := newAccount()
			accountID = account.ID

			if err := repos.Accounts().Create(ctx, account); err != nil {
				return err
			}

			// 同一事务内可见刚写入的账号（直查，避开 entity 内存缓存）
			found, err := repos.Accounts().FindByEmail(ctx, email)
			if err != nil {
				return err
			} else if found.ID != account.ID {
				return fmt.Errorf("unexpected account id %s, want %s", found.ID, account.ID)
			}

			return repos.Oauths().Bind(ctx, account.ID, vendor, vendorUID)
		})).To(Succeed())

		got, err := NewOauthRepository(testDB).Find(ctx, vendor, vendorUID)
		Expect(err).NotTo(HaveOccurred())
		Expect(got).To(Equal(accountID))
	}, specTimeout)

	It("is resolvable from the DI container as the adapter interface", func(ctx SpecContext) {
		injector := do.New(do.Eager(testDB), Providers)

		got, err := do.Invoke[adapter.UnitOfWork](injector)
		Expect(err).NotTo(HaveOccurred())
		Expect(got).NotTo(BeNil())
		_, ok := got.(*unitOfWork)
		Expect(ok).To(BeTrue())
		Expect(got).NotTo(BeAssignableToTypeOf((*sqlx.DB)(nil)))
	}, specTimeout)
})
