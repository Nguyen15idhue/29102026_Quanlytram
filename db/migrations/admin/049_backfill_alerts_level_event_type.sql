-- Plan 21: backfill level/event_type cho cảnh báo admin cũ bị lưu mặc định
-- (level='minor', event_type='system') do createAlertOnce trước đây không ghi
-- 2 cột này. Idempotent, không xoá dòng, không đổi status/ack/unread.
UPDATE alerts
   SET level = CASE severity
                 WHEN 'critical' THEN 'critical'
                 WHEN 'warning'  THEN 'major'
                 ELSE level
               END
 WHERE level = 'minor'
   AND severity IN ('critical', 'warning');

UPDATE alerts
   SET event_type = 'relay'
 WHERE event_type = 'system'
   AND type LIKE 'relay.%';

UPDATE alerts
   SET event_type = 'quality'
 WHERE event_type = 'system'
   AND type LIKE 'quality.%';
