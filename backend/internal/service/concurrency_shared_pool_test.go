//go:build unit

package service

import (
	"context"
	"testing"
)

type poolAccountReaderTest struct{ account *Account }

func (r poolAccountReaderTest) GetUpstreamPoolAccount(context.Context, int64) (*Account, error) {
	return r.account, nil
}

func (r poolAccountReaderTest) WithUpstreamPoolAdmission(ctx context.Context, id int64, fn func(*Account) error) error {
	return fn(r.account)
}

type poolCacheTest struct {
	stubConcurrencyCacheForTest
	poolAcquire bool
	released    int
}

func (c *poolCacheTest) AcquireSharedPoolSlot(context.Context, int64, int64, int, int, string) (bool, error) {
	return c.poolAcquire, nil
}
func (c *poolCacheTest) RefreshSharedPoolSlot(context.Context, int64, int64, string) (bool, error) {
	return true, nil
}
func (c *poolCacheTest) ReleaseSharedPoolSlot(context.Context, int64, int64, string) error {
	c.released++
	return nil
}
func (c *poolCacheTest) GetSharedPoolLoad(context.Context, int64, int64) (int, int, error) {
	return 0, 0, nil
}
func TestSharedPoolServiceRollbackAndRelease(t *testing.T) {
	c := &poolCacheTest{poolAcquire: true}
	svc := NewConcurrencyService(c)
	svc.SetUpstreamPoolAccountReader(poolAccountReaderTest{&Account{Extra: map[string]any{"upstream_pool_id": 1, "upstream_pool_concurrency": 2}}})
	r, err := svc.AcquireAccountSlot(context.Background(), 1, 1)
	if err != nil || r.Acquired || c.released != 1 {
		t.Fatalf("rollback: %#v %v releases=%d", r, err, c.released)
	}
	c.acquireResult = true
	r, err = svc.AcquireAccountSlot(context.Background(), 1, 1)
	if err != nil || !r.Acquired {
		t.Fatalf("acquire: %#v %v", r, err)
	}
	r.ReleaseFunc()
	r.ReleaseFunc()
	if c.released != 2 {
		t.Fatalf("release count %d", c.released)
	}
}
