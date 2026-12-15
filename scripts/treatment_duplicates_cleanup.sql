-- Cleanup: soft-deletes duplicate treatments and their transactions.
--
-- Run scripts/treatment_duplicates_report.sql first and read it. This script
-- removes exactly the rows that report marks REMOVE, except in groups the
-- report flags for review (different therapists, or more than one paid or
-- partial transaction). Those are left for a person to decide.
--
-- Nothing is hard-deleted: deleted_at is set, the same as deleting from the
-- app. Every removed row is recorded in treatment_dedup_log, so
-- scripts/treatment_duplicates_undo.sql can put a run back.
--
-- SAFE BY DEFAULT: the script ends with ROLLBACK, so a run only shows what it
-- would do. To apply it, change the last line to COMMIT. Back up the database
-- before you do.
--
-- Run (MySQL 8+):
--   mysql -u <user> -p <database> --table < scripts/treatment_duplicates_cleanup.sql

-- The log table is created outside the transaction: CREATE TABLE commits
-- implicitly in MySQL. An empty log table is harmless.
CREATE TABLE IF NOT EXISTS treatment_dedup_log (
  id                BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
  run_at            DATETIME(3)     NOT NULL,
  treatment_id      BIGINT UNSIGNED NOT NULL,
  transaction_id    BIGINT UNSIGNED NULL,
  kept_treatment_id BIGINT UNSIGNED NOT NULL,
  patient_code      VARCHAR(191)    NOT NULL,
  treatment_date    VARCHAR(191)    NOT NULL,
  INDEX idx_treatment_dedup_log_run_at (run_at)
);

SET @run_at = NOW(3);

START TRANSACTION;

INSERT INTO treatment_dedup_log (run_at, treatment_id, transaction_id, kept_treatment_id, patient_code, treatment_date)
WITH live AS (
  SELECT t.id, t.patient_code, t.treatment_date, t.therapist_id,
         x.id AS tx_id,
         CASE x.payment_status WHEN 'paid' THEN 3 WHEN 'partial' THEN 2 WHEN 'unpaid' THEN 1 ELSE 0 END AS pay_rank
  FROM treatments t
  LEFT JOIN transactions x ON x.treatment_id = t.id AND x.deleted_at IS NULL
  WHERE t.deleted_at IS NULL
),
ranked AS (
  SELECT live.*,
         COUNT(*) OVER g           AS group_size,
         MIN(therapist_id) OVER g  AS min_therapist,
         MAX(therapist_id) OVER g  AS max_therapist,
         SUM(pay_rank >= 2) OVER g AS paid_tx_in_group,
         ROW_NUMBER() OVER (PARTITION BY UPPER(TRIM(patient_code)), TRIM(treatment_date) ORDER BY pay_rank DESC, id ASC) AS keep_rank,
         FIRST_VALUE(id) OVER (PARTITION BY UPPER(TRIM(patient_code)), TRIM(treatment_date) ORDER BY pay_rank DESC, id ASC) AS kept_id
  FROM live
  WINDOW g AS (PARTITION BY UPPER(TRIM(patient_code)), TRIM(treatment_date))
)
SELECT @run_at, id, tx_id, kept_id, patient_code, treatment_date
FROM ranked
WHERE group_size > 1
  AND keep_rank > 1
  AND min_therapist = max_therapist
  AND paid_tx_in_group <= 1;

UPDATE treatments t
JOIN treatment_dedup_log l ON l.treatment_id = t.id AND l.run_at = @run_at
SET t.deleted_at = @run_at
WHERE t.deleted_at IS NULL;

UPDATE transactions x
JOIN treatment_dedup_log l ON l.transaction_id = x.id AND l.run_at = @run_at
SET x.deleted_at = @run_at
WHERE x.deleted_at IS NULL;

-- What this run did
SELECT @run_at AS run_at,
       COUNT(*)               AS treatments_removed,
       COUNT(transaction_id)  AS transactions_removed
FROM treatment_dedup_log
WHERE run_at = @run_at;

-- Groups left alone because they need review
WITH live AS (
  SELECT t.id, t.patient_code, t.treatment_date, t.therapist_id,
         CASE x.payment_status WHEN 'paid' THEN 3 WHEN 'partial' THEN 2 ELSE 0 END AS pay_rank
  FROM treatments t
  LEFT JOIN transactions x ON x.treatment_id = t.id AND x.deleted_at IS NULL
  WHERE t.deleted_at IS NULL
)
SELECT UPPER(TRIM(patient_code)) AS patient_code,
       TRIM(treatment_date)      AS treatment_date,
       GROUP_CONCAT(id ORDER BY id) AS treatment_ids,
       CONCAT_WS('; ',
         IF(MIN(therapist_id) <> MAX(therapist_id), 'different therapists', NULL),
         IF(SUM(pay_rank >= 2) > 1, 'more than one paid/partial transaction', NULL)
       ) AS left_for_review
FROM live
GROUP BY UPPER(TRIM(patient_code)), TRIM(treatment_date)
HAVING COUNT(*) > 1;

-- Change to COMMIT to apply.
ROLLBACK;
