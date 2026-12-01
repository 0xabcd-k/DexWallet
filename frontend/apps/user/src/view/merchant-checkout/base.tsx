import { useEffect, useRef, useState } from 'react';
import { Button } from 'antd-mobile';
import { decodeData } from '@dexwallet/api-client';
import type { MerchantCheckoutData, MerchantBaseUsdcQuoteData } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { userRequest } from '../../api/account';
import { Failure } from '../../auth/context';
import { nativeCatalog, nativeVault } from '../../app/native/local-wallet/bridge';
import { listWalletRecords } from '../../app/native/local-wallet/repository';
import { merchantBaseDigest, signMerchantBase } from '../../app/native/chain-transfer/base-deposit';

type Wallet = { id: string; name: string; address: string };
export default function BaseCheckout({ row, userIdx, refresh }: { row: MerchantCheckoutData; userIdx: string; refresh: () => void }) {
  const { t } = useTranslation();
  const [wallets, setWallets] = useState<Wallet[]>(), [selected, setSelected] = useState('');
  const [quote, setQuote] = useState<MerchantBaseUsdcQuoteData>(), [error, setError] = useState<unknown>();
  const [busy, setBusy] = useState(false), [lookup, setLookup] = useState(false);

  const active = useRef<AbortController>();
  useEffect(() => {
    let mounted = true;
    void listWalletRecords(userIdx, nativeCatalog, nativeVault).then(records => {
      const items = records.flatMap(r => {
        const addr = r.accounts.find(a => a.network === 'base');
        return addr && r.available && r.state === 'ready' ? [{ id: r.walletId, name: r.name, address: addr.address }] : [];
      });
      if (mounted) { setWallets(items); setSelected(items[0]?.id ?? ''); }
    }).catch(e => { if (mounted) setError(e); });
    return () => { mounted = false; active.current?.abort(); };
  }, [userIdx]);
  useEffect(() => {
    if (!quote) return;
    const timeout = setTimeout(() => setQuote(undefined), Math.max(0, quote.expiresAt - Date.now()));
    return () => clearTimeout(timeout);
  }, [quote]);

  async function act() {
    const wallet = wallets?.find(w => w.id === selected);
    if (!wallet || active.current || lookup) return;
    const ctrl = new AbortController(), { signal } = ctrl;
    active.current = ctrl; setBusy(true); setError(undefined);
    try {
      if (!quote) {
        const q = await userRequest('/v1/user/merchant-checkout/quote-base-usdc', decodeData<MerchantBaseUsdcQuoteData>, { method: 'POST', body: { shareToken: row.shareToken, walletAddress: wallet.address }, signal });
        signal.throwIfAborted();
        merchantBaseDigest(q, row.idx, row.amountUsd, wallet.address);
        setQuote(q);
      } else {
        const userSignature = await signMerchantBase(userIdx, wallet.id, quote, row.idx, row.amountUsd, wallet.address, signal);
        signal.throwIfAborted();
        if (Date.now() >= quote.expiresAt) { setQuote(undefined); return; }
        setLookup(true);
        const accepted = await userRequest('/v1/user/merchant-checkout/authorize-base-usdc', decodeData<MerchantCheckoutData>, { method: 'POST', body: { shareToken: row.shareToken, quoteIdx: quote.quoteIdx, userSignature }, signal });
        if (accepted.idx !== row.idx || accepted.shareToken !== row.shareToken || accepted.amountUsd !== row.amountUsd ||
            !['processing', 'paid'].includes(accepted.state)) throw new TypeError('Unexpected Base merchant receipt');
        if (!signal.aborted) refresh();
      }
    } catch (e) { if (!signal.aborted) setError(e); }
    finally { active.current = undefined; if (!signal.aborted) setBusy(false); }
  }
  return <section>{error !== undefined && <Failure error={error}/>}
    {wallets?.length ? <>
      <label>{t('merchantBaseWallet')} <select value={selected} disabled={busy || lookup} onChange={e => { setSelected(e.target.value); setQuote(undefined); }}>
        {wallets.map(w => <option key={w.id} value={w.id}>{w.name} · {w.address}</option>)}
      </select></label>
      {quote && <><dl><dt>1 ETH</dt><dd>{quote.usdPerEth} USD</dd>
        <dt>1 USDC</dt><dd>{quote.usdPerUsdc} USD</dd>
        <dt>{t('merchantSolPrincipal')}</dt><dd>{quote.principalUsdc} USDC</dd>
        <dt>{t('merchantBaseFeeCap')}</dt><dd>{quote.feeCapUsdc} USDC ({quote.feeCapEth} ETH)</dd>
        <dt>{t('merchantSolTotal')}</dt><dd>{quote.totalUsdc} USDC</dd>
        <dt>{t('solDepositTarget')}</dt><dd className="chain-address">{quote.recipient}</dd></dl>
        <p>{t('merchantBaseReturnTerms')}</p></>}
      {lookup ? <p>{t('orderCheckResult')}</p> : <Button disabled={busy} onClick={() => void act()}>{quote ? t('confirmPayment') : t('merchantBaseQuote')}</Button>}
    </> : wallets && <p>{t('merchantBaseEmpty')}</p>}
  </section>;
}
