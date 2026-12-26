import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { apiFetch } from '../api/client';
import { useAuth } from '../auth/AuthProvider';

export const ALERT_LEVELS = ['critical', 'major', 'minor', 'info'] as const;
export const ALERT_GROUPS = ['system', 'relay', 'quality'] as const;
export type AlertLevel = (typeof ALERT_LEVELS)[number];
export type AlertGroup = (typeof ALERT_GROUPS)[number];

export interface AlertNotifyPrefs {
  levels: AlertLevel[];
  groups: Record<AlertGroup, boolean>;
  updatedAt: string | null;
}

export interface AlertNotifyPrefsInput {
  levels: AlertLevel[];
  groups: Record<AlertGroup, boolean>;
}

export const LEVEL_LABELS: Record<AlertLevel, string> = {
  critical: 'Critical',
  major: 'Major',
  minor: 'Minor',
  info: 'Info'
};

export function defaultAlertNotifyPrefs(): AlertNotifyPrefs {
  return {
    levels: ['critical'],
    groups: { system: true, relay: true, quality: true },
    updatedAt: null
  };
}

export function canonicalLevels(levels: readonly unknown[]): AlertLevel[] {
  const set = new Set(levels.map((item) => String(item)));
  return ALERT_LEVELS.filter((level) => set.has(level));
}

export function normalizeAlertNotifyPrefs(raw: unknown): AlertNotifyPrefs {
  const source = (raw ?? {}) as Partial<AlertNotifyPrefs>;
  const groups = (source.groups ?? {}) as Partial<Record<AlertGroup, boolean>>;
  return {
    levels: canonicalLevels(Array.isArray(source.levels) ? source.levels : ['critical']),
    groups: {
      system: groups.system !== false,
      relay: groups.relay !== false,
      quality: groups.quality !== false
    },
    updatedAt: typeof source.updatedAt === 'string' ? source.updatedAt : null
  };
}

export function levelsParam(levels: readonly AlertLevel[]): string {
  const canonical = canonicalLevels(levels);
  return canonical.length > 0 ? canonical.join(',') : 'none';
}

export function groupsParam(groups: Record<AlertGroup, boolean>): string {
  const enabled = ALERT_GROUPS.filter((group) => groups[group]);
  return enabled.length > 0 ? enabled.join(',') : 'none';
}

export function adminGroupsParam(groups: Record<AlertGroup, boolean>): string {
  const enabled = (['system', 'relay'] as const).filter((group) => groups[group]);
  return enabled.length > 0 ? enabled.join(',') : 'none';
}

export function hasAdminNotifications(prefs: AlertNotifyPrefs): boolean {
  return prefs.levels.length > 0 && (prefs.groups.system || prefs.groups.relay);
}

export function hasAnyNotifications(prefs: AlertNotifyPrefs): boolean {
  return (
    prefs.levels.length > 0 &&
    (prefs.groups.system || prefs.groups.relay || prefs.groups.quality)
  );
}

export function describeAlertNotifyPrefs(prefs: AlertNotifyPrefs): string {
  if (prefs.levels.length === 0) return 'Đã tắt tất cả';
  const labels = ALERT_LEVELS.filter((level) => prefs.levels.includes(level)).map(
    (level) => LEVEL_LABELS[level]
  );
  return labels.join(' + ');
}

export function useAlertNotifyPrefs() {
  const { csrfToken } = useAuth();
  const queryClient = useQueryClient();
  const query = useQuery({
    queryKey: ['alert-prefs'],
    queryFn: () => apiFetch<AlertNotifyPrefs>('/api/alert-prefs').then(normalizeAlertNotifyPrefs),
    staleTime: 60_000
  });
  const mutation = useMutation({
    mutationFn: (input: AlertNotifyPrefsInput) =>
      apiFetch<AlertNotifyPrefs>('/api/alert-prefs', {
        method: 'PUT',
        body: input,
        csrfToken
      }).then(normalizeAlertNotifyPrefs),
    onSuccess: (saved) => {
      queryClient.setQueryData(['alert-prefs'], saved);
      void queryClient.invalidateQueries({ queryKey: ['alerts'] });
      void queryClient.invalidateQueries({ queryKey: ['ops-dashboard'] });
      void queryClient.invalidateQueries({ queryKey: ['quality-alerts'] });
    }
  });

  return {
    prefs: query.data ?? defaultAlertNotifyPrefs(),
    isLoading: query.isLoading,
    isError: query.isError,
    updatePrefs: mutation.mutateAsync,
    isSaving: mutation.isPending
  };
}
