import { z } from 'zod';
import { RowDataPacket } from 'mysql2/promise';
import { adminPool, query } from '../db/pool';
import {
  ALERT_GROUPS,
  ALERT_LEVELS,
  canonicalLevels,
  type AlertGroup,
  type AlertLevel
} from './alertFilters';

export interface AlertPrefs {
  levels: AlertLevel[];
  groups: Record<AlertGroup, boolean>;
  updatedAt: string | null;
}

export function defaultAlertPrefs(): AlertPrefs {
  return {
    levels: ['critical'],
    groups: { system: true, relay: true, quality: true },
    updatedAt: null
  };
}

const prefsInputSchema = z.object({
  levels: z.array(z.enum(ALERT_LEVELS)).max(ALERT_LEVELS.length),
  groups: z.object({
    system: z.boolean(),
    relay: z.boolean(),
    quality: z.boolean()
  })
});

export interface AlertPrefsInput {
  levels: AlertLevel[];
  groups: Record<AlertGroup, boolean>;
}

export function parseAlertPrefsInput(body: unknown): AlertPrefsInput {
  const parsed = prefsInputSchema.parse(body);
  return {
    levels: canonicalLevels(parsed.levels),
    groups: {
      system: parsed.groups.system,
      relay: parsed.groups.relay,
      quality: parsed.groups.quality
    }
  };
}

function parseStoredLevels(value: unknown): AlertLevel[] {
  const text = String(value ?? '');
  const items = text
    .split(',')
    .map((part) => part.trim())
    .filter((part): part is AlertLevel =>
      (ALERT_LEVELS as readonly string[]).includes(part)
    );
  return canonicalLevels(items);
}

export function mapPrefsRow(row: any): AlertPrefs {
  return {
    levels: parseStoredLevels(row.notify_levels),
    groups: {
      system: Boolean(Number(row.notify_system)),
      relay: Boolean(Number(row.notify_relay)),
      quality: Boolean(Number(row.notify_quality))
    },
    updatedAt: row.updated_at ? new Date(row.updated_at).toISOString() : null
  };
}

export async function getAlertPrefs(userId: number): Promise<AlertPrefs> {
  const rows = await query<RowDataPacket[]>(
    `SELECT notify_levels, notify_system, notify_relay, notify_quality, updated_at
       FROM web_user_alert_prefs
      WHERE web_user_id = ?`,
    [userId]
  );
  return rows[0] ? mapPrefsRow(rows[0]) : defaultAlertPrefs();
}

export async function saveAlertPrefs(
  userId: number,
  input: AlertPrefsInput
): Promise<AlertPrefs> {
  const levels = canonicalLevels(input.levels);
  const groups = ALERT_GROUPS.map((group) => (input.groups[group] ? 1 : 0));
  await adminPool.query(
    `INSERT INTO web_user_alert_prefs
       (web_user_id, notify_levels, notify_system, notify_relay, notify_quality)
     VALUES (?, ?, ?, ?, ?)
     ON DUPLICATE KEY UPDATE
       notify_levels = VALUES(notify_levels),
       notify_system = VALUES(notify_system),
       notify_relay = VALUES(notify_relay),
       notify_quality = VALUES(notify_quality)`,
    [userId, levels.join(','), ...groups]
  );
  return getAlertPrefs(userId);
}
