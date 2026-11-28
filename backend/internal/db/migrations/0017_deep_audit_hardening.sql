-- 0017_deep_audit_hardening.sql
-- 1) Backfill NULL messages.from_alias values from legacy 0004 schema and enforce NOT NULL DEFAULT ''.
-- 2) Ensure mailserver_domains_min_plan_id_slug_check is reconciled against current_schema() rather than hardcoded 'public'.

UPDATE messages
SET from_alias = ''
WHERE from_alias IS NULL;

ALTER TABLE messages
    ALTER COLUMN from_alias SET DEFAULT '',
    ALTER COLUMN from_alias SET NOT NULL;

DO $$
DECLARE
    con RECORD;
    cur_schema TEXT := current_schema();
BEGIN
    IF EXISTS (
        SELECT 1
        FROM pg_class t
        JOIN pg_namespace n ON n.oid = t.relnamespace
        WHERE n.nspname = cur_schema
          AND t.relname = 'mailserver_domains'
    ) THEN
        FOR con IN
            SELECT c.conname
            FROM pg_constraint c
            JOIN pg_class t ON t.oid = c.conrelid
            JOIN pg_namespace n ON n.oid = t.relnamespace
            WHERE n.nspname = cur_schema
              AND t.relname = 'mailserver_domains'
              AND c.contype = 'c'
              AND pg_get_constraintdef(c.oid) ILIKE '%min_plan_id%'
              AND c.conname <> 'mailserver_domains_min_plan_id_slug_check'
        LOOP
            EXECUTE format('ALTER TABLE %I.mailserver_domains DROP CONSTRAINT IF EXISTS %I', cur_schema, con.conname);
        END LOOP;

        IF NOT EXISTS (
            SELECT 1
            FROM pg_constraint c
            JOIN pg_class t ON t.oid = c.conrelid
            JOIN pg_namespace n ON n.oid = t.relnamespace
            WHERE n.nspname = cur_schema
              AND t.relname = 'mailserver_domains'
              AND c.conname = 'mailserver_domains_min_plan_id_slug_check'
        ) THEN
            EXECUTE format(
                'ALTER TABLE %I.mailserver_domains ADD CONSTRAINT mailserver_domains_min_plan_id_slug_check CHECK (min_plan_id ~ %L)',
                cur_schema,
                '^[a-z0-9][a-z0-9_-]{0,63}$'
            );
        END IF;
    END IF;
END $$;
