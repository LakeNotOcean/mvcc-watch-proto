-- pgbench mixed workload: DELETE случайной строки (может не найти строку — 0 rows, без ошибки;
-- триггер DELETE fires только на фактических удалениях; GT = l0 n_tup_del)
\set rid random(1, :maxid)
DELETE FROM bench WHERE id = :rid;
