import { useState } from 'react';
import { Button } from 'antd';
import { decodeData } from '@dexwallet/api-client';
import type { MerchantBaseEthRefundPreviewData, MerchantOrderData } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { Failure, useAuth } from './auth';
import { useQuoteExpiry } from './refund-quote';

export function MerchantBaseETHRefund({ order, reload }: { order: MerchantOrderData; reload: () => void }) {
  const { t } = useTranslation(), { client } = useAuth();
  const [quote, setQuote] = useState<MerchantBaseEthRefundPreviewData>();
  const [busy, setBusy] = useState(false), [error, setError] = useState<unknown>();
  const expired = useQuoteExpiry(quote?.expiresAt);
  async function preview() {
    setBusy(true); setQuote(undefined); setError(undefined);
    try {
      const path = '/orders/' + encodeURIComponent(order.orderNo) + '/base-eth-refund-preview';
      const result = await client.request(path, decodeData<MerchantBaseEthRefundPreviewData>, { method: 'POST' });
      if (result.orderNo !== order.orderNo || result.paymentIdx !== order.paymentIdx) {
        reload();
        return;
      }
      setQuote(result);
    } catch (e) { setError(e); } finally { setBusy(false); }
  }
  return <section className="bo-form">
    <h2>{t('baseEthRefundTitle')}</h2>
    <p>{t('srEstimateOnly')}</p>
    {error !== undefined && <Failure error={error}/>}
    <Button onClick={preview} loading={busy}>{t('baseEthRefundPreview')}</Button>
    {quote && (expired ? <p role="status">{t('srExpired')}</p> : <>
      <dl className="merchant-summary">
        <div><dt>{t('srWallet')}</dt><dd>{quote.walletHint}</dd></div>
        <div><dt>{t('srOriginal')}</dt><dd>{quote.paidEth} ETH · {quote.originalUsdPerEth} USD/ETH</dd></div>
        <div><dt>{t('srOriginalFee')}</dt><dd>{quote.originalFeeEth} ETH</dd></div>
        <div><dt>{t('baseEthChange')}</dt><dd>{quote.changeEth} ETH</dd></div>
        <div><dt>{t('srOriginalPrincipal')}</dt><dd>{quote.principalEth} ETH · {quote.principalValueUsd} USD</dd></div>
        <div><dt>{t('srRate')}</dt><dd>{quote.refundUsdPerEth} USD/ETH</dd></div>
        <div><dt>{t('srNetworkEstimate')}</dt><dd>{quote.networkFeeEth} ETH · {quote.networkFeeUsd} USD</dd></div>
        <div><dt>{t('srCap')}</dt><dd>{quote.feeCapEth} ETH · {quote.feeCapUsd} USD</dd></div>
        <div><dt>{t('srUntil')}</dt><dd>{new Date(quote.expiresAt).toLocaleString()}</dd></div>
      </dl>
      <p>{t('baseEthRefundHint')}</p>
    </>)}
  </section>;
}
