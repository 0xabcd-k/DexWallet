import { useEffect, useRef, useState, type ReactNode } from 'react';
import { Link, useLocation } from 'react-router';
import { formatTime, useTranslation } from '@dexwallet/i18n';
import type { ClaimPreviewData, TaskCheckData, TaskData } from '@dexwallet/api-contract/platform';
import { checkTask } from '../../api/tasks';
import { getInvitation } from '../../api/task-rewards';
import { taskSource, useTaskVisit } from './visit';
import { Failure, useAuth } from '../../auth/context';
import artwork from './task-flight.svg';

function Avatar({ name, url }: { name: string; url: string | undefined }) {
  const [failed, setFailed] = useState(false);
  return <span className="task-avatar" aria-hidden="true">
    {url && /^https?:\/\//.test(url) && !failed
      ? <img src={url} alt="" referrerPolicy="no-referrer" onError={() => setFailed(true)} />
      : Array.from(name)[0]?.toUpperCase()}
  </span>;
}

function useInviterAvatar(preview?: ClaimPreviewData) {
  const [avatar, setAvatar] = useState('');
  useEffect(() => {
    if (preview?.mode !== 'help') return;
    const { invitationIdx, inviterIdx, task } = preview;
    const controller = new AbortController();
    // The preview determines who is being helped. The invitation supplies only the optional portrait.
    void getInvitation(invitationIdx, controller.signal).then(inv => {
      if (!controller.signal.aborted && inv.idx === invitationIdx && inv.taskIdx === task.idx && inv.inviterIdx === inviterIdx) {
        setAvatar(inv.inviterAvatarUrl);
      }
    }, () => { /* Keep the initial if the portrait is unavailable. */ });
    return () => controller.abort();
  }, [preview]);
  return avatar;
}

export function PersonalRewards({ preview }: { preview: ClaimPreviewData }) {
  const { t, i18n } = useTranslation();
  if (preview.mode === 'help' && preview.participantStage === 'returning') return null;
  const points = (value: string) => BigInt(value).toLocaleString(i18n.resolvedLanguage);
  return <div className="task-prizes" role="group" aria-label={t('claimEstimate')}>
    {preview.rewardUsd !== '0.00' && <span>${preview.rewardUsd.replace(/\.00$/, '')} {t('rewardCash')}</span>}
    {preview.taskPoints !== '0' && <span>★ {points(preview.taskPoints)} {t('taskPoints')}</span>}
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
    <button className="task-primary task-go" aria-haspopup="dialog" onClick={() => modal.current?.showModal()}>
      {t('taskGo')} <span aria-hidden="true">→</span>
    </button>
    <dialog ref={modal} className="task-requirements" aria-labelledby="task-title" aria-describedby="task-description">
      <div className="task-modal-heading"><strong>{t('taskRequirements')}</strong>
        <button aria-label={t('taskClose')} onClick={() => modal.current?.close()}>×</button>
      </div>
      <h2 id="task-title">{task.title}</h2>
      <p id="task-description">{task.description}</p>
      {channel && <ol>
        <li><strong>{t('taskFollowStep')}</strong><p>{t('taskIdentity')} · Telegram</p></li>
        <li><strong>{t('taskVerifyStep')}</strong><p>{t('taskFollowCondition')}</p></li>
      </ol>}
      <TaskDates task={task} />
      {preview?.mode === 'help' && <p className="task-help-notice">{t(preview.participantStage === 'first' ? 'taskFirstHelp' : 'taskOnlyHelp')}</p>}
      {channel && task.sample ? <>
        <p className="task-sample-note">{t('taskMockAction')}</p>
        <button className="task-primary" onClick={() => { modal.current?.close(); onExecute(); }}>{t('taskOpenTelegram')}</button>
      </> : <p role="status">{t('taskTargetMissing')}</p>}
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
  const { user } = useAuth();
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
  const name = user?.nickname || t('defaultNickname');
  const helping = preview?.mode === 'help';
  const inviterName = helping ? preview.inviterNickname || preview.inviterIdx : '';
  const avatar = useInviterAvatar(preview);
  const inviter = helping && <p className="task-inviter">
    <Avatar name={inviterName} url={avatar} /><span>{t('claimInviter', { name: inviterName })}</span>
  </p>;
  const verified = result?.outcome === 'member' && current.claimAvailable && preview?.task.claimAvailable;
  const active = current.eligibility === 'eligible';
  return <>
    {!returned && active ? <section className="task-poster" aria-label={task.title}>
      <header><Avatar name={name} url={user?.avatarUrl} /><div><strong>{name}</strong><small>idx {user?.idx}</small></div></header>
      <img className="task-art" src={artwork} alt="" />
      <div className="task-message">
        {inviter}
        <h1>{t(helping ? 'taskHelpHeadline' : 'taskHeadline')}</h1>
        {preview && <PersonalRewards preview={preview} />}
      </div>
      <Requirements task={task} preview={preview} onExecute={() => { if (from) visit.remember(); setReturned(true); }} />
      <small>{task.sample ? t('taskSample') : task.title}</small>
    </section> : <section className="task-summary">
      <h1>{current.title}</h1>
      <p>{current.description}</p>
      {inviter}
      {!active ? <>
        <p role="status">{t(`taskEligibility_${current.eligibility}`)}</p>
        <TaskDates task={current} />
        {current.eligibility === 'telegram_required' && <Link className="task-primary" to="/settings" state={{ from: location.pathname + location.search, taskSource: from }}>{t('taskBindTelegram')}</Link>}
        <Link to="/tasks">{t('taskAll')}</Link>
      </> : <>
        {current.sample && <p className="task-sample-note">{t('taskSampleNotice')}</p>}
        {error !== undefined && <Failure error={error} />}
        <div role="status">
          {result ? <><strong>{t(result.outcome === 'member' ? 'taskMember' : 'taskNotMember')}</strong>
            <p>{t('taskCheckedAt', { time: formatTime(Date.parse(result.checkedAt), i18n.resolvedLanguage === 'zh-CN' ? 'zh-CN' : 'en') })}</p>
          </> : !error && <strong>{t(checking ? 'taskChecking' : 'taskReturned')}</strong>}
        </div>
        {!verified && <>
          <p>{t(current.rewardsAvailable ? 'taskReadOnlyNotice' : 'taskPreviewNotice')}</p>
          <button className="task-primary" disabled={checking} onClick={() => void check()}>{t('taskCheck')}</button>
          <button className="task-text" disabled={checking} onClick={() => { visit.forget(); setReturned(false); setError(undefined); setResult(undefined); }}>{t('taskReview')}</button>
        </>}
        {verified && children}
      </>}
    </section>}
    <button className="task-text" disabled={checking} onClick={refresh}>{t('taskRefresh')}</button>
  </>;
}
