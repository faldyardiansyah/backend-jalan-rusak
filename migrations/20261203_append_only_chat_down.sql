-- Archive both tables atomically so replies and grants survive deployment rollback.
RENAME TABLE `riwayat_chat_balasan` TO `riwayat_chat_balasan_rc01_archive`,
             `admin_pu_chat_wilayah` TO `admin_pu_chat_wilayah_rc01_archive`;
