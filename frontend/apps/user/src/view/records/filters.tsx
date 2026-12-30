import { useState } from 'react';
import { useTranslation } from '@dexwallet/i18n';
import type { AccountEntry } from '@dexwallet/api-contract/platform';

export const businessIdPattern = /^(0\d{16,19}|[0-9a-f]{32})$/;
const directions = { '': 'recordsAll', in: 'recordsIncome', out: 'recordsExpense' };
const activities = { '': 'recordsAny', posted: 'recordsPosted', held: 'entryHeld', released: 'entryReleased', consumed: 'entryConsumed' };

export function readFilters(search: URLSearchParams) {
  const direction = search.get('direction') ?? '';
  return {
    direction: Object.hasOwn(directions, direction) ? direction : '',
    start: search.get('start') ?? '',
    end: search.get('end') ?? '',
    activity: Object.hasOwn(activities, search.get('activity') ?? '') ? search.get('activity') ?? '' : '',
    businessIdx: search.get('businessIdx') ?? '',
  };
}
type Filters = ReturnType<typeof readFilters>;

export function matchesLocal(entry: AccountEntry, { direction, start, end }: Filters) {
  if (direction && (entry.activity === 'held' || entry.activity === 'released' || entry.direction !== direction)) return false;
  if (!start && !end) return true;
  // Compare calendar days in the same local time zone as formatTime, including both endpoints.
  const date = new Date(entry.createdAt);
  const day = [date.getFullYear(), String(date.getMonth() + 1).padStart(2, '0'), String(date.getDate()).padStart(2, '0')].join('-');
  return (!start || day >= start) && (!end || day <= end);
}

export function DirectionTabs({ direction, select }: { direction: string; select: (value: string) => void }) {
  const { t } = useTranslation();
  return <div role="group" aria-label={t('recordsDirection')}>
    {Object.entries(directions).map(([value, label]) => <button key={value} type="button"
      aria-pressed={direction === value} onClick={() => select(value)}>{t(label)}</button>)}
  </div>;
}

export function RecordFilters({ filters, change, clear }: {
  filters: Filters; change: (values: Partial<Filters>) => void; clear: () => void;
}) {
  const { t } = useTranslation();
  const [draft, edit] = useState<Filters>();
  const { start, end, activity, businessIdx } = filters;
  const active = !!(start || end || activity || businessIdx);
  const invalidDate = !!draft?.start && !!draft.end && draft.end < draft.start;
  const invalidId = !!draft?.businessIdx.trim() && !businessIdPattern.test(draft.businessIdx.trim());
  return <>
    <div className="record-tabs">
      <DirectionTabs direction={filters.direction} select={direction => change({ direction })}/>
      <button type="button" className="record-open" aria-expanded={!!draft}
        onClick={() => edit(draft ? undefined : filters)}>
        <svg viewBox="0 0 20 20" aria-hidden="true"><path d="M2 6h5m4 0h7M2 14h9m4 0h3"/><circle cx="9" cy="6" r="2"/><circle cx="13" cy="14" r="2"/></svg>
        {t('recordsFilter')}
      </button>
    </div>
    {draft ? <form className="record-filters" onSubmit={e => {
      e.preventDefault();
      if (invalidDate || invalidId) return;
      change({ ...draft, businessIdx: draft.businessIdx.trim(), direction: filters.direction });
      edit(undefined);
    }}>
      <strong>{t('recordsFull')}</strong>
      <label>{t('entryBusinessId')}<input value={draft.businessIdx} placeholder={t('recordsExact')} autoComplete="off"
        onChange={e => edit({ ...draft, businessIdx: e.target.value })} /></label>
      {invalidId && <span role="alert">{t('recordsBadId')}</span>}
      <label>{t('recordsActivity')}<select value={draft.activity} onChange={e => edit({ ...draft, activity: e.target.value })}>
        {Object.entries(activities).map(([key, label]) => <option value={key} key={key}>{t(label)}</option>)}
      </select></label>
      <strong>{t('recordsDates')}</strong>
      <div className="record-dates">
        <label>{t('recordsStart')}<input type="date" value={draft.start} onChange={e => edit({ ...draft, start: e.target.value })}/></label>
        <label>{t('recordsEnd')}<input type="date" value={draft.end} onChange={e => edit({ ...draft, end: e.target.value })}/></label>
      </div>
      {invalidDate && <span role="alert">{t('recordsBadDate')}</span>}
      <div className="record-actions">
        <button type="button" onClick={() => edit(readFilters(new URLSearchParams()))}>{t('recordsReset')}</button>
        <button type="button" onClick={() => edit(undefined)}>{t('recordsCancel')}</button>
        <button type="submit" disabled={invalidDate || invalidId}>{t('recordsApply')}</button>
      </div>
    </form> : active && <div className="record-applied">
      {businessIdx && <span>{t('entryBusinessId')} · {businessIdx}</span>}
      {activity && <span>{t(activities[activity as keyof typeof activities])}</span>}
      {(start || end) && <span>{start || '…'} – {end || '…'}</span>}
      <button type="button" onClick={clear}>{t('recordsClear')}</button>
    </div>}
  </>;
}
