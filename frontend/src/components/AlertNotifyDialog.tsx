import { useEffect, useState } from 'react';
import {
  ALERT_GROUPS,
  ALERT_LEVELS,
  defaultAlertNotifyPrefs,
  LEVEL_LABELS,
  normalizeAlertNotifyPrefs,
  type AlertGroup,
  type AlertLevel,
  type AlertNotifyPrefs,
  type AlertNotifyPrefsInput
} from '../lib/alertNotifyPrefs';
import { Button, Modal, ToggleSwitch } from './ui';

const LEVEL_DESCRIPTIONS: Record<AlertLevel, string> = {
  critical: 'Lỗi nghiêm trọng cần xử lý ngay',
  major: 'Cảnh báo cần chú ý',
  minor: 'Cảnh báo nhẹ',
  info: 'Thông tin'
};

const GROUP_META: Record<AlertGroup, { label: string; description: string }> = {
  system: { label: 'Hệ thống', description: 'Cảnh báo hệ thống (system.*)' },
  relay: { label: 'Relay', description: 'Cảnh báo trạng thái relay (relay.*)' },
  quality: { label: 'Chất lượng', description: 'Cảnh báo chất lượng RTCM (quality.*) trên Dashboard' }
};

export function AlertNotifyDialog({
  open,
  onOpenChange,
  prefs,
  saving,
  onSave
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  prefs: AlertNotifyPrefs;
  saving: boolean;
  onSave: (input: AlertNotifyPrefsInput) => Promise<void>;
}) {
  const [draft, setDraft] = useState<AlertNotifyPrefs>(() => normalizeAlertNotifyPrefs(prefs));

  useEffect(() => {
    if (open) setDraft(normalizeAlertNotifyPrefs(prefs));
  }, [open, prefs]);

  function toggleLevel(level: AlertLevel) {
    setDraft((current) => {
      const next = current.levels.includes(level)
        ? current.levels.filter((item) => item !== level)
        : [...current.levels, level];
      return { ...current, levels: ALERT_LEVELS.filter((item) => next.includes(item)) };
    });
  }

  function toggleGroup(group: AlertGroup) {
    setDraft((current) => ({
      ...current,
      groups: { ...current.groups, [group]: !current.groups[group] }
    }));
  }

  function resetDefaults() {
    setDraft(defaultAlertNotifyPrefs());
  }

  async function save() {
    try {
      await onSave({ levels: draft.levels, groups: draft.groups });
      onOpenChange(false);
    } catch {
      // Lỗi đã được toast ở trang cha; giữ dialog mở để người dùng thử lại.
    }
  }

  return (
    <Modal
      open={open}
      onOpenChange={(next) => {
        if (!saving) onOpenChange(next);
      }}
      title="Tùy chọn thông báo"
      description="Chỉ ảnh hưởng hiển thị cảnh báo với bạn; cảnh báo vẫn được ghi nhận và lưu lịch sử."
      footer={
        <div className="notify-dialog-footer">
          <Button type="button" variant="ghost" onClick={resetDefaults} disabled={saving}>
            Mặc định (chỉ Critical)
          </Button>
          <div className="toolbar">
            <Button
              type="button"
              variant="ghost"
              onClick={() => onOpenChange(false)}
              disabled={saving}
            >
              Hủy
            </Button>
            <Button type="button" variant="primary" onClick={() => void save()} loading={saving}>
              Lưu thay đổi
            </Button>
          </div>
        </div>
      }
    >
      <section className="notify-dialog-section" aria-label="Mức độ thông báo">
        <h3 className="notify-dialog-title">Mức độ</h3>
        {ALERT_LEVELS.map((level) => (
          <div className="toggle-row" key={level}>
            <div className="toggle-row-text">
              <span className="toggle-row-label">{LEVEL_LABELS[level]}</span>
              <span className="toggle-row-desc">{LEVEL_DESCRIPTIONS[level]}</span>
            </div>
            <ToggleSwitch
              checked={draft.levels.includes(level)}
              onChange={() => toggleLevel(level)}
              label={`Bật thông báo ${LEVEL_LABELS[level]}`}
              disabled={saving}
            />
          </div>
        ))}
      </section>
      <section className="notify-dialog-section" aria-label="Nhóm sự kiện">
        <h3 className="notify-dialog-title">Nhóm sự kiện</h3>
        {ALERT_GROUPS.map((group) => (
          <div className="toggle-row" key={group}>
            <div className="toggle-row-text">
              <span className="toggle-row-label">{GROUP_META[group].label}</span>
              <span className="toggle-row-desc">{GROUP_META[group].description}</span>
            </div>
            <ToggleSwitch
              checked={draft.groups[group]}
              onChange={() => toggleGroup(group)}
              label={`Bật thông báo nhóm ${GROUP_META[group].label}`}
              disabled={saving}
            />
          </div>
        ))}
      </section>
      <p className="notify-dialog-note">
        Mặc định chỉ bật Critical. Tắt hết mức sẽ ẩn danh sách cảnh báo nhưng không xoá dữ liệu;
        bạn vẫn có thể xem thủ công bằng bộ lọc.
      </p>
    </Modal>
  );
}
