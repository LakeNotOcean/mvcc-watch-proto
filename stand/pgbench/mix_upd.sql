-- pgbench mixed workload: UPDATE случайной строки (HOT, как bench_upd.sql)
\set rid random(1, :maxid)
UPDATE bench SET payload = repeat(md5(random()::text), 6) WHERE id = :rid;
