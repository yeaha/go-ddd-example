package handler

import (
	"context"
	"errors"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"ddd-example/internal/app/adapter"
	"ddd-example/internal/app/internal/service"
	"ddd-example/internal/domain"
	"ddd-example/pkg/oauth"

	"github.com/google/uuid"
)

// 下面的 fake 只实现 adapter 内约定的接口，不依赖任何数据库，
// 用来验证 handler 只与 UnitOfWork/Repository 抽象协作。
type fakeAccountRepository struct {
	accounts map[uuid.UUID]*domain.Account
}

func newFakeAccountRepository() *fakeAccountRepository {
	return &fakeAccountRepository{accounts: map[uuid.UUID]*domain.Account{}}
}

func (r *fakeAccountRepository) Find(_ context.Context, accountID uuid.UUID) (*domain.Account, error) {
	if account, ok := r.accounts[accountID]; ok {
		return account, nil
	}
	return nil, domain.ErrAccountNotFound
}

func (r *fakeAccountRepository) FindByEmail(_ context.Context, email string) (*domain.Account, error) {
	for _, account := range r.accounts {
		if account.Email == domain.NormalizeEmail(email) {
			return account, nil
		}
	}
	return nil, domain.ErrAccountNotFound
}

func (r *fakeAccountRepository) Create(_ context.Context, account *domain.Account) error {
	r.accounts[account.ID] = account
	return nil
}

func (r *fakeAccountRepository) Update(_ context.Context, account *domain.Account) error {
	r.accounts[account.ID] = account
	return nil
}

type fakeOauthRepository struct {
	bindings map[string]uuid.UUID
	bindErr  error
}

func newFakeOauthRepository() *fakeOauthRepository {
	return &fakeOauthRepository{bindings: map[string]uuid.UUID{}}
}

func (r *fakeOauthRepository) Bind(_ context.Context, accountID uuid.UUID, vendor, vendorUID string) error {
	if r.bindErr != nil {
		return r.bindErr
	}
	r.bindings[vendor+":"+vendorUID] = accountID
	return nil
}

func (r *fakeOauthRepository) Find(_ context.Context, vendor, vendorUID string) (uuid.UUID, error) {
	if accountID, ok := r.bindings[vendor+":"+vendorUID]; ok {
		return accountID, nil
	}
	return uuid.Nil, domain.ErrAccountNotFound
}

type fakeRepositories struct {
	accounts *fakeAccountRepository
	oauths   *fakeOauthRepository
}

func (r *fakeRepositories) Accounts() adapter.AccountRepository {
	return r.accounts
}

func (r *fakeRepositories) Oauths() adapter.OauthRepository {
	return r.oauths
}

type fakeUnitOfWork struct {
	accounts *fakeAccountRepository
	oauths   *fakeOauthRepository
	called   bool
}

func newFakeUnitOfWork() *fakeUnitOfWork {
	return &fakeUnitOfWork{
		accounts: newFakeAccountRepository(),
		oauths:   newFakeOauthRepository(),
	}
}

func (u *fakeUnitOfWork) Do(ctx context.Context, fn func(context.Context, adapter.Repositories) error) error {
	u.called = true
	return fn(ctx, &fakeRepositories{accounts: u.accounts, oauths: u.oauths})
}

type fakeCacher struct {
	values map[string][]byte
}

func newFakeCacher() *fakeCacher {
	return &fakeCacher{values: map[string][]byte{}}
}

func (c *fakeCacher) Put(_ context.Context, key string, value []byte, _ time.Duration) error {
	c.values[key] = value
	return nil
}

func (c *fakeCacher) Get(_ context.Context, key string) ([]byte, error) {
	if value, ok := c.values[key]; ok {
		return value, nil
	}
	return nil, domain.ErrMissingCache
}

func (c *fakeCacher) Delete(_ context.Context, key string) error {
	delete(c.values, key)
	return nil
}

var _ = Describe("RegisterWithOauthHandler", func() {
	const email = "oauth-user@test.com"

	var (
		uow        *fakeUnitOfWork
		oauthToken *service.OauthTokenService
		handler    *RegisterWithOauthHandler
		vendorUser *oauth.User
		token      string
	)

	BeforeEach(func(ctx SpecContext) {
		uow = newFakeUnitOfWork()
		oauthToken = &service.OauthTokenService{Cache: newFakeCacher()}
		handler = &RegisterWithOauthHandler{
			UoW:        uow,
			Session:    &service.SessionTokenService{Accounts: uow.accounts},
			OauthToken: oauthToken,
		}

		vendorUser = &oauth.User{ID: uuid.NewString(), Vendor: "facebook"}
		var err error
		token, err = oauthToken.Save(ctx, vendorUser)
		Expect(err).NotTo(HaveOccurred())
	})

	It("在 UnitOfWork 内完成注册与绑定，并签发会话凭证", func(ctx SpecContext) {
		account, sessionToken, err := handler.Handle(ctx, RegisterWithOauth{
			OauthToken: token,
			Email:      email,
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(uow.called).To(BeTrue())
		Expect(account).NotTo(BeNil())
		Expect(account.Email).To(Equal(email))
		Expect(sessionToken).NotTo(BeEmpty())

		Expect(uow.oauths.bindings[vendorUser.Vendor+":"+vendorUser.ID]).To(Equal(account.ID))
	})

	It("绑定失败时返回错误，不签发会话凭证", func(ctx SpecContext) {
		sentinel := errors.New("bind failed")
		uow.oauths.bindErr = sentinel

		_, sessionToken, err := handler.Handle(ctx, RegisterWithOauth{
			OauthToken: token,
			Email:      email,
		})
		Expect(err).To(MatchError(sentinel))
		Expect(sessionToken).To(BeEmpty())
	})
})
