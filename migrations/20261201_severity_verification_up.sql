-- Apply once to a legacy schema with report writes paused. Select the target database explicitly.
ALTER TABLE `laporan_kerusakan`
  MODIFY COLUMN `severity` varchar(50) NULL DEFAULT NULL,
  ADD COLUMN `severity_legacy` varchar(50) NULL,
  ADD COLUMN `severity_verification_status` varchar(20) NULL,
  ADD COLUMN `severity_verified_by` bigint unsigned NULL,
  ADD COLUMN `severity_verified_at` datetime(3) NULL,
  ADD COLUMN `ai_provider` varchar(20) NULL,
  ADD COLUMN `ai_confidence_type` varchar(30) NULL,
  ADD COLUMN `ai_damage_type` varchar(150) NULL,
  ADD COLUMN `ai_severity_estimate` varchar(50) NULL,
  ADD COLUMN `ai_detections` json NULL,
  ADD COLUMN `ai_requested_engine` varchar(20) NULL,
  ADD COLUMN `ai_fallback_used` boolean NULL,
  ADD COLUMN `ai_fallback_reason` varchar(255) NULL;

CREATE TABLE `riwayat_penilaian_severity` (
  `id` bigint unsigned NOT NULL AUTO_INCREMENT,
  `laporan_id` bigint unsigned NOT NULL,
  `previous_severity` varchar(50) NULL,
  `new_severity` varchar(50) NOT NULL,
  `ai_severity_estimate` varchar(50) NULL,
  `decision` varchar(30) NOT NULL,
  `admin_id` bigint unsigned NOT NULL,
  `admin_name` varchar(150) NOT NULL,
  `admin_role` varchar(50) NOT NULL,
  `note` text NOT NULL,
  `verified_at` datetime(3) NOT NULL,
  PRIMARY KEY (`id`),
  KEY `idx_penilaian_severity_chronology` (`laporan_id`, `verified_at`),
  CONSTRAINT `fk_penilaian_severity_laporan` FOREIGN KEY (`laporan_id`)
    REFERENCES `laporan_kerusakan` (`id`) ON UPDATE CASCADE ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;

UPDATE `laporan_kerusakan`
SET `severity_legacy` = `severity`,
    `severity` = NULL,
    `severity_verification_status` = 'pending'
WHERE `severity_verification_status` IS NULL;

ALTER TABLE `laporan_kerusakan`
  MODIFY COLUMN `severity_verification_status` varchar(20) NOT NULL DEFAULT 'pending';
