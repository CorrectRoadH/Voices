-- Extension installation is optional on managed PostgreSQL. Resolve the
-- operator class in the extension's schema even with a private search_path.
DO $$
DECLARE
  extension_schema text;
BEGIN
  BEGIN
    CREATE EXTENSION IF NOT EXISTS pg_trgm WITH SCHEMA public;
  EXCEPTION WHEN insufficient_privilege OR feature_not_supported OR undefined_file THEN
    RAISE NOTICE 'pg_trgm unavailable, using unindexed substring search';
    RETURN;
  END;
  SELECT n.nspname INTO extension_schema
    FROM pg_extension e JOIN pg_namespace n ON n.oid=e.extnamespace
    WHERE e.extname='pg_trgm';
  EXECUTE format('CREATE INDEX recordings_title_trgm ON recordings USING gin (title %I.gin_trgm_ops)', extension_schema);
  EXECUTE format('CREATE INDEX segments_text_trgm ON segments USING gin ((COALESCE(edited_text,source_text)) %I.gin_trgm_ops)', extension_schema);
END $$;
