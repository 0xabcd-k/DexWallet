import { CheckoutFees } from './fees';
import { useContribution } from './split';
import { MerchantWallet, useCheckoutQuote } from './wallet';
import { useEffect, useRef, useState } from 'react';
import { Button } from 'antd-mobile';
import { ApiError, decodeData, type RequestOptions } from '@dexwallet/api-client';
import type { MerchantCheckoutData, MerchantTonPreviewData, MerchantTonUsdtPreviewData, MerchantNileTrxPreviewData, MerchantNileUsdtPreviewData } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { testJettonMaster } from '../../app/native/chain-transfer/ton-deposit-asset';
import { nileDepositUSDTContract } from '../../api/tron-assets';
import { cents } from '../../api/transfers';
import { previewCombinedNile } from './combined-nile';
import { previewCombinedTon, previewCombinedTonUsdt } from './combined-ton';
import { userRequest } from '../../api/account';
import { nativeCatalog, nativeVault } from '../../app/native/local-wallet/bridge';
import { listWalletRecords } from '../../app/native/local-wallet/repository';
import { TonFeeConsent } from './ton-fees';
import { Failure } from '../../auth/context';

type NetworkEstimate = MerchantTonPreviewData | MerchantTonUsdtPreviewData | MerchantNileTrxPreviewData |
  MerchantNileUsdtPreviewData | Awaited<ReturnType<typeof previewCombinedNile>> | Awaited<ReturnType<typeof previewCombinedTon>> |
  Awaited<ReturnType<typeof previewCombinedTonUsdt>>;

const tonPreviewTimeoutMs = 30_000;

export default function NetworkPreview({ row, userIdx, network, refresh }: { row: MerchantCheckoutData; userIdx: string; network: 'ton' | 'nile' | 'combined-nile' | 'combined-ton'; refresh?: () => void }) {
  const { t } = useTranslation();
  const [wallets, setWallets] = useState<{ id: string; name: string; address: string }[]>();
  const [selected, setSelected] = useState('');
  const [preferToken, setPreferToken] = useState(false);
  const ton = network === 'ton' || network === 'combined-ton';
  const combined = network === 'combined-nile' || network === 'combined-ton';
  const balance = useContribution()?.balance ?? '';
  const share = cents(balance), total = cents(row.amountUsd);
  const validShare = share !== undefined && total !== undefined && share > 0n && share < total;
  const hasNative = ton ? (combined ? row.combinedTonPreviewAvailable : row.tonPreviewAvailable)
    : (combined ? row.combinedNileTrxPreviewAvailable : row.nileTrxPreviewAvailable);
  const hasToken = ton ? (combined ? row.combinedTonUsdtPreviewAvailable : row.tonUsdtPreviewAvailable)
    : (combined ? row.combinedNileUsdtPreviewAvailable : row.nileUsdtPreviewAvailable);
  const token = !!hasToken && (!hasNative || preferToken);
  const nativeSymbol = ton ? 'TON' : 'TRX';
  const { quote: preview, setQuote: setPreview, clock, expired } = useCheckoutQuote<NetworkEstimate>(row.expiresAt);
  const [error, setError] = useState<unknown>();
  const [busy, setBusy] = useState(false);
  const active = useRef<AbortController>();
  useEffect(() => {
    let mounted = true;
    void listWalletRecords(userIdx, nativeCatalog, nativeVault).then(records => {
      const items = records.flatMap(record => {
        if (ton && record.tonVersion !== 'v5r1') return [];
        const account = record.accounts.find(a => a.network === (ton ? 'ton-testnet' : 'tron'));
        return record.available && account && record.state === 'ready'
          ? [{ id: record.walletId, name: record.name, address: account.address }] : [];
      });
      if (mounted) setWallets(items);
    }).catch(e => { if (mounted) setError(e); });
    return () => { mounted = false; active.current?.abort(); };
  }, [userIdx, ton]);


  async function estimate(includeChangeEstimate = false) {
    const wallet = wallets?.find(w => w.id === selected);
    if (!wallet || active.current || Date.now() >= row.expiresAt || (combined && !validShare)) return;
    const controller = new AbortController();
    active.current = controller;
    setBusy(true); setError(undefined);
    if (!includeChangeEstimate) setPreview(undefined);
    try {
      const body = { shareToken: row.shareToken, walletAddress: wallet.address };
      const options: RequestOptions = { method: 'POST', body, signal: controller.signal };
      let q: NetworkEstimate;
      if (network === 'combined-ton') {
        const split = { ...body, balanceUsd: balance };
        q = token ? await previewCombinedTonUsdt(split, row.amountUsd, controller.signal, row.combinedTonUsdtPaymentAvailable)
          : await previewCombinedTon(split, row.amountUsd, controller.signal, row.combinedTonPaymentAvailable);
      } else if (network === 'combined-nile') {
        q = await previewCombinedNile({ ...body, balanceUsd: balance }, token, row.amountUsd, controller.signal);
      } else if (ton && token) {
        q = await userRequest('/v1/user/merchant-checkout/preview-ton-usdt', decodeData<MerchantTonUsdtPreviewData>, {
          ...options, body: includeChangeEstimate ? { ...body, includeChangeEstimate, includeFeeOffer: true } : body, timeoutMs: tonPreviewTimeoutMs,
        });
        if (q.master !== testJettonMaster) throw new Error('Unexpected TON test USDT master');
        if (includeChangeEstimate && (!q.changeNetworkTon || !q.changeNetworkUsd || !q.changeReserveTon)) throw new Error('Incomplete TON test USDT change estimate');
      } else if (ton) {
        q = await userRequest('/v1/user/merchant-checkout/preview-ton', decodeData<MerchantTonPreviewData>, {
          ...options, body: { ...body, includeFeeOffer: true }, timeoutMs: tonPreviewTimeoutMs,
        });
      } else if (token) {
        q = await userRequest('/v1/user/merchant-checkout/preview-nile-usdt', decodeData<MerchantNileUsdtPreviewData>, options);
        if (q.contract !== nileDepositUSDTContract) throw new Error('Unexpected Nile token contract');
      } else {
        q = await userRequest('/v1/user/merchant-checkout/preview-nile-trx', decodeData<MerchantNileTrxPreviewData>, options);
      }
      controller.signal.throwIfAborted();
      if (q.orderIdx !== row.idx || (!combined && q.amountUsd !== row.amountUsd) || q.walletAddress !== wallet.address ||
          !Number.isSafeInteger(q.expiresAt) || q.expiresAt <= Date.now() || q.expiresAt > row.expiresAt) throw new Error('Unexpected merchant estimate');
      setPreview(q);
    } catch (e) { if (!controller.signal.aborted) setError(e); }
    finally { active.current = undefined; if (!controller.signal.aborted) setBusy(false); }
  }

  const tonSplitNotice = token ? (row.combinedTonUsdtPaymentAvailable ? 'combinedTonUsdtPayNotice' : 'combinedTonUsdtNotice')
    : row.combinedTonPaymentAvailable ? 'combinedTonPayNotice' : 'combinedTonNotice';
  const notice = combined ? (ton ? tonSplitNotice : 'combinedNileNotice')
    : ton && token ? 'tonUsdtMerchantPreviewOnly' : ton ? 'tonMerchantPreviewOnly' : 'nileMerchantPreviewOnly';
  return <section>
    <p role="status">{t(notice)}</p>
    {(token || network === 'combined-ton') && error instanceof ApiError && error.code === 'INSUFFICIENT_BALANCE'
      ? <p role="alert">{network === 'combined-ton' && !token ? t('combinedInsufficientAsset', { asset: 'TON' }) : t(ton ? 'tonMerchantInsufficientToken' : 'nileMerchantInsufficientToken')}</p> : error !== undefined && <Failure error={error}/>}
    {hasNative && hasToken && <label>{t('payAsset')} <select value={token ? 'USDT' : nativeSymbol} disabled={busy}
      onChange={e => { setPreferToken(e.target.value === 'USDT'); setPreview(undefined); setError(undefined); }}>
      <option value={nativeSymbol}>{nativeSymbol}</option><option value="USDT">{t('merchantTestUsdt')}</option>
    </select></label>}
    {token && <p className="chain-address">{t('merchantTestUsdt')} · {ton ? testJettonMaster : nileDepositUSDTContract}</p>}
    {wallets?.length ? <>
      <MerchantWallet row={row} wallets={wallets} selected={selected} network={ton ? 'ton-testnet' : 'tron-nile'} asset={token ? t('merchantTestUsdt') : nativeSymbol}
        disabled={busy} choose={id => { setSelected(id); setPreview(undefined); setError(undefined); }}/>
      {clock}
      {preview && 'split' in preview && <>
        <dl>
          <dt>{t('combinedBalanceShare')}</dt><dd style={preview.split.insufficientUsd ? { color: 'var(--adm-color-danger)' } : undefined}>{preview.split.balanceUsd} USD</dd>
          <dt>{t('combinedChainShare', { asset: token ? 'USDT' : nativeSymbol })}</dt><dd>{'chainUsd' in preview ? preview.chainUsd : preview.amountUsd} USD</dd>
        </dl>
        {preview.split.insufficientUsd && <p role="alert">{t('combinedInsufficientUsd')}</p>}
      </>}
      {ton && preview && 'gasBudgetTon' in preview && <CheckoutFees orderUsd={row.amountUsd}
        walletTotal={'totalUsdt' in preview ? preview.totalUsdt + ' USDT' : preview.totalTon + ' TON'}
        estimate={preview.simulatedGasTon + ' TON'} cap={preview.gasBudgetTon + ' TON'}
        walletPaid={'walletPaidTon' in preview && preview.walletPaidTon !== '0' ? preview.walletPaidTon + ' TON' : undefined}
        failureUsd={preview.failureBudgetUsd} changeUsd={preview.changeBudgetUsd} executionDeadline={preview.tonValidUntil}/>}
      {ton && !token && preview && 'principalTon' in preview && <><dl>
        <dt>1 TON</dt><dd>{preview.usdPerTon} USD</dd>
        <dt>{t(combined ? 'combinedWalletPrincipal' : 'merchantSolPrincipal')}</dt><dd>{preview.principalTon} TON</dd>
        <dt>{t('tonMerchantSimulatedGas')}</dt><dd>{preview.simulatedGasTon} TON</dd>
        <dt>{t('tonMerchantGasBudget')}</dt><dd>{preview.gasBudgetTon} TON</dd>
        <dt>{combined ? t('combinedWalletTotal', { asset: 'TON' }) : t('tonMerchantTotal')}</dt><dd>{preview.totalTon} TON</dd>
        <dt>{t('tonMerchantFailureBudget')}</dt><dd>{preview.failureBudgetUsd} USD</dd>
        {preview.changeBudgetTon && <><dt>{t('tonMerchantChangeBudget')}</dt><dd>{preview.changeBudgetTon} TON · {preview.changeBudgetUsd} USD</dd></>}
        {'requiredUsd' in preview && <><dt>{t('combinedRequiredUsd')}</dt><dd style={preview.insufficientUsd ? { color: 'var(--adm-color-danger)' } : undefined}>{preview.requiredUsd} USD</dd></>}
      </dl>
      {!combined && preview.insufficientUsd && <p role="alert">{t('tonMerchantNoReserve')}</p>}
      {preview.quoteIdx && (!combined || (row.combinedTonPaymentAvailable && 'chainUsd' in preview)) && <TonFeeConsent key={preview.quoteIdx} quote={preview} token={row.shareToken} userIdx={userIdx} walletId={selected} refresh={refresh}/>}
      </>}
      {ton && token && preview && 'master' in preview && <><dl>
        <dt>1 USDT</dt><dd>{preview.usdPerUsdt} USD</dd>
        <dt>1 TON</dt><dd>{preview.usdPerTon} USD</dd>
        <dt>{t(combined ? 'combinedWalletPrincipal' : 'merchantSolPrincipal')}</dt><dd>{preview.principalUsdt} USDT</dd>
        <dt>{t('tonMerchantSimulatedGas')}</dt><dd>{preview.simulatedGasTon} TON</dd>
        <dt>{t('tonMerchantGasBudget')}</dt><dd>{preview.gasBudgetTon} TON</dd>
        {preview.walletPaidTon !== '0' && <><dt>{t('tonMerchantWalletPaid')}</dt><dd>{preview.walletPaidTon} TON</dd></>}
        {preview.platformReserveTon !== '0' && <><dt>{t('tonMerchantPlatformReserve')}</dt><dd>{preview.platformReserveTon} TON</dd></>}
        <dt>{t('tonMerchantTokenFeeBudget')}</dt><dd>{preview.feeBudgetUsdt} USDT</dd>
        <dt>{combined ? t('combinedWalletTotal', { asset: 'USDT' }) : t('tonMerchantTotal')}</dt><dd>{preview.totalUsdt} USDT</dd>
      </dl>
      {preview.changeNetworkTon === undefined
        ? <Button disabled={busy} onClick={() => void estimate(true)}>{t('tonUsdtReviewFeeLimits')}</Button>
        : preview.feeBudgetUsdt !== '0' && <><p>{t('tonMerchantChangeEstimateAmount', { amount: preview.feeBudgetUsdt })}</p><dl>
          <dt>{t('tonMerchantChangeNetwork')}</dt><dd>{preview.changeNetworkTon} TON · {preview.changeNetworkUsd} USD</dd>
          {preview.changeReserveTon !== '0' && <><dt>{t('tonMerchantChangeReserve')}</dt><dd>{preview.changeReserveTon} TON</dd></>}
        </dl></>}
      {preview.failureBudgetUsd && preview.changeBudgetUsd && <dl>
        <dt>{t('tonMerchantFailureBudget')}</dt><dd>{preview.failureBudgetUsd} USD</dd>
        <dt>{t('tonUsdtChangeCap')}</dt><dd>{preview.changeBudgetUsd} USD</dd>
        {'requiredUsd' in preview && <><dt>{t('combinedRequiredUsd')}</dt><dd style={preview.insufficientUsd ? { color: 'var(--adm-color-danger)' } : undefined}>{preview.requiredUsd} USD</dd></>}
      </dl>}
      {!combined && preview.insufficientUsd && <p role="alert">{t('tonMerchantNoReserve')}</p>}
      {(!combined || (row.combinedTonUsdtPaymentAvailable && 'chainUsd' in preview)) && preview.quoteIdx && preview.failureBudgetUsd && preview.changeBudgetUsd && <TonFeeConsent key={preview.quoteIdx} quote={preview} token={row.shareToken} userIdx={userIdx} walletId={selected} refresh={refresh}/>}
      </>}
      {!ton && preview && 'energyBurnTrx' in preview && token && <><dl>
        <dt>1 USDT</dt><dd>{preview.usdPerUsdt} USD</dd>
        <dt>1 TRX</dt><dd>{preview.usdPerTrx} USD</dd>
        <dt>{t(combined ? 'combinedWalletPrincipal' : 'merchantSolPrincipal')}</dt><dd>{preview.principalUsdt} USDT</dd>
        <dt>{t('nileMerchantEnergyBurn')}</dt><dd>{preview.energyBurnTrx} TRX</dd>
        <dt>{t('nileMerchantBandwidthBurn')}</dt><dd>{preview.bandwidthBurnTrx} TRX</dd>
        <dt>{t('nileMerchantGasTotal')}</dt><dd style={preview.insufficientTrx ? { color: 'var(--adm-color-danger)' } : undefined}>{preview.estimatedBurnTrx} TRX</dd>
        <dt>{t('nileMerchantEnergyLimit')}</dt><dd>{preview.energyLimitTrx} TRX</dd>
        <dt>{t('nileMerchantFullBurn')}</dt><dd>{preview.burnWithoutBandwidthTrx} TRX</dd>
      </dl>{preview.insufficientTrx && <p role="alert">{t('nileMerchantInsufficientTrx')}</p>}</>}
      {preview && 'principalTrx' in preview && !token && <><dl>
        <dt>1 TRX</dt><dd>{preview.usdPerTrx} USD</dd>
        <dt>{t(combined ? 'combinedWalletPrincipal' : 'merchantSolPrincipal')}</dt><dd>{preview.principalTrx} TRX</dd>
        <dt>{t('nileMerchantBurn')}</dt><dd>{preview.estimatedBurnTrx} TRX</dd>
        <dt>{t('nileMerchantFullBurn')}</dt><dd>{preview.burnWithoutBandwidthTrx} TRX</dd>
        <dt>{t('nileMerchantTotal')}</dt><dd style={preview.insufficientBalance ? { color: 'var(--adm-color-danger)' } : undefined}>{preview.estimatedTotalTrx} TRX</dd>
      </dl>{preview.insufficientBalance && <p role="alert">{t('transferInsufficient')}</p>}</>}
      <Button disabled={busy || !selected || Date.now() >= row.expiresAt || (combined && !validShare)} onClick={() => void estimate()}>{t(busy && !preview ? 'checkoutQuoteLoading' : expired ? 'reviewRefresh' : ton && token ? 'tonMerchantUsdtEstimate' : ton ? 'tonMerchantEstimate' : token ? 'nileMerchantUsdtEstimate' : 'nileMerchantEstimate')}</Button>
    </> : wallets && <p>{t(ton ? 'tonMerchantEmpty' : 'nileMerchantEmpty')}</p>}
  </section>;
}
