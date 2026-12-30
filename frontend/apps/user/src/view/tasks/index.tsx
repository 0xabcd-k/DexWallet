import { useEffect, useState } from 'react';
import { Link, useLocation, useParams, useSearchParams } from 'react-router';
import { Button } from 'antd-mobile';
import { useTranslation } from '@dexwallet/i18n';
import type { TaskData, TaskListData } from '@dexwallet/api-contract/platform';
import { getTasks, getTask } from '../../api/tasks';
import { Failure, useAuth } from '../../auth/context';
import { safeReturn } from '../../app/navigation';
import { TaskFlow } from './poster';
import './style.less';
import './poster.less';
import { ClaimPanel } from './claim';

export default function Tasks() {
  const auth = useAuth();
  return <TaskList key={auth.session.generation} />;
}
function TaskList() {
  const { t } = useTranslation();
  const [before, setBefore] = useState(''); const [revision, setRevision] = useState(0);
  const [state, setState] = useState<{ data?: TaskListData; error?: unknown }>({});
  useEffect(() => {
    const controller = new AbortController(); setState({});
    void getTasks(before, controller.signal).then(data => { if (!controller.signal.aborted) setState({ data }); }, error => { if (!controller.signal.aborted) setState({ error }); });
    return () => controller.abort();
  }, [before, revision]);
  return <section className="task-page"><h1>{t('tasks')}</h1>
    <p>{t('taskIntro')}</p>
    {state.error ? <><Failure error={state.error} /><Button onClick={() => setRevision(n => n + 1)}>{t('common:retry')}</Button></> : !state.data ? <p role="status">{t('common:loading')}</p> : <>
      {state.data.items.length === 0 && <p>{t('taskEmpty')}</p>}
      {state.data.items.map(item => <article className="task-card" key={item.idx}><h2><Link to={`/tasks/${item.idx}`} state={{ from: '/tasks' }}>{item.title}</Link></h2>
        <p>{item.description}</p><p>{t(`taskEligibility_${item.eligibility}`)}</p>
        {item.sample && <span className="task-sample">{t('taskSample')}</span>}
        {item.eligibility === 'eligible' && <Link className="task-start" to={`/tasks/${item.idx}`} state={{ from: '/tasks' }}>{t('taskStart')}</Link>}
      </article>)}
      {state.data.nextCursor && <Button onClick={() => setBefore(state.data!.nextCursor)}>{t('taskNext')}</Button>}
      {before && <Button onClick={() => setBefore('')}>{t('taskFirst')}</Button>}
    </>}
  </section>;
}
export function TaskDetail() {
  const { idx = '' } = useParams();
  const { session } = useAuth();
  const { t } = useTranslation();
  const location = useLocation();
  const [params] = useSearchParams();
  const invitationIdx = params.get('invitationIdx') ?? '';
  const [revision, setRevision] = useState(0);
  return <main className="task-detail">
    {safeReturn(location.state) === '/tasks' && <Link to="/tasks" replace className="task-back" aria-label={t('back')}>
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
