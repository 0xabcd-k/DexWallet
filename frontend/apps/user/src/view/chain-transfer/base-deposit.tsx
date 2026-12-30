import { useEffect, useRef, useState } from 'react';
import { Button } from 'antd-mobile';
import { Link } from 'react-router';
import { useTranslation } from '@dexwallet/i18n';
import type { BaseDepositOrderData, DepositQuoteData, BeneficiaryPaymentsData } from '@dexwallet/api-contract/platform';
import { authorizeBaseDeposit, getBaseOrder, lastBaseQuoteKey } from '../../app/native/chain-transfer/base-deposit';
import { nativeCatalog } from '../../app/native/local-wallet/bridge';
import { Failure } from '../../auth/context';

const labels = { awaiting_signature: 'basePending', accepted: 'baseAccepted', signed: 'baseSigned',
  failed: 'baseDepositFailed', review: 'solDepositReview', expired: 'baseExpired', credited: 'solDepositCredited' } as const;

export function BaseDepositOrder({ idx, local, quote, expired }: {
  idx: string; local?: { userIdx: string; walletId: string }; quote?: DepositQuoteData & { deadline: number }; expired?: boolean;
}) {
  const { t } = useTranslation();
  const [order, setOrder] = useState<BaseDepositOrderData>(), [busy, setBusy] = useState(false), [error, setError] = useState<unknown>();
  const [submitted, setSubmitted] = useState(false);
  const active = useRef<AbortController>();
  const asset = (quote?.assetId ?? order?.assetId) === 'base-sepolia:eth' ? 'ETH' : 'USDC';
  useEffect(() => () => active.current?.abort(), []);
  async function run(sign: boolean) {
    if (busy || sign && (submitted || expired)) return;
    const request = new AbortController();
    active.current = request; setBusy(true); setError(undefined);
    try {
      let result;
      if (sign && quote && local) {
        await nativeCatalog.set({ key: lastBaseQuoteKey(local.userIdx, !!quote.beneficiaryIdx), value: idx });
        result = await authorizeBaseDeposit(local.userIdx, local.walletId, quote, quote.deadline, request.signal, () => {
          setSubmitted(true); setOrder(undefined);
        });
      } else result = await getBaseOrder(idx, request.signal);
      if (quote && (result.baseFailureFeeCapUsd !== quote.baseFailureFeeCapUsd || result.assetId !== quote.assetId || result.beneficiaryIdx !== quote.beneficiaryIdx)) throw new TypeError('Base order differs from quote');
      if (!request.signal.aborted) setOrder(result);
    } catch (e) { if (!request.signal.aborted) setError(e); }
    finally { if (!request.signal.aborted) setBusy(false); }
  }
  return <>
    {quote && <dl><dt>{t('baseRecipient', { asset })}</dt><dd className="chain-address">{quote.baseRecipient}</dd>
      <dt>{t('baseSponsor')}</dt><dd className="chain-address">{quote.baseFeePayer}</dd>
      <dt>{t('baseValidBefore', { asset })}</dt><dd>{new Date(quote.baseValidBefore! * 1000).toLocaleString()}</dd></dl>}
    {!submitted && local && (!order || order.state === 'awaiting_signature') && <Button color="primary" block disabled={busy || expired} onClick={() => void run(true)}>{t('baseSign', { asset })}</Button>}
    {submitted && !order && <p role="status">{t(busy ? 'common:loading' : 'topUpUncertain')}</p>}
    <Button disabled={busy} onClick={() => void run(false)}>{t('baseLookup')}</Button>
    {error !== undefined && <Failure error={error}/>}
    {order && <BaseReceipt order={order}/>}
  </>;
}

export function BaseReceipt({ order }: { order: BaseDepositOrderData }) {
  const { t } = useTranslation();
  const idx = order.quoteIdx;
  const asset = order.assetId === 'base-sepolia:eth' ? 'ETH' : 'USDC';
  return <>
    {order.beneficiaryIdx && order.state !== 'credited' && <p>{t('recipientIdx')} · {order.beneficiaryIdx}</p>}
    <p role="status">{t(order.baseFailureFeeOutcome === 'not_executed' ? 'solGas_not_executed' : order.state === 'credited' && order.beneficiaryIdx ? 'beneficiaryCredited' : labels[order.state as keyof typeof labels], { idx, amount: order.creditedUsd, beneficiary: order.beneficiaryIdx })}</p>
    {order.baseFailureFeeCapUsd !== undefined && <p>{t('solReserveReceipt', { cap: order.baseFailureFeeCapUsd, charged: order.baseFailureFeeChargedUsd ?? '—' })} · {t('solGas_' + (order.baseFailureFeeOutcome || 'pending'))}</p>}
    {order.txHash && <dl><dt>{t('chainToken')}</dt><dd>{asset}</dd><dt>{t('baseTx')}</dt><dd className="chain-address">{order.txHash}</dd>
      {order.actualFeeWei !== undefined && <><dt>{t('solDepositActualFee')}</dt><dd>{order.actualFeeWei} wei</dd></>}</dl>}
    {order.state === 'credited' && !order.beneficiaryIdx && <Link to="/records?kind=usd_balance">{t('viewAccountEntries')}</Link>}
  </>;
}
export function LastBaseDeposit({ userIdx, payments }: { userIdx: string; payments?: BeneficiaryPaymentsData['items'] }) {
  const [idx, setIdx] = useState<string>();
  const forOther = payments !== undefined;
  useEffect(() => {
    let open = true;
    void nativeCatalog.get({ key: lastBaseQuoteKey(userIdx, forOther) }).then(({ value }) => {
      if (open && value && /^[a-f0-9]{32}$/.test(value)) setIdx(value);
    }).catch(() => {});
    return () => { open = false; };
  }, [userIdx, forOther]);
  return idx && !payments?.some(p => p.quoteIdx === idx) ? <BaseDepositOrder key={idx} idx={idx}/> : null;
}
