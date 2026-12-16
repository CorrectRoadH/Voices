package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type AudioConfig struct {
	Endpoint, Bucket, Region, AccessKey, SecretKey string
	DisableWrites                                  bool
}

type Objects interface {
	Put(ctx context.Context, key string, body io.ReadSeeker, size int64) error
	Range(ctx context.Context, key string, start, end, total int64) ([]byte, error)
	Delete(ctx context.Context, key string) error
}

func (s *Store) Configure(ctx context.Context, c AudioConfig) error {
	if c == (AudioConfig{}) {
		var required bool
		if err := s.Pool.QueryRow(ctx, "SELECT EXISTS(SELECT FROM audio_target) OR EXISTS(SELECT FROM audio_objects)").Scan(&required); err != nil {
			return err
		}
		if required {
			return errors.New("S3 connection required")
		}
		return nil
	}
	client, err := NewS3(c)
	if err != nil {
		return err
	}
	if !s.RestoreMode {
		if _, err = s.Pool.Exec(ctx, "INSERT INTO audio_target(endpoint,bucket) VALUES($1,$2) ON CONFLICT DO NOTHING", c.Endpoint, c.Bucket); err != nil {
			return err
		}
	}
	var matches bool
	if err = s.Pool.QueryRow(ctx, "SELECT endpoint=$1 AND bucket=$2 FROM audio_target", c.Endpoint, c.Bucket).Scan(&matches); err != nil || !matches {
		return errors.New("S3 target mismatch")
	}
	s.Objects = client
	s.WriteS3 = !c.DisableWrites && !s.RestoreMode
	return nil
}

func (s *Store) NewAudioWriter(ctx context.Context, recording string, job *JobFence) (*Writer, error) {
	if s.RestoreMode {
		return nil, ErrNotReady
	}
	w, err := s.NewWriter(ctx, recording, job)
	if err == nil {
		w.audio = true
	}
	return w, err
}

func (r *Reader) checkLease() error {
	var valid bool
	err := r.store.Pool.QueryRow(r.ctx, "SELECT EXISTS(SELECT FROM blob_read_leases l JOIN recordings r ON r.id=$2 WHERE l.id=$1 AND l.blob_id=$3 AND l.expires_at>clock_timestamp() AND r.state<>'deleting')", r.ID, r.RecordingID, r.BlobID).Scan(&valid)
	if err != nil {
		return err
	}
	if !valid {
		return ErrLease
	}
	return nil
}

func (w *Writer) writeObject(src io.Reader, max int64) error {
	f, ok := src.(io.ReadSeeker)
	if !ok {
		return errors.New("seekable audio required")
	}
	size, digest, err := hashAudio(f, max)
	if err != nil {
		return err
	}
	key, err := w.store.upload(w.ctx, w.ID, f, size, digest)
	if err != nil {
		return err
	}
	w.objectKey, w.Size, w.Digest = key, size, digest
	return nil
}

func hashAudio(src io.Reader, limit int64) (int64, string, error) {
	h := sha256.New()
	n, err := io.CopyBuffer(h, io.LimitReader(src, limit+1), make([]byte, 256<<10))
	if err != nil {
		return 0, "", err
	}
	if n <= 0 || n > limit {
		return 0, "", errors.New("invalid audio size")
	}
	return n, hex.EncodeToString(h.Sum(nil)), nil
}

func (s *Store) upload(ctx context.Context, id string, f io.ReadSeeker, size int64, digest string) (string, error) {
	if s.Objects == nil || s.RestoreMode {
		return "", ErrNotReady
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	key := "audio/" + uuid.NewString()
	if _, err := s.Pool.Exec(ctx, "INSERT INTO audio_objects(object_key,blob_id,state) VALUES($1,$2,'pending')", key, id); err != nil {
		return "", err
	}
	putCtx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	if err := s.Objects.Put(putCtx, key, f, size); err != nil {
		return "", err
	}
	h := sha256.New()
	for pos := int64(0); pos < size; {
		end := min(pos+4*ChunkSize, size)
		data, err := s.Objects.Range(ctx, key, pos, end-1, size)
		if err != nil {
			return "", err
		}
		if int64(len(data)) != end-pos {
			return "", io.ErrUnexpectedEOF
		}
		h.Write(data)
		pos = end
	}
	if hex.EncodeToString(h.Sum(nil)) != digest {
		return "", errors.New("audio object checksum mismatch")
	}
	return key, nil
}

// The caller holds the blob lock and validates the writer or migration lease.
func publishObject(ctx context.Context, tx pgx.Tx, id, key string, size int64, digest string) error {
	tag, err := tx.Exec(ctx, "UPDATE audio_objects SET state='live' WHERE object_key=$1 AND blob_id=$2 AND state='pending' AND available_at>clock_timestamp()", key, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrLease
	}
	_, err = tx.Exec(ctx, "UPDATE blobs SET state='ready',object_key=$2,size_bytes=$3,sha256=$4,writer_id=NULL,write_lease_until=NULL,updated_at=clock_timestamp() WHERE id=$1", id, key, size, digest)
	return err
}

func (s *Store) CollectObjects(ctx context.Context) error {
	if s.RestoreMode || s.Objects == nil {
		return nil
	}
	if _, err := s.Pool.Exec(ctx, "UPDATE audio_objects SET state='deleting',available_at=clock_timestamp()+interval '30 minutes' WHERE state='pending' AND available_at<=clock_timestamp()"); err != nil {
		return err
	}
	for i := 0; i < 8; i++ {
		var key string
		err := s.Pool.QueryRow(ctx, `UPDATE audio_objects SET available_at=clock_timestamp()+interval '5 minutes' WHERE object_key=(
  SELECT object_key FROM audio_objects o WHERE state='deleting' AND available_at<=clock_timestamp()
  AND NOT EXISTS(SELECT FROM blobs b WHERE b.object_key=o.object_key)
  AND NOT EXISTS(SELECT FROM blob_read_leases l WHERE l.blob_id=o.blob_id AND l.expires_at>clock_timestamp())
  ORDER BY available_at LIMIT 1 FOR UPDATE SKIP LOCKED) RETURNING object_key`).Scan(&key)
		if err == pgx.ErrNoRows {
			return nil
		}
		if err != nil {
			return err
		}
		if err = s.Objects.Delete(ctx, key); err != nil {
			return err
		}
		if _, err = s.Pool.Exec(ctx, "DELETE FROM audio_objects WHERE object_key=$1 AND state='deleting'", key); err != nil {
			return err
		}
	}
	return nil
}
