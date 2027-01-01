import { useEffect, useState } from 'react';
import { Link, useLocation, useParams, useSearchParams } from 'react-router';
import { formatTime, useTranslation } from '@dexwallet/i18n';
import type { RewardTransferData, RewardTransferListData } from '@dexwallet/api-contract/platform';
import { getRewardTransfer, getRewardTransfers, transferStatus } from '../../api/reward-transfers';
import { safeReturn } from '../../app/navigation';
import { Failure, useAuth } from '../../auth/context';
import { useTaskOrigin } from '../tasks/stage';
import { TransferAccounts, TransferAmount, TransferScreen } from './screen';
import { readRewardTransfer } from './pending';

function Time({ at }: { at: string }) {
  const { i18n } = useTranslation();
  return <time dateTime={at}>{formatTime(Date.parse(at), i18n.resolvedLanguage === 'zh-CN' ? 'zh-CN' : 'en')}</time>;
}

export function RewardTransferHistory() {
  const { session } = useAuth();
  const { t } = useTranslation();
  const location = useLocation();
  return <TransferScreen title={t('rtHistory')} back={safeReturn(location.state, '/rewards')}>
    <History key={session.generation} userIdx={session.credential!.idx} />
  </TransferScreen>;
}

function History({ userIdx }: { userIdx: string }) {
  const { t } = useTranslation();
  const location = useLocation();
  const origin = useTaskOrigin();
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
  return <>
    {recovery.amount && <section className="rt-recover" role="status">
      <h2>{t('rtUnknown')}</h2>
      <p>{t('rtPendingRequest', { amount: recovery.amount })}</p>
      <Link to="/reward-transfers" state={origin}>{t('rtLookup')} ›</Link>
    </section>}
    {recovery.error !== undefined && <Failure error={recovery.error} />}
    <div className="rt-list">
      {data?.items.map(item => <Link key={item.idx} to={`/reward-transfers/${item.idx}`}
        state={{ ...origin, expectedAmount: item.amount }}>
        <strong>${item.amount}</strong>
        <span className={item.status}>{t(`rt_${item.status}`)}</span>
        <Time at={item.createdAt} />
        <small>{t('rtNumber')} · {item.idx}</small>
      </Link>)}
    </div>
    {!recovery.amount && data?.items.length === 0 && <p>{t('rtEmpty')}</p>}
    {error !== undefined && <Failure error={error} />}
    {!data && error === undefined && <p role="status">{t('common:loading')}</p>}
    <div className="stage-actions">
      <nav>
        <button className="task-text" onClick={() => setRevision(n => n + 1)}>{t('refreshRecords')}</button>
        {before && <button className="task-text" onClick={() => setParams({}, { state: location.state })}>{t('taskFirst')}</button>}
        {data?.nextCursor && <button className="task-text" onClick={() => setParams({ before: data.nextCursor! }, { state: location.state })}>{t('taskNext')}</button>}
      </nav>
      <Link className="task-primary" to="/rewards" replace>{t('rtReturn')}</Link>
    </div>
  </>;
}

export function RewardTransferDetail() {
  const { session } = useAuth();
  const { t } = useTranslation();
  const { idx = '' } = useParams();
  const location = useLocation();
  const from = safeReturn(location.state, '/reward-transfer-history');
  const expectedAmount = typeof location.state?.expectedAmount === 'string' ? location.state.expectedAmount : undefined;
  return <TransferScreen title={t('rtDetail')} back={from}>
    <Detail key={`${session.generation}:${idx}`} userIdx={session.credential!.idx} idx={idx}
      expectedAmount={expectedAmount} history={from.split('?')[0] === '/reward-transfer-history' ? from : '/reward-transfer-history'} />
  </TransferScreen>;
}

function Detail({ userIdx, idx, expectedAmount, history }: {
  userIdx: string; idx: string; expectedAmount: string | undefined; history: string;
}) {
  const { t } = useTranslation();
  const [revision, setRevision] = useState(0);
  const [state, setState] = useState<{ data?: RewardTransferData; error?: unknown }>({});
  useEffect(() => {
    const c = new AbortController();
    setState({});
    void getRewardTransfer(idx, userIdx, c.signal, expectedAmount).then(
      data => { if (!c.signal.aborted) setState({ data }); },
      error => { if (!c.signal.aborted) setState({ error }); },
    );
    return () => c.abort();
  }, [userIdx, idx, revision, expectedAmount]);
  const { data, error } = state;
  const completed = data?.status === transferStatus.completed;
  const rejected = data?.status === transferStatus.rejected;
  return <>
    {data && <article aria-live="polite">
      <header className="rt-summary">
        <h2 className={data.status}>{t(`rt_${data.status}`)}</h2>
        {completed ? <TransferAmount amount={data.amount} credited /> : <p>{t(`rtExplain_${data.status}`)}</p>}
      </header>
      {completed ? <TransferAccounts fee={data.fee} /> : <dl className="rt-fields">
        <dt>{t(rejected ? 'rtReturned' : 'rtRequested')}</dt><dd>${data.amount}</dd>
        {rejected ? <>
          <dt>{t('rtReturnTo')}</dt><dd>{t('rewardCash')}</dd>
          <dt>{t('rtReviewReason')}</dt><dd>{data.reviewReason}</dd>
        </> : <>
          <dt>{t('rtStatus')}</dt><dd>{t('rtReviewing')}</dd>
        </>}
      </dl>}
      <dl className="rt-meta">
        <dt>{t('rtNumber')}</dt><dd>{data.idx}</dd>
        <dt>{t('rtCreated')}</dt><dd><Time at={data.createdAt} /></dd>
        {data.resolvedAt && <><dt>{t('rtResolved')}</dt><dd><Time at={data.resolvedAt} /></dd></>}
        {completed && data.reviewReason && <><dt>{t('rtReviewReason')}</dt><dd>{data.reviewReason}</dd></>}
      </dl>
    </article>}
    {error !== undefined && <>
      <Failure error={error} />
      <p>{t('rtNumber')} · {idx}</p>
    </>}
    {!data && error === undefined && <p role="status">{t('common:loading')}</p>}
    <div className="stage-actions">
      <nav>
        <Link to={history}>{t('rtHistory')}</Link>
        <button className="task-text" disabled={!data && error === undefined} onClick={() => setRevision(n => n + 1)}>{t('refreshRecords')}</button>
      </nav>
      {data && <Link className="rt-secondary" to={completed ? '/records?kind=usd_balance' : '/records?kind=reward_usd'}
        state={{ from: `/reward-transfers/${idx}` }}>{t(completed ? 'rtUsdLedger' : 'rtLedger')}</Link>}
      <Link className="task-primary" to="/rewards" replace>{t(rejected ? 'rtReapply' : 'rtReturn')}</Link>
    </div>
  </>;
}
