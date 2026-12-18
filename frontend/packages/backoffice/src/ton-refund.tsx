import { useState } from 'react';
import { Button } from 'antd';
import { decodeData } from '@dexwallet/api-client';
import type { MerchantOrderData, MerchantTonRefundPreviewData } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { Failure, useAuth } from './auth';
import { useQuoteExpiry } from './refund-quote';

export function MerchantTonRefund({ order, reload }: { order: MerchantOrderData; reload: () => void }) {
  const { t } = useTranslation(), { client } = useAuth();
  const [quote, setQuote] = useState<MerchantTonRefundPreviewData>();
  const [busy, setBusy] = useState(false), [error, setError] = useState<unknown>();
  const expired = useQuoteExpiry(quote?.expiresAt);
  async function preview() {
    setBusy(true); setError(undefined); setQuote(undefined);
    try {
      const path = '/orders/' + encodeURIComponent(order.orderNo) + '/ton-refund-preview';
      const result = await client.request(path, decodeData<MerchantTonRefundPreviewData>, { method: 'POST' });
      if (result.orderNo !== order.orderNo || !result.paymentIdx || result.paymentIdx !== order.paymentIdx) {
        reload();
        return;
      }
      setQuote(result);
    } catch (e) { setError(e); } finally { setBusy(false); }
  }
  return <section>
    <Button onClick={preview} loading={busy}>{t('tonRefundPreview')}</Button>
    {error !== undefined && <Failure error={error}/>}
    {quote && (expired ? <p role="status">{t('srExpired')}</p> : <>
      <p>{t('srEstimateOnly')}</p>
      <dl className="merchant-summary">
        <div><dt>{t('srWallet')}</dt><dd>{quote.walletHint}</dd></div>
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
    </>)}
  </section>;
}
