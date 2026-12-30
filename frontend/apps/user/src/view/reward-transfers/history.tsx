import { useEffect, useState } from 'react';
import { Link, useLocation, useParams, useSearchParams } from 'react-router';
import { formatTime, useTranslation } from '@dexwallet/i18n';
import type { RewardTransferData, RewardTransferListData } from '@dexwallet/api-contract/platform';
import { getRewardTransfer, getRewardTransfers, transferStatus } from '../../api/reward-transfers';
import { safeReturn } from '../../app/navigation';
import { Failure, useAuth } from '../../auth/context';
import { TaskScreen } from '../tasks/screen';
import { readRewardTransfer } from './pending';

function Time({ at }: { at: string }) {
  const { i18n } = useTranslation();
  return <time dateTime={at}>{formatTime(Date.parse(at), i18n.resolvedLanguage === 'zh-CN' ? 'zh-CN' : 'en')}</time>;
}

export function RewardTransferHistory() {
  const { session } = useAuth();
  const location = useLocation();
  return <TaskScreen from={safeReturn(location.state, '/rewards')}>
    <History key={session.generation} userIdx={session.credential!.idx} />
  </TaskScreen>;
}

function History({ userIdx }: { userIdx: string }) {
  const { t } = useTranslation();
  const location = useLocation();
  const [params, setParams] = useSearchParams();
  const before = params.get('before') ?? '';
  const [revision, setRevision] = useState(0);
  const [state, setState] = useState<{ data?: RewardTransferListData; error?: unknown }>({});
  const [recovery, setRecovery] = useState<{ amount?: string; error?: unknown }>({});
  useEffect(() => {
    const c = new AbortController();
    setState({});
    try {
      const pending = readRewardTransfer(localStorage, userIdx);
      setRecovery(pending ? { amount: pending.amount } : {});
    } catch (error) { setRecovery({ error }); }
    void getRewardTransfers(before, userIdx, c.signal).then(
      data => { if (!c.signal.aborted) setState({ data }); },
      error => { if (!c.signal.aborted) setState({ error }); },
    );
    return () => c.abort();
  }, [before, userIdx, revision]);
  const { data, error } = state;
  return <section className="rt-page">
    <h1>{t('rtHistory')}</h1>
    {recovery.amount && <section className="rt-recover" role="status">
      <h2>{t('rtUnknown')}</h2>
      <p>{t('rtPendingRequest', { amount: recovery.amount })}</p>
      <Link to="/reward-transfers">{t('rtLookup')} ›</Link>
    </section>}
    {recovery.error !== undefined && <Failure error={recovery.error} />}
    <div className="rt-list">
      {data?.items.map(item => <Link key={item.idx} to={`/reward-transfers/${item.idx}`}
        state={{ from: location.pathname + location.search }}>
        <strong>${item.amount}</strong>
        <span className={item.status}>{t(`rt_${item.status}`)}</span>
        <Time at={item.createdAt} />
        <small>{t('rtNumber')} · {item.idx}</small>
      </Link>)}
    </div>
    {!recovery.amount && data?.items.length === 0 && <p>{t('rtEmpty')}</p>}
    {error !== undefined && <Failure error={error} />}
    {!data && error === undefined && <p role="status">{t('common:loading')}</p>}
    <nav>
      <button onClick={() => setRevision(n => n + 1)}>{t('refreshRecords')}</button>
      {before && <button onClick={() => setParams({}, { state: location.state })}>{t('taskFirst')}</button>}
      {data?.nextCursor && <button onClick={() => setParams({ before: data.nextCursor! }, { state: location.state })}>{t('taskNext')}</button>}
    </nav>
  </section>;
}

export function RewardTransferDetail() {
  const { session } = useAuth();
  const { idx = '' } = useParams();
  const location = useLocation();
  const from = safeReturn(location.state, '/reward-transfer-history');
  return <TaskScreen from={from}>
    <Detail key={`${session.generation}:${idx}`} userIdx={session.credential!.idx} idx={idx} />
  </TaskScreen>;
}

function Detail({ userIdx, idx }: { userIdx: string; idx: string }) {
  const { t } = useTranslation();
  const [revision, setRevision] = useState(0);
  const [state, setState] = useState<{ data?: RewardTransferData; error?: unknown }>({});
  useEffect(() => {
    const c = new AbortController();
    setState({});
    void getRewardTransfer(idx, userIdx, c.signal).then(
      data => { if (!c.signal.aborted) setState({ data }); },
      error => { if (!c.signal.aborted) setState({ error }); },
    );
    return () => c.abort();
  }, [userIdx, idx, revision]);
  const { data, error } = state;
  return <section className="rt-page">
    <h1>{t('rtDetail')}</h1>
    {data && <article aria-live="polite">
      <header className="rt-balance">
        <h2 className={data.status}>{t(`rt_${data.status}`)}</h2>
        <strong>${data.amount}</strong>
        <p>{t(`rtExplain_${data.status}`)}</p>
      </header>
      <dl>
        <dt>{t('rtDestination')}</dt><dd>{t('rtOwnUsd')}</dd>
        <dt>{t('rtFee')}</dt><dd>${data.fee}</dd>
        <dt>{t('rtNumber')}</dt><dd>{data.idx}</dd>
        <dt>{t('rtCreated')}</dt><dd><Time at={data.createdAt} /></dd>
        {data.resolvedAt && <><dt>{t('rtResolved')}</dt><dd><Time at={data.resolvedAt} /></dd></>}
        {data.reviewReason && <><dt>{t('rtReviewReason')}</dt><dd>{data.reviewReason}</dd></>}
      </dl>
      {data.status === transferStatus.completed ?
        <Link className="task-primary" to="/records?kind=usd_balance">{t('rtUsdLedger')}</Link> :
        <Link className="task-primary" to="/records?kind=reward_usd">{t('rtLedger')}</Link>}
      {data.status === transferStatus.rejected && <Link to="/rewards">{t('rtReapply')}</Link>}
    </article>}
    {error !== undefined && <Failure error={error} />}
    {!data && error === undefined && <p role="status">{t('common:loading')}</p>}
    <nav><Link to="/reward-transfer-history">{t('rtHistory')}</Link>
      <button onClick={() => setRevision(n => n + 1)}>{t('refreshRecords')}</button>
    </nav>
  </section>;
}
