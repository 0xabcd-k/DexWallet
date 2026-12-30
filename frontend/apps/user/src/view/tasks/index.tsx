import { useEffect, useState } from 'react';
import { Link, useLocation, useParams, useSearchParams } from 'react-router';
import { Button } from 'antd-mobile';
import { useTranslation } from '@dexwallet/i18n';
import type { TaskData, TaskListData } from '@dexwallet/api-contract/platform';
import { getTasks, getTask } from '../../api/tasks';
import { Failure, useAuth } from '../../auth/context';
import { taskSource } from './visit';
import { TaskRow } from './row';
import { TaskFlow } from './poster';
import './style.less';
import './poster.less';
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
    {embedded ? <header><h2>{t('tasks')}</h2><Link to="/tasks" state={{ from }}>{t('taskAll')}</Link></header>
      : <><h1>{t('tasks')}</h1><p>{t('taskIntro')}</p></>}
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
  const { t } = useTranslation();
  const from = taskSource(useLocation().state);
  const [params] = useSearchParams();
  const invitationIdx = params.get('invitationIdx') ?? '';
  const [revision, setRevision] = useState(0);
  return <main className="task-detail">
    {from && <Link to={from} replace className="task-back" aria-label={t('back')}>
      <svg viewBox="0 0 24 24" aria-hidden="true"><path d="m15 5-7 7 7 7" /></svg>
    </Link>}
    <Detail key={`${session.generation}:${idx}:${invitationIdx}:${revision}`} idx={idx} invitationIdx={invitationIdx} refresh={() => setRevision(n => n + 1)} />
    <nav className="task-home"><Link to="/wallet" aria-label={t('common:home')}>
      <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M3 10 12 3l9 7v9a2 2 0 0 1-2 2h-4v-7H9v7H5a2 2 0 0 1-2-2Z" /></svg>
    </Link></nav>
  </main>;
}

function Detail({ idx, invitationIdx, refresh }: { idx: string; invitationIdx: string; refresh: () => void }) {
  const { t } = useTranslation();
  const [state, setState] = useState<{ data?: TaskData; error?: unknown }>({});
  useEffect(() => {
    const controller = new AbortController();
    void getTask(idx, controller.signal).then(data => { if (!controller.signal.aborted) setState({ data }); },
      error => { if (!controller.signal.aborted) setState({ error }); });
    return () => controller.abort();
  }, [idx]);

  if (state.error) return <section className="task-summary"><Failure error={state.error} />
    <Button onClick={refresh}>{t('common:retry')}</Button><Link to="/tasks">{t('taskAll')}</Link></section>;
  if (!state.data) return <p role="status">{t('common:loading')}</p>;
  if (state.data.rewardsAvailable) return <ClaimPanel idx={idx} invitationIdx={invitationIdx} refresh={refresh} />;
  return <TaskFlow task={state.data} refresh={refresh} />;
}
