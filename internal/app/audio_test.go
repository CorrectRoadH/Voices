package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
)

type memoryAudioObjects struct {
	data    sync.Map
	corrupt atomic.Bool
	reads   atomic.Int64
}

func (o *memoryAudioObjects) Put(_ context.Context, key string, body io.ReadSeeker, size int64) error {
	data, err := io.ReadAll(body)
	if err != nil {
		return err
	}
	if key == "" || size <= 0 || int64(len(data)) != size {
		return errors.New("invalid audio upload")
	}
	if o.corrupt.Load() {
		data[len(data)-1] ^= 1
	}
	if _, loaded := o.data.LoadOrStore(key, data); loaded {
		return errors.New("reused audio key")
	}
	return nil
}

func (o *memoryAudioObjects) Range(_ context.Context, key string, start, end, total int64) ([]byte, error) {
	o.reads.Add(1)
	value, _ := o.data.Load(key)
	data, _ := value.([]byte)
	if int64(len(data)) != total || start < 0 || end < start || end >= total {
		return nil, fmt.Errorf("invalid audio range %d-%d/%d (stored %d)", start, end, total, len(data))
	}
	return bytes.Clone(data[start : end+1]), nil
}

func (o *memoryAudioObjects) Delete(_ context.Context, key string) error {
	o.data.Delete(key)
	return nil
}

func audioFixture(t *testing.T) (*fixture, *memoryAudioObjects) {
	t.Helper()
	f := setup(t)
	objects := new(memoryAudioObjects)
	f.a.Blobs.Objects = objects
	f.a.Blobs.WriteS3 = true
	return f, objects
}

func audioCount(t *testing.T, f *fixture, want int, query string, args ...any) {
	t.Helper()
	var got int
	if err := f.db.QueryRow(t.Context(), query, args...).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("%s: got %d, want %d", query, got, want)
	}
}

func audioAsset(t *testing.T, f *fixture, rid, kind string) (id, key string) {
	t.Helper()
	err := f.db.QueryRow(t.Context(), `SELECT b.id,coalesce(b.object_key,'') FROM media_assets m
		JOIN blobs b ON b.id=m.blob_id WHERE m.recording_id=$1 AND m.kind=$2 AND b.state='ready'`, rid, kind).Scan(&id, &key)
	if err != nil {
		t.Fatal(err)
	}
	return id, key
}

// @feature docs/feature/stateless-deployment/architecture/s3-audio.md
func TestAudioS3UploadPlaybackAndCollection(t *testing.T) {
	f, objects := audioFixture(t)
	ctx := t.Context()
	data := wav(80)
	key := uuid.NewString()
	meta := map[string]any{"auto_transcribe": false}
	out := f.upload(t, data, meta, key, 201)
	rid := out["recording"].(map[string]any)["id"].(string)
	f.upload(t, data, meta, key, 200)
	_, original := audioAsset(t, f, rid, "original")
	if stored, ok := objects.data.Load(original); !ok || !bytes.Equal(stored.([]byte), data) {
		t.Fatal("original audio differs from upload")
	}
	f.run(t, "prepare")
	blob, playback := audioAsset(t, f, rid, "playback")
	stored, ok := objects.data.Load(playback)
	if !ok || playback == original {
		t.Fatal("expected a separate playback object")
	}
	mp3 := stored.([]byte)
	audioCount(t, f, 2, `SELECT count(*) FROM audio_objects o JOIN blobs b ON b.id=o.blob_id
		WHERE o.object_key=b.object_key AND o.state='live'`)
	audioCount(t, f, 0, "SELECT count(*) FROM blob_chunks")
	path := "/api/v1/recordings/" + rid
	before := objects.reads.Load()
	anotherAccount(t, f, "listener").request(t, "GET", path+"/audio", nil, "", 404, "")
	if objects.reads.Load() != before {
		t.Fatal("unauthorized playback reached object storage")
	}
	req, err := http.NewRequestWithContext(ctx, "GET", f.server.URL+path+"/audio", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Range", "bytes=-37")
	resp, err := f.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	got, err := io.ReadAll(resp.Body)
	wantRange := fmt.Sprintf("bytes %d-%d/%d", len(mp3)-37, len(mp3)-1, len(mp3))
	if err != nil || resp.StatusCode != 206 || resp.Header.Get("Content-Range") != wantRange || len(mp3) < 37 || !bytes.Equal(got, mp3[len(mp3)-37:]) || objects.reads.Load() == before {
		t.Fatalf("playback range: status=%d headers=%v bytes=%d err=%v", resp.StatusCode, resp.Header, len(got), err)
	}

	reader, err := f.a.Blobs.Open(ctx, rid, blob)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if reader != nil {
			reader.Close()
		}
	}()
	f.json(t, "DELETE", path, nil, 202, "")
	if err := f.a.maintenance(ctx); err != nil {
		t.Fatal(err)
	}
	audioCount(t, f, 2, "SELECT count(*) FROM audio_objects WHERE state='live'")
	if _, err := reader.Read(make([]byte, 1)); err == nil {
		t.Fatal("read continued after recording deletion")
	}
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	reader = nil
	if err := f.a.maintenance(ctx); err != nil {
		t.Fatal(err)
	}
	audioCount(t, f, 0, "SELECT count(*) FROM recordings")
	audioCount(t, f, 2, "SELECT count(*) FROM audio_objects WHERE state='deleting' AND available_at>clock_timestamp()")
	for _, key := range []string{original, playback} {
		if _, ok := objects.data.Load(key); !ok {
			t.Fatal("object deleted before grace period elapsed")
		}
	}
	if _, err := f.db.Exec(ctx, "UPDATE audio_objects SET available_at=clock_timestamp()-interval '1 hour' WHERE state='deleting'"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := f.a.maintenance(ctx); err != nil {
			t.Fatal(err)
		}
	}
	audioCount(t, f, 0, "SELECT count(*) FROM audio_objects")
	objects.data.Range(func(key, value any) bool { t.Errorf("uncollected object %v", key); return true })
}

// @feature docs/feature/stateless-deployment/architecture/s3-audio.md
func TestAudioS3CorruptUploadNeverPublished(t *testing.T) {
	f, objects := audioFixture(t)
	objects.corrupt.Store(true)
	key := uuid.NewString()
	data := wav(3)
	meta := map[string]any{"auto_transcribe": false}
	f.upload(t, data, meta, key, 500)
	if objects.reads.Load() == 0 {
		t.Fatal("upload failed before readback")
	}
	for _, table := range []string{"recordings", "media_assets", "jobs", "blobs WHERE state='ready'", "audio_objects WHERE state='live'"} {
		audioCount(t, f, 0, "SELECT count(*) FROM "+table)
	}
	objects.corrupt.Store(false)
	f.upload(t, data, meta, key, 201)
	audioCount(t, f, 1, "SELECT count(*) FROM audio_objects WHERE state='live'")
}

// @feature docs/feature/stateless-deployment/architecture/s3-audio.md
func TestAudioS3MixedMigrationRollback(t *testing.T) {
	f, objects := audioFixture(t)
	ctx := t.Context()
	f.a.Blobs.WriteS3 = false
	data := wav(40)
	out := f.upload(t, data, map[string]any{"auto_transcribe": false}, uuid.NewString(), 201)
	rid := out["recording"].(map[string]any)["id"].(string)
	original, key := audioAsset(t, f, rid, "original")
	if key != "" {
		t.Fatal("disabled writes stored original in S3")
	}
	f.a.Blobs.WriteS3 = true
	f.run(t, "prepare")
	playback, mp3Key := audioAsset(t, f, rid, "playback")
	mp3, ok := objects.data.Load(mp3Key)
	if !ok {
		t.Fatal("missing S3 playback")
	}
	audioCount(t, f, 0, "SELECT count(*) FROM blob_chunks WHERE blob_id=$1", playback)
	old, err := f.a.Blobs.Open(ctx, rid, original)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	transfer := func(mode string, want int) {
		t.Helper()
		if n, err := f.a.Blobs.Transfer(ctx, mode); err != nil || n != want {
			t.Fatalf("%s: got %d, want %d, err=%v", mode, n, want, err)
		}
	}
	transfer("migrate", 1)
	_, migrated := audioAsset(t, f, rid, "original")
	if stored, ok := objects.data.Load(migrated); !ok || !bytes.Equal(stored.([]byte), data) {
		t.Fatal("migrated original mismatch")
	}
	transfer("migrate", 0)
	if _, again := audioAsset(t, f, rid, "original"); again != migrated {
		t.Fatal("repeat migration replaced object")
	}
	transfer("verify", 2)
	f.a.Blobs.WriteS3 = false
	objects.data.Delete(migrated)
	if _, err := f.a.Blobs.Transfer(ctx, "verify"); err == nil {
		t.Fatal("verification ignored missing object with retained PG chunks")
	}
	got, err := io.ReadAll(old)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("pre-migration reader lost source: %v", err)
	}
	objects.data.Store(migrated, data)
	transfer("rollback", 2)
	id, key := audioAsset(t, f, rid, "original")
	if id != original || key != "" {
		t.Fatal("rollback did not reuse original chunks")
	}
	id, key = audioAsset(t, f, rid, "playback")
	if id == playback || key != "" {
		t.Fatal("rollback did not rebuild object-only playback")
	}
	objects.data.Clear()
	_, got = f.request(t, "GET", "/api/v1/recordings/"+rid+"/audio", nil, "", 200, "")
	if !bytes.Equal(got, mp3.([]byte)) {
		t.Fatal("rebuilt playback mismatch")
	}
	transfer("rollback", 0)
}
