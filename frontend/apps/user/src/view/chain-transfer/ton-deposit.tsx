import { useEffect, useRef, useState } from 'react';
import { Button } from 'antd-mobile';
import { Link } from 'react-router';
import type { BeneficiaryPaymentsData, DepositQuoteData, TonDepositOrderData } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { authorizeTonDeposit, getTonOrder, lastTonQuoteKey } from '../../app/native/chain-transfer/ton-deposit';
import { testJettonAsset, testJettonMaster } from '../../app/native/chain-transfer/ton-deposit-asset';
import { nativeCatalog } from '../../app/native/local-wallet/bridge';
import { Failure } from '../../auth/context';

const states = { awaiting_signature: 'basePending', accepted: 'tonAccepted', signed: 'tonSigned', failed: 'tonDepositFailed', expired: 'baseExpired', review: 'solDepositReview', credited: 'solDepositCredited' } as const;
export function TonDepositOrder({ idx, local, quote, expired, payment }: {
  idx: string; payment?: BeneficiaryPaymentsData['items'][number]; local?: { userIdx: string; walletId: string }; quote?: DepositQuoteData & { deadline: number }; expired?: boolean;
}) {
  const { t } = useTranslation();
  const [order, setOrder] = useState<TonDepositOrderData>(), [busy, setBusy] = useState(false), [error, setError] = useState<unknown>();
  const [submitted, setSubmitted] = useState(false);
  const active = useRef<AbortController>();
  useEffect(() => () => active.current?.abort(), []);
  async function run(sign: boolean) {
    if (busy || sign && (submitted || expired)) return;
    const request = new AbortController();
    active.current = request; setBusy(true); setError(undefined);
    try {
      let result;
      if (sign && quote && local) {
        await nativeCatalog.set({ key: lastTonQuoteKey(local.userIdx, !!quote.beneficiaryIdx), value: idx });
        result = await authorizeTonDeposit(local.userIdx, local.walletId, quote, quote.deadline, request.signal, () => {
          setSubmitted(true); setOrder(undefined);
        });
      } else result = await getTonOrder(idx, request.signal, quote ?? payment);
      if (!request.signal.aborted) setOrder(result);
    } catch (e) { if (!request.signal.aborted) setError(e); }
    finally { if (!request.signal.aborted) setBusy(false); }
  }
  const jetton = (quote?.assetId ?? order?.assetId) === testJettonAsset;
  return <>
    {!quote && !payment && jetton && <p className="chain-address">USDT · {t('chainFixture')} · {t('tonJettonMaster')} · {testJettonMaster}</p>}
    {quote && <dl><dt>{t('tonRelayRecipient')}</dt><dd className="chain-address">{quote.tonRecipient}</dd>
      <dt>{t('tonSigningUntil')}</dt><dd>{new Date(quote.tonValidUntil! * 1000).toLocaleString()}</dd></dl>}
    {quote && !submitted && local && (!order || order.state === 'awaiting_signature') &&
      <Button color="primary" block disabled={busy || expired} onClick={() => void run(true)}>{t(quote.beneficiaryIdx ? (jetton ? 'tonSignJettonBeneficiary' : 'tonSignBeneficiary') : quote.tonJettonWalletCode ? 'tonSignJettonDeposit' : 'tonSignDeposit', { beneficiary: quote.beneficiaryIdx })}</Button>}
    {submitted && !order && <p role="status">{t(busy ? 'common:loading' : 'topUpUncertain')}</p>}
    <Button disabled={busy} onClick={() => void run(false)}>{t('tonOrderLookup')}</Button>
    {error !== undefined && <Failure error={error}/>}
    {order && <TonReceipt order={order}/>}
  </>;
}

export function TonReceipt({ order }: { order: TonDepositOrderData }) {
  const { t } = useTranslation();
  const idx = order.quoteIdx;
  return <>
    {order.beneficiaryIdx && order.state !== 'credited' && <p>{t('recipientIdx')} · {order.beneficiaryIdx}</p>}
    <p role="status">{t(order.tonFailureFeeOutcome === 'not_executed' ? 'tonDepositRequote' : order.state === 'credited' && order.beneficiaryIdx ? 'beneficiaryCredited' : states[order.state as keyof typeof states], { idx, amount: order.creditedUsd, beneficiary: order.beneficiaryIdx })}</p>
    {order.tonFailureFeeCapUsd !== undefined && <p>{t('solReserveReceipt', {cap:order.tonFailureFeeCapUsd, charged:order.tonFailureFeeChargedUsd ?? '—'})} · {t('solGas_' + (order.tonFailureFeeOutcome || 'pending'))}</p>}
    {order.dispatchBodyHash && <dl><dt>{t('tonDispatchBody')}</dt><dd className="chain-address">{order.dispatchBodyHash}</dd>
      {order.receiveTxHash && <><dt>{t('tonReceiveHash')}</dt><dd className="chain-address">{order.receiveTxHash}</dd></>}
      {order.actualFeeNano && <><dt>{t('tonActualTraceFee')}</dt><dd>{order.actualFeeNano} nanoTON</dd></>}
      {order.nativeRelaySurplusNano !== undefined && <><dt>{t('tonActualSurplus')}</dt><dd>{order.nativeRelaySurplusNano} nanoTON</dd></>}
      {order.platformStorageNano !== undefined && <><dt>{t('tonPlatformDepositStorage')}</dt><dd>{order.platformStorageNano} nanoTON</dd></>}
      {order.recoverableFeeNano !== undefined && <><dt>{t('tonRecoverableCost')}</dt><dd>{order.recoverableFeeNano} nanoTON</dd></>}</dl>}
    {order.jettonExcessNano && <dl>
      <dt>{t('tonActualSenderCost')}</dt><dd>{order.jettonSenderFeeNano} nanoTON</dd>

      <dt>{t('tonActualExcess')}</dt><dd>{order.jettonExcessNano} nanoTON</dd>
      <dt>{t('tonActualReserve')}</dt><dd>{order.jettonReserveNano} nanoTON</dd>
      <dt>{t('tonActualSurplus')}</dt><dd>{order.relaySurplusNano} nanoTON</dd>
    </dl>}
    {order.state === 'credited' && !order.beneficiaryIdx && <Link to="/records?kind=usd_balance">{t('viewAccountEntries')}</Link>}
  </>;
}
export function LastTonDeposit({ userIdx, payments }: { userIdx: string; payments?: BeneficiaryPaymentsData['items'] }) {
  const [idx, setIdx] = useState<string>();
  const forOther = payments !== undefined;
  useEffect(() => {
    let open = true;
    void nativeCatalog.get({ key: lastTonQuoteKey(userIdx, forOther) }).then(({ value }) => {
      if (open && value && /^[a-f0-9]{32}$/.test(value)) setIdx(value);
    }).catch(() => {});
    return () => { open = false; };
  }, [userIdx, forOther]);
  return idx && !payments?.some(p => p.quoteIdx === idx) ? <TonDepositOrder key={idx} idx={idx}/> : null;
}
