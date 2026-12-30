import { useCheckoutWrite } from './write';
import { useEffect, useRef, useState } from 'react';
import { Button } from 'antd-mobile';
import { decodeData } from '@dexwallet/api-client';
import type { MerchantCombinedTonPreviewData, MerchantCombinedTonUsdtPreviewData, MerchantTonFeeStateData, MerchantTonPreviewData, MerchantTonUsdtPreviewData } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { testJettonAsset } from '../../app/native/chain-transfer/ton-deposit-asset';
import { userRequest } from '../../api/account';
import { Failure } from '../../auth/context';

export function TonFeeConsent({ quote, token, userIdx, walletId, refresh, reserved = false }: { reserved?: boolean; quote: MerchantCombinedTonPreviewData | MerchantCombinedTonUsdtPreviewData | MerchantTonPreviewData | MerchantTonUsdtPreviewData; token: string; userIdx: string; walletId: string; refresh?: (() => void) | undefined }) {
  const { t } = useTranslation();
  const combined = 'chainUsd' in quote;
  const [failure, setFailure] = useState(reserved), [change, setChange] = useState(reserved);
  const [state, setState] = useState<'offered' | 'reserved' | 'released' | 'accepted'>(reserved ? 'reserved' : 'offered');
  const [busy, setBusy] = useState(false), [error, setError] = useState<unknown>();
  const running = useRef(false);
  const active = useRef<AbortController>();
  useEffect(() => () => active.current?.abort(), []);
  const write = useCheckoutWrite();
  async function pay() {
    if (running.current || Date.now() >= quote.expiresAt || state !== 'reserved' || !quote.tonRecipient || !quote.quoteIdx) return;
    running.current = true;
    const controller = new AbortController();
    active.current = controller;
    setBusy(true); setError(undefined);
    try {
      const { signMerchantTon } = await import('../../app/native/chain-transfer/ton-deposit');
      const proof = await signMerchantTon(userIdx, walletId, quote, controller.signal);
      controller.signal.throwIfAborted();
      if (Date.now() >= quote.expiresAt) return;
      await write(async () => {
        const result = await userRequest('/v1/user/merchant-checkout/authorize-ton', decodeData<MerchantTonFeeStateData>, { method: 'POST',
          body: { shareToken: token, quoteIdx: quote.quoteIdx, ...('master' in quote && {assetId: testJettonAsset}), ...proof }, signal: controller.signal, timeoutMs: 30_000 });
        if (result.quoteIdx !== quote.quoteIdx || result.state !== 'accepted') throw new Error('Unexpected TON payment receipt');
        setState('accepted'); refresh?.();
      });
    } catch (e) { if (!controller.signal.aborted) setError(e); }
    finally { running.current = false; if (!controller.signal.aborted) setBusy(false); }
  }
  async function submit() {
    if ((state === 'offered' && Date.now() >= quote.expiresAt) || !quote.quoteIdx || !quote.failureBudgetUsd || !quote.changeBudgetUsd || running.current || state === 'released' || (!failure || !change)) return;
    running.current = true;
    setBusy(true); setError(undefined);
    try {
      await write(async () => {
        const id = { shareToken: token, quoteIdx: quote.quoteIdx };
        const result = state === 'reserved'
          ? await userRequest('/v1/user/merchant-checkout/release-ton-fees', decodeData<MerchantTonFeeStateData>, { method: 'POST', body: id })
          : await userRequest('/v1/user/merchant-checkout/reserve-ton-fees', decodeData<MerchantTonFeeStateData>, { method: 'POST', body: { ...id, ...(combined && { balanceUsd: quote.balanceUsd }), ...('master' in quote && { assetId: testJettonAsset }), failureBudgetUsd: quote.failureBudgetUsd, changeBudgetUsd: quote.changeBudgetUsd } });
        if (result.quoteIdx !== quote.quoteIdx || result.expiresAt !== quote.expiresAt || !['reserved','released','accepted'].includes(result.state)) throw new Error('Unexpected TON fee reservation');
        setState(result.state); if (combined || result.state === 'accepted') refresh?.();
      });
    } catch (e) { setError(e); }
    finally { running.current = false; setBusy(false); }
  }
  return <>
    {error !== undefined && <Failure error={error}/>}
    {state === 'offered' && <>
      <label><input type="checkbox" checked={failure} disabled={busy} onChange={e => setFailure(e.target.checked)}/>{t('master' in quote ? 'tonUsdtFailureConsent' : 'tonFailureConsent',{amount:quote.failureBudgetUsd})}</label>
      <label><input type="checkbox" checked={change} disabled={busy} onChange={e => setChange(e.target.checked)}/>{t('master' in quote ? 'tonUsdtChangeConsent' : 'tonChangeConsent',{amount:quote.changeBudgetUsd})}</label>
    </>}
    {state === 'reserved' && <p role="status">{t('tonFeesReserved',{time:new Date(quote.expiresAt).toLocaleTimeString()})}</p>}
    {state === 'reserved' && !walletId && <p role="alert">{t('combinedWalletMissing')}</p>}
    {state === 'reserved' && walletId && quote.tonRecipient && <Button color="primary" disabled={busy} onClick={() => void pay()}>{t('master' in quote ? 'tonMerchantSignUsdt' : 'tonMerchantSign')}</Button>}
    {state === 'accepted' ? <p role="status">{t('tonMerchantAccepted')}</p> : state === 'released' ? <p role="status">{t('tonFeesReleased')}</p> :
      <Button disabled={busy || !failure || !change} onClick={() => void submit()}>{combined ? (state === 'reserved' ? t('combinedTonCancel') : t('combinedTonReserve', { amount: quote.requiredUsd })) : t(state === 'reserved' ? 'tonReleaseFees' : 'tonReserveFees')}</Button>}
  </>;
}
