import { useEffect, useRef, useState } from 'react';
import { Button } from 'antd-mobile';
import { Link } from 'react-router';
import { useTranslation } from '@dexwallet/i18n';
import type { TronDepositOrderData, DepositQuoteData, BeneficiaryPaymentsData } from '@dexwallet/api-contract/platform';
import { nileTransferLifetime, authorizeTronDeposit, getTronOrder, lastTronQuoteKey } from '../../app/native/chain-transfer/tron-deposit';
import { nileDepositUSDT, nileDepositUSDTContract, nileDepositEnergyLimitSun } from '../../api/tron-assets';
import { nativeCatalog } from '../../app/native/local-wallet/bridge';
import { Failure } from '../../auth/context';

const labels = { awaiting_signature: 'basePending', signed: 'tronSigned',
  review: 'solDepositReview', expired: 'baseExpired', credited: 'solDepositCredited' } as const;

export function TronDepositOrder({ idx, local, quote, expired }: {
  idx: string; local?: { userIdx: string; walletId: string }; quote?: DepositQuoteData & { deadline: number }; expired?: boolean;
}) {
  const { t } = useTranslation();
  const [order, setOrder] = useState<TronDepositOrderData>(), [busy, setBusy] = useState(false), [error, setError] = useState<unknown>();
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
        await nativeCatalog.set({ key: lastTronQuoteKey(local.userIdx, !!quote.beneficiaryIdx), value: idx });
        result = await authorizeTronDeposit(local.userIdx, local.walletId, quote, quote.deadline, request.signal, () => {
          setSubmitted(true); setOrder(undefined);
        });
      } else result = await getTronOrder(idx, request.signal);
      if (quote && (result.assetId !== quote.assetId || result.beneficiaryIdx !== quote.beneficiaryIdx || (result.txId && result.txId !== quote.messageSha256))) throw new TypeError('Unexpected Nile order transaction');
      if (!request.signal.aborted) setOrder(result);
    } catch (e) { if (!request.signal.aborted) setError(e); }
    finally { if (!request.signal.aborted) setBusy(false); }
  }
  const token = (quote?.assetId ?? order?.assetId) === nileDepositUSDT;
  const asset = token ? t('tronFixtureUSDT') : 'TRX';
  return <>
    {quote && <dl><dt>{t('tronRecipient', { asset })}</dt><dd className="chain-address">{quote.tronRecipient}</dd>
      <dt>{t('tronResourceOwner')}</dt><dd className="chain-address">{quote.tronResourceOwner}</dd>
      <dt>{t('tronExpiry')}</dt><dd>{new Date(quote.tronRefTime! + nileTransferLifetime).toLocaleString()}</dd></dl>}
    {quote && token && <dl><dt>{t('tronTokenContract')}</dt><dd className="chain-address">{nileDepositUSDTContract}</dd>
      <dt>{t('tronEnergyLimit')}</dt><dd>{nileDepositEnergyLimitSun / 1_000_000} TRX</dd></dl>}
    {quote && <p>{t(token ? 'tronTokenResourceNotice' : 'tronResourceNotice')}</p>}
    {!submitted && local && (!order || order.state === 'awaiting_signature') && <Button color="primary" block disabled={busy || expired} onClick={() => void run(true)}>{t(quote?.beneficiaryIdx ? 'tronSignBeneficiary' : 'tronSign', { asset, beneficiary: quote?.beneficiaryIdx })}</Button>}
    {submitted && !order && <p role="status">{t(busy ? 'common:loading' : 'topUpUncertain')}</p>}
    <Button disabled={busy} onClick={() => void run(false)}>{t(quote || order ? 'tronLookupAsset' : 'tronLookup', { asset })}</Button>
    {error !== undefined && <Failure error={error}/>}
    {order && <TronReceipt order={order}/>}
  </>;
}

export function TronReceipt({ order }: { order: TronDepositOrderData }) {
  const { t } = useTranslation();
  const idx = order.quoteIdx;
  const token = order.assetId === nileDepositUSDT;
  const asset = token ? t('tronFixtureUSDT') : 'TRX';
  return <>
    {order.beneficiaryIdx && order.state !== 'credited' && <p>{t('recipientIdx')} · {order.beneficiaryIdx}</p>}
    <p role="status">{t(order.state === 'credited' && order.beneficiaryIdx ? 'beneficiaryCredited' : labels[order.state as keyof typeof labels], { idx, amount: order.creditedUsd, beneficiary: order.beneficiaryIdx })}</p>
    {order.txId && <dl><dt>{t('tronDepositAsset')}</dt><dd>{asset}</dd><dt>{t('tronTx')}</dt><dd className="chain-address">{order.txId}</dd>
      {order.actualBandwidth !== undefined && <><dt>{t('tronActualBandwidth')}</dt><dd>{order.actualBandwidth}</dd></>}
      {token && order.actualFeeSun !== undefined && <><dt>{t('tronActualEnergy')}</dt><dd>{order.actualEnergy ?? 0}</dd></>}
      {order.actualFeeSun !== undefined && <><dt>{t('tronActualFee')}</dt><dd>{order.actualFeeSun} sun</dd></>}</dl>}
    {order.state === 'credited' && !order.beneficiaryIdx && <Link to="/records?kind=usd_balance">{t('viewAccountEntries')}</Link>}
  </>;
}
export function LastTronDeposit({ userIdx, payments }: { userIdx: string; payments?: BeneficiaryPaymentsData['items'] }) {
  const [idx, setIdx] = useState<string>();
  const forOther = payments !== undefined;
  useEffect(() => {
    let open = true;
    void nativeCatalog.get({ key: lastTronQuoteKey(userIdx, forOther) }).then(({ value }) => {
      if (open && value && /^[a-f0-9]{32}$/.test(value)) setIdx(value);
    }).catch(() => {});
    return () => { open = false; };
  }, [userIdx, forOther]);
  return idx && !payments?.some(p => p.quoteIdx === idx) ? <TronDepositOrder key={idx} idx={idx}/> : null;
}
