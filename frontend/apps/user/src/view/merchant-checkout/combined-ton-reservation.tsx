import { useEffect, useState } from 'react';
import { decodeData } from '@dexwallet/api-client';
import type { MerchantCheckoutData, MerchantCombinedTonPreviewData } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { userRequest } from '../../api/account';
import { nativeCatalog, nativeVault } from '../../app/native/local-wallet/bridge';
import { listWalletRecords } from '../../app/native/local-wallet/repository';
import { Failure } from '../../auth/context';
import { validateCombinedTon } from './combined-ton';
import { TonFeeConsent } from './ton-fees';

export default function CombinedTonReservation({ row, userIdx, refresh }: { row: MerchantCheckoutData; userIdx: string; refresh: () => void }) {
  const { t } = useTranslation();
  const [error, setError] = useState<unknown>();
  const [payment, setPayment] = useState<{ quote: MerchantCombinedTonPreviewData; walletId: string }>();
  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    async function restore() {
      const quoteIdx = row.combinedTonReservedQuoteIdx;
      const [q, wallets] = await Promise.all([
        userRequest('/v1/user/merchant-checkout/prepare-combined-ton-signing', decodeData<MerchantCombinedTonPreviewData>,
          { method: 'POST', body: { shareToken: row.shareToken, quoteIdx }, signal }),
        listWalletRecords(userIdx, nativeCatalog, nativeVault),
      ]);
      signal.throwIfAborted();
      if (!quoteIdx || !row.combinedTonBalanceUsd || q.quoteIdx !== quoteIdx || q.orderIdx !== row.idx || q.insufficientUsd ||
          !Number.isSafeInteger(q.expiresAt) || q.expiresAt <= Date.now() || q.expiresAt > row.expiresAt) throw new Error('Invalid TON reservation');
      validateCombinedTon(q, row.amountUsd, row.combinedTonBalanceUsd, true);
      const wallet = wallets.find(w => w.available && w.state === 'ready' && w.tonVersion === 'v5r1' &&
        w.accounts.some(a => a.network === 'ton-testnet' && a.address === q.walletAddress));
      setPayment({ quote: q, walletId: wallet?.walletId ?? '' });
    }
    void restore().catch(e => { if (!signal.aborted) setError(e); });
    return () => controller.abort();
  }, [row, userIdx]);
  if (!payment) return error ? <Failure error={error}/> : <p role="status">{t('common:loading')}</p>;
  const { quote, walletId } = payment;
  return <section>
    <p className="chain-address">{quote.walletAddress}</p>
    <dl>
      <dt>{t('combinedChainShare', { asset: 'TON' })}</dt><dd>{quote.chainUsd} USD</dd>
      <dt>1 TON</dt><dd>{quote.usdPerTon} USD</dd>
      <dt>{t('combinedWalletPrincipal')}</dt><dd>{quote.principalTon} TON</dd>
      <dt>{t('tonMerchantGasBudget')}</dt><dd>{quote.gasBudgetTon} TON</dd>
      <dt>{t('combinedWalletTotal', { asset: 'TON' })}</dt><dd>{quote.totalTon} TON</dd>
      <dt>{t('tonMerchantFailureBudget')}</dt><dd>{quote.failureBudgetUsd} USD</dd>
      <dt>{t('tonMerchantChangeBudget')}</dt><dd>{quote.changeBudgetUsd} USD</dd>
      <dt>{t('combinedRequiredUsd')}</dt><dd>{quote.requiredUsd} USD</dd>
    </dl>
    <TonFeeConsent reserved quote={quote} token={row.shareToken} userIdx={userIdx} walletId={walletId} refresh={refresh}/>
  </section>;
}
