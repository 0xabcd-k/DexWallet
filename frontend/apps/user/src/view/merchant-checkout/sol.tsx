import { useEffect, useRef, useState } from 'react';
import { Button } from 'antd-mobile';
import { decodeData } from '@dexwallet/api-client';
import type { MerchantCheckoutData, MerchantSolQuoteData } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { userRequest } from '../../api/account';
import { Failure } from '../../auth/context';
import { nativeCatalog, nativeVault } from '../../app/native/local-wallet/bridge';
import { listWalletRecords } from '../../app/native/local-wallet/repository';
import { checkedMerchantSolMessage, signLocalMerchantSol } from '../../app/native/chain-transfer/sol-deposit';

type Wallet = { id: string; name: string; address: string };
export default function SolCheckout({ row, userIdx, refresh }: { row: MerchantCheckoutData; userIdx: string; refresh: () => void }) {
  const { t } = useTranslation();
  const [wallets, setWallets] = useState<Wallet[]>(), [selected, setSelected] = useState('');
  const [quote, setQuote] = useState<MerchantSolQuoteData>(), [error, setError] = useState<unknown>();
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
        const q = await userRequest('/v1/user/merchant-checkout/quote-sol', decodeData<MerchantSolQuoteData>, { method: 'POST', body: { shareToken: row.shareToken, walletAddress: wallet.address }, signal });
        signal.throwIfAborted();
        checkedMerchantSolMessage(q, row.idx, row.amountUsd, wallet.address);
        setQuote(q);
      } else {
        const userSignature = await signLocalMerchantSol(userIdx, wallet.id, quote, row.idx, row.amountUsd, wallet.address, signal);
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
      <label>{t('merchantSolWallet')} <select value={selected} disabled={busy || lookup} onChange={e => { setSelected(e.target.value); setQuote(undefined); }}>
        {wallets.map(w => <option key={w.id} value={w.id}>{w.name} · {w.address}</option>)}
      </select></label>
      {quote && <dl><dt>1 SOL</dt><dd>{quote.usdPerSol} USD</dd><dt>{t('merchantSolPrincipal')}</dt><dd>{quote.principalSol} SOL</dd>
        <dt>{t('transferFee')}</dt><dd>{quote.feeSol} SOL</dd><dt>{t('merchantSolTotal')}</dt><dd>{quote.totalSol} SOL</dd>
        <dt>{t('solDepositTarget')}</dt><dd className="chain-address">{quote.recipient}</dd></dl>}
      {lookup ? <p>{t('orderCheckResult')}</p> : <Button disabled={busy} onClick={() => void act()}>{t(quote ? 'confirmPayment' : 'merchantSolQuote')}</Button>}
    </> : wallets && <p>{t('merchantSolEmpty')}</p>}
  </section>;
}
