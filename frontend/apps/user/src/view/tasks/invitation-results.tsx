import { useEffect, useState } from 'react';
import { Link, useLocation, useSearchParams } from 'react-router';
import { useTranslation } from '@dexwallet/i18n';
import type { InvitationEarningsData } from '@dexwallet/api-contract/platform';
import { getInvitationEarnings, type EarningsFilter } from '../../api/task-rewards';
import { safeReturn } from '../../app/navigation';
import { Failure, useAuth } from '../../auth/context';
import { Avatar } from './avatar';
import { TaskStage } from './stage';
import { useRewardSummary } from './use-reward-summary';
import { FriendList, InvitationTime, useInvitationOrigin } from './invitation-rows';
import { emptyFilter, filterIssue, InvitationFilters } from './invitation-filters';
import points from '../draws/icons/points.svg';
import smallPoints from './icons/invitation-points.svg';
import './invitation-results.less';

const home = '/invitations';
const friends = home + '?tab=friends';
const recentCount = 3;
function earningsQuery(filter: EarningsFilter, before = '') {
  const query = new URLSearchParams({ tab: 'earnings' });
  if (filter.reason !== 'all') query.set('reason', filter.reason);
  if (filter.friendIdx) query.set('friendIdx', filter.friendIdx);
  if (filter.from) query.set('from', filter.from);
  if (filter.to) query.set('to', filter.to);
  if (before) query.set('before', before);
  return query;
}

export default function InvitationResults() {
  const { session } = useAuth();
  return <main className="task-detail task-journey invitation-results">
    <Results key={session.generation} />
  </main>;
}

function Results() {
  const { t } = useTranslation();
  const location = useLocation();
  const [params, setParams] = useSearchParams();
  const [revision, setRevision] = useState(0);
  const summary = useRewardSummary(revision);
  const refresh = () => setRevision(n => n + 1);
  const tab = params.get('tab');
  const before = params.get('before') ?? '';
  const reason = params.get('reason');
  const filter: EarningsFilter = {
    friendIdx: params.get('friendIdx') ?? '', from: params.get('from') ?? '', to: params.get('to') ?? '',
    reason: reason === 'assistance' || reason === 'commission' ? reason : 'all',
  };
  const overview = !tab && !before && !params.has('reason') && !filter.friendIdx && !filter.from && !filter.to;
  const back = safeReturn(location.state, overview ? '/rewards' : home);
  const replace = (query: URLSearchParams) => setParams(query, { replace: true, state: location.state });
  if (tab === 'friends') {
    return <TaskStage title={t('invite_friends')} back={back}>
      <h2 className="invite-section">{t('inviteMyFriends')}</h2>
      <FriendList key={before} before={before} page={cursor => {
        const query = new URLSearchParams({ tab: 'friends' });
        if (cursor) query.set('before', cursor);
        replace(query);
      }} />
      <div className="stage-actions"><HomeLink /></div>
    </TaskStage>;
  }
  return <Earnings key={location.search + ':' + revision} overview={overview} back={back} filter={filter} before={before}
    summary={summary} refresh={refresh} show={(value, cursor) => replace(earningsQuery(value, cursor))} />;
}

function HomeLink() {
  const { t } = useTranslation();
  const { state } = useLocation();
  return <Link to={home} replace state={state?.invitationEntry} className="task-primary">{t('inviteHome')}</Link>;
}

function Totals({ summary, compact }: { summary: ReturnType<typeof useRewardSummary>; compact: boolean }) {
  const { t } = useTranslation();
  const origin = useInvitationOrigin();
  const { state } = useLocation();
  const { data, error } = summary;
  function metric(label: string, value: number | string, destination: string) {
    const changeType = compact && destination !== friends;
    return <div><dt><Link to={destination} replace={changeType} state={changeType ? state : origin}>{label}</Link></dt>
      <dd>{typeof value === 'string' && <img src={points} alt="" />}{value}</dd></div>;
  }
  const byType = (reason: EarningsFilter['reason']) => home + '?' + earningsQuery({ ...emptyFilter, reason });
  return <section className={compact ? 'invite-totals compact' : 'invite-totals'} aria-labelledby="invite-totals-title">
    <header>
      <h2 id="invite-totals-title">{t('inviteLifetime')}</h2>
      {!compact && !!data?.friendCount && <Link to={friends} state={origin}>{t('inviteSeeFriends')} ›</Link>}
    </header>
    {data && <dl className={Math.max(data.assistancePoints.length, data.commissionPoints.length) > 8 ? 'long-totals' : undefined}>
      {metric(t('inviteBoundFriends'), data.friendCount, friends)}
      {metric(t('inviteValidHelps'), data.assistanceCount, byType('assistance'))}
      {metric(t('inviteHelpPoints'), data.assistancePoints, byType('assistance'))}
      {metric(t('inviteCommissionPoints'), data.commissionPoints, byType('commission'))}
    </dl>}
    {error !== undefined && <Failure error={error} />}
    {!data && error === undefined && <p role="status">{t('common:loading')}</p>}
  </section>;
}

function Earnings({ overview, back, filter, before, summary, refresh, show }: {
  overview: boolean; back: string; filter: EarningsFilter; before: string;
  summary: ReturnType<typeof useRewardSummary>; refresh: () => void;
  show: (value: EarningsFilter, cursor?: string) => void;
}) {
  const { t } = useTranslation();
  const { session } = useAuth();
  const origin = useInvitationOrigin();
  const [editing, setEditing] = useState(false);
  const [data, setData] = useState<InvitationEarningsData>();
  const [error, setError] = useState<unknown>();
  const { friendIdx, reason, from, to } = filter;
  const combined = !!friendIdx || !!from || !!to;
  const filtered = combined || reason !== 'all';
  const issue = filterIssue(filter);
  useEffect(() => {
    if (issue) return;
    const c = new AbortController();
    void getInvitationEarnings({ friendIdx, reason, from, to }, before, c.signal, overview ? recentCount : undefined).then(
      result => { if (!c.signal.aborted) setData(result); },
      failure => { if (!c.signal.aborted) setError(failure); },
    );
    return () => c.abort();
  }, [overview, before, friendIdx, reason, from, to, issue]);

  if (editing) return <InvitationFilters initial={filter} cancel={() => setEditing(false)}
    apply={value => { setEditing(false); show(value); }} />;

  const reasonTitle = t(reason === 'all' ? 'inviteAll' : `inviteReason_${reason}`);
  const rows = overview || combined;
  const empty = data?.items.length === 0;
  return <TaskStage title={t(overview ? 'inviteResults' : 'invite_earnings')} back={back}>
    {overview ? <>
      <Totals summary={summary} compact={false} />
      <header className="invite-recent">
        <h2>{t('inviteRecent')}</h2>
        {!empty && <Link to={home + '?' + earningsQuery(emptyFilter)} state={origin}>{t('inviteViewAll')} ›</Link>}
      </header>
    </> : combined ? <section className="invite-applied">
      <header><h2>{t('inviteApplied')}</h2>
        <button className="task-text" onClick={() => setEditing(true)}>{t('inviteEdit')} ›</button>
      </header>
      <div><strong>{reasonTitle}</strong>{friendIdx && <span>{t('inviteFriend')}　<bdi>{friendIdx}</bdi></span>}</div>
      <div><span>{from || t('inviteAny')}　—　{to || t('inviteAny')}</span><span>UTC</span></div>
    </section> : <header className="invite-section">
      <h2>{reasonTitle}</h2><button className="task-text" onClick={() => setEditing(true)}>{t('inviteFilters')} ›</button>
    </header>}
    {issue && <p role="alert">{t(issue)}</p>}
    {error !== undefined && <Failure error={error} />}
    {!issue && !data && error === undefined && <p role="status">{t('common:loading')}</p>}
    {empty && <div className="invite-empty" role="status">
      <h2>{t(filtered ? 'inviteEmpty' : 'inviteNoEarnings')}</h2>
      <p>{t(filtered ? 'inviteTryOther' : 'inviteEarnHint')}</p>
    </div>}
    {data?.items.map(item => {
      const name = item.peerNickname || item.peerIdx;
      return <article key={item.grantIdx}>
        <Link className={rows ? 'invite-row' : 'invite-card'} to={`/reward-grants/${item.grantIdx}`}
          state={{ ...origin, owner: session.credential?.idx, earning: item }}>
          {rows && <Avatar name={name} url={undefined} />}
          <div>
            <h3><bdi>{name}</bdi></h3>
            <p>{t(`inviteReason_${item.reason}`)} · <span>{item.taskTitle}</span></p>
            <InvitationTime at={item.createdAt} compact={rows} />
          </div>
          <strong>{rows && <img src={smallPoints} alt="" />}+{item.points}{!rows && <span aria-hidden="true"> ✦</span>}</strong>
        </Link>
      </article>;
    })}
    {!overview && <>
      <nav className="invite-pages">
        {before && <button className="task-text" onClick={() => show(filter)}>{t('taskFirst')}</button>}
        {data?.nextCursor && <button className="task-text" onClick={() => show(filter, data.nextCursor)}>{t('taskNext')}</button>}
      </nav>
      <Totals summary={summary} compact />
    </>}
    <div className="stage-actions">
      <nav className="invite-tools">
        {overview && summary.data && !empty && <Link to="/tasks" state={origin}>
          {t(summary.data.firstCompleted ? 'inviteChooseTask' : 'claimFirstGuide')}
        </Link>}
        <button className="task-text" onClick={refresh}>{t('inviteRefresh')}</button>
      </nav>
      {overview && empty && <Link className="task-primary" to="/tasks" state={origin}>
        {t(summary.data?.firstCompleted !== false ? 'inviteTaskCenter' : 'claimFirstGuide')}
      </Link>}
      {!overview && (filtered
        ? <button className="task-primary" onClick={() => show(emptyFilter)}>{t('inviteClear')}</button>
        : <HomeLink />)}
    </div>
  </TaskStage>;
}
