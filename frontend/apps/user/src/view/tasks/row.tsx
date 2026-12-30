import { useEffect, useRef, useState } from 'react';
import { Link } from 'react-router';
import { useTranslation } from '@dexwallet/i18n';
import type { ClaimPreviewData, TaskCompletionData, TaskData } from '@dexwallet/api-contract/platform';
import { getClaimPreview, getCompletions } from '../../api/task-rewards';
import { Failure } from '../../auth/context';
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
      : <><strong>★ {formatPoints(points)}</strong>{pro && <small>Pro ×2</small>}</>}
    {received && <small>{t('taskEarned')}</small>}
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
  return <article className="task-row" ref={row}>
    <div className="row-intro">
      <svg className="task-channel-icon" viewBox="0 0 32 32" aria-hidden="true">
        <circle cx="16" cy="16" r="16" fill="#1c513e" />
        <path d="m5 15 22-9-5 21-8-7-3 3 1-5z" fill="#81ebbf" />
        <path d="m12 18 15-12-13 14-3 3z" fill="#27956e" />
      </svg>
      <h3><Link to={target} state={{ from }}>{current.title}</Link></h3>
      <p>{current.description}</p>
      {current.sample && <small>{t('taskSample')}</small>}
      {!eligible && <p>{t(`taskEligibility_${current.eligibility}`)}</p>}
      {visit.canResume && <p>{t('taskAwaitingCheck')}</p>}
    </div>
    {preview && <RowReward preview={preview} completion={completion} />}
    <div className="row-actions">
      {eligible && <Link className="row-action" to={target} state={{ from, resume: visit.canResume }}>
        {t(visit.canResume ? 'taskResume' : 'taskStart')}
      </Link>}
      {current.eligibility === 'telegram_required' && <Link className="row-action" to="/settings" state={{ from: target, taskSource: from }}>{t('taskBind')}</Link>}
      {completed && <button className="row-action" disabled>{t('taskDone')}</button>}
      {preview?.canInvite && <TaskInvite idx={current.idx} title={current.title} compact />}
    </div>
    {error !== undefined && <div className="row-error"><Failure error={error} />
      <button onClick={() => { setError(undefined); setRevision(n => n + 1); }}>{t('common:retry')}</button>
    </div>}
  </article>;
}
