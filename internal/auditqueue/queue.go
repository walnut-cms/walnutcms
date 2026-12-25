// Package auditqueue stores failed audit writes durably until PostgreSQL recovers.
// Files must live on persistent storage supporting filesystem locks and fsync.
package auditqueue

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"time"

	bolt "go.etcd.io/bbolt"
)

var ErrFull = errors.New("audit retry queue is full")

var (
	eventsBucket = []byte("events")
	metaBucket   = []byte("meta")
	bytesKey     = []byte("bytes")
)

type Entry struct {
	ID      string
	Payload []byte
}

type Queue struct {
	path     string
	maxBytes uint64
}

func New(directory string) *Queue {
	return &Queue{path: filepath.Join(directory, "events.db"), maxBytes: 64 << 20}
}

// Each operation holds the file lock briefly. API/worker processes may share a
// queue; no file lock is held while contacting PostgreSQL.
func (q *Queue) withDB(fn func(*bolt.DB) error) (err error) {
	if err := os.MkdirAll(filepath.Dir(q.path), 0o700); err != nil {
		return err
	}
	info, err := os.Lstat(q.path)
	if err == nil && !info.Mode().IsRegular() {
		return errors.New("audit queue must be a regular file")
	}
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	db, err := bolt.Open(q.path, 0o600, &bolt.Options{Timeout: time.Second})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	return fn(db)
}

func (q *Queue) Initialize() error {
	return q.withDB(func(db *bolt.DB) error {
		return db.Update(func(tx *bolt.Tx) error {
			if _, err := tx.CreateBucketIfNotExists(eventsBucket); err != nil {
				return err
			}
			_, err := tx.CreateBucketIfNotExists(metaBucket)
			return err
		})
	})
}

func (q *Queue) Put(id string, payload []byte) error {
	return q.withDB(func(db *bolt.DB) error {
		return db.Update(func(tx *bolt.Tx) error {
			bucket, err := tx.CreateBucketIfNotExists(eventsBucket)
			if err != nil {
				return err
			}
			meta, err := tx.CreateBucketIfNotExists(metaBucket)
			if err != nil {
				return err
			}
			if len(id) == 0 || len(payload) == 0 {
				return errors.New("audit event ID and payload are required")
			}
			previous := bucket.Get([]byte(id))
			if previous != nil {
				if !bytes.Equal(previous, payload) {
					return errors.New("audit event ID already contains another payload")
				}
				return nil
			}
			used := pendingBytes(meta) + uint64(len(id)+len(payload))
			if used > q.maxBytes {
				return ErrFull
			}
			if err := bucket.Put([]byte(id), payload); err != nil {
				return err
			}
			return putPendingBytes(meta, used)
		})
	})
}

// Batch resumes after a cursor so a permanently failing event cannot starve
// later entries. Returned bytes are copied before releasing the read lock.
func (q *Queue) Batch(after string, limit int) ([]Entry, error) {
	var entries []Entry
	err := q.withDB(func(db *bolt.DB) error {
		return db.View(func(tx *bolt.Tx) error {
			bucket := tx.Bucket(eventsBucket)
			if bucket == nil {
				return nil
			}
			cursor := bucket.Cursor()
			key, value := cursor.Seek([]byte(after))
			if string(key) == after {
				key, value = cursor.Next()
			}
			for ; key != nil && len(entries) < limit; key, value = cursor.Next() {
				entries = append(entries, Entry{ID: string(key), Payload: bytes.Clone(value)})
			}
			return nil
		})
	})
	return entries, err
}

func (q *Queue) Delete(id string) error {
	return q.withDB(func(db *bolt.DB) error {
		return db.Update(func(tx *bolt.Tx) error {
			bucket := tx.Bucket(eventsBucket)
			if bucket == nil {
				return nil
			}
			value := bucket.Get([]byte(id))
			if value == nil {
				return nil
			}
			meta := tx.Bucket(metaBucket)
			used := pendingBytes(meta) - uint64(len(id)+len(value))
			if err := bucket.Delete([]byte(id)); err != nil {
				return err
			}
			return putPendingBytes(meta, used)
		})
	})
}

type Stats struct {
	Events        int
	Bytes         uint64
	CapacityBytes uint64
}

// Stats reads queue metadata without loading or decrypting event payloads.
func (q *Queue) Stats() (Stats, error) {
	stats := Stats{CapacityBytes: q.maxBytes}
	err := q.withDB(func(db *bolt.DB) error {
		return db.View(func(tx *bolt.Tx) error {
			if bucket := tx.Bucket(eventsBucket); bucket != nil {
				stats.Events = bucket.Stats().KeyN
			}
			if meta := tx.Bucket(metaBucket); meta != nil {
				stats.Bytes = pendingBytes(meta)
			}
			return nil
		})
	})
	return stats, err
}

func pendingBytes(meta *bolt.Bucket) uint64 {
	if value := meta.Get(bytesKey); len(value) == 8 {
		return binary.BigEndian.Uint64(value)
	}
	return 0
}

func putPendingBytes(meta *bolt.Bucket, value uint64) error {
	var encoded [8]byte
	binary.BigEndian.PutUint64(encoded[:], value)
	return meta.Put(bytesKey, encoded[:])
}
