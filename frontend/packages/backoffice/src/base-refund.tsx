import { useState } from 'react';
import { Button, Input, Popconfirm } from 'antd';
import { decodeData } from '@dexwallet/api-client';
import type {
  ApplyBaseEthRefundRequest, AuthorizeBaseRefundFeeRequest, BaseRefundData, BaseRefundFeeData,
  MerchantBaseEthRefundPreviewData, MerchantBaseUsdcRefundPreviewData, MerchantOrderData,
} from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { Failure, useAuth } from './auth';
import { useQuoteExpiry } from './refund-quote';
import { ChainRefundQueue } from './chain-refund-queue';

type Props = { order: MerchantOrderData; reload: () => void };

function RetryFee({ order, reload }: Props) {
  const { t } = useTranslation(), { client } = useAuth();
  const [quote, setQuote] = useState<BaseRefundFeeData>();
  const [busy, setBusy] = useState(false), [error, setError] = useState<unknown>();
  const expired = useQuoteExpiry(quote?.expiresAt);
  const path = '/orders/' + encodeURIComponent(order.orderNo) + '/base-refund-fee';
  async function preview() {
    setBusy(true); setError(undefined); setQuote(undefined);
    try {
      const q = await client.request(path + '-preview', decodeData<BaseRefundFeeData>, { method: 'POST' });
      if (q.paymentIdx !== order.paymentIdx || q.refundIdx !== order.refundIdx || q.payoutHash !== order.refundBaseHash ||
          q.previousCapEth !== order.refundFeeCapEth || q.refundUsdPerEth !== order.refundUsdPerEth) {
        reload();
        return;
      }
      setQuote(q);
    } catch (e) { setError(e); } finally { setBusy(false); }
  }
  async function authorize() {
    if (busy || !quote?.quoteIdx || Date.now() >= quote.expiresAt) return;
    const body: AuthorizeBaseRefundFeeRequest = {
      quoteIdx: quote.quoteIdx, paymentIdx: quote.paymentIdx, refundIdx: quote.refundIdx, payoutHash: quote.payoutHash,
      previousCapEth: quote.previousCapEth, feeCapEth: quote.feeCapEth, feeCapUsd: quote.feeCapUsd,
      addedEth: quote.addedEth, addedUsd: quote.addedUsd, refundUsdPerEth: quote.refundUsdPerEth,
    };
    setBusy(true); setError(undefined);
    try {
      await client.request(path, decodeData<MerchantOrderData>, { method: 'POST', body });
      setQuote(undefined); reload();
    } catch (e) { setError(e); } finally { setBusy(false); }
  }
  return <>
    <Button disabled={busy} onClick={preview}>{t('srRetryQuote')}</Button>
    {quote && (expired ? <p role="status">{t('srExpired')}</p> : quote.addedEth === '0' ? <p role="status">{t('srCovered')}</p> : <>
      <dl className="merchant-summary">
        <div><dt>{t('srAdded')}</dt><dd>{quote.addedEth} ETH · {quote.addedUsd} USD</dd></div>
        <div><dt>{t('srNewCap')}</dt><dd>{quote.feeCapEth} ETH · {quote.feeCapUsd} USD</dd></div>
        <div><dt>{t('srUntil')}</dt><dd>{new Date(quote.expiresAt).toLocaleString()}</dd></div>
      </dl>
      {!quote.quoteIdx ? <p role="status">{t('srShort', { amount: quote.shortfallUsd })}</p> : <>
        <p>{t('srIncreasePolicy')}</p>
        <Popconfirm key={quote.quoteIdx} title={t('srIncreaseConfirm')}
          description={order.orderNo + ' · +' + quote.addedEth + ' ETH · +' + quote.addedUsd + ' USD'}
          okText={t('srIncreaseOK')} cancelText={t('boCancel')} onConfirm={authorize}>
          <Button type="primary" disabled={busy}>{t('srIncrease')}</Button>
        </Popconfirm>
      </>}
    </>)}
    {error !== undefined && <Failure error={error}/>}
  </>;
}

type Terms = Partial<Record<'principalEth' | 'principalUsd' | 'refundUsdPerEth' | 'feeCapEth' | 'feeCapUsd' |
  'payoutHash' | 'merchantGasEth' | 'chargedFeeUsd', string | undefined>>;

function RefundTerms(row: Terms) {
  const { t } = useTranslation();
  return <>
    <div><dt>{t('srPrincipal')}</dt><dd>{row.principalEth} ETH · {row.principalUsd} USD</dd></div>
    <div><dt>{t('srRate')}</dt><dd>{row.refundUsdPerEth} USD/ETH</dd></div>
    <div><dt>{t('srCap')}</dt><dd>{row.feeCapEth} ETH · {row.feeCapUsd} USD</dd></div>
    {row.payoutHash && <div><dt>{t('baseRefundHash')}</dt><dd>{row.payoutHash}</dd></div>}
    {row.merchantGasEth && <div><dt>{t('srUsed')}</dt><dd>{row.merchantGasEth} ETH</dd></div>}
    {row.chargedFeeUsd && <div><dt>{t('srCharged')}</dt><dd>{row.chargedFeeUsd} USD</dd></div>}
  </>;
}

export function BaseRefundQueue() {
  const { t } = useTranslation();
  return <ChainRefundQueue<BaseRefundData> queue="/base-refunds" title={t('baseRefundQueue')}
    quantity={row => row.principalEth + ' ETH'} details={row => <>
      <div><dt>{t('basePaymentHash')}</dt><dd>{row.paymentHash}</dd></div>
      <RefundTerms {...row}/>
    </>}/>;
}

type Preview = MerchantBaseEthRefundPreviewData | MerchantBaseUsdcRefundPreviewData;

function Estimate({ quote }: { quote: Preview }) {
  const { t } = useTranslation();
  const usdc = 'principalUsdc' in quote;
  const symbol = usdc ? 'USDC' : 'ETH';
  return <dl className="merchant-summary">
    <div><dt>{t('srWallet')}</dt><dd>{quote.walletHint}</dd></div>
    {usdc && <div><dt>{t('baseUsdcContract')}</dt><dd>{quote.contract}</dd></div>}
    <div><dt>{t('srOriginal')}</dt><dd>{usdc ? quote.paidUsdc : quote.paidEth} {symbol} · {usdc ? quote.originalUsdPerUsdc : quote.originalUsdPerEth} USD/{symbol}</dd></div>
    <div><dt>{t('srOriginalFee')}</dt><dd>{usdc ? quote.originalFeeUsdc : quote.originalFeeEth} {symbol}</dd></div>
    <div><dt>{t('baseEthChange')}</dt><dd>{usdc ? quote.changeUsdc : quote.changeEth} {symbol}</dd></div>
    <div><dt>{t('srOriginalPrincipal')}</dt><dd>{usdc ? quote.principalUsdc : quote.principalEth} {symbol} · {quote.principalValueUsd} USD</dd></div>
    {usdc && <div><dt>{t('srTokenRate')}</dt><dd>{quote.refundUsdPerUsdc} USD/USDC</dd></div>}
    <div><dt>{t(usdc ? 'baseGasRate' : 'srRate')}</dt><dd>{quote.refundUsdPerEth} USD/ETH</dd></div>
    <div><dt>{t('srNetworkEstimate')}</dt><dd>{quote.networkFeeEth} ETH · {quote.networkFeeUsd} USD</dd></div>
    <div><dt>{t('srCap')}</dt><dd>{quote.feeCapEth} ETH · {quote.feeCapUsd} USD</dd></div>
    {!usdc && <>
      <div><dt>{t('baseEthDebit')}</dt><dd>{quote.principalUsd} USD + {quote.feeBudgetUsd} USD</dd></div>
      <div><dt>{t('srTotal')}</dt><dd>{quote.estimatedDebitUsd} USD</dd></div>
      <div><dt>{t('srAvailable')}</dt><dd>{quote.availableUsd} USD</dd></div>
    </>}
    <div><dt>{t('srUntil')}</dt><dd>{new Date(quote.expiresAt).toLocaleString()}</dd></div>
  </dl>;
}

export function MerchantBaseRefund({ order, reload }: Props) {
  const { t } = useTranslation(), { client } = useAuth();
  const [reason, setReason] = useState('');
  const [quote, setQuote] = useState<Preview>();
  const usdc = !!order.baseUsdcRefundPreviewAvailable;
  const [busy, setBusy] = useState(false), [error, setError] = useState<unknown>();
  const expired = useQuoteExpiry(quote?.expiresAt);
  async function preview() {
    setBusy(true); setQuote(undefined); setError(undefined);
    try {
      const path = '/orders/' + encodeURIComponent(order.orderNo) + (usdc ? '/base-usdc-refund-preview' : '/base-eth-refund-preview');
      const result = await client.request(path, decodeData<Preview>, { method: 'POST' });
      if (result.orderNo !== order.orderNo || result.paymentIdx !== order.paymentIdx || usdc !== ('principalUsdc' in result)) {
        reload();
        return;
      }
      setQuote(result);
    } catch (e) { setError(e); } finally { setBusy(false); }
  }
  async function apply() {
    if (busy || !quote || 'principalUsdc' in quote || !quote.quoteIdx || !reason.trim() || Date.now() >= quote.expiresAt) return;
    const body: ApplyBaseEthRefundRequest = {
      quoteIdx: quote.quoteIdx, paymentIdx: quote.paymentIdx, principalEth: quote.principalEth, principalUsd: quote.principalUsd,
      refundUsdPerEth: quote.refundUsdPerEth, feeCapEth: quote.feeCapEth, feeBudgetUsd: quote.feeBudgetUsd, reason,
    };
    setBusy(true); setError(undefined);
    try {
      const path = '/orders/' + encodeURIComponent(order.orderNo) + '/base-eth-refund';
      await client.request(path, decodeData<MerchantOrderData>, { method: 'POST', body });
      setQuote(undefined); reload();
    } catch (e) { setError(e); } finally { setBusy(false); }
  }
  return <section className="bo-form">
    <h2>{t(usdc ? 'baseUsdcRefundTitle' : 'baseEthRefundTitle')}</h2>
    {usdc && <p>{t('srEstimateOnly')}</p>}
    {order.refundEth && <dl className="merchant-summary">
      <div><dt>{t('rfId')}</dt><dd>{order.refundIdx}</dd></div>
      <div><dt>{t('rfState')}</dt><dd>{t('rf_' + order.refundState)}</dd></div>
      <RefundTerms principalEth={order.refundEth} principalUsd={order.refundAmountUsd} refundUsdPerEth={order.refundUsdPerEth}
        feeCapEth={order.refundFeeCapEth} feeCapUsd={order.refundFeeCapUsd} payoutHash={order.refundBaseHash}
        merchantGasEth={order.refundMerchantGasEth} chargedFeeUsd={order.refundChargedFeeUsd}/>
      <div><dt>{t('rfReason')}</dt><dd>{order.refundReason}</dd></div>
      {order.reviewReason && <div><dt>{t('moReviewReason')}</dt><dd>{order.reviewReason}</dd></div>}
    </dl>}
    {!usdc && (!order.refundBaseHash || order.refundState === 'paying') && <p>{t('srStage')}</p>}
    {order.refundEnabled && order.refundBaseHash && (order.refundState === 'retry_ready' || order.refundState === 'exhausted') &&
      <RetryFee order={order} reload={reload}/>}
    {error !== undefined && <Failure error={error}/>}
    {(order.baseEthRefundPreviewAvailable || usdc) && <Button onClick={preview} disabled={busy}>{t(usdc ? 'baseUsdcRefundPreview' : 'baseEthRefundPreview')}</Button>}
    {quote && (expired ? <p role="status">{t('srExpired')}</p> : <>
      <Estimate quote={quote}/>
      {'principalUsdc' in quote ? <p>{t('baseUsdcRefundHint')}</p> : <>
        <p>{t('baseEthRefundHint')} {t('baseGasNote')}</p>
        <p>{t('srPolicy')}</p>
        {!quote.quoteIdx ? <p role="status">{quote.principalUsd === '0.00' ? t('srMinimum') : t('srShort', { amount: quote.shortfallUsd })}</p> : <>
          <label>{t('rfReason')}<Input.TextArea maxLength={512} disabled={busy} value={reason} onChange={e => setReason(e.target.value)}/></label>
          <Popconfirm key={quote.quoteIdx} title={t('srConfirm')}
            description={order.orderNo + ' · ' + quote.principalEth + ' ETH → ' + quote.walletHint + ' · ' + quote.estimatedDebitUsd + ' USD'}
            okText={t('rfSubmit')} cancelText={t('boCancel')} onConfirm={apply}>
            <Button type="primary" disabled={!reason.trim() || busy}>{t('rfApply')}</Button>
          </Popconfirm>
        </>}
      </>}
    </>)}
  </section>;
}
