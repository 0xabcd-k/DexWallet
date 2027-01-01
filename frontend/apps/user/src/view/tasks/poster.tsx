import { useEffect, useRef, useState, type ReactNode } from 'react';
import { Link, useLocation } from 'react-router';
import { formatTime, useTranslation } from '@dexwallet/i18n';
import type { ClaimPreviewData, TaskCheckData, TaskData } from '@dexwallet/api-contract/platform';
import { checkTask } from '../../api/tasks';
import { getInvitation } from '../../api/task-rewards';
import { Failure } from '../../auth/context';
import { LatestCompletion } from './results';
import { Avatar } from './avatar';
import { RewardLines, TaskCard, TaskStage } from './stage';
import { taskSource, useTaskVisit } from './visit';
import artwork from './task-flight.png';
import pointsIcon from './icons/points.svg';
import detailsIcon from './icons/details.svg';
import goIcon from './icons/go.svg';
import './poster.less';

function Inviter({ preview }: { preview: ClaimPreviewData }) {
  const { t } = useTranslation();
  const [avatar, setAvatar] = useState('');
  const { invitationIdx, inviterIdx, task } = preview;
  useEffect(() => {
    const controller = new AbortController();
    // The preview determines who is being helped. The invitation supplies only the optional portrait.
    void getInvitation(invitationIdx, controller.signal).then(inv => {
      if (!controller.signal.aborted && inv.idx === invitationIdx && inv.taskIdx === task.idx && inv.inviterIdx === inviterIdx) {
        setAvatar(inv.inviterAvatarUrl);
      }
    }, () => { /* Keep the initial if the portrait is unavailable. */ });
    return () => controller.abort();
  }, [invitationIdx, inviterIdx, task.idx]);
  const name = preview.inviterNickname || inviterIdx;
  return <p className="task-inviter">
    <Avatar name={name} url={avatar} /><span>{t('claimInviter', { name })}</span>
  </p>;
}

function PersonalRewards({ preview }: { preview: ClaimPreviewData }) {
  const { t, i18n } = useTranslation();
  if (preview.mode === 'help' && preview.participantStage === 'returning') return null;
  const points = (value: string) => BigInt(value).toLocaleString(i18n.resolvedLanguage);
  return <div className="task-prizes" role="group" aria-label={t('claimEstimate')}>
    {preview.rewardUsd !== '0.00' && <span><b>${preview.rewardUsd.replace(/\.00$/, '')}</b> {t('rewardCash')}</span>}
    {preview.taskPoints !== '0' && <span><b>{points(preview.taskPoints)}</b>
      <img src={pointsIcon} alt="" /><span className="points-unit"> {t('taskPoints')}</span>
    </span>}
    {preview.proDelta !== '0' && <span>Pro +{points(preview.proDelta)}</span>}
  </div>;
}

function TaskDates({ task }: { task: TaskData }) {
  const { t, i18n } = useTranslation();
  const format = (time: string) => formatTime(Date.parse(time), i18n.resolvedLanguage === 'zh-CN' ? 'zh-CN' : 'en');
  return <dl><dt>{t('taskStarts')}</dt><dd>{format(task.startsAt)}</dd>
    <dt>{t('taskEnds')}</dt><dd>{format(task.endsAt)}</dd></dl>;
}

function Requirements({ task, preview, onExecute }: { task: TaskData; preview: ClaimPreviewData | undefined; onExecute: () => void }) {
  const { t } = useTranslation();
  const modal = useRef<HTMLDialogElement>(null);
  const channel = task.kind === 'telegram_channel_follow';
  return <>
    <button className="task-go" aria-haspopup="dialog" onClick={() => modal.current?.showModal()}>
      {t('taskGo')}<img src={goIcon} alt="" />
    </button>
    <dialog ref={modal} className="task-requirements" aria-labelledby="task-title" aria-describedby="task-description"
      onClick={event => { if (event.target === event.currentTarget) modal.current?.close(); }}>
      <div>
        <div className="task-modal-heading">
          <span><img src={detailsIcon} alt="" /></span><strong>{t('taskRequirements')}</strong>
          <button aria-label={t('taskClose')} onClick={() => modal.current?.close()}>×</button>
        </div>
        <h2 id="task-title">{task.title}</h2>
        <p id="task-description">{task.description}</p>
        {channel && <ol className="task-steps">
          <li><strong>{t('taskFollowStep')}</strong><p>{t('taskIdentity')} · Telegram</p></li>
          <li><strong>{t('taskVerifyStep')}</strong><p>{t('taskFollowCondition')}</p></li>
        </ol>}
        <TaskDates task={task} />
        {preview && <div className="task-terms">
          {(preview.mode === 'self' || preview.participantStage === 'first') &&
            <RewardLines usd={preview.rewardUsd} points={preview.taskPoints} progress={preview.proDelta} />}
          {preview.mode === 'help' && <p>{t(preview.participantStage === 'first' ? 'taskFirstHelp' : 'taskOnlyHelp')}</p>}
        </div>}
        {channel && task.sample ? <>
          <p className="task-sample-note">{t('taskMockAction')}</p>
          <button className="task-primary" onClick={() => { modal.current?.close(); onExecute(); }}>{t('taskOpenTelegram')}</button>
        </> : <p role="status">{t('taskTargetMissing')}</p>}
      </div>
    </dialog>
  </>;
}

interface TaskFlowProps {
  task: TaskData;
  preview?: ClaimPreviewData;
  refresh: () => void;
  children?: ReactNode;
}

export function TaskFlow({ task, preview, refresh, children }: TaskFlowProps) {
  const { t, i18n } = useTranslation();
  const location = useLocation();
  const from = taskSource(location.state);
  const visit = useTaskVisit(preview);
  const [returned, setReturned] = useState(() => Boolean(from && location.state?.resume && visit.canResume));
  const [result, setResult] = useState<TaskCheckData>();
  const [error, setError] = useState<unknown>();
  const [checking, setChecking] = useState(false);
  const checkController = useRef<AbortController>();
  useEffect(() => () => checkController.current?.abort(), []);

  async function check() {
    if (checkController.current) return;
    const controller = new AbortController();
    checkController.current = controller;
    setChecking(true); setError(undefined); setResult(undefined);
    try {
      const next = await checkTask(task.idx, controller.signal);
      if (!controller.signal.aborted) setResult(next);
    } catch (failure) {
      if (!controller.signal.aborted) setError(failure);
    } finally {
      if (!controller.signal.aborted) setChecking(false);
      checkController.current = undefined;
    }
  }

  const current = result?.task ?? task;
  const inviter = preview?.mode === 'help' && <Inviter preview={preview} />;
  const onlyHelping = preview?.mode === 'help' && preview.participantStage === 'returning';
  const verified = result?.outcome === 'member' && current.claimAvailable && preview?.task.claimAvailable;
  const refreshAction = <button className="task-text" disabled={checking} onClick={refresh}>{t('taskRefresh')}</button>;

  if (current.eligibility !== 'eligible') {
    const bind = current.eligibility === 'telegram_required';
    const completed = current.eligibility === 'completed';
    return <TaskStage title={t(completed || bind ? 'taskRequirements' : 'taskUnavailable')}>
      <TaskCard task={current} status={t(completed ? 'taskDone' : bind ? 'taskNeedsTelegram' : 'taskChanged')}
        tone={completed ? 'muted' : 'danger'} />
      <div className="stage-card">
        {inviter}
        <h2 role="status">{t(`taskEligibility_${current.eligibility}`)}</h2>
        <TaskDates task={current} />
      </div>
      {completed && preview && <LatestCompletion taskIdx={current.idx} />}
      <div className="stage-actions">
        {bind && <Link className="task-primary" to="/settings" state={{ from: location.pathname + location.search, taskSource: from }}>{t('taskBindTelegram')}</Link>}
        <Link className="stage-secondary" to="/tasks">{t('taskAll')}</Link>
      </div>
      {refreshAction}
    </TaskStage>;
  }

  if (!returned) return <>
    <TaskStage>
      <div className="task-poster" aria-label={task.title}>
        <img className="task-art" src={artwork} alt="" />
        <strong className="task-brand">DexWallet</strong>
        <div className="task-message">
          {inviter}
          <h1>{t(onlyHelping ? 'taskHelpHeadline' : preview ? 'taskRewardHeadline' : 'taskHeadline')}</h1>
          {preview && <PersonalRewards preview={preview} />}
        </div>
        <Requirements task={task} preview={preview} onExecute={() => { if (from) visit.remember(); setReturned(true); }} />
      </div>
    </TaskStage>
    {refreshAction}
  </>;

  const member = result?.outcome === 'member';
  const status = checking ? 'taskCheckingTag' : error || result && !member ? 'taskRecheck' : member ? 'taskMember' : 'taskAwaiting';
  return <TaskStage title={t(checking ? 'taskVerification' : result ? 'taskCheckResult' : 'taskRequirements')}>
    <TaskCard task={current} status={t(status)} tone={member ? 'success' : error || result ? 'danger' : undefined} />
    {inviter}
    {checking ? <div className="stage-card stage-notice" role="status">
      <span className="stage-symbol" aria-hidden="true">↻</span>
      <h2>{t('taskChecking')}</h2><p>{t('taskReadOnlyNotice')}</p>
    </div> : verified ? children : <>
      <div className="stage-card" role="status">
        {error !== undefined ? <Failure error={error} /> : result ?
          <strong>{t(member ? 'taskChecked' : 'taskNotMember')}</strong> : <strong>{t('taskReturned')}</strong>}
        {current.sample && <p>{t('taskSampleNotice')}</p>}
        <p>{t(current.rewardsAvailable ? 'taskReadOnlyNotice' : 'taskPreviewNotice')}</p>
      </div>
      <section>
        <h2>{t('taskSteps')}</h2>
        <ol className="task-steps stage-card">
          <li>{t('taskFollowStep')}</li><li>{t('taskReturnStep')}</li><li>{t('taskVerifyStep')}</li>
        </ol>
      </section>
    </>}
    {result && <p className="stage-hint">{t('taskCheckedAt', { time: formatTime(Date.parse(result.checkedAt), i18n.resolvedLanguage === 'zh-CN' ? 'zh-CN' : 'en') })}</p>}
    {!verified && <div className="stage-actions">
      <button className="task-primary" disabled={checking} onClick={() => void check()}>{t('taskCheck')}</button>
      <button className="task-text" disabled={checking} onClick={() => { visit.forget(); setReturned(false); setError(undefined); setResult(undefined); }}>{t('taskReview')}</button>
    </div>}
    {refreshAction}
  </TaskStage>;
}
