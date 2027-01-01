import { useEffect, useRef, useState } from 'react';
import { Link } from 'react-router';
import { useTranslation } from '@dexwallet/i18n';
import type { ClaimPreviewData, TaskCompletionData, TaskData } from '@dexwallet/api-contract/platform';
import { getClaimPreview, getCompletions } from '../../api/task-rewards';
import { Failure } from '../../auth/context';
import taskIcon from './icons/task.svg';
import rewardIcon from './icons/reward-task.svg';
import { TaskInvite } from './invite';
import { useTaskVisit } from './visit';

function RowReward({ preview, completion }: { preview: ClaimPreviewData; completion: TaskCompletionData | undefined }) {
  const { t, i18n } = useTranslation();
  const received = preview.task.eligibility === 'completed';
  const award = received ? completion?.grants.find(g => g.reason === 'first_task' || g.reason === 'own_task') : preview;
  if (!award) return null;
  const first = 'reason' in award ? award.reason === 'first_task' : award.participantStage === 'first';
  const points = 'points' in award ? award.points : award.taskPoints;
  const pro = 'wasPro' in award ? award.wasPro : award.pro;
  const formatPoints = (value: string) => BigInt(value).toLocaleString(i18n.resolvedLanguage);
  return <div className="row-reward" role="group" aria-label={t(received ? 'taskEarned' : 'claimEstimate')}>
    {first ? <><strong>${award.rewardUsd.replace(/\.00$/, '')}</strong><small>Pro +{formatPoints(award.proDelta)}</small></>
      : <><strong><img src={rewardIcon} alt="" width="14" height="14" />
          {formatPoints(points)}<span className="reward-unit"> {t('pointsUnit')}</span>
        </strong>{pro && <small>Pro ×2</small>}</>}
    {received && <small className="earned">{t('taskEarned')}</small>}
  </div>;
}

export function TaskRow({ task, from }: { task: TaskData; from: string }) {
  const { t } = useTranslation();
  const row = useRef<HTMLElement>(null);
  const [preview, setPreview] = useState<ClaimPreviewData>();
  const [completion, setCompletion] = useState<TaskCompletionData>();
  const [error, setError] = useState<unknown>();
  const [revision, setRevision] = useState(0);
  const visit = useTaskVisit(preview);

  useEffect(() => {
    if (!row.current || !task.rewardsAvailable || !['eligible', 'telegram_required', 'completed'].includes(task.eligibility)) return;
    const controller = new AbortController();
    const { signal } = controller;
    async function load() {
      try {
        const data = await getClaimPreview(task.idx, '', signal);
        if (signal.aborted) return;
        setPreview(data);
        if (data.task.eligibility === 'completed') {
          // A Telegram identity can have used its attempt without a reward for this product user.
          const history = await getCompletions(task.idx, '', signal, 1);
          if (!signal.aborted) setCompletion(history.items[0]);
        }
      } catch (failure) { if (!signal.aborted) setError(failure); }
    }
    // The list itself does not contain personal rewards. Only request previews for visible rows.
    const observer = new IntersectionObserver(entries => {
      if (signal.aborted || !entries.some(entry => entry.isIntersecting)) return;
      observer.disconnect();
      void load();
    });
    observer.observe(row.current);
    return () => { observer.disconnect(); controller.abort(); };
  }, [task, revision]);

  const current = preview?.task ?? task;
  const target = `/tasks/${current.idx}`;
  const eligible = current.eligibility === 'eligible';
  const completed = current.eligibility === 'completed';
  let status = `taskEligibility_${current.eligibility}`;
  if (visit.canResume) status = 'taskAwaitingCheck';
  else if (eligible) status = 'taskReady';
  else if (completed) status = 'taskFinished';
  else if (current.eligibility === 'telegram_required') status = 'taskNeedsTelegram';

  return <article className="task-row" ref={row}>
    <img src={taskIcon} alt="" width="24" height="24" />
    <div className="row-intro">
      <h3><Link to={target} state={{ from }}>{current.title}</Link></h3>
      <p>{current.description}</p>
      <p>{current.sample && <small>{t('taskSample')} · </small>}{t(status)}</p>
    </div>
    {preview && <RowReward preview={preview} completion={completion} />}
    <div className="row-actions">
      {eligible && <Link className="row-action" to={target} state={{ from, resume: visit.canResume }}>
        <span>{t(visit.canResume ? 'taskResume' : 'taskStart')}</span>
      </Link>}
      {current.eligibility === 'telegram_required' && <Link className="row-action" to="/settings" state={{ from: target, taskSource: from }}><span>{t('taskBind')}</span></Link>}
      {completed && <button className="row-action" disabled><span>{t('taskDone')}</span></button>}
      {preview?.canInvite && <TaskInvite idx={current.idx} title={current.title} compact />}
    </div>
    {error !== undefined && <div className="row-error"><Failure error={error} />
      <button onClick={() => { setError(undefined); setRevision(n => n + 1); }}>{t('common:retry')}</button>
    </div>}
  </article>;
}
