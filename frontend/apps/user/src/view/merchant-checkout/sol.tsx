import { useEffect, useRef, useState } from 'react';
import { Button } from 'antd-mobile';
import { decodeData } from '@dexwallet/api-client';
import type { MerchantCheckoutData } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { userRequest } from '../../api/account';
import { Failure } from '../../auth/context';
import { nativeCatalog, nativeVault } from '../../app/native/local-wallet/bridge';
import { listWalletRecords } from '../../app/native/local-wallet/repository';
import { checkedMerchantSolMessage, signLocalMerchantSol, type MerchantSolanaCurrency, type MerchantSolanaQuote } from '../../app/native/chain-transfer/sol-deposit';

type Wallet = { id: string; name: string; address: string };
export default function SolCheckout({ row, userIdx, refresh }: { row: MerchantCheckoutData; userIdx: string; refresh: () => void }) {
  const { t } = useTranslation();
  const [wallets, setWallets] = useState<Wallet[]>(), [selected, setSelected] = useState('');
  const [currency, setCurrency] = useState<MerchantSolanaCurrency>(row.solPaymentAvailable ? 'SOL' : 'USDC');
  const [quote, setQuote] = useState<MerchantSolanaQuote>(), [error, setError] = useState<unknown>();
  const [busy, setBusy] = useState(false), [lookup, setLookup] = useState(false);
  const active = useRef<AbortController>();
  useEffect(() => {
    let mounted = true;
    void listWalletRecords(userIdx, nativeCatalog, nativeVault).then(records => {
      const items = records.flatMap(r => {
        const addr = r.accounts.find(a => a.network === 'solana');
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
        const route = currency === 'USDC' ? 'quote-sol-usdc' : 'quote-sol';
        const q = await userRequest('/v1/user/merchant-checkout/' + route, decodeData<MerchantSolanaQuote>, { method: 'POST', body: { shareToken: row.shareToken, walletAddress: wallet.address }, signal });
        signal.throwIfAborted();
        checkedMerchantSolMessage(q, row.idx, row.amountUsd, wallet.address, currency);
        setQuote(q);
      } else {
        const userSignature = await signLocalMerchantSol(userIdx, wallet.id, quote, row.idx, row.amountUsd, wallet.address, signal, currency);
        signal.throwIfAborted();
        if (Date.now() >= quote.expiresAt) { setQuote(undefined); return; }
        setLookup(true);
        await userRequest('/v1/user/merchant-checkout/authorize-sol', decodeData<MerchantCheckoutData>, { method: 'POST', body: { shareToken: row.shareToken, quoteIdx: quote.quoteIdx, userSignature }, signal });
        if (!signal.aborted) refresh();
      }
    } catch (e) { if (!signal.aborted) setError(e); }
    finally { active.current = undefined; if (!signal.aborted) setBusy(false); }
  }
  return <section>{error !== undefined && <Failure error={error}/>}
    {wallets?.length ? <>
      {row.solPaymentAvailable && row.solUsdcPaymentAvailable && <label>{t('merchantSolAsset')} <select value={currency} disabled={busy || lookup}
        onChange={e => { setCurrency(e.target.value === 'USDC' ? 'USDC' : 'SOL'); setQuote(undefined); }}>
        <option value="SOL">SOL</option><option value="USDC">USDC</option>
      </select></label>}
      <label>{t('merchantSolWallet')} <select value={selected} disabled={busy || lookup} onChange={e => { setSelected(e.target.value); setQuote(undefined); }}>
        {wallets.map(w => <option key={w.id} value={w.id}>{w.name} · {w.address}</option>)}
      </select></label>
      {quote && <dl><dt>1 SOL</dt><dd>{quote.usdPerSol} USD</dd>
        {'totalUsdc' in quote ? <>
          <dt>1 USDC</dt><dd>{quote.usdPerUsdc} USD</dd>
          <dt>{t('merchantSolPrincipal')}</dt><dd>{quote.principalUsdc} USDC</dd>
          <dt>{t('transferFee')}</dt><dd>{quote.feeUsdc} USDC ({quote.feeSol} SOL)</dd>
          <dt>{t('merchantSolTotal')}</dt><dd>{quote.totalUsdc} USDC</dd>
        </> : <>
          <dt>{t('merchantSolPrincipal')}</dt><dd>{quote.principalSol} SOL</dd>
          <dt>{t('transferFee')}</dt><dd>{quote.feeSol} SOL</dd>
          <dt>{t('merchantSolTotal')}</dt><dd>{quote.totalSol} SOL</dd>
        </>}
        <dt>{t('solDepositTarget')}</dt><dd className="chain-address">{quote.recipient}</dd></dl>}
      {lookup ? <p>{t('orderCheckResult')}</p> : <Button disabled={busy} onClick={() => void act()}>{quote ? t('confirmPayment') : t('merchantSolQuote', { asset: currency })}</Button>}
    </> : wallets && <p>{t('merchantSolEmpty')}</p>}
  </section>;
}
