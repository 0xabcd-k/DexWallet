import { useContext, useLayoutEffect, useRef, useState } from 'react';
import { PaymentDepth } from '../../app/payment-navigation';
import { AccountKind } from '../../api/balances';
import filterIcon from './icons/filter.svg';
import { useTranslation } from '@dexwallet/i18n';
import type { AccountEntry } from '@dexwallet/api-contract/platform';

export const kindNames: Record<string, string> = { [AccountKind.usd]: 'usdBalance', [AccountKind.reward]: 'rewardCash', [AccountKind.points]: 'taskPoints' };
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
  const day = localDay(entry.createdAt);
  return (!start || day >= start) && (!end || day <= end);
}

// Use the same device calendar day for filters and list headings.
export function localDay(createdAt: string) {
  const date = new Date(createdAt);
  return [date.getFullYear(), String(date.getMonth() + 1).padStart(2, '0'), String(date.getDate()).padStart(2, '0')].join('-');
}

export function DirectionTabs({ direction, select }: { direction: string; select: (value: string) => void }) {
  const { t } = useTranslation();
  return <div role="group" aria-label={t('recordsDirection')}>
    {Object.entries(directions).map(([value, label]) => <button key={value} type="button"
      aria-pressed={direction === value} onClick={() => select(value)}>{t(label)}</button>)}
  </div>;
}

interface FilterProps {
  filters: Filters;
  kind?: string;
  entries: AccountEntry[];
  change: (values: Record<string, string>) => void;
}

export function RecordFilters({ clear, ...props }: FilterProps & { clear: () => void }) {
  const { t } = useTranslation();
  const { kind, filters, change } = props;
  const { start, end, activity, businessIdx } = filters;
  const active = !!(start || end || activity || businessIdx);
  const [opened, show] = useState(false);
  const summary = start || end ? `${start || '…'} – ${end || '…'}` : t('statementDates');
  const open = <button type="button" className="record-open" aria-haspopup="dialog" onClick={() => show(true)}><img src={filterIcon} alt=""/>{t('recordsFilter')}</button>;
  return <>
    {kind !== undefined && <div className="statement-filter">
      <div>{t(kind ? kindNames[kind]! : 'allAccounts')} · <span>{summary}</span></div>{open}
    </div>}
    <div className="record-tabs">
      <DirectionTabs direction={filters.direction} select={direction => change({ direction })}/>
      {kind === undefined && open}
    </div>
    {active && <div className="record-applied">
      {businessIdx && <span>{t('entryBusinessId')} · {businessIdx}</span>}
      {activity && <span>{t(activities[activity as keyof typeof activities])}</span>}
      {kind === undefined && (start || end) && <span>{summary}</span>}
      <button type="button" onClick={clear}>{t('recordsClear')}</button>
    </div>}
    {opened && <FilterSheet {...props} close={() => show(false)}/>}
  </>;
}

function FilterSheet({ filters, kind, entries, change, close }: FilterProps & { close: () => void }) {
  const { t, i18n } = useTranslation();
  const dialog = useRef<HTMLDialogElement>(null);
  const depth = useContext(PaymentDepth);
  useLayoutEffect(() => {
    const node = dialog.current!;
    node.showModal();
    depth?.(n => n + 1);
    return () => { node.close(); depth?.(n => n - 1); };
  }, [depth]);
  const [draft, edit] = useState({ ...filters, kind: kind ?? '' });
  const invalidDate = !!draft.start && !!draft.end && draft.end < draft.start;
  const invalidId = !!draft.businessIdx.trim() && !businessIdPattern.test(draft.businessIdx.trim());
  const dates = [...new Set(entries.map(entry => localDay(entry.createdAt)))].slice(0, 2);
  return <dialog ref={dialog} className="statement-sheet" aria-labelledby="statement-title" onCancel={close}
    onClick={event => { if (event.target === event.currentTarget) close(); }}>
    <form onSubmit={event => {
      event.preventDefault();
      if (invalidDate || invalidId) return;
      close();
      change({ ...draft, kind: kind === undefined ? AccountKind.usd : draft.kind,
        businessIdx: draft.businessIdx.trim(), direction: filters.direction });
    }}>
      <header><h2 id="statement-title">{t('statementFilters')}</h2>
        <button type="button" data-payment-back onClick={close}>{t('recordsCancel')}</button>
      </header>
      {kind !== undefined && <fieldset>
        <legend>{t('recordAccount')}</legend>
        <div className="statement-options">
          {Object.entries({ '': 'allAccounts', ...kindNames }).map(([value, name]) =>
            <button key={value} type="button" aria-pressed={draft.kind === value}
              onClick={() => edit({ ...draft, kind: value })}>{t(name)}</button>)}
        </div>
      </fieldset>}
      <fieldset>
        <legend>{t('statementDays')} <small>{t('recordsDates')}</small></legend>
        <div className="statement-options statement-days">
          {['', ...dates].map(day => <button key={day} type="button" aria-pressed={draft.start === day && draft.end === day}
            onClick={() => edit({ ...draft, start: day, end: day })}>
            {day ? new Date(day + 'T00:00:00').toLocaleDateString(i18n.resolvedLanguage, { month: 'short', day: 'numeric',
              ...(day.slice(0, 4) !== String(new Date().getFullYear()) && { year: 'numeric' }) }) : t('statementDates')}
          </button>)}
        </div>
        <p>{t('recordsScope')}</p>
      </fieldset>
      <details open={!!(filters.start || filters.end || filters.activity || filters.businessIdx)}>
        <summary>{t('statementAdvanced')}</summary>
        <div className="statement-range">
          <label>{t('recordsStart')}<input type="date" value={draft.start} onChange={e => edit({ ...draft, start: e.target.value })}/></label>
          <label>{t('recordsEnd')}<input type="date" value={draft.end} onChange={e => edit({ ...draft, end: e.target.value })}/></label>
        </div>
        <h3>{t('recordsFull')}</h3>
        <label>{t('entryBusinessId')}<input value={draft.businessIdx} placeholder={t('recordsExact')} autoComplete="off"
          onChange={e => edit({ ...draft, businessIdx: e.target.value })} /></label>
        <label>{t('recordsActivity')}<select value={draft.activity} onChange={e => edit({ ...draft, activity: e.target.value })}>
          {Object.entries(activities).map(([key, label]) => <option value={key} key={key}>{t(label)}</option>)}
        </select></label>
      </details>
      {invalidDate && <p role="alert">{t('recordsBadDate')}</p>}
      {invalidId && <p role="alert">{t('recordsBadId')}</p>}
      <footer>
        <button type="button" onClick={() => edit({ ...readFilters(new URLSearchParams()), kind: '' })}>{t('recordsReset')}</button>
        <button type="submit" disabled={invalidDate || invalidId}>{t('recordsApply')}</button>
      </footer>
    </form>
  </dialog>;
}
