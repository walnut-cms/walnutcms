package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

const multipartMinimumPartSize int64 = 8 << 20
const multipartMaximumPartCount int64 = 10000
const multipartMaximumObjectSize int64 = 5_000_000_000_000

type multipartS3API interface {
	CreateMultipartUpload(context.Context, *s3.CreateMultipartUploadInput, ...func(*s3.Options)) (*s3.CreateMultipartUploadOutput, error)
	UploadPart(context.Context, *s3.UploadPartInput, ...func(*s3.Options)) (*s3.UploadPartOutput, error)
	CompleteMultipartUpload(context.Context, *s3.CompleteMultipartUploadInput, ...func(*s3.Options)) (*s3.CompleteMultipartUploadOutput, error)
	AbortMultipartUpload(context.Context, *s3.AbortMultipartUploadInput, ...func(*s3.Options)) (*s3.AbortMultipartUploadOutput, error)
}

// UploadMultipart streams a large recovery archive without the 5 GiB limit
// of a single S3 PutObject. Failure aborts the incomplete multipart upload;
// the caller separately downloads and hashes the completed object.
func UploadMultipart(ctx context.Context, client Client, key string, source io.ReaderAt, size int64) error {
	var api multipartS3API
	var bucket string
	switch concrete := client.(type) {
	case *S3Client:
		api, bucket = concrete.client, concrete.bucket
	case *R2Client:
		api, bucket = concrete.client, concrete.bucket
	default:
		return errors.New("recovery storage provider does not support multipart upload")
	}
	partSize, err := multipartPartSize(size)
	if err != nil {
		return err
	}
	created, err := api.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{
		Bucket: aws.String(bucket), Key: aws.String(key), ContentType: aws.String("application/octet-stream"),
	})
	if err != nil {
		return fmt.Errorf("start multipart recovery upload: %w", err)
	}
	uploadID := aws.ToString(created.UploadId)
	if uploadID == "" {
		return errors.New("recovery storage returned no multipart upload ID")
	}
	completed := false
	defer func() {
		if !completed {
			abortCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_, _ = api.AbortMultipartUpload(abortCtx, &s3.AbortMultipartUploadInput{
				Bucket: aws.String(bucket), Key: aws.String(key), UploadId: aws.String(uploadID),
			})
		}
	}()
	parts := make([]types.CompletedPart, 0, (size+partSize-1)/partSize)
	for offset, number := int64(0), int32(1); offset < size; offset, number = offset+partSize, number+1 {
		length := partSize
		if remaining := size - offset; remaining < length {
			length = remaining
		}
		result, err := api.UploadPart(ctx, &s3.UploadPartInput{
			Bucket: aws.String(bucket), Key: aws.String(key), UploadId: aws.String(uploadID),
			PartNumber: aws.Int32(number), ContentLength: aws.Int64(length),
			Body: io.NewSectionReader(source, offset, length),
		})
		if err != nil {
			return fmt.Errorf("upload recovery archive part %d: %w", number, err)
		}
		if aws.ToString(result.ETag) == "" {
			return fmt.Errorf("recovery archive part %d has no ETag", number)
		}
		parts = append(parts, types.CompletedPart{PartNumber: aws.Int32(number), ETag: result.ETag})
	}
	if _, err := api.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{
		Bucket: aws.String(bucket), Key: aws.String(key), UploadId: aws.String(uploadID),
		MultipartUpload: &types.CompletedMultipartUpload{Parts: parts},
	}); err != nil {
		return fmt.Errorf("complete multipart recovery upload: %w", err)
	}
	completed = true
	return nil
}

func multipartPartSize(size int64) (int64, error) {
	if size <= 0 || size > multipartMaximumObjectSize {
		return 0, errors.New("recovery archive exceeds S3 multipart size limits")
	}
	minimum := (size + multipartMaximumPartCount - 1) / multipartMaximumPartCount
	if minimum < multipartMinimumPartSize {
		return multipartMinimumPartSize, nil
	}
	// Round up to whole MiB parts for predictable upload and memory use.
	const unit int64 = 1 << 20
	return ((minimum + unit - 1) / unit) * unit, nil
}
