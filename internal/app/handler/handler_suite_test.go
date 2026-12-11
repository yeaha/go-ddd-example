package handler

import (
	"context"
	"sync"
	"testing"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"ddd-example/internal/app/adapter"
	"ddd-example/internal/app/event"
	"ddd-example/internal/domain"

	"github.com/google/uuid"
	"github.com/reactivex/rxgo/v2"
)

func TestHandler(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Handler Suite")
}

var (
	publishedMu sync.Mutex
	published   []any

	eventCancel     context.CancelFunc
	eventReaderDone chan struct{}
)

// handler 测试不启动 observer，事件流没有消费者时每次 Publish 会等待 3s 超时；
// suite 级订阅只做消费，保证 handler 的测试聚焦于事务与仓储行为。
var _ = BeforeSuite(func() {
	ctx, cancel := context.WithCancel(context.Background())
	eventCancel = cancel
	eventReaderDone = make(chan struct{})

	items := event.Stream.Observe(rxgo.WithContext(ctx))
	go func() {
		defer close(eventReaderDone)

		for {
			select {
			case <-ctx.Done():
				return
			case item, ok := <-items:
				if !ok {
					return
				} else if item.Error() {
					continue
				}

				publishedMu.Lock()
				published = append(published, item.V)
				publishedMu.Unlock()
			}
		}
	}()
})

var _ = AfterSuite(func() {
	eventCancel()
	Eventually(eventReaderDone, time.Second).Should(BeClosed())
})

var _ = BeforeEach(func() {
	publishedMu.Lock()
	published = nil
	publishedMu.Unlock()
})

// fakeUnitOfWork 内存实现事务边界，回调返回错误时恢复快照模拟回滚
type fakeUnitOfWork struct {
	repos   *fakeRepositories
	calls   int
	lastErr error
}

func newFakeUnitOfWork() *fakeUnitOfWork {
	return &fakeUnitOfWork{repos: newFakeRepositories()}
}

func (u *fakeUnitOfWork) Do(_ context.Context, fn func(repos adapter.Repositories) error) error {
	u.calls++

	snapshot := u.repos.snapshot()
	err := fn(u.repos)
	u.lastErr = err
	if err != nil {
		u.repos.restore(snapshot)
	}
	return err
}

// fakeRepositories 事务内仓储集合
type fakeRepositories struct {
	accounts *fakeAccountRepository
	oauths   *fakeOauthRepository
}

func newFakeRepositories() *fakeRepositories {
	return &fakeRepositories{
		accounts: newFakeAccountRepository(),
		oauths:   newFakeOauthRepository(),
	}
}

func (r *fakeRepositories) Accounts() adapter.AccountRepository { return r.accounts }

func (r *fakeRepositories) Oauths() adapter.OauthRepository { return r.oauths }

func (r *fakeRepositories) snapshot() fakeSnapshot {
	return fakeSnapshot{
		accounts: r.accounts.cloneData(),
		oauths:   r.oauths.cloneData(),
	}
}

// restore 只恢复仓储数据，保留调用次数等观测数据
func (r *fakeRepositories) restore(s fakeSnapshot) {
	r.accounts.data = s.accounts
	r.oauths.data = s.oauths
}

type fakeSnapshot struct {
	accounts map[uuid.UUID]*domain.Account
	oauths   map[string]uuid.UUID
}

// fakeAccountRepository 账号内存存储
type fakeAccountRepository struct {
	data    map[uuid.UUID]*domain.Account
	creates int
	updates int
}

func newFakeAccountRepository() *fakeAccountRepository {
	return &fakeAccountRepository{data: map[uuid.UUID]*domain.Account{}}
}

func (r *fakeAccountRepository) cloneData() map[uuid.UUID]*domain.Account {
	data := make(map[uuid.UUID]*domain.Account, len(r.data))
	for id, account := range r.data {
		copied := *account
		data[id] = &copied
	}
	return data
}

func (r *fakeAccountRepository) Find(_ context.Context, id uuid.UUID) (*domain.Account, error) {
	account, ok := r.data[id]
	if !ok {
		return nil, domain.ErrAccountNotFound
	}

	copied := *account
	return &copied, nil
}

func (r *fakeAccountRepository) FindByEmail(_ context.Context, email string) (*domain.Account, error) {
	email = domain.NormalizeEmail(email)
	for _, account := range r.data {
		if domain.NormalizeEmail(account.Email) == email {
			copied := *account
			return &copied, nil
		}
	}
	return nil, domain.ErrAccountNotFound
}

func (r *fakeAccountRepository) Create(_ context.Context, account *domain.Account) error {
	copied := *account
	r.data[account.ID] = &copied
	r.creates++
	return nil
}

func (r *fakeAccountRepository) Update(_ context.Context, account *domain.Account) error {
	if _, ok := r.data[account.ID]; !ok {
		return domain.ErrAccountNotFound
	}

	copied := *account
	r.data[account.ID] = &copied
	r.updates++
	return nil
}

// fakeBindCall 记录 Bind 调用参数
type fakeBindCall struct {
	AccountID uuid.UUID
	Vendor    string
	VendorUID string
}

// fakeOauthRepository 三方账号关联内存存储
type fakeOauthRepository struct {
	data      map[string]uuid.UUID
	bindCalls []fakeBindCall
	bindErr   error
}

func newFakeOauthRepository() *fakeOauthRepository {
	return &fakeOauthRepository{data: map[string]uuid.UUID{}}
}

func (r *fakeOauthRepository) cloneData() map[string]uuid.UUID {
	data := make(map[string]uuid.UUID, len(r.data))
	for k, v := range r.data {
		data[k] = v
	}
	return data
}

func oauthKey(vendor, vendorUID string) string {
	return vendor + "/" + vendorUID
}

func (r *fakeOauthRepository) Bind(_ context.Context, accountID uuid.UUID, vendor, vendorUID string) error {
	r.bindCalls = append(r.bindCalls, fakeBindCall{
		AccountID: accountID,
		Vendor:    vendor,
		VendorUID: vendorUID,
	})
	if r.bindErr != nil {
		return r.bindErr
	}

	r.data[oauthKey(vendor, vendorUID)] = accountID
	return nil
}

func (r *fakeOauthRepository) Find(_ context.Context, vendor, vendorUID string) (uuid.UUID, error) {
	accountID, ok := r.data[oauthKey(vendor, vendorUID)]
	if !ok {
		return uuid.Nil, domain.ErrAccountNotFound
	}
	return accountID, nil
}

// fakeCacher 缓存内存存储
type fakeCacher struct {
	data map[string][]byte
}

func newFakeCacher() *fakeCacher {
	return &fakeCacher{data: map[string][]byte{}}
}

func (c *fakeCacher) Put(_ context.Context, key string, value []byte, _ time.Duration) error {
	copied := make([]byte, len(value))
	copy(copied, value)
	c.data[key] = copied
	return nil
}

func (c *fakeCacher) Get(_ context.Context, key string) ([]byte, error) {
	value, ok := c.data[key]
	if !ok {
		return nil, domain.ErrMissingCache
	}

	copied := make([]byte, len(value))
	copy(copied, value)
	return copied, nil
}

func (c *fakeCacher) Delete(_ context.Context, key string) error {
	delete(c.data, key)
	return nil
}
