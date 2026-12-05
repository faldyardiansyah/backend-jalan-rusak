CREATE TABLE IF NOT EXISTS `riwayat_chat_balasan` (
  `id` bigint unsigned NOT NULL AUTO_INCREMENT,
  `chat_id` bigint unsigned NOT NULL,
  `sender_id` bigint unsigned NOT NULL,
  `recipient_id` bigint unsigned NOT NULL,
  `pesan` text,
  `lampiran_url` varchar(255) DEFAULT NULL,
  `lampiran_nama` varchar(255) DEFAULT NULL,
  `lampiran_mime_type` varchar(100) DEFAULT NULL,
  `created_at` datetime(3) DEFAULT NULL,
  PRIMARY KEY (`id`),
  KEY `idx_riwayat_chat_balasan_chat_id` (`chat_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS `admin_pu_chat_wilayah` (
  `admin_id` bigint unsigned NOT NULL,
  `wilayah_id` bigint unsigned NOT NULL,
  PRIMARY KEY (`admin_id`, `wilayah_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS `riwayat_chat_lampiran_warga` (
  `chat_id` bigint unsigned NOT NULL,
  `public_id` varchar(255) DEFAULT NULL,
  `format` varchar(50) DEFAULT NULL,
  `mime_type` varchar(100) DEFAULT NULL,
  `size_bytes` bigint unsigned DEFAULT '0',
  PRIMARY KEY (`chat_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
