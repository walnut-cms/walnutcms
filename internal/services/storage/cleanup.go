package storage

import (
	"context"
	"time"
)

const cleanupTimeout = 10 * time.Second

// DeleteObjectForCleanup removes an object that was uploaded but could not be
// committed to the database. It deliberately outlives a canceled request.
func DeleteObjectForCleanup(client Client, key string) error {
	ctx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
	defer cancel()
	return client.DeleteObject(ctx, key)
}
