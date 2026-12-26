import { describe, expect, it } from 'vitest';
import {
  alertGroupForType,
  alertGroupSql,
  alertLevelSql,
  incidentMatchesFilter,
  normalizeAlertLevel,
  parseEventGroups,
  parseLevels,
  qualityAlertFilterSql
} from '../src/lib/alertFilters';

describe('Plan 21 - parse filter cảnh báo', () => {
  it('parse levels hợp lệ, dedupe, rỗng và none', () => {
    expect(parseLevels(undefined)).toBeUndefined();
    expect(parseLevels('')).toBeUndefined();
    expect(parseLevels('critical')).toEqual(['critical']);
    expect(parseLevels('Major, critical, major')).toEqual(['major', 'critical']);
    expect(parseLevels('none')).toEqual([]);
  });

  it('parse eventGroups hợp lệ và báo lỗi 400 khi sai', () => {
    expect(parseEventGroups('system,relay')).toEqual(['system', 'relay']);
    expect(parseEventGroups('none')).toEqual([]);
    expect(() => parseLevels('critical,foo')).toThrowError(/levels/);
    expect(() => parseEventGroups('foo')).toThrowError(/eventGroups/);
    try {
      parseLevels('foo');
    } catch (err: any) {
      expect(err.status).toBe(400);
      expect(err.code).toBe('VALIDATION_ERROR');
    }
  });

  it('build SQL levels/groups và none = 1=0', () => {
    expect(alertLevelSql(undefined)).toBeNull();
    expect(alertLevelSql([])).toEqual({ clause: '1=0', params: [] });
    expect(alertLevelSql(['critical', 'major'])).toEqual({
      clause: 'a.level IN (?,?)',
      params: ['critical', 'major']
    });
    expect(alertGroupSql([])).toEqual({ clause: '1=0', params: [] });
    expect(alertGroupSql(['system', 'relay'])).toEqual({
      clause: '(a.type LIKE ? OR a.type LIKE ?)',
      params: ['system.%', 'relay.%']
    });
  });

  it('qualityAlertFilterSql chỉ áp dụng khi có nhóm quality', () => {
    expect(qualityAlertFilterSql(['critical'], ['system'])).toEqual({
      clauses: ['a.level IN (?)', '1=0'],
      params: ['critical']
    });
    expect(qualityAlertFilterSql(['critical'], ['quality'])).toEqual({
      clauses: ['a.level IN (?)'],
      params: ['critical']
    });
    expect(qualityAlertFilterSql([], undefined)).toEqual({
      clauses: ['1=0'],
      params: []
    });
  });

  it('lọc incident theo level/group và map severity legacy', () => {
    expect(normalizeAlertLevel('warning')).toBe('major');
    expect(alertGroupForType('relay.state.error')).toBe('relay');
    expect(alertGroupForType('system.go_unavailable')).toBe('system');
    expect(alertGroupForType('quality.msm_drop')).toBe('quality');
    const critical = { group: 'system' as const, level: 'critical' };
    const major = { group: 'relay' as const, level: 'major' };
    expect(incidentMatchesFilter(critical, ['critical'], undefined)).toBe(true);
    expect(incidentMatchesFilter(major, ['critical'], undefined)).toBe(false);
    expect(incidentMatchesFilter(major, ['critical', 'major'], ['relay'])).toBe(true);
    expect(incidentMatchesFilter(major, undefined, ['system'])).toBe(false);
    expect(incidentMatchesFilter(major, [], undefined)).toBe(false);
  });
});
