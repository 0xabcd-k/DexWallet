import { useEffect, useState } from 'react';
import { Link, useLocation, useSearchParams } from 'react-router';
import { formatTime, useTranslation } from '@dexwallet/i18n';
import type { InvitationEarningsData, ReferralFriendsData } from '@dexwallet/api-contract/platform';
import { getInvitationEarnings, getReferralFriends, type EarningsFilter } from '../../api/task-rewards';
import { safeReturn } from '../../app/navigation';
import { Failure, useAuth } from '../../auth/context';
import { TaskScreen } from './screen';
import { useRewardSummary } from './use-reward-summary';
import './invitation-results.less';

const empty: EarningsFilter = { friendIdx: '', reason: 'all', from: '', to: '' };
const reasons = ['all', 'assistance', 'commission'] as const;
type Tab = 'friends' | 'earnings';

export default function InvitationResults() {
  const { session } = useAuth();
  const location = useLocation();
  return <TaskScreen from={safeReturn(location.state, '/rewards')}>
    <Results key={session.generation} />
  </TaskScreen>;
}

function Results() {
  const { t } = useTranslation();
  const location = useLocation();
  const [params, setParams] = useSearchParams();
  const [revision, setRevision] = useState(0);
  const { data, error } = useRewardSummary(revision);
  const tab = params.get('tab') === 'friends' ? 'friends' : 'earnings';
  const filter: EarningsFilter = {
    friendIdx: params.get('friendIdx') ?? '', from: params.get('from') ?? '', to: params.get('to') ?? '',
    reason: reasons.find(reason => reason === params.get('reason')) ?? 'all',
  };
  function show(next: Tab, applied = filter, before = '') {
    const query = new URLSearchParams();
    if (next === 'friends') query.set('tab', next);
    if (applied.friendIdx) query.set('friendIdx', applied.friendIdx);
    if (applied.reason !== 'all') query.set('reason', applied.reason);
    if (applied.from) query.set('from', applied.from);
    if (applied.to) query.set('to', applied.to);
    if (before) query.set('before', before);
    setParams(query, { replace: true, state: location.state });
  }
  return <section className="invitation-results">
    <h1>{t('inviteResults')}</h1>
    <section className="invitation-summary" aria-labelledby="invitation-summary-title">
      <header><h2 id="invitation-summary-title">{t('inviteLifetime')}</h2>
        <button onClick={() => setRevision(n => n + 1)}>{t('inviteRefresh')}</button>
      </header>
      {data && <dl className={Math.max(data.assistancePoints.length, data.commissionPoints.length) > 8 ? 'long-totals' : undefined}>
        <div><dt><button onClick={() => show('friends')}>{t('inviteBoundFriends')}</button></dt><dd>{data.friendCount}</dd></div>
        <div><dt><button onClick={() => show('earnings', { ...empty, reason: 'assistance' })}>{t('inviteValidHelps')}</button></dt><dd>{data.assistanceCount}</dd></div>
        <div><dt><button onClick={() => show('earnings', { ...empty, reason: 'assistance' })}>{t('inviteHelpPoints')}</button></dt><dd><span aria-hidden="true">☆</span>{data.assistancePoints}</dd></div>
        <div><dt><button onClick={() => show('earnings', { ...empty, reason: 'commission' })}>{t('inviteCommissionPoints')}</button></dt><dd><span aria-hidden="true">☆</span>{data.commissionPoints}</dd></div>
      </dl>}
      {error !== undefined && <Failure error={error} />}
      {!data && error === undefined && <p role="status">{t('common:loading')}</p>}
    </section>
    <p>{t('inviteBoundary')}</p>
    {data && <Link className="task-primary" to="/tasks" state={{ from: '/invitations' }}>
      {t(data.firstCompleted ? 'inviteChooseTask' : 'claimFirstGuide')}
    </Link>}
    <div role="tablist" aria-label={t('inviteResults')}>
      {(['earnings', 'friends'] as const).map(value => <button type="button" key={value} role="tab"
        aria-selected={tab === value} onClick={() => show(value)}>{t(`invite_${value}`)}</button>)}
    </div>
    <Activity key={`${location.search}:${revision}`} tab={tab} before={params.get('before') ?? ''}
      filter={filter} show={show} />
    <nav className="invitation-links"><Link to="/rewards">{t('claimRewardOverview')}</Link>
      <Link to="/task-completions">{t('claimHistory')}</Link></nav>
  </section>;
}

interface ActivityProps {
  tab: Tab;
  before: string;
  filter: EarningsFilter;
  show: (tab: Tab, filter?: EarningsFilter, before?: string) => void;
}

function Activity({ tab, before, filter, show }: ActivityProps) {
  const { t, i18n } = useTranslation();
  const { session } = useAuth();
  const location = useLocation();
  const [earnings, setEarnings] = useState<InvitationEarningsData>();
  const [friends, setFriends] = useState<ReferralFriendsData>();
  const [error, setError] = useState<unknown>();
  const { friendIdx, reason, from, to } = filter;
  const filtered = !!friendIdx || reason !== 'all' || !!from || !!to;
  const invalid = tab === 'earnings' && !!from && !!to && from > to;
  const when = (value: string) => formatTime(Date.parse(value), i18n.resolvedLanguage === 'zh-CN' ? 'zh-CN' : 'en');

  useEffect(() => {
    if (invalid) return;
    const controller = new AbortController();
    const { signal } = controller;
    const work = tab === 'friends'
      ? getReferralFriends(before, signal).then(data => { if (!signal.aborted) setFriends(data); })
      : getInvitationEarnings({ friendIdx, reason, from, to }, before, signal).then(data => { if (!signal.aborted) setEarnings(data); });
    void work.catch(failure => { if (!signal.aborted) setError(failure); });
    return () => controller.abort();
  }, [tab, before, friendIdx, reason, from, to, invalid]);

  const next = friends?.nextCursor || earnings?.nextCursor;
  return <>
    {tab === 'earnings' && <Filters initial={filter} filtered={filtered} apply={value => show('earnings', value)} />}
    {friends?.items.map(f => <article key={f.userIdx}>
      <h2>{f.nickname || f.userIdx}</h2><p>idx {f.userIdx}</p><p>{t('inviteBoundAt')} · {when(f.boundAt)}</p>
      <button onClick={() => show('earnings', { ...empty, friendIdx: f.userIdx })}>{t('inviteViewIncome')}</button>
    </article>)}
    {earnings?.items.map(e => <article key={e.grantIdx}>
      <header><h2>{e.taskTitle}</h2><strong>+{e.points} ★</strong></header>
      <p>{t(`claimReason_${e.reason}`)}</p>
      <p>{e.peerNickname} · {e.peerIdx}</p>
      <time dateTime={e.createdAt}>{when(e.createdAt)}</time>
      <Link to={`/reward-grants/${e.grantIdx}`} state={{
        from: location.pathname + location.search, owner: session.credential?.idx,
        peerIdx: e.peerIdx, peerNickname: e.peerNickname, grantIdx: e.grantIdx,
      }}>{t('claimResult')}</Link>
    </article>)}
    {(friends?.items.length === 0 || earnings?.items.length === 0) &&
      <p role="status">{t(tab === 'friends' ? 'inviteNoFriends' : filtered ? 'inviteEmpty' : 'inviteNoEarnings')}</p>}
    {!invalid && !friends && !earnings && error === undefined && <p role="status">{t('common:loading')}</p>}
    {error !== undefined && <Failure error={error} />}
    {next && <button onClick={() => show(tab, filter, next)}>{t('taskNext')}</button>}
    {before && <button onClick={() => show(tab)}>{t('taskFirst')}</button>}
  </>;
}

function Filters({ initial, filtered, apply }: { initial: EarningsFilter; filtered: boolean; apply: (filter: EarningsFilter) => void }) {
  const { t } = useTranslation();
  const [draft, setDraft] = useState(initial);
  const invalid = !!draft.from && !!draft.to && draft.from > draft.to;
  return <details open={filtered}>
    <summary>{t('inviteFilters')}{filtered && <span> · {t('inviteApplied')}</span>}</summary>
    <form onSubmit={e => { e.preventDefault(); if (!invalid) apply({ ...draft, friendIdx: draft.friendIdx.trim() }); }}>
      <label>{t('inviteFriendIdx')}<input inputMode="numeric" value={draft.friendIdx} onChange={e => setDraft({ ...draft, friendIdx: e.target.value })} /></label>
      <label>{t('inviteType')}<select value={draft.reason} onChange={e => {
        const reason = reasons.find(value => value === e.target.value);
        if (reason) setDraft({ ...draft, reason });
      }}>{reasons.map(r => <option key={r} value={r}>{t(r === 'all' ? 'inviteAll' : `claimReason_${r}`)}</option>)}</select></label>
      <label>{t('inviteFrom')}<input type="date" value={draft.from} onChange={e => setDraft({ ...draft, from: e.target.value })} /></label>
      <label>{t('inviteTo')}<input type="date" value={draft.to} onChange={e => setDraft({ ...draft, to: e.target.value })} /></label>
      {invalid && <p role="alert">{t('inviteDateOrder')}</p>}
      <footer><button type="button" onClick={() => { setDraft(empty); apply(empty); }}>{t('inviteClear')}</button>
        <button type="submit" className="task-primary" disabled={invalid}>{t('inviteFilter')}</button></footer>
    </form>
  </details>;
}
