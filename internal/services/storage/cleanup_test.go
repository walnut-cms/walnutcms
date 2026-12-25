package storage

import (
	"context"
	"io"
	"testing"
	"time"
)

type cleanupTestClient struct {
	deleteContext context.Context
	deletedKey    string
}

func (c *cleanupTestClient) Upload(context.Context, string, string, io.Reader, int64) (*UploadResult, error) {
	return nil, nil
}

func (c *cleanupTestClient) Download(context.Context, string) (io.ReadCloser, error) {
	return nil, nil
}

func (c *cleanupTestClient) DeleteObject(ctx context.Context, key string) error {
	c.deleteContext = ctx
	c.deletedKey = key
	return nil
}

func (c *cleanupTestClient) GetPublicURL(string) string { return "" }

func (c *cleanupTestClient) GetSignedURL(context.Context, string, int64) (string, error) {
	return "", nil
}

func TestDeleteObjectForCleanupUsesFreshBoundedContext(t *testing.T) {
	client := &cleanupTestClient{}
	if err := DeleteObjectForCleanup(client, "orphaned-key"); err != nil {
		t.Fatal(err)
	}
	if client.deletedKey != "orphaned-key" {
		t.Fatalf("deleted key = %q", client.deletedKey)
	}
	if err := client.deleteContext.Err(); err != context.Canceled {
		t.Fatalf("cleanup context error after return = %v, want context.Canceled", err)
	}
	deadline, ok := client.deleteContext.Deadline()
	if !ok || time.Until(deadline) > cleanupTimeout {
		t.Fatal("cleanup context did not have the expected timeout")
	}
}
