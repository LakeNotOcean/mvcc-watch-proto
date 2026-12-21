-- pgbench: случайные update payload в bench (HOT, payload не индексируется)
-- запуск в контейнере:
-- pgbench -U mvcc -d mvccwatch -c 4 -j 2 -T 60 -n -f /tmp/bench_upd.sql -D maxid=1000000
\set rid random(1, :maxid)
UPDATE bench SET payload = repeat(md5(random()::text), 6) WHERE id = :rid;
