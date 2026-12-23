-- Этап 1: минимальный аудит-триггер (эквивалент выхода снимкового метода:
-- id + md5(payload) для INSERT/UPDATE; для DELETE только id).
-- Создаётся после gen+snap окна; снимается audit_drop.sql после окна.
CREATE TABLE IF NOT EXISTS audit_log (
  ts     timestamptz NOT NULL DEFAULT clock_timestamp(),
  op     char(1)     NOT NULL,
  id     bigint      NOT NULL,
  row_md5 text
);
CREATE INDEX IF NOT EXISTS audit_log_ts_idx ON audit_log (ts);

CREATE OR REPLACE FUNCTION audit_log_fn() RETURNS trigger AS $$
BEGIN
  IF TG_OP = 'DELETE' THEN
    INSERT INTO audit_log(op, id) VALUES ('D', OLD.id);
    RETURN OLD;
  END IF;
  INSERT INTO audit_log(op, id, row_md5)
  VALUES (substr(TG_OP, 1, 1), NEW.id, md5(NEW.payload));
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS bench_audit ON bench;
CREATE TRIGGER bench_audit AFTER INSERT OR UPDATE OR DELETE ON bench
  FOR EACH ROW EXECUTE FUNCTION audit_log_fn();
