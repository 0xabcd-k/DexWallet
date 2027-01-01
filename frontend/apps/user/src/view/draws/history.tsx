import { useEffect, useState } from 'react';
import { Link, useLocation, useParams, useSearchParams } from 'react-router';
import { formatTime, useTranslation } from '@dexwallet/i18n';
import type { DrawResultData, DrawListData } from '@dexwallet/api-contract/platform';
import { getDraw, getDraws } from '../../api/draws';
import { safeReturn } from '../../app/navigation';
import { Failure, useAuth } from '../../auth/context';
import { DrawScreen, Points } from './screen';
import credited from './icons/record-credited.svg';
import { Reels } from './reels';

const recentCount = 3;

function DrawTime({ at, compact }: { at: string; compact?: boolean }) {
  const { i18n } = useTranslation();
  const language = i18n.resolvedLanguage === 'zh-CN' ? 'zh-CN' : 'en';
  const time = Date.parse(at);
  const full = formatTime(time, language);
  return <time dateTime={at} title={full}>{compact ? new Intl.DateTimeFormat(language, {
    month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hourCycle: 'h23',
  }).format(time) : full}</time>;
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
    {!recent && <header className="draw-section">
      <h2>{t('drawAll')}</h2>
      {data && <span>{t(before || data.nextCursor ? 'drawPageCount' : 'drawCount', { count: data.items.length })}</span>}
    </header>}
    {data && <div className="draw-rows">
      {data.items.map(row => <Link key={row.idx} to={`/draws/${row.idx}`} state={{ from: location.pathname + location.search }}>
        <Reels values={row.symbols} size="mini" />
        <span>{t(`drawPrize_${row.prizeCode}`)}<DrawTime at={row.createdAt} compact /></span>
        <strong>+${row.rewardUsd}</strong>
      </Link>)}
      {!data.items.length && <p>{t('drawNoHistory')}</p>}
      {!recent && data.nextCursor && <button className="task-text" onClick={() => setParams({ before: data.nextCursor })}>{t('taskNext')}</button>}
      {before && <button className="task-text" onClick={() => setParams({})}>{t('taskFirst')}</button>}
    </div>}
    {error !== undefined && <><Failure error={error} /><button className="task-text" onClick={() => setRevision(n => n + 1)}>{t('common:retry')}</button></>}
    {!data && error === undefined && <p role="status">{t('common:loading')}</p>}
  </>;
}

export function DrawHistory() {
  const { session } = useAuth();
  const { t } = useTranslation();
  return <DrawScreen title={t('drawHistory')} back="/draws">
    <DrawRows key={session.generation} />
    <div className="stage-actions"><Link className="task-primary" to="/draws" replace>{t('drawBack')}</Link></div>
  </DrawScreen>;
}

export function DrawDetail() {
  const { idx = '' } = useParams();
  const { session } = useAuth();
  const location = useLocation();
  const { t } = useTranslation();
  return <DrawScreen title={t('drawDetail')} back={safeReturn(location.state, '/draw-history')}>
    <Detail key={`${session.generation}:${idx}`} idx={idx} />
  </DrawScreen>;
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
  return <>
    {data && <>
      <article className="draw-receipt">
        <h2>{t(`drawPrize_${data.prizeCode}`)}</h2>
        <Reels values={data.symbols} size="detail" />
        <strong className="draw-amount">+${data.rewardUsd}</strong>
        <small><img alt="" src={credited} />{t('drawCreditedTo')}</small>
      </article>
      <dl className="draw-fields">
        <dt>{t('drawSpent')}</dt><dd><Points value={data.costPoints} /></dd>
        <dt>{t('drawInto')}</dt><dd>{t('rewardCash')}</dd>
        <dt>{t('drawTime')}</dt><dd><DrawTime at={data.createdAt} /></dd>
        <dt>{t('drawVersion')}</dt><dd>{data.versionName}</dd>
      </dl>
      <Link className="task-text" to="/records?kind=reward_usd" state={{ from: `/draws/${idx}` }}>{t('records')}</Link>
    </>}
    {error !== undefined && <><Failure error={error} /><button className="task-text" onClick={() => setRevision(n => n + 1)}>{t('common:retry')}</button></>}
    {!data && error === undefined && <p role="status">{t('common:loading')}</p>}
  </>;
}
