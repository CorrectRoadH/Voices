package storage

import (
	"context"
	"errors"
	"io"
	"os"

	"github.com/jackc/pgx/v5"
	"voices/internal/persistence"
)

type audioAsset struct {
	Recording, ID, Digest, Key string
	Size                       int64
	Chunks                     int
}

func (s *Store) Transfer(ctx context.Context, mode string) (int, error) {
	switch mode {
	case "verify":
	case "migrate", "rollback":
		if s.RestoreMode || s.Objects == nil || mode == "rollback" && s.WriteS3 {
			return 0, ErrNotReady
		}
	default:
		return 0, errors.New("invalid audio operation")
	}
	rows, err := s.Pool.Query(ctx, `SELECT a.recording_id,b.id,b.sha256,COALESCE(b.object_key,''),b.size_bytes,b.chunk_count
 FROM media_assets a JOIN blobs b ON b.id=a.blob_id JOIN recordings r ON r.id=a.recording_id
 WHERE r.state<>'deleting' AND a.kind IN ('original','playback')
 AND ($1='verify' OR ($1='migrate')=(b.object_key IS NULL)) ORDER BY b.id`, mode)
	if err != nil {
		return 0, err
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[audioAsset])
	if err != nil {
		return 0, err
	}
	for i, a := range items {
		if err = s.transferOne(ctx, mode, a); err != nil {
			return i, err
		}
	}
	return len(items), nil
}

func (s *Store) transferOne(ctx context.Context, mode string, a audioAsset) error {
	r, err := s.Open(ctx, a.Recording, a.ID)
	if err != nil {
		return err
	}
	defer r.Close()
	if r.objectKey != a.Key || r.Size != a.Size {
		return ErrLease
	}
	ctx = r.ctx
	var key string
	var replacement *Writer
	switch {
	case mode == "rollback" && a.Chunks == 0:
		replacement, err = s.NewWriter(ctx, a.Recording, nil)
		if err != nil {
			return err
		}
		defer replacement.Close()
		if err = replacement.WriteFrom(ctx, r, a.Size); err != nil {
			return err
		}
		if replacement.Digest != a.Digest || replacement.Size != a.Size {
			return ErrNotReady
		}
	default:
		if mode == "rollback" {
			r.objectKey = ""
		}
		var input io.Reader = r
		var f *os.File
		if mode == "migrate" {
			f, err = os.CreateTemp(s.TempDir, "voices-migrate-*")
			if err != nil {
				return err
			}
			defer os.Remove(f.Name())
			defer f.Close()
			input = io.TeeReader(r, f)
		}
		size, digest, err := hashAudio(input, a.Size)
		if err != nil {
			return err
		}
		if size != a.Size || digest != a.Digest {
			return errors.New("audio source checksum mismatch")
		}
		if mode == "verify" {
			return nil
		}
		if mode == "migrate" {
			key, err = s.upload(ctx, a.ID, f, size, digest)
			if err != nil {
				return err
			}
		}
	}
	return persistence.Transaction(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := lockOwner(ctx, tx, a.Recording, nil); err != nil {
			return err
		}
		var valid bool
		err := tx.QueryRow(ctx, `SELECT state='ready' AND COALESCE(object_key,'')=$2 AND sha256=$3 AND size_bytes=$4
   AND EXISTS(SELECT FROM media_assets WHERE recording_id=$5 AND blob_id=$1)
   AND EXISTS(SELECT FROM blob_read_leases WHERE id=$6 AND blob_id=$1 AND expires_at>clock_timestamp())
   FROM blobs WHERE id=$1 FOR UPDATE`, a.ID, a.Key, a.Digest, a.Size, a.Recording, r.ID).Scan(&valid)
		if err != nil {
			return err
		}
		if !valid {
			return ErrLease
		}
		if mode == "migrate" {
			return publishObject(ctx, tx, a.ID, key, a.Size, a.Digest)
		}
		if replacement != nil {
			if err = replacement.Publish(ctx, tx); err != nil {
				return err
			}
			_, err = tx.Exec(ctx, "UPDATE media_assets SET blob_id=$2 WHERE blob_id=$1", a.ID, replacement.ID)
			// Unreferenced old blobs stay readable until their final lease drains.
			return err
		}
		if _, err = tx.Exec(ctx, "UPDATE blobs SET object_key=NULL,updated_at=clock_timestamp() WHERE id=$1", a.ID); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "UPDATE audio_objects SET state='deleting',available_at=clock_timestamp()+interval '30 minutes' WHERE object_key=$1 AND state='live'", a.Key)
		return err
	})
}
