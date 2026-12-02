-- Roll back report behavior with writers paused. Retain metadata and audit history.
UPDATE `laporan_kerusakan`
SET `severity` = `severity_legacy`
WHERE `severity_verification_status` = 'pending' AND `severity` IS NULL;

ALTER TABLE `laporan_kerusakan`
  MODIFY COLUMN `severity` varchar(50) NULL DEFAULT 'belum_dinilai';
