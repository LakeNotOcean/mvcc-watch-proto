-- Снятие триггеров и очистка аудит-таблиц между окнами.
-- CREATE IF NOT EXISTS — чтобы TRUNCATE не падал до первого создания.
DROP TRIGGER IF EXISTS bench_audit ON bench;
DROP TRIGGER IF EXISTS bench_audit_jsonb ON bench;
CREATE TABLE IF NOT EXISTS audit_log (
  ts     timestamptz NOT NULL DEFAULT clock_timestamp(),
  op     char(1)     NOT NULL,
  id     bigint      NOT NULL,
  row_md5 text
);
CREATE TABLE IF NOT EXISTS audit_log_jsonb (
  ts      timestamptz NOT NULL DEFAULT clock_timestamp(),
  op      char(1)     NOT NULL,
  id      bigint      NOT NULL,
  old_row jsonb,
  new_row jsonb
);
TRUNCATE audit_log;
TRUNCATE audit_log_jsonb;
