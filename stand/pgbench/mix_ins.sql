-- pgbench mixed workload: INSERT (большое id-пространство, ON CONFLICT DO NOTHING — без failed-транзакций)
-- запуск: pgbench ... -f /sql/mix_ins.sql@1 -f /sql/mix_upd.sql@2 -f /sql/mix_del.sql@1 -D maxid=1000000
-- GT: фактические вставки = l0 n_tup_ins (ON CONFLICT может проглатывать коллизии)
\set nid random(1000001, 1000000000)
INSERT INTO bench (id, payload) VALUES (:nid, repeat(md5(random()::text), 6)) ON CONFLICT (id) DO NOTHING;
