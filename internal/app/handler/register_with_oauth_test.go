package handler

import (
	"errors"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"ddd-example/internal/app/internal/service"
	"ddd-example/internal/domain"
	"ddd-example/pkg/oauth"
)

var _ = Describe("RegisterWithOauthHandler", func() {
	const (
		vendor     = "facebook"
		vendorUID  = "vendor-uid"
		inputEmail = "  Foo@Bar.com "
		wantEmail  = "foo@bar.com"
	)

	var (
		uow         *fakeUnitOfWork
		oauthTokens *service.OauthTokenService
		handler     *RegisterWithOauthHandler
	)

	BeforeEach(func() {
		uow = newFakeUnitOfWork()
		oauthTokens = &service.OauthTokenService{Cache: newFakeCacher()}
		handler = &RegisterWithOauthHandler{
			Uow:        uow,
			Session:    &service.SessionTokenService{Accounts: uow.repos.accounts},
			OauthToken: oauthTokens,
		}
	})

	// saveToken 预置三方用户信息，返回缓存凭证
	saveToken := func(ctx SpecContext) string {
		GinkgoHelper()

		token, err := oauthTokens.Save(ctx, &oauth.User{
			Vendor: vendor,
			ID:     vendorUID,
		})
		Expect(err).NotTo(HaveOccurred())
		return token
	}

	It("registers a new account and binds the vendor account", func(ctx SpecContext) {
		token := saveToken(ctx)

		account, sessionToken, err := handler.Handle(ctx, RegisterWithOauth{
			OauthToken: token,
			Email:      inputEmail,
		})

		Expect(err).NotTo(HaveOccurred())
		Expect(account).NotTo(BeNil())
		Expect(account.Email).To(Equal(wantEmail))
		Expect(sessionToken).NotTo(BeEmpty())
		Expect(uow.calls).To(Equal(1))

		Expect(uow.repos.accounts.creates).To(Equal(1))
		stored, err := uow.repos.accounts.FindByEmail(ctx, wantEmail)
		Expect(err).NotTo(HaveOccurred())
		Expect(stored.ID).To(Equal(account.ID))

		Expect(uow.repos.oauths.bindCalls).To(HaveLen(1))
		Expect(uow.repos.oauths.bindCalls[0]).To(Equal(fakeBindCall{
			AccountID: account.ID,
			Vendor:    vendor,
			VendorUID: vendorUID,
		}))

		// Session.Generate -> Suspend -> Accounts.Update，证明会话逻辑在事务之外执行
		Expect(uow.repos.accounts.updates).To(Equal(1))
	})

	It("rolls back the created account when binding fails", func(ctx SpecContext) {
		token := saveToken(ctx)

		sentinel := errors.New("bind vendor account failed")
		uow.repos.oauths.bindErr = sentinel

		account, sessionToken, err := handler.Handle(ctx, RegisterWithOauth{
			OauthToken: token,
			Email:      inputEmail,
		})

		Expect(errors.Is(err, sentinel)).To(BeTrue(), "unexpected error: %v", err)
		Expect(account).To(BeNil())
		Expect(sessionToken).To(BeEmpty())
		Expect(uow.calls).To(Equal(1))
		Expect(uow.lastErr).To(MatchError(sentinel))

		Expect(uow.repos.accounts.creates).To(Equal(1))
		_, err = uow.repos.accounts.FindByEmail(ctx, wantEmail)
		Expect(err).To(MatchError(domain.ErrAccountNotFound), "created account should be rolled back")

		// 未进入生成会话阶段
		Expect(uow.repos.accounts.updates).To(Equal(0))
	})
})
