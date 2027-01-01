import { useEffect, useState, type ReactNode } from 'react';
import { Link, useLocation, useNavigate, useParams } from 'react-router';
import { Button } from 'antd-mobile';
import { formatAmount, useTranslation } from '@dexwallet/i18n';
import type { TransferData } from '@dexwallet/api-contract/platform';
import { formatCents } from '../../api/reward-transfers';
import { cents, getTransfer } from '../../api/transfers';
import { Failure, useAuth } from '../../auth/context';
import { paymentHistory, Progress, ResultSummary, TransactionInfo } from '../payment/result';
import { ReviewPage } from '../payment/review';
import type { PendingTransfer } from './pending';

type Receipt = { data: TransferData } | { original: PendingTransfer; status: 'failed' | 'pending' | 'submitting' };

function TransferReceipt({ receipt, expanded, children }: { receipt: Receipt; expanded: boolean; children?: ReactNode }) {
  const { t, i18n } = useTranslation();
  const data = 'data' in receipt ? receipt.data : undefined;
  const original = 'original' in receipt ? receipt.original : undefined;
  const status = 'status' in receipt ? receipt.status : 'completed';
  const incoming = data?.direction === 'in';
  const failed = status === 'failed';
  const tone = data ? 'done' : failed ? 'failed' : 'waiting';
  const origin = useLocation().state?.from;
  const statement = data && typeof origin === 'string' && origin.split('?')[0] === '/records';
  const title = t(data ? 'transferCompleted' : failed ? 'paymentFailed' : status === 'submitting' ? 'resultPaymentPending' : 'pendingTransfer');
  const amount = formatAmount('data' in receipt ? receipt.data.amount : formatCents(cents(receipt.original.amount)!), 'USD');
  const time = data && new Date(data.createdAt).toLocaleString(i18n.resolvedLanguage);
  const reference = 'data' in receipt ? receipt.data.idx : receipt.original.requestKey;
  return <article className="result-page">
    {statement ? <header className="result-summary statement-transfer">
      <p><bdi>{t(incoming ? 'statementFrom' : 'statementTo', { name: data.counterparty.nickname || t('defaultNickname') })}</bdi></p>
      <strong>{incoming ? '+' : '−'}{amount}</strong>
      <h2>{title}</h2>
    </header> : <ResultSummary tone={tone} title={title} amount={amount}>
      {!data && <small>{t('resultRequested')}</small>}
      {failed && <p>{t('resultNoDebit')}</p>}
      {status === 'pending' && <p>{t('resultPending')}</p>}
    </ResultSummary>}
    <dl className="result-facts">
      <dt>{t(incoming ? 'sender' : 'recipient')}</dt>
      <dd>{data && <><bdi>{data.counterparty.nickname || t('defaultNickname')}</bdi><br/></>}<bdi>{data?.counterparty.idx ?? original?.recipientIdx}</bdi></dd>
      <dt>{t('payAsset')}</dt><dd>{t('usdBalance')}</dd>
      {statement && <><dt>{t('inviteCredited')}</dt><dd>{time}</dd></>}
      {data && <><dt>{t('transferFee')}</dt><dd>{formatAmount(data.fee, 'USD')}</dd></>}
      {expanded && data && <><dt>{t(incoming ? 'reviewReceives' : 'resultPaid')}</dt><dd>{amount}</dd></>}
      {!data && !failed && <><dt>{t('resultPaid')}</dt><dd>{t('resultAwaiting')}</dd></>}
      <dt>{t(data ? 'entryBusinessId' : 'recordsRequest')}</dt><dd><bdi>{reference}</bdi></dd>
    </dl>
    {children}
    {expanded && <>
      <Progress steps={time ? [{ title: t('resultPosted'), time }] : [{ title, tone }]}/>
      <TransactionInfo reference={reference} request={!data} fields={[{ label: t('resultRecorded'), value: time }]}/>
      {data && <Link className="result-action" to={'/records?kind=usd_balance&businessIdx=' + data.idx}>{t('orderBill')}</Link>}
    </>}
  </article>;
}

export function TransferResult({ receipt, children }: { receipt: Receipt; children?: ReactNode }) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const [details, expand] = useState(false);
  return <ReviewPage title={t(details ? 'paymentDetails' : 'paymentResult')}
    back={() => details ? expand(false) : navigate(paymentHistory, { replace: true })}>
    <TransferReceipt receipt={receipt} expanded={details}>{children}</TransferReceipt>
    {!details && <button type="button" className="review-primary" onClick={() => expand(true)}>{t('resultDetails')}</button>}
    <Link className="result-action" to={paymentHistory} replace>{t('resultOpen')}</Link>
  </ReviewPage>;
}

export default function TransferDetail() {
  const { idx = '' } = useParams();
  const { session } = useAuth();
  return <Lookup key={session.generation + ':' + idx} idx={idx}/>;
}

function Lookup({ idx }: { idx: string }) {
  const { t } = useTranslation();
  const [data, setData] = useState<TransferData>();
  const [error, setError] = useState<unknown>();
  const [revision, refresh] = useState(0);
  useEffect(() => {
    const abort = new AbortController();
    void getTransfer(idx, abort.signal).then(
      row => { if (!abort.signal.aborted) setData(row); },
      cause => { if (!abort.signal.aborted) setError(cause); },
    );
    return () => abort.abort();
  }, [idx, revision]);
  if (data) return <TransferReceipt receipt={{ data }} expanded/>;
  return <section className="result-page">
    <p>{t('entryBusinessId')} · {idx}</p>
    {error !== undefined ? <><Failure error={error}/><Button onClick={() => { setError(undefined); refresh(n => n + 1); }}>{t('common:retry')}</Button></>
      : <p role="status">{t('common:loading')}</p>}
  </section>;
}
