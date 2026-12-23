-- Этап 2: полный захват строки (pgMemento-style): old/new в jsonb.
CREATE TABLE IF NOT EXISTS audit_log_jsonb (
  ts      timestamptz NOT NULL DEFAULT clock_timestamp(),
  op      char(1)     NOT NULL,
  id      bigint      NOT NULL,
  old_row jsonb,
  new_row jsonb
);
CREATE INDEX IF NOT EXISTS audit_log_jsonb_ts_idx ON audit_log_jsonb (ts);

CREATE OR REPLACE FUNCTION audit_log_jsonb_fn() RETURNS trigger AS $$
BEGIN
  IF TG_OP = 'INSERT' THEN
    INSERT INTO audit_log_jsonb(op, id, new_row)
    VALUES ('I', NEW.id, to_jsonb(NEW));
    RETURN NEW;
  ELSIF TG_OP = 'UPDATE' THEN
    INSERT INTO audit_log_jsonb(op, id, old_row, new_row)
    VALUES ('U', NEW.id, to_jsonb(OLD), to_jsonb(NEW));
    RETURN NEW;
  ELSE
    INSERT INTO audit_log_jsonb(op, id, old_row)
    VALUES ('D', OLD.id, to_jsonb(OLD));
    RETURN OLD;
  END IF;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS bench_audit_jsonb ON bench;
CREATE TRIGGER bench_audit_jsonb AFTER INSERT OR UPDATE OR DELETE ON bench
  FOR EACH ROW EXECUTE FUNCTION audit_log_jsonb_fn();
