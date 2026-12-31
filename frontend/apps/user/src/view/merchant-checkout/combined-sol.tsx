import { CheckoutFees } from './fees';
import { useContribution } from './split';
import { useCheckoutWrite } from './write';
import { useCheckoutQuote } from './wallet';
import { useEffect, useRef, useState } from 'react';
import { Button } from 'antd-mobile';
import { decodeData } from '@dexwallet/api-client';
import type { MerchantCheckoutData, MerchantCombinedSolPreviewData, MerchantCombinedSolTokenPreviewData, MerchantCombinedUsdcPreviewData, MerchantCombinedSolReservationData, MerchantCombinedUsdcReservationData, MerchantCombinedSolTokenReservationData } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { userRequest } from '../../api/account';
import { cents } from '../../api/transfers';
import { nativeCatalog, nativeVault } from '../../app/native/local-wallet/bridge';
import { listWalletRecords } from '../../app/native/local-wallet/repository';
import { isMerchantTestUsdt, solanaTestUSDTPrefix } from '../../api/solana-assets';
import { signLocalMerchantSol, type MerchantSolanaCurrency, type MerchantSolanaQuote } from '../../app/native/chain-transfer/sol-deposit';
import { Failure } from '../../auth/context';

type Reservation = MerchantCombinedSolReservationData | MerchantCombinedUsdcReservationData | MerchantCombinedSolTokenReservationData;
function routeFor(asset: MerchantSolanaCurrency) {
  return asset === 'SOL' ? 'sol' : asset === 'USDC' ? 'usdc' : 'sol-token';
}

export function CombinedSolPreview({ row, wallet, refresh, asset }: { asset: MerchantSolanaCurrency; row: MerchantCheckoutData; wallet: string; refresh: () => void }) {
  const { t } = useTranslation();
  const testToken = isMerchantTestUsdt(asset);
  const label = testToken ? t('merchantTestUsdt') : asset;
  const balance = useContribution()?.balance ?? '';
  const { quote, setQuote, clock, expired } = useCheckoutQuote<MerchantCombinedSolPreviewData | MerchantCombinedUsdcPreviewData | MerchantCombinedSolTokenPreviewData>(row.expiresAt);
  const [busy, setBusy] = useState(false), [error, setError] = useState<unknown>();
  const active = useRef<AbortController>();
  const sol = asset === 'SOL' && quote && 'totalSol' in quote ? quote : undefined;
  const usdc = asset === 'USDC' && quote && 'totalUsdc' in quote ? quote : undefined;
  const token = testToken && quote && 'totalToken' in quote ? quote : undefined;
  const funding = token?.platformFundingSol ?? usdc?.platformFundingSol;
  const share = cents(balance), total = cents(row.amountUsd);
  const valid = share !== undefined && total !== undefined && share > 0n && share < total;
  useEffect(() => () => active.current?.abort(), []);

  async function preview() {
    if (!valid || active.current || Date.now() >= row.expiresAt) return;
    const controller = new AbortController();
    active.current = controller;
    setBusy(true); setError(undefined); setQuote(undefined);
    try {
      const body = { shareToken: row.shareToken, walletAddress: wallet, balanceUsd: balance };
      const options = { method: 'POST' as const, signal: controller.signal };
      let q: NonNullable<typeof quote>;
      if (testToken) {
        q = await userRequest('/v1/user/merchant-checkout/offer-combined-sol-token', decodeData<MerchantCombinedSolTokenPreviewData>,
          { ...options, body: { ...body, assetId: asset } });
        if (q.assetId !== asset || q.mint !== asset.slice(solanaTestUSDTPrefix.length) || !('totalToken' in q)) {
          throw new Error('Unexpected test token in combined estimate');
        }
      } else if (asset === 'USDC') {
        q = await userRequest('/v1/user/merchant-checkout/offer-combined-usdc', decodeData<MerchantCombinedUsdcPreviewData>, { ...options, body });
        if (!('totalUsdc' in q)) throw new Error('Missing USDC total');
      } else {
        q = await userRequest('/v1/user/merchant-checkout/preview-combined-sol', decodeData<MerchantCombinedSolPreviewData>,
          { ...options, body: { ...body, includeOffer: true } });
        if (!('totalSol' in q)) throw new Error('Missing SOL total');
      }
      controller.signal.throwIfAborted();
      if (q.orderIdx !== row.idx || q.amountUsd !== row.amountUsd || q.walletAddress !== wallet ||
        cents(q.balanceUsd) !== share || cents(q.chainUsd) !== total - share || q.expiresAt > row.expiresAt || q.expiresAt <= Date.now()) {
        throw new Error('Unexpected combined payment estimate');
      }
      setQuote(q);
    } catch (e) { if (!controller.signal.aborted) setError(e); }
    finally { if (!controller.signal.aborted) { active.current = undefined; setBusy(false); } }
  }

  const offer = token ?? usdc ?? sol;
  const canReserve = offer?.quoteIdx && !offer.insufficientUsd && !(token?.insufficientToken ?? usdc?.insufficientUsdc ?? sol?.insufficientSol);
  const write = useCheckoutWrite();
  async function reserve() {
    if (!canReserve || !offer || active.current || Date.now() >= offer.expiresAt) return;
    const controller = new AbortController();
    active.current = controller;
    setBusy(true); setError(undefined);
    try {
      const options = { method: 'POST' as const, body: { shareToken: row.shareToken, quoteIdx: offer.quoteIdx,
        balanceUsd: offer.balanceUsd, failureFeeCapUsd: offer.failureFeeCapUsd }, signal: controller.signal };
      await write(async () => {
        const result = await userRequest('/v1/user/merchant-checkout/reserve-combined-' + routeFor(asset), decodeData<Reservation>, options);
        controller.signal.throwIfAborted();
        const sameTotal = token ? 'totalToken' in result && result.assetId === token.assetId && result.totalToken === token.totalToken :
          usdc ? 'totalUsdc' in result && result.totalUsdc === usdc.totalUsdc : 'totalSol' in result && result.totalSol === sol?.totalSol;
        if (!sameTotal || result.quoteIdx !== offer.quoteIdx || result.balanceUsd !== offer.balanceUsd || result.failureFeeCapUsd !== offer.failureFeeCapUsd ||
          result.walletAddress !== wallet || result.expiresAt !== offer.expiresAt || !['reserved_unsigned', 'released', 'accepted', 'settled', 'failed'].includes(result.state)) {
          throw new Error('Unexpected combined reservation receipt');
        }
        refresh();
      });
    } catch (e) { if (!controller.signal.aborted) setError(e); }
    finally { if (!controller.signal.aborted) { active.current = undefined; setBusy(false); } }
  }

  return <section>
    {clock}
    <Button disabled={!valid || busy || Date.now() >= row.expiresAt} onClick={() => void preview()}>{t(busy && !quote ? 'checkoutQuoteLoading' : expired ? 'reviewRefresh' : testToken ? 'combinedTestUsdtMode' : asset === 'USDC' ? 'combinedUsdcMode' : 'combinedSolMode')}</Button>
    {error !== undefined && <Failure error={error}/>}
    {quote && <>
      <dl><dt>{t('combinedBalanceShare')}</dt><dd>{quote.balanceUsd} USD</dd>
        <dt>{t('combinedChainShare', { asset: label })}</dt><dd>{quote.chainUsd} USD · {token?.principalToken ?? usdc?.principalUsdc ?? sol?.principalSol} {label}</dd>
        {(usdc || token) && <><dt>1 {label}</dt><dd>{token?.usdPerToken ?? usdc?.usdPerUsdc} USD</dd></>}
        <dt>1 SOL</dt><dd>{quote.usdPerSol} USD</dd>
        <dt>{t('combinedNetworkFee')}</dt><dd>{quote.estimatedFeeSol} SOL · {t('combinedCap', { fee: quote.maxFeeSol })}</dd>
        {(usdc || token) && <><dt>{t('combinedFeeInToken')}</dt><dd>{token?.feeToken ?? usdc?.feeUsdc} {label}</dd></>}
        <dt>{t('combinedWalletTotal', { asset: label })}</dt><dd>{token?.totalToken ?? usdc?.totalUsdc ?? sol?.totalSol} {label}</dd>
        <dt>{t('combinedFailureHold')}</dt><dd>{quote.failureFeeCapUsd} USD</dd>
        <dt>{t('combinedRequiredUsd')}</dt><dd>{quote.requiredUsd} USD</dd></dl>
      <CheckoutFees orderUsd={row.amountUsd} walletTotal={(token?.totalToken ?? usdc?.totalUsdc ?? sol?.totalSol) + ' ' + label}
        estimate={quote.estimatedFeeSol + ' SOL'} cap={quote.maxFeeSol + ' SOL'} failureUsd={quote.failureFeeCapUsd}/>
      {funding && funding !== '0' && <p>{t('combinedPlatformFunding', { funding, asset: label })}</p>}
      {canReserve && <>
        <p>{t('combinedReserveConsent', { principal: quote.balanceUsd, fee: quote.failureFeeCapUsd })}</p>
        <Button color="primary" disabled={busy} onClick={() => void reserve()}>{t('combinedReserveAction')}</Button>
      </>}
      {quote.insufficientUsd && <p role="alert">{t('combinedInsufficientUsd')}</p>}
      {(token?.insufficientToken || usdc?.insufficientUsdc || sol?.insufficientSol) && <p role="alert">{t('combinedInsufficientAsset', { asset: label })}</p>}
    </>}
  </section>;
}

function reservedPayment(row: MerchantCheckoutData) {
  if (row.combinedTokenReservedQuoteIdx) {
    const asset = row.combinedTokenReservedAssetId;
    if (!isMerchantTestUsdt(asset)) return;
    return { asset, quoteIdx: row.combinedTokenReservedQuoteIdx, expiresAt: row.combinedTokenReserveExpiresAt,
      state: row.combinedTokenState, wallet: row.combinedTokenReservedWallet, balanceUsd: row.combinedTokenReservedBalanceUsd,
      failureUsd: row.combinedTokenReservedFailureUsd, totalAsset: row.combinedTokenReservedTotalToken, hash: row.combinedTokenSigningMessageSha256 };
  }
  if (row.combinedUsdcReservedQuoteIdx) {
    return { asset: 'USDC' as const, quoteIdx: row.combinedUsdcReservedQuoteIdx, expiresAt: row.combinedUsdcReserveExpiresAt,
      state: row.combinedUsdcState, wallet: row.combinedUsdcReservedWallet, balanceUsd: row.combinedUsdcReservedBalanceUsd,
      failureUsd: row.combinedUsdcReservedFailureUsd, totalAsset: row.combinedUsdcReservedTotalUsdc, hash: row.combinedUsdcSigningMessageSha256 };
  }
  return { asset: 'SOL' as const, quoteIdx: row.combinedSolReservedQuoteIdx, expiresAt: row.combinedSolReserveExpiresAt,
    state: row.combinedSolState, wallet: row.combinedSolReservedWallet, balanceUsd: row.combinedSolReservedBalanceUsd,
    failureUsd: row.combinedSolReservedFailureUsd, totalAsset: row.combinedSolReservedTotalSol, hash: undefined };
}

export function CombinedSolReceipt({ row, userIdx, refresh }: { row: MerchantCheckoutData; userIdx: string; refresh: () => void }) {
  const { t } = useTranslation();
  const [busy, setBusy] = useState(false), [error, setError] = useState<unknown>();
  const active = useRef<AbortController>();
  useEffect(() => () => active.current?.abort(), []);
  const [submitted, setSubmitted] = useState(false);
  const reservation = reservedPayment(row);
  const { expiresAt, state } = reservation ?? {};
  const unsigned = !state || state === 'reserved_unsigned';
  useEffect(() => {
    if (busy || !unsigned || !expiresAt) return;
    const timer = setTimeout(refresh, Math.max(5000, expiresAt - Date.now()));
    return () => clearTimeout(timer);
  }, [busy, unsigned, expiresAt, refresh]);
  if (!reservation) return <Failure error={new Error('Invalid combined reservation asset')}/>;
  const { asset, quoteIdx, wallet, balanceUsd, failureUsd, totalAsset, hash } = reservation;
  const testToken = isMerchantTestUsdt(asset);
  const label = testToken ? t('merchantTestUsdt') : asset;
  const route = routeFor(asset);
  const canSign = state === 'reserved_unsigned' && (asset === 'SOL' || !!hash);
  async function sign() {
    if (!canSign || active.current || submitted || !quoteIdx || !wallet) return;
    const controller = new AbortController(), { signal } = controller;
    active.current = controller;
    setBusy(true); setError(undefined);
    try {
      const options = { method: 'POST' as const, body: { shareToken: row.shareToken, quoteIdx }, signal };
      const q = await userRequest('/v1/user/merchant-checkout/prepare-combined-' + route + '-signing', decodeData<MerchantSolanaQuote>, options);
      const full = cents(row.amountUsd), balance = cents(balanceUsd ?? '');
      const sameAsset = testToken ? 'totalToken' in q && q.totalToken === totalAsset && q.assetId === asset &&
        q.mint === asset.slice(solanaTestUSDTPrefix.length) && q.messageSha256 === hash :
        asset === 'USDC' ? 'totalUsdc' in q && q.totalUsdc === totalAsset && q.messageSha256 === hash :
        'totalSol' in q && q.totalSol === totalAsset;
      if (!sameAsset || full === undefined || !balance || balance >= full || cents(q.amountUsd) !== full - balance ||
        q.quoteIdx !== quoteIdx || q.orderIdx !== row.idx || q.walletAddress !== wallet || q.solFailureFeeCapUsd !== failureUsd || q.expiresAt !== expiresAt) {
        throw new Error('Combined signing terms differ from reserved order');
      }
      const wallets = await listWalletRecords(userIdx, nativeCatalog, nativeVault);
      const local = wallets.find(w => w.available && w.state === 'ready' && w.accounts.some(a => a.network === 'solana' && a.address === wallet));
      if (!local) throw new Error(t('combinedWalletMissing'));
      signal.throwIfAborted();
      const userSignature = await signLocalMerchantSol(userIdx, local.walletId, q, row.idx, q.amountUsd, wallet, signal, asset);
      signal.throwIfAborted();
      if (Date.now() >= q.expiresAt) { refresh(); return; }
      setSubmitted(true);
      const receipt = await userRequest('/v1/user/merchant-checkout/authorize-combined-' + route, decodeData<MerchantCheckoutData>, {
        method: 'POST', body: { shareToken: row.shareToken, quoteIdx, userSignature, solFailureFeeCapUsd: q.solFailureFeeCapUsd }, signal,
      });
      signal.throwIfAborted();
      if (receipt.idx !== row.idx || receipt.shareToken !== row.shareToken || receipt.amountUsd !== row.amountUsd) {
        throw new Error('Unexpected combined payment receipt');
      }
      refresh();
    } catch (e) { if (!signal.aborted) setError(e); }
    finally { if (!signal.aborted) { active.current = undefined; setBusy(false); } }
  }
  async function release() {
    if (!quoteIdx || active.current) return;
    const controller = new AbortController();
    active.current = controller;
    setBusy(true); setError(undefined);
    try {
      const result = await userRequest('/v1/user/merchant-checkout/release-combined-' + route, decodeData<Reservation>, {
        method: 'POST', body: { shareToken: row.shareToken, quoteIdx, ...(testToken && { assetId: asset }) }, signal: controller.signal,
      });
      controller.signal.throwIfAborted();
      if (result.quoteIdx !== quoteIdx || result.state !== 'released' || (testToken && (!('assetId' in result) || result.assetId !== asset))) { throw new Error('Unexpected combined release receipt'); }
      refresh();
    } catch (e) { if (!controller.signal.aborted) setError(e); }
    finally { if (!controller.signal.aborted) { active.current = undefined; setBusy(false); } }
  }
  return <section>
    <p role="status">{t(unsigned ? 'combinedReservedStatus' : state === 'settled' ? 'combinedSettledStatus' : 'combinedSignedStatus', { principal: balanceUsd, fee: failureUsd,
      expiry: new Date(expiresAt!).toLocaleString() })}</p>
    <p className="chain-address">{wallet} · {totalAsset} {label}</p>
    {testToken && <p className="chain-address">{asset.slice(solanaTestUSDTPrefix.length)}</p>}
    {error !== undefined && <Failure error={error}/>}
    {submitted && <p>{t('orderCheckResult')}</p>}
    {unsigned && !submitted && <>
      {asset !== 'SOL' && !canSign && <p>{t('combinedTokenRequote', { asset: label })}</p>}
      {canSign && <Button color="primary" disabled={busy || Date.now() >= expiresAt!} onClick={() => void sign()}>{t('combinedSignAction', { asset: label })}</Button>}
      <Button disabled={busy} onClick={() => void release()}>{t('combinedReleaseAction')}</Button>
    </>}
  </section>;
}
