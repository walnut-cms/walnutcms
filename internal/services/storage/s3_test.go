package storage

import (
	"context"
	"net/url"
	"testing"
)

func TestS3SignedURLUsesAWSV4Signature(t *testing.T) {
	t.Parallel()
	client := NewS3Client(&Config{
		Bucket:          "private-bucket",
		AccessKey:       "test-access-key",
		SecretKey:       "test-secret-key",
		Region:          "us-east-1",
		IsPrivate:       true,
		CloudFrontURL:   "https://cdn.example.com",
		CloudFrontKeyID: "legacy-key-id",
	})

	signedURL, err := client.GetSignedURL(context.Background(), "uploads/image.png", 300)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(signedURL)
	if err != nil {
		t.Fatal(err)
	}
	query := parsed.Query()
	if query.Get("X-Amz-Signature") == "" {
		t.Fatalf("signed URL is missing X-Amz-Signature: %s", signedURL)
	}
	if query.Get("Policy") != "" {
		t.Fatalf("signed URL contains an unsigned CloudFront policy: %s", signedURL)
	}
}
