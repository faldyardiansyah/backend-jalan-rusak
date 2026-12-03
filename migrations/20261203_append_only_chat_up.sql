-- Restore rollback archives before creating missing tables. A name collision
-- aborts the rename rather than replacing live or archived history.
SET @roadis_chat_reply_archive = EXISTS (
  SELECT 1 FROM information_schema.tables
  WHERE table_schema = DATABASE() AND table_name = 'riwayat_chat_balasan_rc01_archive'
);
SET @roadis_chat_grant_archive = EXISTS (
  SELECT 1 FROM information_schema.tables
  WHERE table_schema = DATABASE() AND table_name = 'admin_pu_chat_wilayah_rc01_archive'
);
SET @roadis_chat_restore_ddl = CASE
  WHEN @roadis_chat_reply_archive AND @roadis_chat_grant_archive THEN
    'RENAME TABLE riwayat_chat_balasan_rc01_archive TO riwayat_chat_balasan,
                  admin_pu_chat_wilayah_rc01_archive TO admin_pu_chat_wilayah'
  WHEN @roadis_chat_reply_archive THEN
    'RENAME TABLE riwayat_chat_balasan_rc01_archive TO riwayat_chat_balasan'
  WHEN @roadis_chat_grant_archive THEN
    'RENAME TABLE admin_pu_chat_wilayah_rc01_archive TO admin_pu_chat_wilayah'
  ELSE 'SELECT 1 WHERE FALSE'
END;
PREPARE roadis_chat_restore_statement FROM @roadis_chat_restore_ddl;
EXECUTE roadis_chat_restore_statement;
DEALLOCATE PREPARE roadis_chat_restore_statement;

CREATE TABLE IF NOT EXISTS `riwayat_chat_balasan` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  `chat_id` BIGINT UNSIGNED NOT NULL,
  `sender_id` BIGINT UNSIGNED NOT NULL,
  `recipient_id` BIGINT UNSIGNED NOT NULL,
  `pesan` TEXT NOT NULL,
  `lampiran_url` VARCHAR(255) NOT NULL DEFAULT '',
  `lampiran_nama` VARCHAR(255) NOT NULL DEFAULT '',
  `lampiran_mime_type` VARCHAR(100) NOT NULL DEFAULT '',
  `created_at` DATETIME(6) NOT NULL,
  PRIMARY KEY (`id`),
  KEY `idx_chat_balasan_parent_time` (`chat_id`, `created_at`, `id`),
  CONSTRAINT `fk_chat_balasan_parent` FOREIGN KEY (`chat_id`) REFERENCES `riwayat_chat` (`id`) ON DELETE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS `admin_pu_chat_wilayah` (
  `admin_id` BIGINT UNSIGNED NOT NULL,
  `wilayah_id` BIGINT UNSIGNED NOT NULL,
  PRIMARY KEY (`admin_id`, `wilayah_id`),
  KEY `idx_pu_chat_wilayah` (`wilayah_id`),
  CONSTRAINT `fk_pu_chat_user` FOREIGN KEY (`admin_id`) REFERENCES `user` (`id`) ON DELETE CASCADE,
  CONSTRAINT `fk_pu_chat_region` FOREIGN KEY (`wilayah_id`) REFERENCES `wilayah` (`id`) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
