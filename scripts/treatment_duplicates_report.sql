-- Dry run: lists duplicate treatments and the transactions linked to them.
-- READ-ONLY. It changes nothing; every statement is a SELECT.
--
-- A duplicate is a live treatment (deleted_at IS NULL) with the same patient
-- code and treatment date and time as another live one, ignoring surrounding
-- spaces and letter case. These came from double-submitted forms (two POSTs a
-- few milliseconds apart) and from visits retyped under a duplicate patient.
--
-- In each group one row is marked KEEP: the one whose transaction is furthest
-- paid (paid, then partial, then unpaid, then none), then the oldest. The
-- others are marked REMOVE, together with their transaction. Groups that need
-- a person to decide are flagged in review_reason:
--   - different therapists: may be two real sessions, not a duplicate;
--   - more than one paid or partial transaction: the patient may have paid
--     twice, so a refund or a merge of payments may be due.
--
-- Run (MySQL 8+):
--   mysql -u <user> -p <database> --table < scripts/treatment_duplicates_report.sql

-- 1. Summary
WITH live AS (
  SELECT t.id, t.patient_code, t.treatment_date, t.therapist_id,
         x.id AS tx_id, x.payment_status, x.amount,
         CASE x.payment_status WHEN 'paid' THEN 3 WHEN 'partial' THEN 2 WHEN 'unpaid' THEN 1 ELSE 0 END AS pay_rank
  FROM treatments t
  LEFT JOIN transactions x ON x.treatment_id = t.id AND x.deleted_at IS NULL
  WHERE t.deleted_at IS NULL
),
ranked AS (
  SELECT live.*,
         COUNT(*) OVER g AS group_size,
         ROW_NUMBER() OVER (PARTITION BY UPPER(TRIM(patient_code)), TRIM(treatment_date) ORDER BY pay_rank DESC, id ASC) AS keep_rank
  FROM live
  WINDOW g AS (PARTITION BY UPPER(TRIM(patient_code)), TRIM(treatment_date))
)
SELECT COUNT(DISTINCT UPPER(TRIM(patient_code)), TRIM(treatment_date)) AS duplicate_groups,
       SUM(keep_rank > 1)                                   AS treatments_to_remove,
       SUM(keep_rank > 1 AND tx_id IS NOT NULL)             AS transactions_to_remove,
       SUM(CASE WHEN keep_rank > 1 AND payment_status = 'paid'    THEN amount ELSE 0 END) AS paid_amount_to_remove,
       SUM(CASE WHEN keep_rank > 1 AND payment_status = 'partial' THEN amount ELSE 0 END) AS partial_amount_to_remove,
       SUM(CASE WHEN keep_rank > 1 AND payment_status = 'unpaid'  THEN amount ELSE 0 END) AS unpaid_amount_to_remove
FROM ranked
WHERE group_size > 1;

-- 2. Every row in a duplicate group, with the proposed action
WITH live AS (
  SELECT t.id, t.patient_code, t.treatment_date, t.therapist_id, t.issues, t.created_at,
         x.id AS tx_id, x.payment_status, x.amount,
         CASE x.payment_status WHEN 'paid' THEN 3 WHEN 'partial' THEN 2 WHEN 'unpaid' THEN 1 ELSE 0 END AS pay_rank
  FROM treatments t
  LEFT JOIN transactions x ON x.treatment_id = t.id AND x.deleted_at IS NULL
  WHERE t.deleted_at IS NULL
),
ranked AS (
  SELECT live.*,
         COUNT(*) OVER g AS group_size,
         MIN(therapist_id) OVER g AS min_therapist,
         MAX(therapist_id) OVER g AS max_therapist,
         SUM(pay_rank >= 2) OVER g AS paid_tx_in_group,
         ROW_NUMBER() OVER (PARTITION BY UPPER(TRIM(patient_code)), TRIM(treatment_date) ORDER BY pay_rank DESC, id ASC) AS keep_rank
  FROM live
  WINDOW g AS (PARTITION BY UPPER(TRIM(patient_code)), TRIM(treatment_date))
)
SELECT UPPER(TRIM(r.patient_code)) AS patient_code,
       TRIM(r.treatment_date)      AS treatment_date,
       CASE WHEN r.keep_rank = 1 THEN 'KEEP' ELSE 'REMOVE' END AS action,
       r.id                        AS treatment_id,
       r.created_at,
       th.full_name                AS therapist,
       LEFT(r.issues, 40)          AS issues,
       r.tx_id                     AS transaction_id,
       r.payment_status,
       r.amount,
       CONCAT_WS('; ',
         IF(r.min_therapist <> r.max_therapist, 'different therapists', NULL),
         IF(r.paid_tx_in_group > 1, 'more than one paid/partial transaction', NULL)
       ) AS review_reason
FROM ranked r
LEFT JOIN therapists th ON th.id = r.therapist_id
WHERE r.group_size > 1
ORDER BY UPPER(TRIM(r.patient_code)), TRIM(r.treatment_date), r.keep_rank;
