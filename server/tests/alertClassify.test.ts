import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { RawData } from '../src/realtime/filter';

const mocks = vi.hoisted(() => ({
  query: vi.fn()
}));

vi.mock('../src/db/pool', () => ({ query: mocks.query }));

import { evaluateAlerts, resetAlertDedupeCache } from '../src/lib/alerts';

function baseData(overrides: Partial<RawData> = {}): RawData {
  return {
    relay: [],
    connections: [],
    jobs: [],
    stations: [],
    mountpoints: [],
    listenersCount: 1,
    goOk: true,
    casterOk: true,
    stale: false,
    ts: '2026-12-26T00:00:00.000Z',
    ...overrides
  };
}

function insertParams(): any[][] {
  return mocks.query.mock.calls
    .filter(([sql]) => String(sql).includes('INSERT INTO alerts'))
    .map(([, params]) => params as any[]);
}

describe('P21-1 phân loại cảnh báo khi tạo', () => {
  beforeEach(() => {
    resetAlertDedupeCache();
    mocks.query.mockReset();
    let id = 1;
    mocks.query.mockImplementation(async (sql: string) => {
      if (String(sql).includes('INSERT INTO alerts')) return { insertId: id++ };
      return [];
    });
  });

  it('INSERT ghi event_type và level đúng vị trí', async () => {
    await evaluateAlerts(baseData({ goOk: false }));

    const params = insertParams();
    expect(params).toHaveLength(1);
    // [type, eventType, level, severity, targetType, targetId, ...]
    expect(params[0][0]).toBe('system.go_unavailable');
    expect(params[0][1]).toBe('system');
    expect(params[0][2]).toBe('critical');
    expect(params[0][3]).toBe('critical');
  });

  it('map đủ 4 loại system/relay đúng level', async () => {
    const relayMetric = (jobId: number, state: string) => ({
      jobId,
      state,
      appliedRevision: 1,
      bytesUp: 0,
      bytesDown: 0,
      frames: 0,
      crcErrors: 0,
      lastError: 'lỗi thử'
    });
    await evaluateAlerts(
      baseData({
        goOk: false,
        casterOk: false,
        jobs: [
          { id: 1, name: 'Job A', enabled: true, ownerId: 7 },
          { id: 2, name: 'Job B', enabled: true, ownerId: 7 }
        ],
        relay: [relayMetric(1, 'error'), relayMetric(2, 'backoff')]
      })
    );

    const byType = new Map(insertParams().map((p) => [p[0], p]));
    expect(byType.get('system.go_unavailable')?.slice(1, 4)).toEqual([
      'system',
      'critical',
      'critical'
    ]);
    expect(byType.get('system.caster_unavailable')?.slice(1, 4)).toEqual([
      'system',
      'major',
      'warning'
    ]);
    expect(byType.get('relay.state.error')?.slice(1, 4)).toEqual([
      'relay',
      'critical',
      'critical'
    ]);
    expect(byType.get('relay.state.backoff')?.slice(1, 4)).toEqual([
      'relay',
      'major',
      'warning'
    ]);
  });
});
