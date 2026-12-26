import { beforeEach, describe, expect, it, vi } from 'vitest';

const mocks = vi.hoisted(() => ({
  query: vi.fn(),
  adminQuery: vi.fn()
}));

vi.mock('../src/db/pool', () => ({
  query: mocks.query,
  adminPool: { query: mocks.adminQuery }
}));

import {
  defaultAlertPrefs,
  getAlertPrefs,
  mapPrefsRow,
  parseAlertPrefsInput,
  saveAlertPrefs
} from '../src/lib/alertPrefs';

describe('Plan 21 - preference thông báo theo tài khoản', () => {
  beforeEach(() => {
    mocks.query.mockReset();
    mocks.adminQuery.mockReset();
  });

  it('mặc định chỉ critical, cả 3 nhóm bật', () => {
    expect(defaultAlertPrefs()).toEqual({
      levels: ['critical'],
      groups: { system: true, relay: true, quality: true },
      updatedAt: null
    });
  });

  it('validate input, dedupe và sắp xếp canonical; cho phép rỗng', () => {
    expect(
      parseAlertPrefsInput({
        levels: ['major', 'critical', 'major'],
        groups: { system: true, relay: false, quality: true }
      })
    ).toEqual({
      levels: ['critical', 'major'],
      groups: { system: true, relay: false, quality: true }
    });
    expect(
      parseAlertPrefsInput({
        levels: [],
        groups: { system: false, relay: false, quality: false }
      })
    ).toEqual({ levels: [], groups: { system: false, relay: false, quality: false } });
    expect(() =>
      parseAlertPrefsInput({
        levels: ['foo'],
        groups: { system: true, relay: true, quality: true }
      })
    ).toThrow();
    expect(() =>
      parseAlertPrefsInput({
        levels: ['critical'],
        groups: { system: true, relay: true }
      })
    ).toThrow();
  });

  it('map row SET levels và boolean groups', () => {
    expect(
      mapPrefsRow({
        notify_levels: 'critical,major',
        notify_system: 1,
        notify_relay: 0,
        notify_quality: 1,
        updated_at: '2026-12-26T12:00:00.000Z'
      })
    ).toEqual({
      levels: ['critical', 'major'],
      groups: { system: true, relay: false, quality: true },
      updatedAt: '2026-12-26T12:00:00.000Z'
    });
    expect(mapPrefsRow({ notify_levels: '' }).levels).toEqual([]);
  });

  it('GET không có dòng trả default, có dòng trả dữ liệu', async () => {
    mocks.query.mockResolvedValueOnce([]);
    await expect(getAlertPrefs(7)).resolves.toEqual(defaultAlertPrefs());

    mocks.query.mockResolvedValueOnce([
      {
        notify_levels: 'critical',
        notify_system: 1,
        notify_relay: 1,
        notify_quality: 0,
        updated_at: '2026-12-26T12:00:00.000Z'
      }
    ]);
    const result = await getAlertPrefs(7);
    expect(result.levels).toEqual(['critical']);
    expect(result.groups.quality).toBe(false);
    expect(mocks.query.mock.calls[1][1]).toEqual([7]);
  });

  it('save upsert đúng tham số và trả preference đã lưu', async () => {
    mocks.adminQuery.mockResolvedValueOnce([{ affectedRows: 1 }]);
    mocks.query.mockResolvedValueOnce([
      {
        notify_levels: 'critical,major',
        notify_system: 1,
        notify_relay: 1,
        notify_quality: 0,
        updated_at: '2026-12-26T12:00:00.000Z'
      }
    ]);

    const saved = await saveAlertPrefs(7, {
      levels: ['major', 'critical'],
      groups: { system: true, relay: true, quality: false }
    });

    expect(mocks.adminQuery).toHaveBeenCalledWith(
      expect.stringContaining('INSERT INTO web_user_alert_prefs'),
      [7, 'critical,major', 1, 1, 0]
    );
    expect(saved.levels).toEqual(['critical', 'major']);
    expect(saved.groups).toEqual({ system: true, relay: true, quality: false });
  });
});
