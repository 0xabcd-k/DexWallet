import { useEffect, useState } from 'react';
import { decodeData } from '@dexwallet/api-client';
import type { MerchantCheckoutData, MerchantCombinedTonPreviewData, MerchantCombinedTonUsdtPreviewData } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { userRequest } from '../../api/account';
import { nativeCatalog, nativeVault } from '../../app/native/local-wallet/bridge';
import { listWalletRecords } from '../../app/native/local-wallet/repository';
import { Failure } from '../../auth/context';
import { validateCombinedTon, validateCombinedTonUsdt } from './combined-ton';
import { TonFeeConsent } from './ton-fees';

type Reservation = MerchantCombinedTonPreviewData | MerchantCombinedTonUsdtPreviewData;

export default function CombinedTonReservation({ row, userIdx, refresh }: { row: MerchantCheckoutData; userIdx: string; refresh: () => void }) {
  const { t } = useTranslation();
  const [error, setError] = useState<unknown>();
  const [payment, setPayment] = useState<{ quote: Reservation; walletId: string }>();
  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    async function restore() {
      const quoteIdx = row.combinedTonUsdtReservedQuoteIdx ?? row.combinedTonReservedQuoteIdx;
      const path = row.combinedTonUsdtReservedQuoteIdx ? 'prepare-combined-ton-usdt-signing' : 'prepare-combined-ton-signing';
      const [q, wallets] = await Promise.all([
        userRequest('/v1/user/merchant-checkout/' + path, decodeData<Reservation>,
          { method: 'POST', body: { shareToken: row.shareToken, quoteIdx }, signal }),
        listWalletRecords(userIdx, nativeCatalog, nativeVault),
      ]);
      signal.throwIfAborted();
      if (!quoteIdx || !row.combinedTonBalanceUsd || q.quoteIdx !== quoteIdx || q.orderIdx !== row.idx || q.insufficientUsd ||
          !Number.isSafeInteger(q.expiresAt) || q.expiresAt <= Date.now() || q.expiresAt > row.expiresAt) throw new Error('Invalid TON reservation');
      if (('master' in q) !== !!row.combinedTonUsdtReservedQuoteIdx) throw new Error('Unexpected TON asset');
      if ('master' in q) validateCombinedTonUsdt(q, row.amountUsd, row.combinedTonBalanceUsd, true);
      else validateCombinedTon(q, row.amountUsd, row.combinedTonBalanceUsd, true);
      const wallet = wallets.find(w => w.available && w.state === 'ready' && w.tonVersion === 'v5r1' &&
        w.accounts.some(a => a.network === 'ton-testnet' && a.address === q.walletAddress));
      setPayment({ quote: q, walletId: wallet?.walletId ?? '' });
    }
    void restore().catch(e => { if (!signal.aborted) setError(e); });
    return () => controller.abort();
  }, [row, userIdx]);
  if (!payment) return error ? <Failure error={error}/> : <p role="status">{t('common:loading')}</p>;
  const { quote, walletId } = payment;
  const jetton = 'master' in quote;
  const asset = jetton ? 'USDT' : 'TON';
  return <section>
    <p className="chain-address">{quote.walletAddress}</p>
    <dl>
      <dt>{t('combinedChainShare', { asset })}</dt><dd>{quote.chainUsd} USD</dd>
      {jetton && <><dt>1 USDT</dt><dd>{quote.usdPerUsdt} USD</dd></>}
      <dt>1 TON</dt><dd>{quote.usdPerTon} USD</dd>
      <dt>{t('combinedWalletPrincipal')}</dt><dd>{jetton ? quote.principalUsdt : quote.principalTon} {asset}</dd>
      <dt>{t('tonMerchantGasBudget')}</dt><dd>{quote.gasBudgetTon} TON</dd>
      {jetton && <>
        {quote.walletPaidTon !== '0' && <><dt>{t('tonMerchantWalletPaid')}</dt><dd>{quote.walletPaidTon} TON</dd></>}
        <dt>{t('tonMerchantTokenFeeBudget')}</dt><dd>{quote.feeBudgetUsdt} USDT</dd>
        <dt>{t('tonMerchantChangeNetwork')}</dt><dd>{quote.changeNetworkTon} TON · {quote.changeNetworkUsd} USD</dd>
        {quote.changeReserveTon !== '0' && <><dt>{t('tonMerchantChangeReserve')}</dt><dd>{quote.changeReserveTon} TON</dd></>}
      </>}
      <dt>{t('combinedWalletTotal', { asset })}</dt><dd>{jetton ? quote.totalUsdt : quote.totalTon} {asset}</dd>
      <dt>{t('tonMerchantFailureBudget')}</dt><dd>{quote.failureBudgetUsd} USD</dd>
      <dt>{t(jetton ? 'tonUsdtChangeCap' : 'tonMerchantChangeBudget')}</dt><dd>{quote.changeBudgetUsd} USD</dd>
      <dt>{t('combinedRequiredUsd')}</dt><dd>{quote.requiredUsd} USD</dd>
    </dl>
    <TonFeeConsent reserved quote={quote} token={row.shareToken} userIdx={userIdx} walletId={walletId} refresh={refresh}/>
  </section>;
}
