import { useState } from 'react';
import { useTranslation } from '@dexwallet/i18n';
import { validIdx, type EarningsFilter } from '../../api/task-rewards';
import { StagePanel, TaskStage } from './stage';
import { FriendList } from './invitation-rows';

export const emptyFilter: EarningsFilter = { friendIdx: '', reason: 'all', from: '', to: '' };
type Picker = 'friendIdx' | 'from' | 'to';

function validDay(day: string) {
  const date = new Date(day);
  return !day.startsWith('0000') && /^\d{4}-\d\d-\d\d$/.test(day) && Number.isFinite(date.getTime()) && date.toISOString().slice(0, 10) === day;
}

export function filterIssue({ friendIdx, from, to }: EarningsFilter) {
  if (friendIdx && !validIdx(friendIdx)) return 'inviteInvalidId';
  if ((from && !validDay(from)) || (to && !validDay(to))) return 'inviteInvalidDate';
  if (from && to && from > to) return 'inviteDateOrder';
}

export function InvitationFilters({ initial, cancel, apply }: {
  initial: EarningsFilter; cancel: () => void; apply: (filter: EarningsFilter) => void;
}) {
  const { t } = useTranslation();
  const [draft, setDraft] = useState(initial);
  const [picker, setPicker] = useState<Picker>();
  const title = t(picker === 'friendIdx' ? 'inviteSource' : picker === 'from' ? 'inviteFrom'
    : picker === 'to' ? 'inviteTo' : 'inviteFilters');
  const close = () => picker ? setPicker(undefined) : cancel();
  function select(value: string) {
    if (picker) setDraft({ ...draft, [picker]: value });
    setPicker(undefined);
  }
  const issue = filterIssue(draft);
  return <TaskStage title={title} back={close}>
    <StagePanel key={title} title={title} close={close} className="invite-filters">
      {picker === 'friendIdx' ? <FriendPicker initial={draft.friendIdx} select={select} /> :
        picker ? <DayPicker field={picker} draft={draft} select={select} /> : <>
          <h2>{t('inviteType')}</h2>
          <div className="invite-types">
            {(['all', 'assistance', 'commission'] as const).map(reason =>
              <button key={reason} aria-pressed={draft.reason === reason} onClick={() => setDraft({ ...draft, reason })}>
                {t(reason === 'all' ? 'inviteAllShort' : `inviteReason_${reason}`)}
              </button>)}
          </div>
          <h3>{t('inviteSource')}</h3>
          <button className="invite-field" onClick={() => setPicker('friendIdx')}>
            {draft.friendIdx || t('inviteEveryone')}
          </button>
          <h3>{t('inviteRange')}</h3>
          <div className="invite-field">
            {(['from', 'to'] as const).map(field => <button className="task-text" key={field}
              aria-label={t(field === 'from' ? 'inviteFrom' : 'inviteTo') + ' ' + (draft[field] || t('inviteAny'))}
              onClick={() => setPicker(field)}>{draft[field] || t('inviteAny')}</button>)}
          </div>
          {issue && <p role="alert">{t(issue)}</p>}
          <div className="stage-actions">
            <button className="task-text" onClick={() => setDraft(emptyFilter)}>{t('inviteReset')}</button>
            <button className="task-primary" disabled={!!issue} onClick={() => apply(draft)}>{t('inviteFilter')}</button>
          </div>
        </>}
    </StagePanel>
  </TaskStage>;
}

function FriendPicker({ initial, select }: { initial: string; select: (value: string) => void }) {
  const { t } = useTranslation();
  const [value, setValue] = useState(initial);
  const [before, setBefore] = useState('');
  return <>
    <label htmlFor="invite-idx">{t('inviteFriendIdx')}</label>
    <input id="invite-idx" autoComplete="off" inputMode="none" value={value} onChange={event => setValue(event.target.value.trim())} />
    {value && !validIdx(value) && <p role="alert">{t('inviteInvalidId')}</p>}
    <p>{t('invitePickFriend')}</p>
    <FriendList key={before} before={before} page={setBefore} pick={select} />
    <div className="invite-keypad">
      {[1,2,3,4,5,6,7,8,9].map(n => <button key={n} onClick={() => setValue(value + n)}>{n}</button>)}
      <button onClick={() => setValue('')}>{t('inviteStartOver')}</button>
      <button onClick={() => setValue(value + '0')}>0</button>
      <button onClick={() => setValue(value.slice(0, -1))} aria-label={t('inviteBackspace')}>⌫</button>
    </div>
    <div className="stage-actions">
      <button className="task-primary" disabled={!validIdx(value)} onClick={() => select(value)}>{t('inviteUseId')}</button>
    </div>
  </>;
}

function DayPicker({ field, draft, select }: {
  field: 'from' | 'to'; draft: EarningsFilter; select: (value: string) => void;
}) {
  const { t, i18n } = useTranslation();
  const [month, setMonth] = useState(() => {
    const seed = [draft[field], draft.from, draft.to].find(validDay);
    const start = seed ? new Date(seed) : new Date();
    start.setUTCDate(1);
    return start;
  });
  const shift = (offset: number) => {
    const date = new Date(month);
    date.setUTCMonth(date.getUTCMonth() + offset);
    return date;
  };
  const lastDay = shift(1);
  lastDay.setUTCDate(0);
  const prefix = month.toISOString().slice(0, 7);
  const weekdays = new Intl.DateTimeFormat(i18n.resolvedLanguage, {
    weekday: i18n.resolvedLanguage === 'zh-CN' ? 'narrow' : 'short', timeZone: 'UTC',
  });
  const weekdayNames = Array.from({ length: 7 }, (_, index) => {
    const date = new Date(month);
    date.setUTCDate(1 - month.getUTCDay() + index);
    return weekdays.format(date);
  });
  const title = new Intl.DateTimeFormat(i18n.resolvedLanguage, { year: 'numeric', month: 'long', timeZone: 'UTC' });
  return <>
    <div className="invite-calendar">
      <header>
        <button className="task-text" aria-label={t('invitePrevMonth')} disabled={prefix === '0001-01'} onClick={() => setMonth(shift(-1))}>‹</button>
        <h2 aria-live="polite">{title.format(month)}</h2>
        <button className="task-text" aria-label={t('inviteNextMonth')} disabled={prefix === '9999-12'} onClick={() => setMonth(shift(1))}>›</button>
      </header>
      <div>
        {weekdayNames.map(day => <span key={day}>{day}</span>)}
        {Array.from({ length: lastDay.getUTCDate() }, (_, index) => {
          const iso = prefix + '-' + String(index + 1).padStart(2, '0');
          return <button className="task-text" key={iso} aria-pressed={draft[field] === iso} aria-label={iso}
            style={index === 0 ? { gridColumn: month.getUTCDay() + 1 } : undefined} onClick={() => select(iso)}>{index + 1}</button>;
        })}
      </div>
    </div>
    <p>{t('inviteUtcHint')}</p>
    <button className="stage-secondary" onClick={() => select('')}>{t(field === 'from' ? 'inviteNoFrom' : 'inviteNoTo')}</button>
  </>;
}
