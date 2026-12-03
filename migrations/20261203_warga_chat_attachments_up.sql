-- Restore the archive after a rollback, preserving all private attachment links.
SET @roadis_chat_attachment_ddl = IF(
  EXISTS (
    SELECT 1 FROM information_schema.tables
    WHERE table_schema = DATABASE()
      AND table_name = 'riwayat_chat_lampiran_warga_p004c_archive'
  ),
  'RENAME TABLE riwayat_chat_lampiran_warga_p004c_archive TO riwayat_chat_lampiran_warga',
  'CREATE TABLE IF NOT EXISTS riwayat_chat_lampiran_warga (
     chat_id BIGINT UNSIGNED NOT NULL,
     public_id VARCHAR(255) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
     format VARCHAR(8) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
     mime_type VARCHAR(32) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
     size_bytes INT UNSIGNED NOT NULL,
     PRIMARY KEY (chat_id),
     UNIQUE KEY uq_chat_lampiran_warga_public_id (public_id),
     CONSTRAINT fk_chat_lampiran_warga_parent FOREIGN KEY (chat_id)
       REFERENCES riwayat_chat (id) ON DELETE RESTRICT,
     CONSTRAINT chk_chat_lampiran_warga_size CHECK (size_bytes BETWEEN 1 AND 5242880),
     CONSTRAINT chk_chat_lampiran_warga_format CHECK (
       (format IN (''jpg'', ''jpeg'') AND mime_type = ''image/jpeg'') OR
       (format = ''png'' AND mime_type = ''image/png'') OR
       (format = ''webp'' AND mime_type = ''image/webp'')
     )
   ) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4'
);
PREPARE roadis_chat_attachment_statement FROM @roadis_chat_attachment_ddl;
EXECUTE roadis_chat_attachment_statement;
DEALLOCATE PREPARE roadis_chat_attachment_statement;
