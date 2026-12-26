import { RowDataPacket } from 'mysql2/promise';
import { query } from '../db/pool';
import type { RawData, RawJob, RawRelayMetric } from '../realtime/filter';

export type AlertLevel = 'critical' | 'major' | 'minor' | 'info';

export interface AlertInput {
  type: string;
  eventType: 'system' | 'relay' | 'quality';
  level: AlertLevel;
  severity: 'info' | 'warning' | 'critical';
  targetType: 'relay_job' | 'caster' | 'system';
  targetId: number | null;
  title: string;
  message: string;
  dedupeKey: string;
  ownerId: number | null;
  cooldownMinutes?: number;
}

const MAX_TITLE = 200;
const MAX_MESSAGE = 500;
const MAX_DEDUPE_ENTRIES = 2000;

// Plan 20 (D20-16): nhớ dedupe_key đã tạo/gần đây để tick realtime 3 s không
// query `alerts` lặp lại cho cùng một cảnh báo trong thời gian cooldown.
const recentAlerts = new Map<string, number>();

export function resetAlertDedupeCache(): void {
  recentAlerts.clear();
}

export function shouldSkipAlert(dedupeKey: string, now = Date.now()): boolean {
  const expiresAt = recentAlerts.get(dedupeKey);
  if (expiresAt === undefined) return false;
  if (expiresAt > now) return true;
  recentAlerts.delete(dedupeKey);
  return false;
}

export function rememberAlert(dedupeKey: string, now: number, cooldownMinutes: number): void {
  if (recentAlerts.size >= MAX_DEDUPE_ENTRIES) {
    for (const [key, expiresAt] of recentAlerts) {
      if (expiresAt <= now) recentAlerts.delete(key);
    }
    while (recentAlerts.size >= MAX_DEDUPE_ENTRIES) {
      const oldest = recentAlerts.keys().next().value;
      if (oldest === undefined) break;
      recentAlerts.delete(oldest);
    }
  }
  recentAlerts.set(dedupeKey, now + cooldownMinutes * 60_000);
}

export async function createAlertOnce(input: AlertInput): Promise<number | null> {
  const cooldownMinutes = input.cooldownMinutes ?? 5;
  const now = Date.now();
  if (shouldSkipAlert(input.dedupeKey, now)) return null;
  const cutoff = new Date(now - cooldownMinutes * 60_000);
  const existing = await query<RowDataPacket[]>(
    `SELECT id FROM alerts
      WHERE dedupe_key = ? AND created_at > ?
      LIMIT 1`,
    [input.dedupeKey, cutoff]
  );
  if (existing.length > 0) {
    rememberAlert(input.dedupeKey, now, cooldownMinutes);
    return null;
  }

  const result = await query<any>(
    `INSERT INTO alerts
       (type, event_type, level, severity, target_type, target_id, title, message,
        dedupe_key, owner_web_user_id, company_id)
     VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, (SELECT company_id FROM web_users WHERE id = ?))`,
    [
      input.type,
      input.eventType,
      input.level,
      input.severity,
      input.targetType,
      input.targetId,
      input.title.slice(0, MAX_TITLE),
      input.message.slice(0, MAX_MESSAGE),
      input.dedupeKey,
      input.ownerId,
      input.ownerId
    ]
  );
  rememberAlert(input.dedupeKey, now, cooldownMinutes);
  return Number(result.insertId);
}

export async function evaluateAlerts(data: RawData): Promise<number> {
  const created: Array<Promise<number | null>> = [];
  if (!data.goOk) {
    created.push(
      createAlertOnce({
        type: 'system.go_unavailable',
        eventType: 'system',
        level: 'critical',
        severity: 'critical',
        targetType: 'system',
        targetId: null,
        title: 'Dịch vụ GNSS/relay không phản hồi',
        message: 'Node không lấy được snapshot từ Go internal API. Relay có thể đang gián đoạn.',
        dedupeKey: 'system:go_unavailable',
        ownerId: null
      })
    );
  }
  if (!data.casterOk) {
    created.push(
      createAlertOnce({
        type: 'system.caster_unavailable',
        eventType: 'system',
        level: 'major',
        severity: 'warning',
        targetType: 'caster',
        targetId: null,
        title: 'Không lấy được kết nối caster',
        message: 'Node không lấy được danh sách kết nối caster từ Go internal API.',
        dedupeKey: 'system:caster_unavailable',
        ownerId: null
      })
    );
  }

  const jobById = new Map<number, RawJob>(data.jobs.map((job) => [job.id, job]));
  for (const metric of data.relay) {
    const job = jobById.get(metric.jobId);
    if (!job) continue;
    if (metric.state === 'error') {
      created.push(relayAlert(job, metric, 'critical', 'critical'));
    } else if (metric.state === 'backoff') {
      created.push(relayAlert(job, metric, 'warning', 'major'));
    }
  }

  let count = 0;
  for (const id of await Promise.all(created)) {
    if (id !== null) count += 1;
  }
  return count;
}

function relayAlert(
  job: RawJob,
  metric: RawRelayMetric,
  severity: 'warning' | 'critical',
  level: AlertLevel
): Promise<number | null> {
  const detail = metric.lastError ? ` Lỗi: ${metric.lastError}` : '';
  return createAlertOnce({
    type: `relay.state.${metric.state}`,
    eventType: 'relay',
    level,
    severity,
    targetType: 'relay_job',
    targetId: job.id,
    title: `Relay ${job.name} đang ${metric.state}`,
    message: `Relay job #${job.id} ở trạng thái ${metric.state}.${detail}`,
    dedupeKey: `relay:${job.id}:${metric.state}`,
    ownerId: job.ownerId,
    // Backoff thường kéo dài khi upstream lỗi; 30 phút tránh tạo lại cảnh báo
    // trùng mỗi 5 phút (giảm alert storm, Plan 22).
    cooldownMinutes: metric.state === 'backoff' ? 30 : 5
  });
}
