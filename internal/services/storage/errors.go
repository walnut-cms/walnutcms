package storage

import "errors"

// IsBucketMissing reports whether the provider said the bucket itself does not
// exist, so none of its objects do either.
func IsBucketMissing(err error) bool {
	var apiErr interface{ ErrorCode() string }
	return errors.As(err, &apiErr) && apiErr.ErrorCode() == "NoSuchBucket"
}
