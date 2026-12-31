import { useEffect, useState, type ReactNode } from 'react';
import { useParams } from 'react-router';
import { Button } from 'antd-mobile';
import { useTranslation } from '@dexwallet/i18n';
import type { BaseDepositOrderData, SolDepositOrderData, TonDepositOrderData, TronDepositOrderData } from '@dexwallet/api-contract/platform';
import { Failure, RequireAuth, useAuth } from '../../auth/context';
import { getBaseOrder } from '../../app/native/chain-transfer/base-deposit';
import { getSolOrder } from '../../app/native/chain-transfer/sol-deposit';
import { getTonOrder } from '../../app/native/chain-transfer/ton-deposit';
import { getTronOrder } from '../../app/native/chain-transfer/tron-deposit';
import { BaseReceipt } from '../chain-transfer/base-deposit';
import { SolReceipt } from '../chain-transfer/sol-deposit';
import { TonReceipt } from '../chain-transfer/ton-deposit';
import { TronReceipt } from '../chain-transfer/tron-deposit';
import { explorerLink } from '../payment/explorer';
import { Progress, ResultSummary, TransactionInfo, type Step } from '../payment/result';
import { DepositAsset } from './deposit-credit-receipt';

type Reference = { network: string; quoteIdx: string; orderIdx: string };
type Deposit = SolDepositOrderData | BaseDepositOrderData | TronDepositOrderData | TonDepositOrderData;
type Receipt = { order: Deposit; body: ReactNode; hash: string | undefined };

async function receipt({ network, quoteIdx, orderIdx }: Reference, signal: AbortSignal): Promise<Receipt> {
  if (![quoteIdx, orderIdx].every(value => /^[0-9a-f]{32}$/.test(value)) ||
      (network !== 'solana-devnet' && orderIdx !== quoteIdx)) throw new TypeError('Invalid deposit reference');
  function show(order: Deposit, hash: string | undefined, body: ReactNode) {
    if (order.assetId.split(':')[0] !== network) throw new TypeError('Wrong deposit network');
    return { order, hash, body };
  }
  switch (network) {
    case 'solana-devnet': {
      const order = await getSolOrder(quoteIdx, signal);
      if (order.orderIdx !== orderIdx) throw new TypeError('Mismatched Solana deposit');
      return show(order, order.txSignature, <SolReceipt order={order}/>);
    }
    case 'base-sepolia': {
      const order = await getBaseOrder(quoteIdx, signal);
      return show(order, order.txHash, <BaseReceipt order={order}/>);
    }
    case 'tron-nile': {
      const order = await getTronOrder(quoteIdx, signal);
      return show(order, order.txId, <TronReceipt order={order}/>);
    }
    case 'ton-testnet': {
      const order = await getTonOrder(quoteIdx, signal);
      return show(order, order.receiveTxHash, <TonReceipt order={order}/>);
    }
    default: throw new TypeError('Unknown deposit network');
  }
}

function DepositReceipt({ network, orderIdx, receipt: { order, body, hash } }: Pick<Reference, 'network' | 'orderIdx'> & { receipt: Receipt }) {
  const { t, i18n } = useTranslation();
  const sol = 'executionState' in order ? order : undefined;
  const time = (at?: number) => at ? new Date(at).toLocaleString(i18n.resolvedLanguage) : undefined;
  const state = sol?.state === 'accepted' ? sol.executionState : order.state;
  const credited = order.creditedUsd !== undefined;
  const unpaid = state === 'expired' || (sol?.state === 'awaiting_signature' && Date.now() >= sol.quoteExpiresAt) ||
    sol?.solFailureFeeOutcome === 'not_executed' ||
    ('baseFailureFeeOutcome' in order && order.baseFailureFeeOutcome === 'not_executed') ||
    ('tonFailureFeeOutcome' in order && order.tonFailureFeeOutcome === 'not_executed');
  const tone = credited ? 'done' : unpaid || state === 'failed' ? 'failed' : 'waiting';
  const title = t(credited ? 'historyCredited' : unpaid ? 'resultUnpaid' :
    state === 'failed' ? 'resultChainFailed' : state === 'awaiting_signature' ? 'resultSignature' :
    state === 'review' ? 'resultVerifying' : state === 'finalized' ? 'resultCrediting' : 'resultChainPending');
  const steps: Step[] = [];
  if (sol?.acceptedAt) steps.push({ title: t('resultAccepted'), time: time(sol.acceptedAt) });
  if (credited || state === 'finalized') steps.push({ title: t('resultChainReceived') });
  steps.push({ title, tone, time: time(sol?.creditedAt) });
  return <>
    <ResultSummary tone={tone} title={title} amount={credited ? order.creditedUsd + ' USD' : undefined}>
      <small><DepositAsset assetId={order.assetId}/></small>
    </ResultSummary>
    <div className="chain-receipt">{body}</div>
    <Progress steps={steps}/>
    <TransactionInfo reference={orderIdx} fields={[
      { label: t('resultNetwork'), value: t('chainNetwork_' + network) },
      { label: t('resultAccepted'), value: time(sol?.acceptedAt) },
      { label: t('resultDone'), value: time(sol?.creditedAt) },
      { label: t('resultHash'), value: hash, copy: true, href: explorerLink(network, hash) },
      { label: t('tonMerchantDispatch'), value: 'dispatchBodyHash' in order ? order.dispatchBodyHash : undefined, copy: true },
    ]}/>
  </>;
}

export default function DepositDetail() {
  const { session } = useAuth();
  const { network = '', quoteIdx = '', orderIdx = '' } = useParams();
  return <RequireAuth><Lookup key={`${session.generation}:${network}:${quoteIdx}:${orderIdx}`}
    network={network} quoteIdx={quoteIdx} orderIdx={orderIdx}/></RequireAuth>;
}

function Lookup({ network, quoteIdx, orderIdx }: Reference) {
  const { t } = useTranslation();
  const [revision, refresh] = useState(0);
  const [content, setContent] = useState<Receipt>();
  const [error, setError] = useState<unknown>();
  const [busy, setBusy] = useState(true);
  useEffect(() => {
    const controller = new AbortController();
    setBusy(true);
    setError(undefined);
    void receipt({ network, quoteIdx, orderIdx }, controller.signal).then(
      result => {
        if (controller.signal.aborted) return;
        if (content && (content.order.assetId !== result.order.assetId ||
            content.order.beneficiaryIdx !== result.order.beneficiaryIdx || (content.hash && content.hash !== result.hash))) {
          setError(new TypeError('Deposit receipt changed'));
          return;
        }
        setContent(result);
      },
      cause => { if (!controller.signal.aborted) setError(cause); },
    ).finally(() => { if (!controller.signal.aborted) setBusy(false); });
    return () => controller.abort();
  }, [network, quoteIdx, orderIdx, revision]);
  return <section className="result-page">
    {content ? <DepositReceipt network={network} orderIdx={orderIdx} receipt={content}/>
      : <p>{t('entryBusinessId')} · {orderIdx}</p>}
    {!!error && <><p>{t('resultQueryFailed')}</p><Failure error={error}/></>}
    <Button disabled={busy} onClick={() => refresh(n => n + 1)}>{t(busy ? 'resultChecking' : 'wdRefresh')}</Button>
  </section>;
}
