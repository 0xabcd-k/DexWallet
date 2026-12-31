import { CheckoutFees } from './fees';
import { useCheckoutWrite } from './write';
import { MerchantWallet, useCheckoutQuote } from './wallet';
import { useEffect, useRef, useState } from 'react';
import { Button } from 'antd-mobile';
import { decodeData } from '@dexwallet/api-client';
import type { MerchantCheckoutData } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { userRequest } from '../../api/account';
import { Failure } from '../../auth/context';
import { nativeCatalog, nativeVault } from '../../app/native/local-wallet/bridge';
import { listWalletRecords } from '../../app/native/local-wallet/repository';
import { checkedMerchantSolMessage, signLocalMerchantSol, merchantSolanaAmounts, type MerchantSolanaCurrency, type MerchantSolanaQuote } from '../../app/native/chain-transfer/sol-deposit';
import { isMerchantTestUsdt, solanaTestUSDTPrefix } from '../../api/solana-assets';
import { CombinedSolPreview } from './combined-sol';

type Wallet = { id: string; name: string; address: string };
export default function SolCheckout({ row, userIdx, refresh, combined }: { combined?: MerchantSolanaCurrency | undefined; row: MerchantCheckoutData; userIdx: string; refresh: () => void }) {
  const { t } = useTranslation();
  const [wallets, setWallets] = useState<Wallet[]>(), [selected, setSelected] = useState('');
  const currencies: MerchantSolanaCurrency[] = [];
  if (row.solPaymentAvailable) currencies.push('SOL');
  if (row.solUsdcPaymentAvailable) currencies.push('USDC');
  if (isMerchantTestUsdt(row.solTestUsdtAssetId)) currencies.push(row.solTestUsdtAssetId);
  const [currency, setCurrency] = useState<MerchantSolanaCurrency>(currencies[0] ?? 'SOL');
  const label = (id: MerchantSolanaCurrency) => isMerchantTestUsdt(id) ? t('merchantTestUsdt') : id;
  const currencyLabel = label(currency);
  const selectedAsset = combined ?? currency;
  const { quote, setQuote, clock, expired } = useCheckoutQuote<MerchantSolanaQuote>(row.expiresAt);
  const [error, setError] = useState<unknown>();
  const [busy, setBusy] = useState(false), [lookup, setLookup] = useState(false);
  const amounts = quote && merchantSolanaAmounts(quote);
  const active = useRef<AbortController>();
  useEffect(() => {
    let mounted = true;
    void listWalletRecords(userIdx, nativeCatalog, nativeVault).then(records => {
      const items = records.flatMap(r => {
        const addr = r.accounts.find(a => a.network === 'solana');
        return addr && r.available && r.state === 'ready' ? [{ id: r.walletId, name: r.name, address: addr.address }] : [];
      });
      if (mounted) setWallets(items);
    }).catch(e => { if (mounted) setError(e); });
    return () => { mounted = false; active.current?.abort(); };
  }, [userIdx]);

  const write = useCheckoutWrite();
  async function act() {
    const wallet = wallets?.find(w => w.id === selected);
    if (!wallet || active.current || lookup || Date.now() >= row.expiresAt || (quote && Date.now() >= quote.expiresAt)) return;
    const ctrl = new AbortController(), { signal } = ctrl;
    active.current = ctrl; setBusy(true); setError(undefined);
    try {
      if (!quote) {
        const route = currency === 'SOL' ? 'quote-sol' : currency === 'USDC' ? 'quote-sol-usdc' : 'quote-sol-token';
        const body = { supportsSolGasReserve: true, shareToken: row.shareToken, walletAddress: wallet.address, ...(isMerchantTestUsdt(currency) && { assetId: currency }) };
        const q = await userRequest('/v1/user/merchant-checkout/' + route, decodeData<MerchantSolanaQuote>, { method: 'POST', body, signal });
        signal.throwIfAborted();
        if (q.feeFundingPending) {
          if (q.quoteIdx || q.orderIdx !== row.idx || q.amountUsd !== row.amountUsd || q.walletAddress !== wallet.address) throw new TypeError('Unexpected fee preview');
        } else checkedMerchantSolMessage(q, row.idx, row.amountUsd, wallet.address, currency);
        setQuote(q);
      } else {
        if (quote.feeFundingPending) return;
        const userSignature = await signLocalMerchantSol(userIdx, wallet.id, quote, row.idx, row.amountUsd, wallet.address, signal, currency);
        signal.throwIfAborted();
        if (Date.now() >= Math.min(row.expiresAt, quote.expiresAt)) return;
        await write(async () => {
          setLookup(true);
          await userRequest('/v1/user/merchant-checkout/authorize-sol', decodeData<MerchantCheckoutData>, { method: 'POST', body: { shareToken: row.shareToken, quoteIdx: quote.quoteIdx, userSignature, solFailureFeeCapUsd: quote.solFailureFeeCapUsd }, signal });
          if (!signal.aborted) refresh();
        });
      }
    } catch (e) { if (!signal.aborted) setError(e); }
    finally { active.current = undefined; if (!signal.aborted) setBusy(false); }
  }
  const wallet = wallets?.find(w => w.id === selected);
  return <section>{error !== undefined && <Failure error={error}/>}
    {wallets?.length ? <>
      {!combined && currencies.length > 1 && <label>{t('merchantSolAsset')} <select value={currency} disabled={busy || lookup}
        onChange={e => { const next = currencies.find(id => id === e.target.value); if (next) { setCurrency(next); setQuote(undefined); } }}>
        {currencies.map(id => <option key={id} value={id}>{label(id)}</option>)}
      </select></label>}
      {isMerchantTestUsdt(selectedAsset) && <p className="chain-address">{t('merchantTestUsdt')} · {selectedAsset.slice(solanaTestUSDTPrefix.length)}</p>}
      <MerchantWallet row={row} wallets={wallets} selected={selected} network="solana-devnet" asset={label(selectedAsset)}
        disabled={busy || lookup} choose={id => { setSelected(id); setQuote(undefined); setError(undefined); }}/>
      {clock}
      {combined ? wallet && <CombinedSolPreview key={combined + wallet.address} asset={combined} row={row} wallet={wallet.address} refresh={refresh}/> : <>
        {quote && amounts && <dl><dt>1 SOL</dt><dd>{quote.usdPerSol} USD</dd>
          {currency !== 'SOL' && <><dt>1 {currencyLabel}</dt><dd>{amounts.price} USD</dd></>}
          <dt>{t('merchantSolPrincipal')}</dt><dd>{amounts.principal} {currencyLabel}</dd>
          <dt>{t('transferFee')}</dt><dd>{amounts.fee} {currencyLabel}{currency !== 'SOL' && ` (${quote.feeSol} SOL)`}</dd>
          <dt>{t('merchantSolTotal')}</dt><dd>{amounts.total} {currencyLabel}</dd>
          <dt>{t('solDepositTarget')}</dt><dd className="chain-address">{quote.recipient}</dd></dl>}
        {quote && amounts && <CheckoutFees orderUsd={row.amountUsd} walletTotal={amounts.total + ' ' + currencyLabel}
          estimate={quote.feeSol + ' SOL'} cap={amounts.fee + ' ' + currencyLabel} failureUsd={quote.solFailureFeeCapUsd}/>}
        {quote?.solFailureFeeCapUsd !== undefined && !quote.feeFundingPending && <p>{t('solReserveConsent', {cap:quote.solFailureFeeCapUsd})}</p>}
        {quote?.feeFundingPending ? <p role="status">{quote.solFailureFeeCapUsd === undefined ? t('sponsoredFeePreview') : t('solReserveInsufficient', {cap:quote.solFailureFeeCapUsd})}</p> : lookup ? <p>{t('orderCheckResult')}</p> : <Button disabled={busy || !wallet || Date.now() >= row.expiresAt} onClick={() => void act()}>{busy && !quote ? t('checkoutQuoteLoading') : expired ? t('reviewRefresh') : quote ? t('confirmPayment') : t('merchantSolQuote', { asset: currencyLabel })}</Button>}
      </>}
    </> : wallets && <p>{t('merchantSolEmpty')}</p>}
  </section>;
}
