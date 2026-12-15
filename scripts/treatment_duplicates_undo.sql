-- Undo: restores the treatments and transactions one run of
-- scripts/treatment_duplicates_cleanup.sql soft-deleted.
--
-- 1. Find the run:  SELECT run_at, COUNT(*) FROM treatment_dedup_log GROUP BY run_at;
-- 2. Put its run_at below.
-- 3. Change the last line to COMMIT.
--
-- Only rows still carrying that run's deleted_at are restored, so a row that
-- was deleted again later, from the app, stays deleted.

SET @run_at = '2026-01-01 00:00:00.000';  -- replace with the run_at to undo

START TRANSACTION;

UPDATE treatments t
JOIN treatment_dedup_log l ON l.treatment_id = t.id AND l.run_at = @run_at
SET t.deleted_at = NULL
WHERE t.deleted_at = @run_at;

UPDATE transactions x
JOIN treatment_dedup_log l ON l.transaction_id = x.id AND l.run_at = @run_at
SET x.deleted_at = NULL
WHERE x.deleted_at = @run_at;

DELETE FROM treatment_dedup_log WHERE run_at = @run_at;

SELECT ROW_COUNT() AS log_rows_removed;

-- Change to COMMIT to apply.
ROLLBACK;
