import { useEffect, useRef, useState } from 'react';
import { Button } from 'antd-mobile';
import { decodeData } from '@dexwallet/api-client';
import type { MerchantCheckoutData, MerchantCombinedBaseEthPreviewData } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { userRequest } from '../../api/account';
import { cents } from '../../api/transfers';
import { checkCombinedBaseEth } from '../../app/native/chain-transfer/base-deposit';
import { Failure } from '../../auth/context';

export function CombinedBaseEthPreview({ row, wallet }: { row: MerchantCheckoutData; wallet: string }) {
  const { t } = useTranslation();
  const [balance, setBalance] = useState('');
  const [quote, setQuote] = useState<MerchantCombinedBaseEthPreviewData>();
  const [busy, setBusy] = useState(false), [error, setError] = useState<unknown>();
  const active = useRef<AbortController>();
  const share = cents(balance), total = cents(row.amountUsd);
  const valid = share !== undefined && total !== undefined && share > 0n && share < total;

  useEffect(() => () => active.current?.abort(), []);
  useEffect(() => {
    if (!quote) return;
    const timer = setTimeout(() => setQuote(undefined), Math.max(0, quote.expiresAt - Date.now()));
    return () => clearTimeout(timer);
  }, [quote]);

  async function preview() {
    if (!valid || active.current || Date.now() >= row.expiresAt) return;
    const controller = new AbortController();
    active.current = controller;
    setBusy(true); setQuote(undefined); setError(undefined);
    try {
      const q = await userRequest('/v1/user/merchant-checkout/preview-combined-base-eth', decodeData<MerchantCombinedBaseEthPreviewData>, {
        method: 'POST', signal: controller.signal, body: { shareToken: row.shareToken, walletAddress: wallet, balanceUsd: balance },
      });
      controller.signal.throwIfAborted();
      checkCombinedBaseEth(q, row, share, wallet);
      setQuote(q);
    } catch (e) {
      if (!controller.signal.aborted) setError(e);
    } finally {
      active.current = undefined;
      if (!controller.signal.aborted) setBusy(false);
    }
  }

  return <section>
    <p>{t('combinedBaseEthNotice')}</p>
    <label>{t('combinedBalanceShare')} <input inputMode="decimal" value={balance} disabled={busy}
      onChange={e => { setBalance(e.target.value); setQuote(undefined); setError(undefined); }}/></label>
    {balance && !valid && <p role="alert">{t('combinedInvalidShare', { total: row.amountUsd })}</p>}
    <Button loading={busy} disabled={!valid || busy || Date.now() >= row.expiresAt} onClick={() => void preview()}>{t('combinedBaseEthMode')}</Button>
    {error !== undefined && <Failure error={error}/>}
    {quote && <>
      <dl>
        <dt>{t('combinedBalanceShare')}</dt><dd>{quote.balanceUsd} USD</dd>
        <dt>1 ETH</dt><dd>{quote.usdPerEth} USD</dd>
        <dt>{t('combinedChainShare', { asset: 'ETH' })}</dt><dd>{quote.chainUsd} USD · {quote.principalEth} ETH</dd>
        <dt>{t('merchantBaseFeeCap')}</dt><dd>{quote.feeCapEth} ETH</dd>
        <dt>{t('combinedWalletTotal', { asset: 'ETH' })}</dt><dd>{quote.totalEth} ETH</dd>
        <dt>{t('merchantChangeEstimate')}</dt><dd>{quote.changeGasEstimateEth} ETH · {quote.changeGasEstimateUsd} USD</dd>
        <dt>{t('merchantChangeBudget')}</dt><dd>{quote.changeGasBudgetEth} ETH · {quote.changeGasBudgetUsd} USD</dd>
        <dt>{t('combinedFailureHold')}</dt><dd>{quote.basePaymentCapUsd} USD</dd>
        <dt>{t('baseReturnGas')}</dt><dd>{quote.baseChangeCapUsd} USD</dd>
        <dt>{t('combinedRequiredUsd')}</dt><dd>{quote.requiredUsd} USD</dd>
      </dl>
      {quote.insufficientUsd && <p role="alert">{t('combinedInsufficientUsd')}</p>}
      {quote.insufficientEth && <p role="alert">{t('combinedInsufficientAsset', { asset: 'ETH' })}</p>}
      <p>{t('combinedBaseEthExpiry', { time: new Date(quote.expiresAt).toLocaleTimeString() })}</p>
    </>}
  </section>;
}
