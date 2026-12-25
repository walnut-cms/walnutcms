// Package state persists the sidecar's migration checkpoints in a local bbolt
// file so an interrupted run resumes where it left off. Server-side
// import_refs are the second line of defense: losing this file costs
// re-checks, never duplicates.
package state

import (
	"encoding/json"
	"fmt"
	"time"

	bolt "go.etcd.io/bbolt"
)

var (
	bucketMeta        = []byte("meta")
	bucketTerms       = []byte("terms")
	bucketItems       = []byte("items")
	bucketMedia       = []byte("media")
	bucketAttachments = []byte("attachments")
)

const (
	StatusPending = "pending"
	StatusDone    = "done"
	StatusWarn    = "done-with-warnings"
	StatusFailed  = "failed"
)

type ItemState struct {
	Status   string   `json:"status"`
	EntryID  string   `json:"entry_id,omitempty"`
	Error    string   `json:"error,omitempty"`
	Warnings []string `json:"warnings,omitempty"`
	Attempts int      `json:"attempts,omitempty"`
}

type MediaState struct {
	Status  string `json:"status"`
	AssetID string `json:"asset_id,omitempty"`
	URL     string `json:"url,omitempty"`
	Error   string `json:"error,omitempty"`
}

type Store struct {
	db *bolt.DB
}

func Open(path string) (*Store, error) {
	db, err := bolt.Open(path, 0o600, &bolt.Options{Timeout: 2 * time.Second})
	if err != nil {
		return nil, err
	}

	err = db.Update(func(tx *bolt.Tx) error {
		for _, name := range [][]byte{bucketMeta, bucketTerms, bucketItems, bucketMedia, bucketAttachments} {
			if _, err := tx.CreateBucketIfNotExists(name); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		_ = db.Close()
		return nil, err
	}

	return &Store{db: db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

// CheckFingerprint refuses to resume against a different WXR/site/CMS than
// the state file was created for. An empty stored fingerprint adopts the new
// one.
func (s *Store) CheckFingerprint(fingerprint string) error {
	var stored string
	if err := s.db.View(func(tx *bolt.Tx) error {
		stored = string(tx.Bucket(bucketMeta).Get([]byte("fingerprint")))
		return nil
	}); err != nil {
		return err
	}

	if stored == "" {
		return s.db.Update(func(tx *bolt.Tx) error {
			return tx.Bucket(bucketMeta).Put([]byte("fingerprint"), []byte(fingerprint))
		})
	}
	if stored != fingerprint {
		return fmt.Errorf("state file belongs to a different run (stored %s, current %s); use a fresh --state file or the original inputs", stored, fingerprint)
	}
	return nil
}

func putJSON(tx *bolt.Tx, bucket []byte, key string, value interface{}) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return tx.Bucket(bucket).Put([]byte(key), data)
}

func getJSON(tx *bolt.Tx, bucket []byte, key string, target interface{}) (bool, error) {
	data := tx.Bucket(bucket).Get([]byte(key))
	if data == nil {
		return false, nil
	}
	return true, json.Unmarshal(data, target)
}

func (s *Store) TermDone(externalID string) (bool, error) {
	var done bool
	err := s.db.View(func(tx *bolt.Tx) error {
		done = tx.Bucket(bucketTerms).Get([]byte(externalID)) != nil
		return nil
	})
	return done, err
}

func (s *Store) SetTermDone(externalID, termID string) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket(bucketTerms).Put([]byte(externalID), []byte(termID))
	})
}

func (s *Store) GetItem(externalID string) (*ItemState, error) {
	var item ItemState
	var found bool
	err := s.db.View(func(tx *bolt.Tx) error {
		var err error
		found, err = getJSON(tx, bucketItems, externalID, &item)
		return err
	})
	if err != nil || !found {
		return nil, err
	}
	return &item, nil
}

func (s *Store) SetItem(externalID string, item ItemState) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		return putJSON(tx, bucketItems, externalID, item)
	})
}

// ResetFailedItems flips failed items back to pending so `retry-failed` can
// reprocess only those.
func (s *Store) ResetFailedItems() (int, error) {
	count := 0
	err := s.db.Update(func(tx *bolt.Tx) error {
		bucket := tx.Bucket(bucketItems)
		cursor := bucket.Cursor()
		for key, value := cursor.First(); key != nil; key, value = cursor.Next() {
			var item ItemState
			if err := json.Unmarshal(value, &item); err != nil {
				continue
			}
			if item.Status != StatusFailed {
				continue
			}
			item.Status = StatusPending
			item.Error = ""
			data, err := json.Marshal(item)
			if err != nil {
				return err
			}
			if err := bucket.Put(key, data); err != nil {
				return err
			}
			count++
		}
		return nil
	})
	return count, err
}

func (s *Store) CountItems() (map[string]int, error) {
	counts := map[string]int{}
	err := s.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket(bucketItems).ForEach(func(_, value []byte) error {
			var item ItemState
			if err := json.Unmarshal(value, &item); err != nil {
				return nil
			}
			counts[item.Status]++
			return nil
		})
	})
	return counts, err
}

func (s *Store) GetMedia(sourceURL string) (*MediaState, error) {
	var media MediaState
	var found bool
	err := s.db.View(func(tx *bolt.Tx) error {
		var err error
		found, err = getJSON(tx, bucketMedia, sourceURL, &media)
		return err
	})
	if err != nil || !found {
		return nil, err
	}
	return &media, nil
}

func (s *Store) SetMedia(sourceURL string, media MediaState) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		return putJSON(tx, bucketMedia, sourceURL, media)
	})
}

func (s *Store) SetAttachmentURL(attachmentID, url string) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket(bucketAttachments).Put([]byte(attachmentID), []byte(url))
	})
}

func (s *Store) GetAttachmentURL(attachmentID string) (string, error) {
	var url string
	err := s.db.View(func(tx *bolt.Tx) error {
		url = string(tx.Bucket(bucketAttachments).Get([]byte(attachmentID)))
		return nil
	})
	return url, err
}
