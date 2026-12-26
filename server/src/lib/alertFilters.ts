import { ApiError } from './http';

export const ALERT_LEVELS = ['critical', 'major', 'minor', 'info'] as const;
export const ALERT_GROUPS = ['system', 'relay', 'quality'] as const;

export type AlertLevel = (typeof ALERT_LEVELS)[number];
export type AlertGroup = (typeof ALERT_GROUPS)[number];

function parseList<T extends string>(
  raw: unknown,
  allowed: readonly T[],
  name: string
): T[] | undefined {
  if (raw === undefined || raw === null) return undefined;
  const text = String(raw).trim();
  if (!text) return undefined;
  if (text.toLowerCase() === 'none') return [];
  const parts = text
    .split(',')
    .map((part) => part.trim().toLowerCase())
    .filter(Boolean);
  if (parts.length === 0) {
    throw new ApiError(400, 'VALIDATION_ERROR', `${name} không hợp lệ`);
  }
  const result: T[] = [];
  for (const part of parts) {
    if (!(allowed as readonly string[]).includes(part)) {
      throw new ApiError(400, 'VALIDATION_ERROR', `${name} không hợp lệ: ${part}`);
    }
    if (!result.includes(part as T)) result.push(part as T);
  }
  return result;
}

export function parseLevels(raw: unknown): AlertLevel[] | undefined {
  return parseList(raw, ALERT_LEVELS, 'levels');
}

export function parseEventGroups(raw: unknown): AlertGroup[] | undefined {
  return parseList(raw, ALERT_GROUPS, 'eventGroups');
}

export function canonicalLevels(levels: readonly AlertLevel[]): AlertLevel[] {
  const set = new Set(levels);
  return ALERT_LEVELS.filter((level) => set.has(level));
}

export function alertLevelSql(
  levels: AlertLevel[] | undefined,
  alias = 'a'
): { clause: string; params: unknown[] } | null {
  if (levels === undefined) return null;
  if (levels.length === 0) return { clause: '1=0', params: [] };
  const column = alias ? `${alias}.level` : 'level';
  return {
    clause: `${column} IN (${levels.map(() => '?').join(',')})`,
    params: [...levels]
  };
}

export function alertGroupSql(
  groups: AlertGroup[] | undefined,
  alias = 'a'
): { clause: string; params: unknown[] } | null {
  if (groups === undefined) return null;
  if (groups.length === 0) return { clause: '1=0', params: [] };
  const column = alias ? `${alias}.type` : 'type';
  return {
    clause: `(${groups.map(() => `${column} LIKE ?`).join(' OR ')})`,
    params: groups.map((group) => `${group}.%`)
  };
}

export function qualityAlertFilterSql(
  levels: AlertLevel[] | undefined,
  groups: AlertGroup[] | undefined
): { clauses: string[]; params: unknown[] } {
  const clauses: string[] = [];
  const params: unknown[] = [];
  // Bảng quality_alerts không dùng alias trong các query hiện tại.
  const levelClause = alertLevelSql(levels, '');
  if (levelClause) {
    clauses.push(levelClause.clause);
    params.push(...levelClause.params);
  }
  if (groups !== undefined && !groups.includes('quality')) {
    clauses.push('1=0');
  }
  return { clauses, params };
}

export function normalizeAlertLevel(value: unknown): AlertLevel {
  const text = String(value ?? '').trim().toLowerCase();
  if (text === 'critical') return 'critical';
  if (text === 'major' || text === 'warning') return 'major';
  if (text === 'minor') return 'minor';
  if (text === 'info') return 'info';
  return 'minor';
}

export function alertGroupForType(type: unknown): AlertGroup {
  const text = String(type ?? '');
  if (text.startsWith('relay.')) return 'relay';
  if (text.startsWith('quality.')) return 'quality';
  return 'system';
}

export function incidentMatchesFilter(
  item: { group: AlertGroup; level: string },
  levels: AlertLevel[] | undefined,
  groups: AlertGroup[] | undefined
): boolean {
  if (levels !== undefined && !levels.includes(normalizeAlertLevel(item.level))) {
    return false;
  }
  if (groups !== undefined && !groups.includes(item.group)) {
    return false;
  }
  return true;
}
