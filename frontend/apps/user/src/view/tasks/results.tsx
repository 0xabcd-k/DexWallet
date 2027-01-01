import { useEffect, useState, type ReactNode } from 'react';
import { Link, Navigate, useLocation, useParams, useSearchParams } from 'react-router';
import { Button } from 'antd-mobile';
import { formatTime, useTranslation } from '@dexwallet/i18n';
import type { InvitationEarningData, RewardGrantData, TaskCompletionData, TaskCompletionListData, TaskInvitationData } from '@dexwallet/api-contract/platform';
import { getCompletion, getCompletions, getInvitation, getRewardGrant, validInvitationEarning } from '../../api/task-rewards';
import { Failure, useAuth } from '../../auth/context';
import { isRecord } from '@dexwallet/api-client';
import { safeReturn } from '../../app/navigation';
import { RewardLines, TaskStage, useTaskOrigin } from './stage';
import { TaskScreen } from './screen';
import { InvitationTime } from './invitation-rows';

export function GrantResult({ data }: { data: RewardGrantData }) {
  const { t } = useTranslation();
  return <article className="task-card"><h3>{t(`claimReason_${data.reason}`)}</h3>
    <dl><dt>{t('rewardCash')}</dt><dd>${data.rewardUsd}</dd><dt>{t('taskPoints')}</dt><dd>{data.points}</dd>
      <dt>{t('claimProDelta')}</dt><dd>{data.proDelta}</dd><dt>{t('claimProAfter')}</dt><dd>{data.proAfter}</dd></dl>
    {data.unlockedPro && <p>{t('claimProUnlocked')}</p>}
    <Link to={data.reason === 'first_task' ? '/records?kind=reward_usd' : '/records?kind=task_points'}>{t('records')}</Link>
  </article>;
}
function CompletionSummary({ data, compact }: { data: TaskCompletionData; compact?: boolean }) {
  const { t, i18n } = useTranslation();
  return <div className={compact ? 'stage-card' : 'stage-card stage-notice'}>
    {!compact && <span className="stage-symbol" aria-hidden="true">✓</span>}
    <h2>{t('claimCompleted')}</h2>
    <p>{data.taskTitle} · {formatTime(Date.parse(data.completedAt), i18n.resolvedLanguage === 'zh-CN' ? 'zh-CN' : 'en')}</p>
    {compact && data.grants.map(grant => <RewardLines key={grant.idx} usd={grant.rewardUsd} points={grant.points} progress={grant.proDelta} />)}
    {!data.grants.length && <p>{t(data.mode === 'help' ? 'claimNoReward' : 'claimNoGrant')}</p>}
  </div>;
}

export function CompletionResult({ data, invite, back }: {
  data: TaskCompletionData; invite?: ReactNode; back?: string;
}) {
  const { t } = useTranslation();
  const origin = useTaskOrigin();
  return <TaskStage title={t('taskResult')} back={back}>
    <CompletionSummary data={data} />
    {data.grants.map(grant => <article key={grant.idx} className="stage-card task-grant">
      <h3>{t(`claimReason_${grant.reason}`)}</h3>
      <RewardLines usd={grant.rewardUsd} points={grant.points} progress={grant.proDelta} />
      {grant.unlockedPro && <p>{t('claimProUnlocked')}</p>}
      <Link to={`/reward-grants/${grant.idx}`} state={origin}>{t('records')} ›</Link>
    </article>)}
    {!back && <div className="stage-card result-links">
      <Link to={`/task-completions/${data.idx}`} state={origin}>{t('claimResult')}</Link>
      {invite}
    </div>}
    <div className="stage-actions"><Link className="task-primary" to="/rewards">{t('claimBackRewards')}</Link></div>
  </TaskStage>;
}

function useCompletions(taskIdx: string, before: string, limit?: number) {
  const { session } = useAuth();
  const [revision, setRevision] = useState(0);
  const [state, setState] = useState<{ data?: TaskCompletionListData; error?: unknown }>({});
  useEffect(() => {
    const controller = new AbortController(); setState({});
    void getCompletions(taskIdx, before, controller.signal, limit).then(
      data => { if (!controller.signal.aborted) setState({ data }); },
      error => { if (!controller.signal.aborted) setState({ error }); },
    );
    return () => controller.abort();
  }, [taskIdx, before, limit, revision, session.generation]);

  return { ...state, retry: () => setRevision(n => n + 1) };
}

export function LatestCompletion({ taskIdx }: { taskIdx: string }) {
  const { t } = useTranslation();
  const { data, error, retry } = useCompletions(taskIdx, '', 1);
  if (error !== undefined) return <><Failure error={error} />
    <button className="stage-secondary" onClick={retry}>{t('common:retry')}</button></>;
  if (!data) return <p role="status">{t('common:loading')}</p>;
  // An external identity can be spent even when this product account has no receipt.
  const receipt = data.items[0];
  if (!receipt) return <p className="stage-hint">{t('claimNoHistory')}</p>;
  return <HistoryItem data={receipt} />;
}

function HistoryItem({ data }: { data: TaskCompletionData }) {
  const { t } = useTranslation();
  const origin = useTaskOrigin();
  return <article className="history-item">
    <CompletionSummary data={data} compact />
    <Link to={`/task-completions/${data.idx}`} state={origin}>{t('claimResult')} ›</Link>
  </article>;
}

export function CompletionHistory() {
  const location = useLocation();
  const [params, setParams] = useSearchParams();
  const { t } = useTranslation();
  const taskIdx = params.get('taskIdx') ?? '';
  const before = params.get('before') ?? '';
  const state = useCompletions(taskIdx, before);

  function page(cursor: string) {
    const next = new URLSearchParams(params);
    if (cursor) next.set('before', cursor);
    else next.delete('before');
    setParams(next, { replace: true, state: location.state });
  }

  return <main className="task-detail task-journey">
    <TaskStage title={t('claimHistory')} back={safeReturn(location.state, '/rewards')}>
      {state.data?.items.map(data => <HistoryItem key={data.idx} data={data} />)}
      {state.data?.items.length === 0 && <p>{t('claimNoHistory')}</p>}
      {state.error !== undefined && <><Failure error={state.error} />
        <button className="stage-secondary" onClick={state.retry}>{t('common:retry')}</button></>}
      {!state.data && state.error === undefined && <p role="status">{t('common:loading')}</p>}
      {state.data?.nextCursor && <button className="stage-secondary" onClick={() => page(state.data!.nextCursor)}>{t('taskNext')}</button>}
      {before && <button className="task-text" onClick={() => page('')}>{t('taskFirst')}</button>}
      <Link to="/tasks">{t('taskAll')}</Link>
    </TaskStage>
  </main>;
}

export function CompletionDetail() {
  const { session } = useAuth();
  const { idx = '' } = useParams();
  return <main className="task-detail task-journey"><StoredResult key={`${session.generation}:${idx}`} idx={idx} grant={false} /></main>;
}

export function RewardGrantDetail() {
  const { session } = useAuth();
  const { idx = '' } = useParams();
  const { state } = useLocation();
  const { t } = useTranslation();
  const origin = safeReturn(state, '');
  const item = isRecord(state) && state.owner === session.credential?.idx && origin.split('?')[0] === '/invitations'
    ? state.earning : undefined;
  const key = `${session.generation}:${idx}`;
  if (validInvitationEarning(item) && item.grantIdx === idx) {
    return <main className="task-detail task-journey invitation-results">
      <TaskStage title={t('inviteDetail')} back={origin}>
        <StoredResult key={key} idx={idx} grant peer={item} />
        <div className="stage-actions">
          <Link to="/records?kind=task_points" state={{ from: `/reward-grants/${idx}`, taskParent: state }}>{t('records')}</Link>
          <Link className="task-primary" to={origin} state={state.taskParent} replace>
            {t(origin === '/invitations' ? 'inviteHome' : 'inviteBackToEarnings')}
          </Link>
        </div>
      </TaskStage>
    </main>;
  }
  if (origin.split('?')[0] === '/records') return <main className="task-detail task-journey invitation-results">
    <TaskStage title={t('statementGrant')} back={origin}>
      <StoredResult key={key} idx={idx} grant statement />
    </TaskStage>
  </main>;
  const from = /^\/(records|balance|wallet|task-completions|tasks)(\/|\?|$)/.test(origin) ? origin : '/invitations';
  return <TaskScreen from={from} backState={state?.taskParent}>
    <div className="task-summary"><StoredResult key={key} idx={idx} grant /></div>
  </TaskScreen>;
}

function StoredResult({ idx, grant, peer, statement }: { idx: string; grant: boolean; peer?: InvitationEarningData; statement?: boolean }) {
  const location = useLocation();
  const { t, i18n } = useTranslation(); const [data, setData] = useState<TaskCompletionData>(); const [award, setAward] = useState<RewardGrantData>();
  const [error, setError] = useState<unknown>(); const [revision, setRevision] = useState(0);
  useEffect(() => {
    const controller = new AbortController(); setError(undefined);
    const work = grant ? getRewardGrant(idx, controller.signal).then(d => { if (!controller.signal.aborted) setAward(d); }) : getCompletion(idx, controller.signal).then(d => { if (!controller.signal.aborted) setData(d); });
    void work.catch(e => { if (!controller.signal.aborted) setError(e); });
    return () => controller.abort();
  }, [idx, grant, revision]);
  if (!grant) {
    const back = safeReturn(location.state, '/task-completions');
    if (data) return <CompletionResult data={data} back={back} />;
    return <TaskStage title={t('taskResult')} back={back}>
      {error !== undefined ? <><Failure error={error} />
        <button className="stage-secondary" onClick={() => setRevision(n => n + 1)}>{t('common:retry')}</button></>
        : <p role="status">{t('common:loading')}</p>}
    </TaskStage>;
  }
  if (statement) {
    if (error !== undefined) return <><Failure error={error} />
      <button className="stage-secondary" onClick={() => setRevision(n => n + 1)}>{t('common:retry')}</button></>;
    if (!award) return <p role="status">{t('common:loading')}</p>;
    return <>
      <div className="invite-credit">
        <h2>{t(`claimReason_${award.reason}`)}</h2>
        {award.points !== '0' && <strong>+{award.points} <span aria-hidden="true">✦</span></strong>}
        {award.rewardUsd !== '0.00' && <strong>+{award.rewardUsd} USD</strong>}
        <p className="statement-posted">{t('statementPosted')}</p>
      </div>
      <dl className="invite-details">
        <dt>{t('inviteTask')}</dt><dd><bdi>{award.taskTitle}</bdi></dd>
        <dt>{t('statementRewardAccount')}</dt><dd>{[award.points !== '0' && t('taskPoints'), award.rewardUsd !== '0.00' && t('rewardCash')].filter(Boolean).join(' · ')}</dd>
        <dt>{t('inviteCredited')}</dt><dd><time dateTime={award.createdAt}>
          {formatTime(Date.parse(award.createdAt), i18n.resolvedLanguage === 'zh-CN' ? 'zh-CN' : 'en')}
        </time></dd>
        <dt>{t('entryBusinessId')}</dt><dd>{award.idx}</dd>
        <dt>{t('claimProDelta')}</dt><dd>{award.proDelta}</dd>
        <dt>{t('claimProAfter')}</dt><dd>{award.proAfter}</dd>
      </dl>
      <div className="stage-actions">
        {award.unlockedPro && <p>{t('claimProUnlocked')}</p>}
        <Link className="stage-secondary" to="/tasks">{t('taskAll')}</Link>
      </div>
    </>;
  }
  if (peer) {
    const mismatch = award && (award.points !== peer.points || award.reason !== peer.reason ||
      award.taskTitle !== peer.taskTitle || award.createdAt !== peer.createdAt);
    if (mismatch || error !== undefined) return <>
      {mismatch ? <p role="alert">{t('inviteMismatch')}</p> : <Failure error={error} />}
      <button className="stage-secondary" onClick={() => { setAward(undefined); setRevision(n => n + 1); }}>{t('common:retry')}</button>
    </>;
    if (!award) return <p role="status">{t('common:loading')}</p>;
    return <>
      <div className="invite-credit">
        <h2>{t(`inviteReason_${award.reason}`)}</h2>
        <strong>+{award.points} <span aria-hidden="true">✦</span></strong>
      </div>
      <dl className="invite-details">
        <dt>{t('inviteSource')}</dt><dd><bdi>{peer.peerNickname || t('defaultNickname')}</bdi></dd>
        <dt>{t('inviteFriendIdx')}</dt><dd>{peer.peerIdx}</dd>
        <dt>{t('inviteTask')}</dt><dd>{award.taskTitle}</dd>
        <dt>{t('inviteCredited')}</dt><dd><InvitationTime at={award.createdAt} /></dd>
      </dl>
    </>;
  }
  return <section className="grant-detail">
    {award && <>
      <h1>{award.taskTitle}</h1>
      <p>{t('inviteCredited')} · {formatTime(Date.parse(award.createdAt), i18n.resolvedLanguage === 'zh-CN' ? 'zh-CN' : 'en')}</p>
      <GrantResult data={award} />
    </>}
    <Link to="/tasks">{t('taskAll')}</Link>
    {error !== undefined && <><Failure error={error} /><Button onClick={() => setRevision(n => n + 1)}>{t('common:retry')}</Button></>}
    {!award && error === undefined && <p role="status">{t('common:loading')}</p>}</section>;
}
export function InvitationLanding() {
  const { idx = '' } = useParams(); const auth = useAuth(); const { t } = useTranslation();
  const [data, setData] = useState<TaskInvitationData>(); const [error, setError] = useState<unknown>();
  useEffect(() => { const controller = new AbortController(); setData(undefined); setError(undefined);
    void getInvitation(idx, controller.signal).then(d => { if (!controller.signal.aborted) setData(d); }, e => { if (!controller.signal.aborted) setError(e); });
    return () => controller.abort();
  }, [idx, auth.session.generation]);
  // Build an internal destination from validated idx values, never redirect to an API-supplied URL.
  if (data && data.idx === idx && /^0\d{16,19}$/.test(data.taskIdx) && /^0\d{16,19}$/.test(data.idx)) return <Navigate to={`/tasks/${data.taskIdx}?invitationIdx=${data.idx}`} replace />;
  return <main className="task-detail task-journey">
    <TaskStage title={t('taskRequirements')}>
      {error !== undefined || data ? <div className="stage-card stage-notice">
        <span className="stage-symbol danger" aria-hidden="true">!</span>
        <h2>{t('taskInvalidInvitation')}</h2>
        {error !== undefined && <Failure error={error} />}
      </div> : <p role="status">{t('common:loading')}</p>}
      <Link to="/tasks" className="stage-secondary">{t('taskAll')}</Link>
    </TaskStage>
  </main>;
}
