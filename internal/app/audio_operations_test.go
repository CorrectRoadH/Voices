package app

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/google/uuid"
	"voices/internal/storage"
)

type deletingUpload struct {
	*memoryAudioObjects
	after func()
}

func (d deletingUpload) Put(ctx context.Context, key string, r io.ReadSeeker, size int64) error {
	if err := d.memoryAudioObjects.Put(ctx, key, r, size); err != nil {
		return err
	}
	d.after()
	return nil
}

// @feature docs/feature/stateless-deployment/architecture/s3-audio.md
func TestAudioS3DeleteDuringMigrationAndRestore(t *testing.T) {
	f, o := audioFixture(t)
	ctx := t.Context()
	f.a.Blobs.WriteS3 = false
	out := f.upload(t, wav(1), map[string]any{"auto_transcribe": false}, uuid.NewString(), 201)
	rid := out["recording"].(map[string]any)["id"].(string)
	f.a.Blobs.Objects = deletingUpload{o, func() { f.json(t, "DELETE", "/api/v1/recordings/"+rid, nil, 202, "") }}
	if _, err := f.a.Blobs.Transfer(ctx, "migrate"); err == nil {
		t.Fatal("published after deletion")
	}
	audioCount(t, f, 0, "SELECT count(*) FROM blobs WHERE object_key IS NOT NULL")
	audioCount(t, f, 1, "SELECT count(*) FROM audio_objects WHERE state='pending'")
	if err := f.a.maintenance(ctx); err != nil {
		t.Fatal(err)
	}
	audioCount(t, f, 1, "SELECT count(*) FROM audio_objects WHERE state='deleting'")
	f.a.Config.RestoreMode = true
	if err := f.a.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	f.a.Config.RestoreMode = false
	if _, err := f.db.Exec(ctx, "UPDATE audio_objects SET available_at=now()-interval '1 day'"); err != nil {
		t.Fatal(err)
	}
	if err := f.a.maintenance(ctx); err != nil {
		t.Fatal(err)
	}
	audioCount(t, f, 1, "SELECT count(*) FROM audio_objects WHERE state='restore_hold'")
}

// @feature docs/feature/stateless-deployment/architecture/s3-audio.md
func TestAudioS3TargetBinding(t *testing.T) {
	f := setup(t)
	c := storage.AudioConfig{Bucket: "voices-test", Endpoint: "https://example.test", AccessKey: "test", SecretKey: "test"}
	if err := f.a.Blobs.Configure(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	c.Bucket = "wrong-bucket"
	for _, cfg := range []storage.AudioConfig{c, {}} {
		if err := (&storage.Store{Pool: f.db}).Configure(t.Context(), cfg); err == nil {
			t.Fatal("accepted missing or changed target")
		}
	}
}

// @feature docs/feature/stateless-deployment/architecture/s3-audio.md
func TestAudioS3LocalCLI(t *testing.T) {
	binary := os.Getenv("VOICES_TEST_BINARY")
	port := os.Getenv("VOICES_TEST_MOTO_PORT")
	if binary == "" || port == "" {
		t.Skip("requires isolated local S3 emulator with voices-isolated bucket and a built CLI")
	}
	f := setup(t)
	ctx := t.Context()
	out := f.upload(t, wav(145), map[string]any{"auto_transcribe": false}, uuid.NewString(), 201)
	rid := out["recording"].(map[string]any)["id"].(string)
	f.run(t, "prepare")
	path := "/api/v1/recordings/" + rid + "/audio"
	_, before := f.request(t, "GET", path, nil, "", 200, "")
	schema := f.db.Config().ConnConfig.RuntimeParams["search_path"]
	endpoint := "http://127.0.0.1:" + port
	run := func(args string, want string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, binary, strings.Fields("audio "+args)...)
		cmd.Dir = t.TempDir()
		cmd.Env = []string{"DATABASE_URL=" + os.Getenv("TEST_DATABASE_URL"), "PGOPTIONS=-c search_path=" + schema, "S3_ENDPOINT=" + endpoint, "S3_BUCKET=voices-isolated", "S3_ACCESS_KEY_ID=test", "S3_SECRET_ACCESS_KEY=test"}
		if args == "rollback --apply" {
			cmd.Env = append(cmd.Env, "S3_WRITE=false")
		}
		result, err := cmd.CombinedOutput()
		if err != nil || !bytes.Contains(result, []byte(want)) {
			t.Fatalf("%s %v %s", args, err, result)
		}
		t.Log(string(result))
	}
	run("", "invalid=0")
	run("migrate --apply", "completed=2")
	run("migrate --apply", "completed=0")
	run("verify", "completed=2")
	if err := f.a.Blobs.Configure(ctx, storage.AudioConfig{Bucket: "voices-isolated", Endpoint: endpoint, AccessKey: "test", SecretKey: "test"}); err != nil {
		t.Fatal(err)
	}
	_, after := f.request(t, "GET", path, nil, "", 200, "")
	if !bytes.Equal(before, after) {
		t.Fatal("playback changed")
	}
	run("rollback --apply", "completed=2")
	run("verify", "completed=2")
	if _, err := f.db.Exec(ctx, "UPDATE audio_objects SET available_at=now()-interval '1 hour'"); err != nil {
		t.Fatal(err)
	}
	if err := f.a.Blobs.CollectObjects(ctx); err != nil {
		t.Fatal(err)
	}
	audioCount(t, f, 0, "SELECT count(*) FROM audio_objects")
}

// @feature docs/feature/stateless-deployment/architecture/s3-audio.md
func TestAudioS3DefaultWrites(t *testing.T) {
	f := setup(t)
	for _, k := range []string{"S3_ENDPOINT", "S3_BUCKET", "S3_REGION", "S3_ACCESS_KEY_ID", "S3_SECRET_ACCESS_KEY", "S3_ACCESS_KEY_ID_FILE", "S3_SECRET_ACCESS_KEY_FILE", "S3_WRITE", "DATABASE_URL_FILE", "RESTORE_MODE"} {
		t.Setenv(k, "")
	}
	t.Setenv("DATABASE_URL", os.Getenv("TEST_DATABASE_URL"))
	start := func() (*App, error) {
		c, err := LoadConfig()
		if err != nil {
			return nil, err
		}
		return NewServer(t.Context(), c, f.db)
	}
	a, err := start()
	if err != nil || a.Blobs.Objects != nil || a.Blobs.WriteS3 {
		t.Fatalf("expected default PostgreSQL: %v", err)
	}
	t.Setenv("S3_ENDPOINT", "https://example.test")
	if _, err := start(); err == nil {
		t.Fatal("partial connection accepted")
	}
	t.Setenv("S3_BUCKET", "voices-test")
	t.Setenv("S3_ACCESS_KEY_ID", "test")
	t.Setenv("S3_SECRET_ACCESS_KEY", "test")
	a, err = start()
	if err != nil || a.Blobs.Objects == nil || !a.Blobs.WriteS3 {
		t.Fatalf("configured storage did not enable writes: %v", err)
	}
	t.Setenv("S3_WRITE", "false")
	a, err = start()
	if err != nil || a.Blobs.Objects == nil || a.Blobs.WriteS3 {
		t.Fatalf("rollback must preserve reads and stop new S3 writes: %v", err)
	}
	t.Setenv("S3_WRITE", "")
	t.Setenv("RESTORE_MODE", "true")
	a, err = start()
	if err != nil || a.Blobs.Objects == nil || a.Blobs.WriteS3 {
		t.Fatalf("restore must disable S3 writes: %v", err)
	}
}
