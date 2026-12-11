//go:build unit

package service

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type blockingUpdateStatusClient struct {
	updateServiceGitHubClientStub
	stage   string
	entered chan struct{}
	release chan struct{}
}

func (c *blockingUpdateStatusClient) block(stage string) {
	if c.stage == stage {
		close(c.entered)
		<-c.release
	}
}

func (c *blockingUpdateStatusClient) FetchLatestRelease(context.Context, string) (*GitHubRelease, error) {
	c.block("lookup")
	return c.releaseInfo(), nil
}

func (c *blockingUpdateStatusClient) FetchRecentReleases(context.Context, string, int) ([]*GitHubRelease, error) {
	c.block("lookup")
	return []*GitHubRelease{c.releaseInfo()}, nil
}

func (c *blockingUpdateStatusClient) releaseInfo() *GitHubRelease {
	return c.updateServiceGitHubClientStub.release
}

func (c *blockingUpdateStatusClient) DownloadFile(context.Context, string, string, int64) error {
	c.block("download")
	// Never replace the test executable in this test.
	return errors.New("controlled download failure")
}

func TestUpdateServiceStatusDuringOperation(t *testing.T) {
	for _, operation := range []string{"update", "rollback"} {
		for _, stage := range []string{"lookup", "download"} {
			t.Run(operation+"-"+stage, func(t *testing.T) {
				client := &blockingUpdateStatusClient{stage: stage, entered: make(chan struct{}), release: make(chan struct{})}
				var releaseOnce sync.Once
				unblock := func() { releaseOnce.Do(func() { close(client.release) }) }
				t.Cleanup(unblock)
				svc := NewUpdateService(&updateServiceCacheStub{}, client, "1.0.0", "release")
				version := "2.0.0"
				if operation == "rollback" {
					version = "0.9.0"
				}
				client.updateServiceGitHubClientStub.release = &GitHubRelease{
					TagName: "v" + version,
					Assets:  []GitHubAsset{{Name: svc.getArchiveName(), BrowserDownloadURL: "https://github.com/example/" + svc.getArchiveName()}},
				}
				done := make(chan error, 1)
				go func() {
					if operation == "rollback" {
						done <- svc.RollbackToVersion(context.Background(), version)
					} else {
						done <- svc.PerformUpdate(context.Background())
					}
				}()
				select {
				case <-client.entered:
				case <-time.After(5 * time.Second):
					t.Fatal("operation did not reach blocked stage")
				}

				read := make(chan UpdateStatus, 1)
				go func() { read <- svc.GetUpdateStatus() }()
				select {
				case status := <-read:
					require.Equal(t, UpdateStatus{Version: "1.0.0", Operation: operation, InProgress: true}, status)
				case <-time.After(time.Second):
					t.Fatal("read-only status blocked behind installation")
				}
				// Both public mutation entry points reject a second operation before
				// release lookup or file replacement; the installation lock remains.
				require.ErrorIs(t, svc.PerformUpdate(context.Background()), ErrSystemOperationBusy)
				require.ErrorIs(t, svc.Rollback(), ErrSystemOperationBusy)
				require.ErrorIs(t, svc.RollbackToVersion(context.Background(), "0.9.0"), ErrSystemOperationBusy)
				unblock()
				select {
				case err := <-done:
					require.ErrorContains(t, err, "controlled download failure")
				case <-time.After(5 * time.Second):
					t.Fatal("operation did not finish")
				}
				require.Equal(t, UpdateStatus{Version: "1.0.0", Operation: operation}, svc.GetUpdateStatus())
			})
		}
	}
}
