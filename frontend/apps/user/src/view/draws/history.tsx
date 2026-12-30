import { useEffect, useState } from 'react';
import { Link, useLocation, useParams, useSearchParams } from 'react-router';
import { formatTime, useTranslation } from '@dexwallet/i18n';
import type { DrawResultData, DrawListData } from '@dexwallet/api-contract/platform';
import { getDraw, getDraws } from '../../api/draws';
import { safeReturn } from '../../app/navigation';
import { Failure, useAuth } from '../../auth/context';
import { TaskScreen } from '../tasks/screen';
import { Reels } from './reels';

const recentCount = 3;

function DrawTime({ at }: { at: string }) {
  const { i18n } = useTranslation();
  return <time dateTime={at}>{formatTime(Date.parse(at), i18n.resolvedLanguage === 'zh-CN' ? 'zh-CN' : 'en')}</time>;
}

export function DrawRows({ recent = false }: { recent?: boolean }) {
  const { t } = useTranslation();
  const location = useLocation();
  const [params, setParams] = useSearchParams();
  const before = recent ? '' : params.get('before') ?? '';
  const [revision, setRevision] = useState(0);
  const [state, setState] = useState<{ data?: DrawListData; error?: unknown }>({});
  useEffect(() => {
    const controller = new AbortController();
    setState({});
    void getDraws(before, controller.signal, recent ? recentCount : undefined).then(
      data => { if (!controller.signal.aborted) setState({ data }); },
      error => { if (!controller.signal.aborted) setState({ error }); },
    );
    return () => controller.abort();
  }, [before, recent, revision]);
  const { data, error } = state;
  return <>
    {data && <div className="draw-rows">
      {data.items.map(row => <Link key={row.idx} to={`/draws/${row.idx}`} state={{ from: location.pathname + location.search }}>
        <Reels values={row.symbols} compact />
        <span>{t(`drawPrize_${row.prizeCode}`)}<DrawTime at={row.createdAt} /></span>
        <strong>+${row.rewardUsd}</strong>
      </Link>)}
      {!data.items.length && <p>{t('drawNoHistory')}</p>}
      {!recent && data.nextCursor && <button onClick={() => setParams({ before: data.nextCursor })}>{t('taskNext')}</button>}
      {before && <button onClick={() => setParams({})}>{t('taskFirst')}</button>}
    </div>}
    {error !== undefined && <><Failure error={error} /><button onClick={() => setRevision(n => n + 1)}>{t('common:retry')}</button></>}
    {!data && error === undefined && <p role="status">{t('common:loading')}</p>}
  </>;
}

export function DrawHistory() {
  const { session } = useAuth();
  const { t } = useTranslation();
  return <TaskScreen from="/draws"><section className="draw-page">
    <h1>{t('drawHistory')}</h1>
    <DrawRows key={session.generation} />
  </section></TaskScreen>;
}

export function DrawDetail() {
  const { idx = '' } = useParams();
  const { session } = useAuth();
  const location = useLocation();
  return <TaskScreen from={safeReturn(location.state, '/draw-history')}>
    <Detail key={`${session.generation}:${idx}`} idx={idx} />
  </TaskScreen>;
}

function Detail({ idx }: { idx: string }) {
  const { t } = useTranslation();
  const [data, setData] = useState<DrawResultData>();
  const [error, setError] = useState<unknown>();
  const [revision, setRevision] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    setError(undefined);
    void getDraw(idx, controller.signal).then(
      result => { if (!controller.signal.aborted) setData(result); },
      failure => { if (!controller.signal.aborted) setError(failure); },
    );
    return () => controller.abort();
  }, [idx, revision]);
  return <section className="draw-page">
    <h1>{t('drawDetail')}</h1>
    {data && <>
      <article className="draw-cabinet">
        <h2>{t(`drawPrize_${data.prizeCode}`)}</h2>
        <Reels values={data.symbols} />
        <strong className="draw-amount">+${data.rewardUsd}</strong>
        <small>{t('drawCreditedTo')}</small>
      </article>
      <dl className="draw-fields">
        <dt>{t('drawSpent')}</dt><dd>☆ {data.costPoints}</dd>
        <dt>{t('drawInto')}</dt><dd>{t('rewardCash')}</dd>
        <dt>{t('drawTime')}</dt><dd><DrawTime at={data.createdAt} /></dd>
        <dt>{t('drawVersion')}</dt><dd>{data.versionName}</dd>
      </dl>
      <Link to="/records?kind=reward_usd">{t('records')}</Link>
    </>}
    {error !== undefined && <><Failure error={error} /><button onClick={() => setRevision(n => n + 1)}>{t('common:retry')}</button></>}
    {!data && error === undefined && <p role="status">{t('common:loading')}</p>}
  </section>;
}
