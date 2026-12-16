ALTER TABLE blobs ADD COLUMN object_key text UNIQUE;
CREATE TABLE audio_target (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 endpoint text NOT NULL, bucket text NOT NULL
);
-- Upload reservations must survive blob deletion and late network completions.
CREATE TABLE audio_objects (
 object_key text PRIMARY KEY CHECK(object_key ~ '^audio/[0-9a-f-]{36}$'),
 blob_id uuid NOT NULL,
 state text NOT NULL CHECK(state IN ('pending','live','deleting','restore_hold')),
 available_at timestamptz NOT NULL DEFAULT clock_timestamp()+interval '1 hour'
);
CREATE INDEX audio_object_gc ON audio_objects(available_at) WHERE state IN ('pending','deleting');
CREATE INDEX audio_object_blob ON audio_objects(blob_id);
ALTER TABLE blobs ADD FOREIGN KEY(object_key) REFERENCES audio_objects(object_key);
CREATE FUNCTION retire_audio_objects() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 UPDATE audio_objects SET state='deleting',available_at=clock_timestamp()+interval '30 minutes'
 WHERE blob_id=OLD.id AND state IN ('live','pending');
 RETURN NULL;
END $$;
CREATE TRIGGER retire_deleted_audio AFTER DELETE ON blobs FOR EACH ROW EXECUTE FUNCTION retire_audio_objects();
CREATE TRIGGER retire_deleting_audio AFTER UPDATE OF state ON blobs FOR EACH ROW
 WHEN (NEW.state='deleting' AND OLD.state<>'deleting') EXECUTE FUNCTION retire_audio_objects();
