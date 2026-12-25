package storage

import "testing"

func TestMultipartArchiveSizingStaysWithinS3PartLimits(t *testing.T) {
	for _, size := range []int64{64 << 20, 5 << 30, multipartMaximumObjectSize} {
		partSize, err := multipartPartSize(size)
		if err != nil {
			t.Fatalf("archive size %d: %v", size, err)
		}
		if partSize < multipartMinimumPartSize || (size+partSize-1)/partSize > multipartMaximumPartCount {
			t.Fatalf("archive size %d uses invalid part size %d", size, partSize)
		}
	}
	if _, err := multipartPartSize(multipartMaximumObjectSize + 1); err == nil {
		t.Fatal("oversized recovery archive was accepted")
	}
}
