import { useEffect, useState } from 'react';
import { Link, useParams, useSearchParams } from 'react-router';
import { Button } from 'antd-mobile';
import { useTranslation } from '@dexwallet/i18n';
import type { TaskData, TaskListData } from '@dexwallet/api-contract/platform';
import { getTasks, getTask } from '../../api/tasks';
import { Failure, useAuth } from '../../auth/context';
import { readClaim } from './pending';
import type { ClaimSubmission } from '../../api/task-rewards';
import { TaskStage } from './stage';
import { TaskRow } from './row';
import { TaskFlow } from './poster';
import './style.less';
import { ClaimPanel } from './claim';

const REWARD_PAGE_TASKS = 3;

export default function Tasks({ embedded = false }: { embedded?: boolean }) {
  const { session } = useAuth();
  const [params, setParams] = useSearchParams();
  const before = embedded ? '' : params.get('before') ?? '';
  if (!session.credential) return null;
  return <TaskList key={`${session.generation}:${before}`} embedded={embedded} before={before}
    page={cursor => setParams(cursor ? { before: cursor } : {}, { replace: true })} />;
}

function TaskList({ embedded, before, page }: { embedded: boolean; before: string; page: (cursor: string) => void }) {
  const { t } = useTranslation();
  const [revision, setRevision] = useState(0);
  const [state, setState] = useState<{ data?: TaskListData; error?: unknown }>({});
  useEffect(() => {
    const controller = new AbortController(); setState({});
    void getTasks(before, controller.signal, embedded ? REWARD_PAGE_TASKS : undefined).then(
      data => { if (!controller.signal.aborted) setState({ data }); },
      error => { if (!controller.signal.aborted) setState({ error }); });
    return () => controller.abort();
  }, [before, embedded, revision]);
  const from = embedded ? '/rewards' : before ? `/tasks?before=${before}` : '/tasks';
  return <section className="task-list" aria-label={t('tasks')}>
    {embedded ? <header><h2>{t('recommendedTasks')}</h2><Link to="/tasks" state={{ from }}>{t('taskAll')}</Link></header>
      : <p>{t('taskIntro')}</p>}
    {state.error ? <><Failure error={state.error} /><Button onClick={() => setRevision(n => n + 1)}>{t('common:retry')}</Button></> : !state.data ? <p role="status">{t('common:loading')}</p> : <>
      {state.data.items.length === 0 && <p>{t('taskEmpty')}</p>}
      {state.data.items.map(item => <TaskRow key={item.idx} task={item} from={from} />)}
      {!embedded && state.data.nextCursor && <Button onClick={() => page(state.data!.nextCursor)}>{t('taskNext')}</Button>}
      {before && <Button onClick={() => page('')}>{t('taskFirst')}</Button>}
    </>}
  </section>;
}
export function TaskDetail() {
  const { idx = '' } = useParams();
  const { session } = useAuth();
  const [params] = useSearchParams();
  const invitationIdx = params.get('invitationIdx') ?? '';
  const [revision, setRevision] = useState(0);
  return <main className="task-detail task-journey">
    <Detail key={`${session.generation}:${idx}:${invitationIdx}:${revision}`} idx={idx} invitationIdx={invitationIdx} refresh={() => setRevision(n => n + 1)} />
  </main>;
}

function Detail({ idx, invitationIdx, refresh }: { idx: string; invitationIdx: string; refresh: () => void }) {
  const { t } = useTranslation();
  const userIdx = useAuth().session.credential!.idx;
  const [state, setState] = useState<{ data?: TaskData; pending?: ClaimSubmission; error?: unknown }>({});
  useEffect(() => {
    // A submitted claim is recoverable even if the task has since closed or stopped offering rewards.
    try {
      const pending = readClaim(localStorage, userIdx);
      if (pending) { setState({ pending }); return; }
    } catch (error) { setState({ error }); return; }
    const controller = new AbortController();
    void getTask(idx, controller.signal).then(data => { if (!controller.signal.aborted) setState({ data }); },
      error => { if (!controller.signal.aborted) setState({ error }); });
    return () => controller.abort();
  }, [idx, userIdx]);

  if (state.pending || state.data?.rewardsAvailable) {
    return <ClaimPanel idx={idx} invitationIdx={invitationIdx} original={state.pending} refresh={refresh} />;
  }
  if (state.data) return <TaskFlow task={state.data} refresh={refresh} />;
  return <TaskStage title={t('taskRequirements')}>
    {state.error !== undefined ? <>
      <Failure error={state.error} />
      <button className="task-primary" onClick={refresh}>{t('common:retry')}</button>
      <Link to="/tasks">{t('taskAll')}</Link>
    </> : <p role="status">{t('common:loading')}</p>}
  </TaskStage>;
}
