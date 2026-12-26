-- Plan 21: tùy chọn bật/tắt thông báo cảnh báo theo tài khoản web.
-- Chưa có dòng = mặc định chỉ bật critical, cả 3 nhóm bật.
CREATE TABLE IF NOT EXISTS web_user_alert_prefs (
  web_user_id BIGINT UNSIGNED NOT NULL,
  notify_levels SET('critical','major','minor','info') NOT NULL DEFAULT 'critical',
  notify_system TINYINT(1) NOT NULL DEFAULT 1,
  notify_relay TINYINT(1) NOT NULL DEFAULT 1,
  notify_quality TINYINT(1) NOT NULL DEFAULT 1,
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3)
    ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (web_user_id),
  CONSTRAINT fk_web_user_alert_prefs_user
    FOREIGN KEY (web_user_id) REFERENCES web_users(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;
