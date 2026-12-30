import { CheckoutWrite } from './write';
import { lazy, Suspense, useEffect, useRef, useState } from 'react';
import { Button } from 'antd-mobile';
import { Link, useLocation, useParams } from 'react-router';
import { decodeData } from '@dexwallet/api-client';
import type { MerchantCheckoutData, TransferPolicyData } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { isMerchantTestUsdt, solanaTestUSDTPrefix } from '../../api/solana-assets';
import { userRequest } from '../../api/account';
import { getBalances, AccountKind } from '../../api/balances';
import { cents, getTransferPolicy } from '../../api/transfers';
import { Failure, useAuth } from '../../auth/context';
import { session } from '../../auth/session';
import { baseDepositETH } from '../../app/native/chain-transfer/base-deposit-asset';
import { CheckoutReturn } from './return';
import { ReturnProgress, validReturns } from './return-progress';
import { BalanceSummary } from '../payment/review';
import { showAppGuide } from '../transfers/app-download';

const SolCheckout = import.meta.env.NATIVE_APP ? lazy(() => import('./sol')) : undefined;

const TonReturns = import.meta.env.NATIVE_APP ? lazy(() => import('./combined-ton-returns')) : undefined;
const BaseReturns = import.meta.env.NATIVE_APP ? lazy(() => import('./combined-base-returns')) : undefined;
const CombinedReturns = import.meta.env.NATIVE_APP ? lazy(() => import('./combined-sol-returns')) : undefined;

const CombinedReceipt = import.meta.env.NATIVE_APP ? lazy(() => import('./combined-sol').then(m => ({ default: m.CombinedSolReceipt }))) : undefined;

const BaseCheckout = import.meta.env.NATIVE_APP ? lazy(() => import('./base')) : undefined;

const BaseSplitReceipt = import.meta.env.NATIVE_APP ? lazy(() => import('./combined-base').then(m => ({ default: m.CombinedBaseReceipt }))) : undefined;

const TonSplitReceipt = import.meta.env.NATIVE_APP ? lazy(() => import('./combined-ton-reservation')) : undefined;
const NetworkPreview = import.meta.env.NATIVE_APP ? lazy(() => import('./preview')) : undefined;

type Budget = { balance: string; policy: TransferPolicyData };
function paymentProblem(amount: string, { balance, policy }: Budget) {
  const value = cents(amount), min = cents(policy.plan.minAmount), max = cents(policy.plan.maxAmount);
  const remaining = cents(policy.remainingToday), available = cents(balance);
  if (value === undefined || min === undefined || max === undefined || remaining === undefined || available === undefined || value <= 0n) return 'invalidTransferAmount';
  if (policy.merchantPaymentRestricted) return 'transactionRestricted';
  if (Date.parse(policy.restrictedUntil) > Date.now()) return 'transferRestricted';
  if (value < min || value > max) return 'transferAmountLimit';
  if (value > remaining) return 'transferDailyLimit';
  if (value > available) return 'transferInsufficient';
  return '';
}

export default function MerchantCheckout() {
  const { token = '' } = useParams(), location = useLocation(), auth = useAuth();
  const scanned: unknown = location.state?.orderCode;
  const code = typeof scanned === 'string' ? scanned : token;
  const returnsOnly = new URLSearchParams(location.search).get('view') === 'returns';
  return <Checkout key={JSON.stringify([auth.session.generation, token, code, returnsOnly])} token={token} code={code} returnsOnly={returnsOnly}/>;
}

function Checkout({ token, code, returnsOnly }: { token: string; code: string; returnsOnly: boolean }) {
  const { t } = useTranslation(), { launch, session: identity } = useAuth();
  const [row, setRow] = useState<MerchantCheckoutData>(), [budget, setBudget] = useState<Budget>();
  const [error, setError] = useState<unknown>(), [refresh, setRefresh] = useState(0), [busy, setBusy] = useState(false);
  const [checkResult, setCheckResult] = useState(false);
  const [method, setMethod] = useState('balance');
  const [network, setNetwork] = useState('solana');
  const solAvailable = !!(row?.solPaymentAvailable || row?.solUsdcPaymentAvailable || row?.solTestUsdtAssetId);
  const trackOriginal = row && (!row.methods.includes('combined') || row.solAttemptStatus || row.baseState || row.tonPaymentState);
  const baseAvailable = row?.baseUsdcAvailable || row?.baseEthAvailable;
  const combinedBaseIdx = row?.combinedBaseUsdcQuoteIdx ?? row?.combinedBaseEthQuoteIdx;
  const baseSymbol = row?.baseAssetId === baseDepositETH ? 'ETH' : 'USDC';
  const combinedTestAsset = isMerchantTestUsdt(row?.combinedTestUsdtAssetId) ? row.combinedTestUsdtAssetId : undefined;
  const combinedNile = row?.combinedNileTrxPreviewAvailable || row?.combinedNileUsdtPreviewAvailable;
  const mini = !import.meta.env.NATIVE_APP && launch.mode === 'telegram';
  const selectedMethod = mini ? row?.methods.find(v => v === 'balance')
    : row?.methods.includes(method) ? method : row?.methods[0];
  const networks = [
    ...(row?.combinedSolPreviewAvailable ? [{ id: 'combined-sol', name: t('combinedSolMode') }] : []),
    ...(row?.combinedUsdcPreviewAvailable ? [{ id: 'combined-usdc', name: t('combinedUsdcMode') }] : []),
    ...(combinedTestAsset ? [{ id: 'combined-test-usdt', name: t('combinedTestUsdtMode') }] : []),
    ...(row?.combinedBaseEthPreviewAvailable ? [{ id: 'combined-base-eth', name: t('combinedBaseEthMode') }] : []),
    ...(row?.combinedBaseUsdcPreviewAvailable ? [{ id: 'combined-base-usdc', name: t('combinedBaseUsdcMode') }] : []),
    ...(combinedNile ? [{ id: 'combined-nile', name: t('combinedNileMode') }] : []),
    ...(row?.combinedTonPreviewAvailable || row?.combinedTonUsdtPreviewAvailable ? [{ id: 'combined-ton', name: t(row.combinedTonPaymentAvailable || row.combinedTonUsdtPaymentAvailable ? 'combinedTonPayMode' : 'combinedTonMode') }] : []),
    ...(solAvailable ? [{ id: 'solana', name: 'Solana Devnet' }] : []),
    ...(baseAvailable ? [{ id: 'base', name: 'Base Sepolia' }] : []),
    ...(row?.nileTrxPreviewAvailable || row?.nileUsdtPreviewAvailable ? [{ id: 'nile', name: 'TRON Nile' }] : []),
    ...(row?.tonPreviewAvailable || row?.tonUsdtPreviewAvailable ? [{ id: 'ton', name: 'TON Testnet' }] : []),
  ].filter(n => selectedMethod === (n.id.startsWith('combined-') ? 'combined' : 'chain'));
  const selectedNetwork = networks.find(n => n.id === network)?.id ?? networks[0]?.id;
  const previewNetwork = selectedNetwork === 'ton' || selectedNetwork === 'nile' || selectedNetwork === 'combined-nile' || selectedNetwork === 'combined-ton'
    ? selectedNetwork : undefined;
  const combinedBase = selectedNetwork === 'combined-base-eth' ? 'ETH' : selectedNetwork === 'combined-base-usdc' ? 'USDC' : undefined;
  const combinedAsset = selectedNetwork === 'combined-test-usdt' ? combinedTestAsset :
    selectedNetwork === 'combined-usdc' ? 'USDC' : selectedNetwork === 'combined-sol' ? 'SOL' : undefined;
  const running = useRef(false);
  useEffect(() => {
    const controller = new AbortController(), ticket = session.capture();
    const { signal } = controller;
    setRow(undefined); setBudget(undefined); setError(undefined);
    async function read() {
      const v = await userRequest('/v1/user/merchant-checkout', decodeData<MerchantCheckoutData>, { method: 'POST', body: { code }, signal }, ticket);
      if (signal.aborted) return;
      if (v.shareToken !== token) throw new Error('Order link mismatch');
      if (!validReturns(v.combinedReturns)) throw new Error('Invalid combined return progress');
      setRow(v); setCheckResult(false);
      if (!returnsOnly && v.state === 'open' && v.balancePaymentAvailable) {
        const [accounts, policy] = await Promise.all([getBalances(signal), getTransferPolicy(ticket)]);
        if (!signal.aborted) setBudget({ balance: accounts.find(a => a.kind === AccountKind.usd)!.balance, policy });
      }
    }
    void read().catch(e => { if (!signal.aborted) setError(e); });
    return () => controller.abort();
  }, [code, token, refresh, returnsOnly]);

  useEffect(() => {
    if (returnsOnly || row?.state !== 'open' || busy || checkResult) return;
    const resets = [row.expiresAt, Date.parse(budget?.policy.resetAt ?? ''), Date.parse(budget?.policy.restrictedUntil ?? '')];
    const next = Math.min(row.expiresAt, ...resets.filter(at => at > Date.now()));
    const id = setTimeout(() => setRefresh(n => n + 1), Math.max(1000, next - Date.now() + 1));
    return () => clearTimeout(id);
  }, [row, budget, busy, checkResult, returnsOnly]);
  const refundQuantity = row?.refundTonUsdt ?? row?.refundTon ?? row?.refundEth ?? row?.refundTestUsdt ?? row?.refundUsdc ?? row?.refundSol;
  const refundAsset = row?.refundTonUsdt ? t('merchantTestUsdt') : row?.refundTon ? 'TON' : row?.refundEth ? 'ETH' : row?.refundTestUsdt ? t('merchantTestUsdt') : row?.refundUsdc ? 'USDC' : 'SOL';
  const problem = row && budget ? paymentProblem(row.amountUsd, budget) : '';
  async function confirm() {
    if (selectedMethod !== 'balance' || running.current || !row?.balancePaymentAvailable || row.state !== 'open' || checkResult || !budget || paymentProblem(row.amountUsd, budget) || row.expiresAt <= Date.now()) return;
    await write(async () => {
      const paid = await userRequest('/v1/user/merchant-checkout/pay-balance', decodeData<MerchantCheckoutData>, {
        method: 'POST', body: { orderIdx: row.idx, amountUsd: row.amountUsd, shareToken: token },
      });
      if (paid.idx !== row.idx || paid.shareToken !== token || paid.amountUsd !== row.amountUsd || paid.state !== 'paid' || !paid.paymentIdx || paid.paidMethod !== 'balance' || paid.feeUsd !== '0.00') throw new Error('Unexpected payment receipt');
      setRow(paid); setBudget(undefined);
    });
  }
  async function write(request: () => Promise<void>) {
    if (running.current || checkResult) return;
    running.current = true; setBusy(true); setError(undefined);
    try { await request(); }
    catch (e) { setError(e); setCheckResult(true); }
    finally { running.current = false; setBusy(false); }
  }
  const returns = row && identity.credential && row.methods.includes('combined') && <>
    {!!row.combinedReturns?.length && <ReturnProgress rows={row.combinedReturns} mini={mini}/>}
    {TonReturns && <Suspense fallback={null}><TonReturns shareToken={token} refresh={refresh}/></Suspense>}
    {BaseReturns && <Suspense fallback={null}><BaseReturns shareToken={token} refresh={refresh}/></Suspense>}
    {CombinedReturns && <Suspense fallback={null}><CombinedReturns shareToken={token} refresh={refresh}/></Suspense>}
  </>;
  const query = <Button disabled={busy} onClick={() => setRefresh(n => n + 1)}>{t('orderRefresh')}</Button>;
  if (returnsOnly) return <section className="transfer-page return-detail">
    <h1>{t('returnOrder')}</h1>
    {error !== undefined ? <Failure error={error}/> : row ? <>
      <header className="checkout-summary">
        <h2>{row.title}</h2><p>{t('orderMerchant')} · {row.merchantName}</p>
        <p>{t('returnOrderNumber')} · {row.idx}</p>
        <p>{t('historyOrderAmount')} · {row.amountUsd} USD</p>
        <p>{t('returnOrderState')} · {t('order_' + row.state)}</p>
      </header>
      {row.combinedReturns?.length ? returns : <p role="status">{t('returnNoMatch')}</p>}
    </> : <p role="status">{t('common:loading')}</p>}
    {query}
  </section>;
  return <section className={row?.state === 'open' ? 'transfer-page checkout-review' : 'transfer-page'}><h1>{t('orderCheckout')}</h1>
    {error !== undefined && <Failure error={error}/>}
    {row ? <>
      <header className="checkout-summary" data-state={row.state}>
        <h2>{row.title}</h2><p>{t('orderMerchant')} · {row.merchantName}</p>
        <p>{t('returnOrderNumber')} · <bdi>{row.idx}</bdi></p>
        <strong>{row.amountUsd} USD</strong><p role="status">{t('order_' + row.state)}</p>
        {row.state === 'processing' && <p>{t('orderWait')}</p>}
        {(row.state === 'closed' || row.state === 'expired') && <p>{t('orderEnded')}</p>}
      </header>
      {returns}
      {row.state === 'paid' ? row.paymentIdx && <>
        {row.paidMethod && <p>{t('order_' + row.paidMethod)}{row.feeUsd && <> · {t('transferFee')} {row.feeUsd} USD</>}</p>}
        <p>{t('orderReceipt')} · {row.paymentIdx}{!!row.paidAt && <><br/>{new Date(row.paidAt).toLocaleString()}</>}</p>
        {row.refundIdx && <section><h2>{t('entryMerchantRefund')}</h2>
        {refundQuantity ? <><p>{t('solOrderRefund_' + row.refundState, { asset: refundAsset })} · {refundQuantity} {refundAsset}</p>
          {row.refundBalanceUsd && <p>{t(row.refundState === 'refunded' ? 'splitBalanceReturned' : 'splitBalanceOriginal')} · {row.refundBalanceUsd} USD</p>}
          {row.refundTonHash && <p className="chain-address">{t('baseOrderRefundHash')}<br/>{row.refundTonHash}</p>}
          {row.refundBaseHash && <p className="chain-address">{t('baseOrderRefundHash')}<br/>{row.refundBaseHash}</p>}
          {row.refundSolSignature && <p className="chain-address">{t('solOrderRefundSignature')}<br/>{row.refundSolSignature}</p>}
          <p>{t('solOrderRefundTerms')}</p></> : <p>{t('balanceRefund_' + row.refundState)} · {row.refundAmountUsd} USD</p>}
        <p>{t('balanceRefundId')} · {row.refundIdx}</p></section>}
        {(row.paidMethod === 'balance' || (row.refundBalanceUsd && row.refundState === 'refunded')) && <Link to="/balance">{t('orderBill')}</Link>}
        <CheckoutReturn key={refresh} row={row} code={code}/>
      </>
        : <p>{t('orderDeadline')} · {new Date(row.expiresAt).toLocaleString()}</p>}
      {row.solPaidUsdc && <p>{t('merchantTokenPaid', { total: row.solPaidUsdc, fee: row.solChargedFeeUsdc, asset: 'USDC' })}</p>}
      {row.solTokenAssetId?.startsWith(solanaTestUSDTPrefix) && row.solPaidToken && <p className="chain-address">
        {t('merchantTokenPaid', { total: row.solPaidToken, fee: row.solChargedFeeToken, asset: t('merchantTestUsdt') })}<br/>{row.solTokenAssetId.slice(solanaTestUSDTPrefix.length)}
      </p>}
      {row.solTxSignature && <p className="chain-address">{t('solDepositTransaction')} · {row.solTxSignature}</p>}
      {row.solAttemptStatus === 'failed' && !row.solFailureFeeCapUsd && <p role="status">{t('merchantSolFailed')}</p>}
      {row.solFailureFeeCapUsd && <p>{t('solReserveReceipt', {cap:row.solFailureFeeCapUsd,charged:row.solFailureFeeChargedUsd ?? '—'})} · {t(row.solAttemptStatus === 'expired_unpaid' && row.solFailureFeeOutcome === 'not_executed' ? 'combinedSolExpiredUnpaid' : 'solGas_' + (row.solFailureFeeOutcome || 'pending'))}</p>}
      {row.solNetworkFee && <p>{t('solDepositActualFee')} · {row.solNetworkFee} SOL</p>}
      {row.combinedTonBalanceUsd && <p>{t('combinedBalanceShare')} · {row.combinedTonBalanceUsd} USD</p>}
      {(row.combinedTonReservedQuoteIdx || row.combinedTonUsdtReservedQuoteIdx) && TonSplitReceipt && identity.credential && <Suspense fallback={null}>
        <TonSplitReceipt key={row.combinedTonReservedQuoteIdx ?? row.combinedTonUsdtReservedQuoteIdx} row={row} userIdx={identity.credential.idx} refresh={() => setRefresh(n => n + 1)}/>
      </Suspense>}
      {row.tonPaymentState && <p role="status">TON · {(row.tonFailureOutcome === 'not_executed' ? t('solGas_not_executed') : t('tonMerchantStatus', {context: row.tonPaymentState}))}</p>}
      {row.tonFailureCapUsd && <p>{t('solReserveReceipt',{cap:row.tonFailureCapUsd,charged:row.tonFailureChargedUsd ?? '—'})} · {t('solGas_' + (row.tonFailureOutcome || 'pending'))}</p>}
      {row.tonDispatchHash && <p className="chain-address">{t('tonMerchantDispatch')} · {row.tonDispatchHash}</p>}
      {row.tonChangeReceiveHash && <><p>{t('tonMerchantReturned')} · {row.tonChangeDueUsdt ? row.tonChangeDueUsdt + ' USDT' : row.tonChangeNetNano + ' nanoTON'}</p>
        <p className="chain-address">{row.tonChangeReceiveHash}</p></>}
      {row.tonChangeDueNano && row.tonChangeDueNano !== '0' && !row.tonChangeReceiveHash && <p>{t('tonMerchantChangeDue')} · {row.tonChangeDueNano} nanoTON</p>}
      {row.tonChangeDueUsdt && row.tonChangeDueUsdt !== '0.000000' && !row.tonChangeReceiveHash && <p>{t('tonMerchantChangeDue')} · {row.tonChangeDueUsdt} USDT</p>}
      {row.tonChangeNetworkNano && <p>{t('merchantRefundFee')} · {row.tonChangeNetworkNano} nanoTON</p>}
      {row.tonChangeFundingNano && row.tonChangeFundingNano !== '0' && <p>{t('tonMerchantReturnFunding')} · {row.tonChangeFundingNano} nanoTON</p>}
      {row.tonChangeFailureState && <p role="status">{t('tonMerchantReturnState_' + row.tonChangeFailureState)}</p>}
      {row.tonChangeChargedUsd && <p>{t(row.tonChangeDueUsdt ? 'tonMerchantReturnTotal' : 'tonMerchantReturnFee')} · {row.tonChangeChargedUsd} USD</p>}
      {row.baseHash && <p className="chain-address">{t('solDepositTransaction')} · {row.baseHash}</p>}
      {row.baseState === 'failed' && row.basePaymentCapUsd === undefined && <p role="status">{t('merchantBaseFailed', { symbol: baseSymbol })}</p>}
      {row.baseNetworkFeeWei && <p>{t('solDepositActualFee')} · {row.baseNetworkFeeWei} wei (ETH)</p>}
      {row.baseFeeOutsideBudgetWei && row.baseFeeOutsideBudgetWei !== '0' && <p>{t('wdOutsideBudget')} · {row.baseFeeOutsideBudgetWei} wei (ETH)</p>}
      {row.baseFeeRoundingUsd && row.baseFeeRoundingUsd !== '0' && <p>{t('merchantFeeRounding')} · ${row.baseFeeRoundingUsd}</p>}
      {row.baseState === 'credited' && <dl><dt>{t('merchantBaseCollected', { symbol: baseSymbol })}</dt><dd>{baseSymbol === 'ETH' ? row.baseGrossEth : row.baseGrossUsdc} {baseSymbol}</dd><dt>{t('merchantBaseCharged')}</dt><dd>{baseSymbol === 'ETH' ? row.baseChargedEth : row.baseChargedUsdc} {baseSymbol}</dd></dl>}
      {row.basePaymentCapUsd !== undefined && <dl>
        <dt>{t('basePaymentGas')}</dt><dd>{t('solReserveReceipt', {cap:row.basePaymentCapUsd,charged:row.basePaymentChargedUsd ?? '—'})} · {t('baseGas_' + (row.basePaymentGasOutcome || 'pending'))}</dd>
        <dt>{t('baseReturnGas')}</dt><dd>{t('solReserveReceipt', {cap:row.baseChangeCapUsd,charged:row.baseChangeChargedUsd ?? '—'})} · {t('baseGas_' + (row.baseChangeGasOutcome || 'pending'))}</dd>
      </dl>}
      {row.basePriorRefunds?.map(attempt => <p className="chain-address" key={attempt.hash}>
        {t('merchantPriorRefund', {number:attempt.attempt})} · {attempt.feeWei === undefined ? t('merchantRefundFeeUnknown') : attempt.feeWei + ' wei (ETH)'}<br/>{attempt.hash}
      </p>)}
      {row.baseRefundState && row.baseRefundState !== 'none' && <p className="chain-address" role="status">{t('merchantBaseChange', { symbol: baseSymbol })} · {baseSymbol === 'ETH' ? row.baseRefundEth : row.baseRefundUsdc} {baseSymbol} · {t(row.baseRefundState === 'confirmed' ? 'merchantChangeConfirmed' : row.baseRefundState === 'failed' ? 'merchantChangeRetry' : 'merchantChangePending')}<br/>{row.baseRefundHash}{row.baseRefundNetworkFeeWei && <><br/>{t('merchantRefundFee')} · {row.baseRefundNetworkFeeWei} wei</>}</p>}
      {(row.combinedSolReservedQuoteIdx || row.combinedUsdcReservedQuoteIdx || row.combinedTokenReservedQuoteIdx) && CombinedReceipt && identity.credential && <Suspense fallback={null}><CombinedReceipt userIdx={identity.credential.idx} row={row} refresh={() => setRefresh(n => n + 1)}/></Suspense>}
      {combinedBaseIdx && BaseSplitReceipt && identity.credential && <Suspense fallback={null}>
        <BaseSplitReceipt key={combinedBaseIdx} row={row} userIdx={identity.credential.idx} refresh={() => setRefresh(n => n + 1)}/>
      </Suspense>}
      {row.state === 'processing' && !combinedBaseIdx && trackOriginal && !row.combinedSolReservedQuoteIdx && !row.combinedUsdcReservedQuoteIdx && !row.combinedTokenReservedQuoteIdx && <p role="status">{t('merchantChainTracking')}</p>}
      {row.state === 'open' && checkResult && <p role="status">{t('orderCheckResult')}</p>}
      {row.state === 'open' && !checkResult && (busy || Date.now() < row.expiresAt) && <CheckoutWrite.Provider value={write}>
        <fieldset className="checkout-options" disabled={busy}>
          <div className="checkout-methods">
            {row.methods.map(v => <button type="button" key={v} disabled={busy} aria-pressed={v === selectedMethod}
              onClick={() => { if (mini && v !== 'balance') void showAppGuide(t, 'pay'); else setMethod(v); }}>
              {t('order_' + v)}
            </button>)}
          </div>
          {import.meta.env.NATIVE_APP && networks.length > 1 && <label>{t(networks.some(n => n.id.startsWith('combined-')) ? 'combinedMethodSelector' : 'merchantNetwork')} <select value={selectedNetwork} onChange={e => setNetwork(e.target.value)}>
            {networks.map(n => <option key={n.id} value={n.id}>{n.name}</option>)}
          </select></label>}
          {BaseCheckout && (selectedNetwork === 'base' || combinedBase) && identity.credential && <Suspense fallback={null}><BaseCheckout key={selectedNetwork} combined={combinedBase} row={row} userIdx={identity.credential.idx} refresh={() => setRefresh(n => n + 1)}/></Suspense>}
          {SolCheckout && (selectedNetwork === 'solana' || combinedAsset) && identity.credential && <Suspense fallback={null}><SolCheckout key={selectedNetwork} combined={combinedAsset} row={row} userIdx={identity.credential.idx} refresh={() => setRefresh(n => n + 1)} /></Suspense>}
          {NetworkPreview && previewNetwork && identity.credential && <Suspense fallback={null}><NetworkPreview refresh={() => setRefresh(n => n + 1)} key={previewNetwork} network={previewNetwork} row={row} userIdx={identity.credential.idx}/></Suspense>}
          {selectedMethod === 'balance' && row.balancePaymentAvailable ? <>
            {budget && <BalanceSummary amount={row.amountUsd} available={budget.balance} problem={problem}/>}
            {problem === 'transferRestricted' && <p>{new Date(budget!.policy.restrictedUntil).toLocaleString()}</p>}
            <Button block color="primary" disabled={busy || !budget || !!problem || Date.now() >= row.expiresAt} onClick={() => void confirm()}>{t('confirmPayment')}</Button>
          </> : networks.length === 0 && <p>{t('orderReadOnly')}</p>}
        </fieldset>
      </CheckoutWrite.Provider>}
    </> : error === undefined && <p role="status">{t('common:loading')}</p>}
    {query}
  </section>;
}
