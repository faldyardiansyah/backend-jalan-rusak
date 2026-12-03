# Phase 02A · Severity verification

The SQL scripts follow the repository's manual migration convention. Select the database explicitly and take a verified backup. Pause all report writers, including older Backend instances and seeders, before applying the migration. Check that the schema still has the legacy `severity`, `ai_model`, and `ai_confidence` columns and uses the expected InnoDB report table. Apply the `_up.sql` file once with the MySQL client or XAMPP SQL UI, then deploy the Phase 02A Backend before resuming writes. MySQL DDL commits implicitly. If a statement fails, inspect the applied schema before continuing.

The up migration copies severity from every existing row, including soft-deleted reports, to `severity_legacy`. A legacy NULL remains NULL. Each row begins pending, with a NULL official severity. Existing confidence and model values remain in their original columns.

For a deployment rollback, pause writers, apply `_down.sql`, and use the previous Backend. The script restores the legacy value for pending reports and restores the old column default. It keeps any verified severity, AI metadata, and verification events. Keep report writes paused during rollback if you plan to reactivate Phase 02A without reconciling legacy writes. The previous Backend can update the shared severity column without creating a verification event.

To reactivate Phase 02A after this rollback with writers still paused, run the following SQL against the same schema, then restart the Phase 02A Backend. The additive schema and existing audit records remain available.

```sql
UPDATE laporan_kerusakan
SET severity = NULL
WHERE severity_verification_status = 'pending';

ALTER TABLE laporan_kerusakan
  MODIFY COLUMN severity varchar(50) NULL DEFAULT NULL;
```
