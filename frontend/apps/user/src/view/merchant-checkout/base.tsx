import { CheckoutFees } from './fees';
import { useCheckoutWrite } from './write';
import { MerchantWallet, useCheckoutQuote } from './wallet';
import { useEffect, useRef, useState } from 'react';
import { Button } from 'antd-mobile';
import { decodeData } from '@dexwallet/api-client';
import type { MerchantCheckoutData } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { userRequest } from '../../api/account';
import { CombinedBasePreview } from './combined-base';
import { Failure } from '../../auth/context';
import { nativeCatalog, nativeVault } from '../../app/native/local-wallet/bridge';
import { listWalletRecords } from '../../app/native/local-wallet/repository';
import { type MerchantBaseQuote, checkMerchantBaseGas, merchantBaseDigest, signMerchantBase } from '../../app/native/chain-transfer/base-deposit';

type Wallet = { id: string; name: string; address: string };
type Props = { combined?: Currency | undefined; row: MerchantCheckoutData; userIdx: string; refresh: () => void };
type Currency = 'USDC' | 'ETH';
export default function BaseCheckout(props: Props) {
  const { t } = useTranslation();
  const [preferred, setPreferred] = useState<Currency>('USDC');
  const { row } = props;
  const symbol = props.combined ?? (row.baseEthAvailable && (!row.baseUsdcAvailable || preferred === 'ETH') ? 'ETH' : 'USDC');
  return <>
    {!props.combined && row.baseEthAvailable && row.baseUsdcAvailable && <label>{t('payAsset')} <select value={symbol} onChange={e => setPreferred(e.target.value === 'ETH' ? 'ETH' : 'USDC')}>
      <option>USDC</option><option>ETH</option>
    </select></label>}
    <BasePayment key={row.idx + ':' + symbol} {...props} symbol={symbol}/>
  </>;
}
function BasePayment({ row, userIdx, refresh, symbol, combined }: Props & { symbol: Currency }) {
  const { t } = useTranslation();
  const [wallets, setWallets] = useState<Wallet[]>(), [selected, setSelected] = useState('');
  const { quote, setQuote, clock, expired } = useCheckoutQuote<MerchantBaseQuote>(row.expiresAt);
  const [error, setError] = useState<unknown>();
  const [busy, setBusy] = useState(false), [lookup, setLookup] = useState(false);

  const active = useRef<AbortController>();
  useEffect(() => {
    let mounted = true;
    void listWalletRecords(userIdx, nativeCatalog, nativeVault).then(records => {
      const items = records.flatMap(r => {
        const addr = r.accounts.find(a => a.network === 'base');
        return addr && r.available && r.state === 'ready' ? [{ id: r.walletId, name: r.name, address: addr.address }] : [];
      });
      if (mounted) setWallets(items);
    }).catch(e => { if (mounted) setError(e); });
    return () => { mounted = false; active.current?.abort(); };
  }, [userIdx]);

  const wallet = wallets?.find(w => w.id === selected);
  const write = useCheckoutWrite();
  async function act() {
    if (!wallet || active.current || lookup || Date.now() >= row.expiresAt || (quote && Date.now() >= quote.expiresAt)) return;
    const ctrl = new AbortController(), { signal } = ctrl;
    active.current = ctrl; setBusy(true); setError(undefined);
    try {
      if (!quote) {
        const q = await userRequest('/v1/user/merchant-checkout/quote-base-' + symbol.toLowerCase(), decodeData<MerchantBaseQuote>, { method: 'POST', body: { shareToken: row.shareToken, walletAddress: wallet.address, supportsBaseGasReserve: true }, signal });
        signal.throwIfAborted();
        if (('totalEth' in q) !== (symbol === 'ETH')) throw new TypeError('Wrong merchant payment asset');
        if (!q.feeFundingPending || q.basePaymentCapUsd !== undefined) checkMerchantBaseGas(q);
        if (q.feeFundingPending) {
          if (q.quoteIdx || q.orderIdx !== row.idx || q.amountUsd !== row.amountUsd || q.walletAddress.toLowerCase() !== wallet.address.toLowerCase()) throw new TypeError('Unexpected fee preview');
        } else merchantBaseDigest(q, row.idx, row.amountUsd, wallet.address);
        setQuote(q);
      } else {
        if (quote.feeFundingPending) return;
        const userSignature = await signMerchantBase(userIdx, wallet.id, quote, row.idx, row.amountUsd, wallet.address, signal);
        signal.throwIfAborted();
        if (Date.now() >= Math.min(row.expiresAt, quote.expiresAt)) return;
        await write(async () => {
          setLookup(true);
          const accepted = await userRequest('/v1/user/merchant-checkout/authorize-base-' + symbol.toLowerCase(), decodeData<MerchantCheckoutData>, { method: 'POST', body: { shareToken: row.shareToken, quoteIdx: quote.quoteIdx, userSignature, basePaymentCapUsd: quote.basePaymentCapUsd, baseChangeCapUsd: quote.baseChangeCapUsd }, signal });
          if (accepted.idx !== row.idx || accepted.shareToken !== row.shareToken || accepted.amountUsd !== row.amountUsd ||
              !['processing', 'paid'].includes(accepted.state)) throw new TypeError('Unexpected Base merchant receipt');
          if (!signal.aborted) refresh();
        });
      }
    } catch (e) { if (!signal.aborted) setError(e); }
    finally { active.current = undefined; if (!signal.aborted) setBusy(false); }
  }
  return <section>{error !== undefined && <Failure error={error}/>}
    {symbol === 'ETH' && <p>{t('merchantBaseEthWalletRequirement')}</p>}
    {wallets?.length ? <>
      <MerchantWallet row={row} wallets={wallets} selected={selected} network="base-sepolia" asset={symbol}
        disabled={busy || lookup} choose={id => { setSelected(id); setQuote(undefined); setError(undefined); }}/>
      {clock}
      {combined ? wallet && <CombinedBasePreview asset={combined} refresh={refresh} key={wallet.id} row={row} wallet={wallet.address}/> : <>
      {quote && <><dl><dt>1 ETH</dt><dd>{quote.usdPerEth} USD</dd>
        {'usdPerUsdc' in quote && <><dt>1 USDC</dt><dd>{quote.usdPerUsdc} USD</dd></>}
        <dt>{t('merchantSolPrincipal')}</dt><dd>{'principalEth' in quote ? quote.principalEth : quote.principalUsdc} {symbol}</dd>
        <dt>{t('merchantBaseFeeCap')}</dt><dd>{'feeCapUsdc' in quote ? quote.feeCapUsdc + ' USDC (' + quote.feeCapEth + ' ETH)' : quote.feeCapEth + ' ETH'}</dd>
        {quote.changeGasEstimateEth !== undefined && <>
          <dt>{t('merchantChangeEstimate')}</dt><dd>{quote.changeGasEstimateEth} ETH · ${quote.changeGasEstimateUsd}</dd>
          <dt>{t('merchantChangeBudget')}</dt><dd>{quote.changeGasBudgetEth} ETH · ${quote.changeGasBudgetUsd}</dd>
        </>}
        <dt>{t('merchantSolTotal')}</dt><dd>{'totalEth' in quote ? quote.totalEth : quote.totalUsdc} {symbol}</dd>
        <dt>{t('solDepositTarget')}</dt><dd className="chain-address">{quote.recipient}</dd></dl>
        <CheckoutFees orderUsd={row.amountUsd} walletTotal={'totalEth' in quote ? quote.totalEth + ' ETH' : quote.totalUsdc + ' USDC'}
          cap={quote.feeCapEth + ' ETH'} failureUsd={quote.basePaymentCapUsd} changeUsd={quote.baseChangeCapUsd} executionDeadline={quote.validBefore}/>
        {quote.basePaymentCapUsd !== undefined && <p>{t('baseMerchantGasConsent', {main:quote.basePaymentCapUsd, change:quote.baseChangeCapUsd, symbol})}</p>}</>}
      {quote?.feeFundingPending ? <p role="status">{t(quote.basePaymentCapUsd === undefined ? 'merchantBaseFeePreview' : 'baseMerchantGasInsufficient')}</p> : lookup ? <p>{t('orderCheckResult')}</p> : <Button disabled={busy || !wallet || Date.now() >= row.expiresAt} onClick={() => void act()}>{busy && !quote ? t('checkoutQuoteLoading') : expired ? t('reviewRefresh') : quote ? t('confirmPayment') : t('merchantBaseQuote', { symbol })}</Button>}
      </>}
    </> : wallets && <p>{t('merchantBaseEmpty', { symbol })}</p>}
  </section>;
}
