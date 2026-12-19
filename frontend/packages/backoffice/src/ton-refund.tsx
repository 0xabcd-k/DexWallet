import { useState } from 'react';
import { Button, Input, Popconfirm } from 'antd';
import { decodeData } from '@dexwallet/api-client';
import type { ApplyTonRefundRequest, ApplyTonUsdtRefundRequest, AuthorizeTonRefundFeeRequest, TonRefundFeeData, TonRefundData, MerchantOrderData, MerchantTonRefundPreviewData, MerchantTonUsdtRefundPreviewData } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { Failure, useAuth } from './auth';
import { useQuoteExpiry } from './refund-quote';

import { ChainRefundQueue } from './chain-refund-queue';

type Props = { order: MerchantOrderData; reload: () => void };

function RetryFee({ order, reload }: Props) {
  const { t } = useTranslation(), { client } = useAuth();
  const [quote, setQuote] = useState<TonRefundFeeData>();
  const [busy, setBusy] = useState(false), [error, setError] = useState<unknown>();
  const expired = useQuoteExpiry(quote?.expiresAt);
  const path = '/orders/' + encodeURIComponent(order.orderNo) + '/ton-refund-fee';
  async function preview() {
    setBusy(true); setError(undefined); setQuote(undefined);
    try {
      const q = await client.request(path + '-preview', decodeData<TonRefundFeeData>, { method: 'POST' });
      if (q.paymentIdx !== order.paymentIdx || q.refundIdx !== order.refundIdx || (q.bodyHash ?? '') !== (order.refundTonBodyHash ?? '') ||
          q.previousCapTon !== order.refundFeeCapTon || q.previousFundingTon !== order.refundFundingCapTon || q.refundUsdPerTon !== order.refundUsdPerTon) {
        reload();
        return;
      }
      setQuote(q);
    } catch (e) { setError(e); } finally { setBusy(false); }
  }
  async function authorize() {
    if (busy || !quote?.quoteIdx || Date.now() >= quote.expiresAt) return;
    const body: AuthorizeTonRefundFeeRequest = {
      quoteIdx: quote.quoteIdx, paymentIdx: quote.paymentIdx, refundIdx: quote.refundIdx, bodyHash: quote.bodyHash ?? '',
      previousCapTon: quote.previousCapTon, feeCapTon: quote.feeCapTon, feeCapUsd: quote.feeCapUsd,
      ...(quote.previousFundingTon && quote.fundingCapTon && quote.addedFundingTon ? {
        previousFundingTon: quote.previousFundingTon, fundingCapTon: quote.fundingCapTon, addedFundingTon: quote.addedFundingTon,
      } : {}),
      addedTon: quote.addedTon, addedUsd: quote.addedUsd, refundUsdPerTon: quote.refundUsdPerTon,
    };
    setBusy(true); setError(undefined);
    try {
      await client.request(path, decodeData<MerchantOrderData>, { method: 'POST', body });
      setQuote(undefined); reload();
    } catch (e) { setError(e); } finally { setBusy(false); }
  }
  return <>
    <Button disabled={busy} onClick={preview}>{t(order.refundState === 'approved' ? 'tonCheckFee' : 'srRetryQuote')}</Button>
    {quote && (expired ? <p role="status">{t('srExpired')}</p> : quote.addedTon === '0' && (quote.addedFundingTon ?? '0') === '0' ? <p role="status">{t('srCovered')}</p> : <>
      <dl className="merchant-summary">
        {quote.fundingCapTon ? <>
          <div><dt>{t('tonRfExtra')}</dt><dd>{quote.addedUsd} USD</dd></div>
          <div><dt>{t('tonRfAddGas')}</dt><dd>{quote.addedTon} TON</dd></div>
          <div><dt>{t('tonRfAddFunding')}</dt><dd>{quote.addedFundingTon} TON</dd></div>
          <div><dt>{t('srNewCap')}</dt><dd>{quote.feeCapTon} TON</dd></div>
          <div><dt>{t('tonRfFundingCap')}</dt><dd>{quote.fundingCapTon} TON</dd></div>
          <div><dt>{t('tonRfBudget')}</dt><dd>{quote.feeCapUsd} USD</dd></div>
        </> : <>
          <div><dt>{t('srAdded')}</dt><dd>{quote.addedTon} TON · {quote.addedUsd} USD</dd></div>
          <div><dt>{t('srNewCap')}</dt><dd>{quote.feeCapTon} TON · {quote.feeCapUsd} USD</dd></div>
        </>}
        <div><dt>{t('srUntil')}</dt><dd>{new Date(quote.expiresAt).toLocaleString()}</dd></div>
      </dl>
      {!quote.quoteIdx ? <p role="status">{t('srShort', { amount: quote.shortfallUsd })}</p> : <>
        <p>{t('srIncreasePolicy')} {quote.fundingCapTon && t('tonRfLimits')}</p>
        <Popconfirm key={quote.quoteIdx} title={t(quote.fundingCapTon ? 'srBudgetConfirm' : 'srIncreaseConfirm')}
          description={order.orderNo + ' · +' + quote.addedTon + ' TON' +
            (quote.fundingCapTon ? ' · ' + t('tonRfAddFunding') + ' +' + quote.addedFundingTon + ' TON' : '') + ' · +' + quote.addedUsd + ' USD'}
          okText={t('srIncreaseOK')} cancelText={t('boCancel')} onConfirm={authorize}>
          <Button type="primary" disabled={busy}>{t(quote.fundingCapTon ? 'srBudgetIncrease' : 'srIncrease')}</Button>
        </Popconfirm>
      </>}
    </>)}
    {error !== undefined && <Failure error={error}/>}
  </>;
}

type Terms = Partial<Record<'balanceUsd' | 'principalUsdt' | 'refundUsdPerUsdt' | 'fundingCapTon' | 'fundingTon' | 'principalTon' | 'principalUsd' | 'refundUsdPerTon' | 'feeCapTon' | 'feeCapUsd' |
  'bodyHash' | 'receiveHash' | 'merchantGasTon' | 'chargedFeeUsd', string | undefined>>;

function RefundTerms(row: Terms) {
  const { t } = useTranslation();
  return <>
    {row.balanceUsd && <div><dt>{t('srBalance')}</dt><dd>{row.balanceUsd} USD</dd></div>}
    <div><dt>{t('srPrincipal')}</dt><dd>{row.principalUsdt ? row.principalUsdt + ' ' + t('srTestUsdt') : row.principalTon + ' TON'} · {row.principalUsd} USD</dd></div>
    {row.principalUsdt ? <>
      <div><dt>{t('srRate')}</dt><dd>{row.refundUsdPerUsdt} USD/USDT</dd></div>
      <div><dt>{t('baseGasRate')}</dt><dd>{row.refundUsdPerTon} USD/TON</dd></div>
      <div><dt>{t('srCap')}</dt><dd>{row.feeCapTon} TON</dd></div>
      <div><dt>{t('tonRfFundingCap')}</dt><dd>{row.fundingCapTon} TON</dd></div>
      <div><dt>{t('tonRfBudget')}</dt><dd>{row.feeCapUsd} USD</dd></div>
      {row.fundingTon && <div><dt>{t('tonRfFunding')}</dt><dd>{row.fundingTon} TON</dd></div>}
    </> : <>
      <div><dt>{t('srRate')}</dt><dd>{row.refundUsdPerTon} USD/TON</dd></div>
      <div><dt>{t('srCap')}</dt><dd>{row.feeCapTon} TON · {row.feeCapUsd} USD</dd></div>
    </>}
    {row.bodyHash && <div><dt>{t('tonBodyHash')}</dt><dd>{row.bodyHash}</dd></div>}
    {row.receiveHash && <div><dt>{t('tonReceiveHash')}</dt><dd>{row.receiveHash}</dd></div>}
    {row.merchantGasTon && <div><dt>{t('srUsed')}</dt><dd>{row.merchantGasTon} TON</dd></div>}
    {row.chargedFeeUsd && <div><dt>{t('srCharged')}</dt><dd>{row.chargedFeeUsd} USD</dd></div>}
  </>;
}

export function TonRefundQueue() {
  const { t } = useTranslation();
  return <ChainRefundQueue<TonRefundData> queue="/ton-refunds" title={t('tonRefundQueue')}
    quantity={row => row.principalUsdt ? row.principalUsdt + ' ' + t('srTestUsdt') : row.principalTon + ' TON'} details={row => <>
      <div><dt>{t('basePaymentHash')}</dt><dd>{row.paymentHash}</dd></div>
      <RefundTerms {...row}/>
    </>}/>;
}

type TonEstimates = {
  'ton-refund-preview': MerchantTonRefundPreviewData;
  'ton-usdt-refund-preview': MerchantTonUsdtRefundPreviewData;
};

function useTonEstimate<K extends keyof TonEstimates>(order: MerchantOrderData, reload: () => void, route: K) {
  const { client } = useAuth();
  const [quote, setQuote] = useState<TonEstimates[K]>();
  const [busy, setBusy] = useState(false), [error, setError] = useState<unknown>();
  const expired = useQuoteExpiry(quote?.expiresAt);
  async function preview() {
    setBusy(true); setError(undefined); setQuote(undefined);
    try {
      const path = '/orders/' + encodeURIComponent(order.orderNo) + '/' + route;
      const result = await client.request(path, decodeData<TonEstimates[K]>, { method: 'POST' });
      if (result.orderNo !== order.orderNo || !result.paymentIdx || result.paymentIdx !== order.paymentIdx ||
          (order.paidMethod === 'combined') !== !!result.balanceUsd) {
        reload();
        return;
      }
      setQuote(result);
    } catch (e) { setError(e); } finally { setBusy(false); }
  }
  return { client, quote, setQuote, busy, setBusy, error, setError, expired, preview };
}

function RefundStatus({ order, reload }: Props) {
  const { t } = useTranslation();
  return <>
    <dl className="merchant-summary">
      <div><dt>{t('rfId')}</dt><dd>{order.refundIdx}</dd></div>
      <div><dt>{t('rfState')}</dt><dd>{t('rf_' + order.refundState)}</dd></div>
      <RefundTerms principalUsdt={order.refundTonUsdt} refundUsdPerUsdt={order.refundTonUsdPerUsdt}
        fundingCapTon={order.refundFundingCapTon} fundingTon={order.refundFundingTon}
        balanceUsd={order.refundBalanceUsd} principalTon={order.refundTon} principalUsd={order.refundChainUsd ?? order.refundAmountUsd} refundUsdPerTon={order.refundUsdPerTon}
        feeCapTon={order.refundFeeCapTon} feeCapUsd={order.refundFeeCapUsd} bodyHash={order.refundTonBodyHash}
        receiveHash={order.refundTonHash} merchantGasTon={order.refundMerchantGasTon} chargedFeeUsd={order.refundChargedFeeUsd}/>
      <div><dt>{t('rfReason')}</dt><dd>{order.refundReason}</dd></div>
      {order.reviewReason && <div><dt>{t('moReviewReason')}</dt><dd>{order.reviewReason}</dd></div>}
    </dl>
    {order.refundState !== 'refunded' && order.refundState !== 'rejected' && <p>{t('srStage')}</p>}
    {order.refundEnabled && <RetryFee order={order} reload={reload}/>}
  </>;
}

export function MerchantTonUsdtRefund({ order, reload }: Props) {
  const { t } = useTranslation();
  const [reason, setReason] = useState('');
  const { client, quote, setQuote, busy, setBusy, error, setError, expired, preview } = useTonEstimate(order, reload, 'ton-usdt-refund-preview');
  async function apply() {
    if (busy || !quote?.executionEnabled || !quote.quoteIdx || !reason.trim() || Date.now() >= quote.expiresAt ||
        !quote.principalUsd || !quote.feeBudgetUsd || !quote.feeCapTon || !quote.fundingCapTon) return;
    const body: ApplyTonUsdtRefundRequest = {
      ...(quote.balanceUsd && { balanceUsd: quote.balanceUsd }),
      quoteIdx: quote.quoteIdx, paymentIdx: quote.paymentIdx, principalUsdt: quote.principalUsdt, principalUsd: quote.principalUsd,
      refundUsdPerUsdt: quote.refundUsdPerUsdt, refundUsdPerTon: quote.refundUsdPerTon,
      feeCapTon: quote.feeCapTon, fundingCapTon: quote.fundingCapTon, feeBudgetUsd: quote.feeBudgetUsd, reason,
    };
    setBusy(true); setError(undefined);
    try {
      await client.request('/orders/' + encodeURIComponent(order.orderNo) + '/ton-usdt-refund', decodeData<MerchantOrderData>, { method: 'POST', body });
      setQuote(undefined); reload();
    } catch (e) { setError(e); } finally { setBusy(false); }
  }
  return <section className="bo-form">
    <h2>{t(order.paidMethod === 'combined' ? 'tonCombinedUsdtRefundTitle' : 'tonUsdtRfTitle')}</h2>
    {order.paidMethod === 'combined' && <p>{t('srCombinedTerms', { asset: t('srTestUsdt') })}</p>}
    {order.refundTonUsdt && <RefundStatus order={order} reload={reload}/>}
    {order.tonUsdtRefundPreviewAvailable && <Button onClick={preview} disabled={busy}>{t('tonUsdtRfEstimate')}</Button>}
    {error !== undefined && <Failure error={error}/>}
    {quote && (expired ? <p role="status">{t('srExpired')}</p> : <>
      {!quote.executionEnabled && <p>{t('srEstimateOnly')}</p>}
      <dl className="merchant-summary">
        <div><dt>{t('srWallet')}</dt><dd>{quote.walletHint}</dd></div>
        {quote.balanceUsd && <div><dt>{t('srBalance')}</dt><dd>{quote.balanceUsd} USD</dd></div>}
        <div><dt>{t('tonUsdtRfMaster')}</dt><dd>{quote.master}</dd></div>
        <div><dt>{t('srOriginal')}</dt><dd>{quote.paidUsdt} {t('srTestUsdt')} · {quote.originalUsdPerUsdt} USD/USDT</dd></div>
        <div><dt>{t('srOriginalFee')}</dt><dd>{quote.originalFeeUsdt} {t('srTestUsdt')}</dd></div>
        <div><dt>{t('tonUsdtRfPaid')}</dt><dd>{quote.walletPaidTon} TON</dd></div>
        <div><dt>{t('baseEthChange')}</dt><dd>{quote.changeUsdt} {t('srTestUsdt')}</dd></div>
        <div><dt>{t('srOriginalPrincipal')}</dt><dd>{quote.principalUsdt} {t('srTestUsdt')} · {quote.principalValueUsd} USD</dd></div>
        <div><dt>{t('srRate')}</dt><dd>{quote.refundUsdPerUsdt} USD/USDT</dd></div>
        <div><dt>{t('baseGasRate')}</dt><dd>{quote.refundUsdPerTon} USD/TON</dd></div>
        <div><dt>{t('srNetworkEstimate')}</dt><dd>{quote.networkFeeTon} TON · {quote.networkFeeUsd} USD</dd></div>
        <div><dt>{t('tonUsdtRfFunding')}</dt><dd>{quote.accountFundingTon} TON · {quote.accountFundingUsd} USD</dd></div>
        <div><dt>{t('tonUsdtRfTotal')}</dt><dd>{quote.estimatedDebitUsd} USD</dd></div>
        <div><dt>{t('srAvailable')}</dt><dd>{quote.availableUsd} USD</dd></div>
        <div><dt>{t('srUntil')}</dt><dd>{new Date(quote.expiresAt).toLocaleString()}</dd></div>
      </dl>
      {quote.firstReceipt && <p>{t('tonUsdtRfFirst')}</p>}
      {!quote.executionEnabled && (quote.maxShortfallUsd ?? quote.shortfallUsd) !== '0.00' &&
        <p role="status">{t('srShort', { amount: quote.maxShortfallUsd ?? quote.shortfallUsd })}</p>}
      <p>{t(quote.balanceUsd ? 'tonCombinedUsdtNote' : 'tonUsdtRfNote')}</p>
      {(quote.executionEnabled || quote.balanceUsd) && <>
        <dl className="merchant-summary">
          <div><dt>{t('srCap')}</dt><dd>{quote.feeCapTon} TON</dd></div>
          <div><dt>{t('tonRfFundingCap')}</dt><dd>{quote.fundingCapTon} TON</dd></div>
          <div><dt>{t('baseEthDebit')}</dt><dd>{quote.balanceUsd && quote.balanceUsd + ' USD + '}{quote.principalUsd} USD + {quote.feeBudgetUsd} USD</dd></div>
          <div><dt>{t('srTotal')}</dt><dd>{quote.maxDebitUsd} USD</dd></div>
        </dl>
        <p>{t('srPolicy')} {t('tonRfLimits')}</p>
      </>}
      {quote.executionEnabled && <>
        {!quote.quoteIdx ? <p role="status">{quote.principalUsd === '0.00' ? t('srMinimum') : t('srShort', { amount: quote.maxShortfallUsd ?? quote.shortfallUsd })}</p> : <>
          <label>{t('rfReason')}<Input.TextArea maxLength={512} disabled={busy} value={reason} onChange={e => setReason(e.target.value)}/></label>
          <Popconfirm key={quote.quoteIdx} title={t('srConfirm')}
            description={<>{quote.balanceUsd && <>{t('srBalance')} · {quote.balanceUsd} USD<br/></>}
              {order.orderNo} · {quote.principalUsdt} {t('srTestUsdt')} → {quote.walletHint}<br/>
              {t('srCap')} {quote.feeCapTon} TON · {t('tonRfFundingCap')} {quote.fundingCapTon} TON · {quote.maxDebitUsd} USD</>}
            okText={t('rfSubmit')} cancelText={t('boCancel')} onConfirm={apply}>
            <Button type="primary" disabled={!reason.trim() || busy}>{t('rfApply')}</Button>
          </Popconfirm>
        </>}
      </>}
    </>)}
  </section>;
}

export function MerchantTonRefund({ order, reload }: Props) {
  const [reason, setReason] = useState('');
  const { t } = useTranslation();
  const { client, quote, setQuote, busy, setBusy, error, setError, expired, preview } = useTonEstimate(order, reload, 'ton-refund-preview');
  async function apply() {
    if (busy || !quote?.executionEnabled || !quote.quoteIdx || !reason.trim() || Date.now() >= quote.expiresAt) return;
    const body: ApplyTonRefundRequest = {
      ...(quote.balanceUsd && { balanceUsd: quote.balanceUsd }),
      quoteIdx: quote.quoteIdx, paymentIdx: quote.paymentIdx, principalTon: quote.principalTon, principalUsd: quote.principalUsd,
      refundUsdPerTon: quote.refundUsdPerTon, feeCapTon: quote.feeCapTon, feeBudgetUsd: quote.feeBudgetUsd, reason,
    };
    setBusy(true); setError(undefined);
    try {
      await client.request('/orders/' + encodeURIComponent(order.orderNo) + '/ton-refund', decodeData<MerchantOrderData>, { method: 'POST', body });
      setQuote(undefined); reload();
    } catch (e) { setError(e); } finally { setBusy(false); }
  }
  return <section className="bo-form">
    <h2>{t(order.paidMethod === 'combined' ? 'tonCombinedRefundTitle' : 'tonRefundTitle')}</h2>
    {order.paidMethod === 'combined' && <p>{t('srCombinedTerms', { asset: 'TON' })}</p>}
    {order.refundTon && <RefundStatus order={order} reload={reload}/>}
    {order.tonRefundPreviewAvailable && <Button onClick={preview} disabled={busy}>{t('tonRefundPreview')}</Button>}
    {error !== undefined && <Failure error={error}/>}
    {quote && (expired ? <p role="status">{t('srExpired')}</p> : <>
      {!quote.executionEnabled && <p>{t('srEstimateOnly')}</p>}
      <dl className="merchant-summary">
        <div><dt>{t('srWallet')}</dt><dd>{quote.walletHint}</dd></div>
        {quote.balanceUsd && <div><dt>{t('srBalance')}</dt><dd>{quote.balanceUsd} USD</dd></div>}
        <div><dt>{t('srOriginal')}</dt><dd>{quote.paidTon} TON · {quote.originalUsdPerTon} USD/TON</dd></div>
        <div><dt>{t('srOriginalFee')}</dt><dd>{quote.originalFeeTon} TON</dd></div>
        <div><dt>{t('baseEthChange')}</dt><dd>{quote.changeTon} TON</dd></div>
        <div><dt>{t('srRate')}</dt><dd>{quote.refundUsdPerTon} USD/TON</dd></div>
        <div><dt>{t('srOriginalPrincipal')}</dt><dd>{quote.principalTon} TON · {quote.principalValueUsd} USD</dd></div>
        <div><dt>{t('tonRefundSend')}</dt><dd>{quote.sentTon} TON</dd></div>
        <div><dt>{t('tonRefundGain')}</dt><dd>{quote.estimatedGainTon} TON</dd></div>
        <div><dt>{t('srNetworkEstimate')}</dt><dd>{quote.networkFeeTon} TON · {quote.networkFeeUsd} USD</dd></div>
        <div><dt>{t('tonRefundRecipientFee')}</dt><dd>{quote.recipientFeeTon} TON</dd></div>
        <div><dt>{t('srCap')}</dt><dd>{quote.feeCapTon} TON · {quote.feeCapUsd} USD</dd></div>
        <div><dt>{t('srUntil')}</dt><dd>{new Date(quote.expiresAt).toLocaleString()}</dd></div>
      </dl>
      <p>{t('tonRefundNote')}</p>
      {quote.balanceUsd && !quote.executionEnabled && <p>{t('tonRefundCost')}</p>}
      {(quote.executionEnabled || quote.balanceUsd) && (
        <dl className="merchant-summary">
          <div><dt>{t('baseEthDebit')}</dt><dd>{quote.balanceUsd && quote.balanceUsd + ' USD + '}{quote.principalUsd} USD + {quote.feeBudgetUsd} USD</dd></div>
          <div><dt>{t('srTotal')}</dt><dd>{quote.estimatedDebitUsd} USD</dd></div>
          <div><dt>{t('srAvailable')}</dt><dd>{quote.availableUsd} USD</dd></div>
        </dl>
      )}
      {quote.executionEnabled && <>
        <p>{t('srPolicy')} {t('tonRefundCost')}</p>
        {!quote.quoteIdx ? <p role="status">{quote.principalUsd === '0.00' ? t('srMinimum') : t('srShort', { amount: quote.shortfallUsd })}</p> : <>
          <label>{t('rfReason')}<Input.TextArea maxLength={512} disabled={busy} value={reason} onChange={e => setReason(e.target.value)}/></label>
          <Popconfirm key={quote.quoteIdx} title={t('srConfirm')}
            description={<>{quote.balanceUsd && <>{t('srBalance')} · {quote.balanceUsd} USD<br/></>}
              {order.orderNo} · {quote.principalTon} TON → {quote.walletHint} · {quote.estimatedDebitUsd} USD</>}
            okText={t('rfSubmit')} cancelText={t('boCancel')} onConfirm={apply}>
            <Button type="primary" disabled={!reason.trim() || busy}>{t('rfApply')}</Button>
          </Popconfirm>
        </>}
      </>}
    </>)}
  </section>;
}
