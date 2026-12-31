import { ReceiptHeader } from '../../app/receipt-header';
import { PaymentDetail } from './payment-detail';
import { paymentHistory } from '../payment/result';
import { CheckoutSplit } from './split';
import { balanceShare, hasOriginalPayment, OrderSummary } from './summary';
import './checkout.less';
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
  const fromPayments = useLocation().state?.from === paymentHistory;
  const [row, setRow] = useState<MerchantCheckoutData>(), [budget, setBudget] = useState<Budget>();
  const [error, setError] = useState<unknown>(), [refresh, setRefresh] = useState(0), [busy, setBusy] = useState(false);
  const [checking, setChecking] = useState(true);
  const [checkResult, setCheckResult] = useState(false);
  const [method, setMethod] = useState('');
  const [available, setAvailable] = useState<string>();
  const [network, setNetwork] = useState('solana');
  const solAvailable = !!(row?.solPaymentAvailable || row?.solUsdcPaymentAvailable || row?.solTestUsdtAssetId);
  const baseAvailable = row?.baseUsdcAvailable || row?.baseEthAvailable;
  const combinedBaseIdx = row?.combinedBaseUsdcQuoteIdx ?? row?.combinedBaseEthQuoteIdx;
  const baseSymbol = row?.baseAssetId === baseDepositETH ? 'ETH' : 'USDC';
  const combinedTestAsset = isMerchantTestUsdt(row?.combinedTestUsdtAssetId) ? row.combinedTestUsdtAssetId : undefined;
  const combinedNile = row?.combinedNileTrxPreviewAvailable || row?.combinedNileUsdtPreviewAvailable;
  const mini = !import.meta.env.NATIVE_APP && launch.mode === 'telegram';
  const channels = import.meta.env.NATIVE_APP ? [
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
  ] : [];
  const canSplit = row?.methods.includes('combined') && channels.some(n => n.id.startsWith('combined-'));
  const canChain = row?.methods.includes('chain') && channels.some(n => !n.id.startsWith('combined-'));
  const canBalance = row?.methods.includes('balance') && row.balancePaymentAvailable;
  const funds = available ? cents(available)! : 0n;
  const partial = row && funds > 0n && funds < cents(row.amountUsd)!;
  const defaultMethod = canSplit && partial ? 'combined' : canBalance ? 'balance' :
    canSplit && funds > 0n ? 'combined' : canChain ? 'chain' : row?.methods[0];
  const selectedMethod = mini ? row?.methods.find(v => v === 'balance')
    : row?.methods.includes(method) ? method : defaultMethod;
  const networks = channels.filter(n => selectedMethod === (n.id.startsWith('combined-') ? 'combined' : 'chain'));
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
    setChecking(true); setBudget(undefined); setAvailable(undefined); setError(undefined);
    async function read() {
      const v = await userRequest('/v1/user/merchant-checkout', decodeData<MerchantCheckoutData>, { method: 'POST', body: { code }, signal }, ticket);
      if (signal.aborted) return;
      if (v.shareToken !== token || !cents(v.amountUsd) || !Array.isArray(v.methods) ||
          (row && (v.idx !== row.idx || v.amountUsd !== row.amountUsd ||
            (row.state === 'paid' && (v.state !== 'paid' || row.paymentIdx !== v.paymentIdx))))) throw new Error('Order link mismatch');
      if (!returnsOnly && v.state === 'open' && !hasOriginalPayment(v) && !Number.isSafeInteger(v.expiresAt)) {
        throw new Error('Missing payment deadline');
      }
      if (!validReturns(v.combinedReturns)) throw new Error('Invalid combined return progress');
      setRow(v); setCheckResult(false);
      if (returnsOnly || fromPayments || v.state !== 'open' || hasOriginalPayment(v) || v.expiresAt <= Date.now()) return;
      const balanceMethod = v.balancePaymentAvailable && v.methods.includes('balance');
      if (!balanceMethod && !(import.meta.env.NATIVE_APP && v.methods.includes('combined'))) return;
      const [accounts, policy] = await Promise.all([getBalances(signal), balanceMethod ? getTransferPolicy(ticket, signal) : undefined]);
      if (signal.aborted) return;
      const balance = accounts.find(a => a.kind === AccountKind.usd)?.balance;
      if (!balance || cents(balance) === undefined) throw new Error('Missing available USD');
      setAvailable(balance);
      if (policy) setBudget({ balance, policy });
    }
    void read().catch(e => { if (!signal.aborted) setError(e); })
      .finally(() => { if (!signal.aborted) setChecking(false); });
    return () => controller.abort();
  }, [code, token, refresh, returnsOnly, fromPayments]);

  useEffect(() => {
    if (checking || error !== undefined || fromPayments || returnsOnly || row?.state !== 'open' || hasOriginalPayment(row) || busy || checkResult) return;
    const resets = [row.expiresAt, Date.parse(budget?.policy.resetAt ?? ''), Date.parse(budget?.policy.restrictedUntil ?? '')];
    const next = Math.min(...resets.filter(at => at > Date.now()));
    if (!Number.isFinite(next)) return;
    const id = setTimeout(() => setRefresh(n => n + 1), Math.min(2_147_483_647, next - Date.now() + 1));
    return () => clearTimeout(id);
  }, [row, budget, busy, checkResult, returnsOnly, checking, error, fromPayments]);
  const refundQuantity = row?.refundTonUsdt ?? row?.refundTon ?? row?.refundEth ?? row?.refundTestUsdt ?? row?.refundUsdc ?? row?.refundSol;
  const refundAsset = row?.refundTonUsdt ? t('merchantTestUsdt') : row?.refundTon ? 'TON' : row?.refundEth ? 'ETH' : row?.refundTestUsdt ? t('merchantTestUsdt') : row?.refundUsdc ? 'USDC' : 'SOL';
  const refundStatus = row?.refundState ? refundQuantity ? t('solOrderRefund_' + row.refundState, { asset: refundAsset }) :
    t('balanceRefund_' + row.refundState) : '';
  const problem = row && budget ? paymentProblem(row.amountUsd, budget) : '';
  async function confirm() {
    if (selectedMethod !== 'balance' || running.current || !row?.balancePaymentAvailable || row.state !== 'open' || hasOriginalPayment(row) || checkResult || !budget || paymentProblem(row.amountUsd, budget) || row.expiresAt <= Date.now()) return;
    await write(async () => {
      const paid = await userRequest('/v1/user/merchant-checkout/pay-balance', decodeData<MerchantCheckoutData>, {
        method: 'POST', body: { orderIdx: row.idx, amountUsd: row.amountUsd, shareToken: token },
      });
      if (paid.idx !== row.idx || paid.shareToken !== token || paid.amountUsd !== row.amountUsd || paid.state !== 'paid' || !paid.paymentIdx || paid.paidMethod !== 'balance' || paid.feeUsd !== '0.00') throw new Error('Unexpected payment receipt');
      setRow(paid); setBudget(undefined);
    });
  }
  async function write(request: () => Promise<void>) {
    if (running.current || checking || error !== undefined || checkResult || !row || hasOriginalPayment(row) || Date.now() >= row.expiresAt) return;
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
  const reload = () => setRefresh(n => n + 1);
  const query = <Button disabled={busy || checking} onClick={reload}>{t(checking ? 'resultChecking' : 'orderRefresh')}</Button>;
  const stale = checking || error !== undefined;
  if (returnsOnly) return <section className="transfer-page return-detail">
    <h1>{t('returnOrder')}</h1>
    {error !== undefined && <Failure error={error}/>}
    {row ? <>
      <header className="checkout-summary">
        <h2>{row.title}</h2><p>{t('orderMerchant')} · {row.merchantName}</p>
        <p>{t('returnOrderNumber')} · {row.idx}</p>
        <p>{t('historyOrderAmount')} · {row.amountUsd} USD</p>
        <p>{t('returnOrderState')} · {t('order_' + row.state)}</p>
      </header>
      {row.combinedReturns?.length ? returns : <p role="status">{t('returnNoMatch')}</p>}
    </> : checking && <p role="status">{t('common:loading')}</p>}
    {query}
  </section>;
  const chainOptions = row && identity.credential && <>
    {networks.length > 1 && <label>{t(selectedMethod === 'combined' ? 'combinedMethodSelector' : 'merchantNetwork')}
      <select value={selectedNetwork} onChange={e => setNetwork(e.target.value)}>
        {networks.map(n => <option key={n.id} value={n.id}>{n.name}</option>)}
      </select>
    </label>}
    <Suspense fallback={<p role="status">{t('common:loading')}</p>}>
      {BaseCheckout && (selectedNetwork === 'base' || combinedBase) &&
        <BaseCheckout key={selectedNetwork} combined={combinedBase} row={row} userIdx={identity.credential.idx} refresh={reload}/>}
      {SolCheckout && (selectedNetwork === 'solana' || combinedAsset) &&
        <SolCheckout key={selectedNetwork} combined={combinedAsset} row={row} userIdx={identity.credential.idx} refresh={reload}/>}
      {NetworkPreview && previewNetwork &&
        <NetworkPreview key={previewNetwork} network={previewNetwork} row={row} userIdx={identity.credential.idx} refresh={reload}/>}
    </Suspense>
  </>;
  const result = !!(row && (row.paymentIdx || checkResult || row.solAttemptStatus || row.baseState || row.tonPaymentState || balanceShare(row)));
  return <><ReceiptHeader title={result ? 'paymentResult' : 'orderCheckout'} fallback={result ? paymentHistory : '/wallet'}/>
    <main><section className="transfer-page checkout-review">
    {error !== undefined && <Failure error={error}/>}
    {row ? <>
      <OrderSummary row={row} uncertain={checkResult || busy}/>
      {result &&
        <PaymentDetail row={row} uncertain={checkResult} refundStatus={refundStatus}/>}
      {returns}
      {row.state === 'paid' && row.paymentIdx && <>
        {row.paidMethod && <p>{t('order_' + row.paidMethod)}{row.feeUsd && <> · {t('transferFee')} {row.feeUsd} USD</>}</p>}
        <p>{t('orderReceipt')} · {row.paymentIdx}{!!row.paidAt && <><br/>{new Date(row.paidAt).toLocaleString()}</>}</p>
        {row.refundIdx && <section><h2>{t('entryMerchantRefund')}</h2>
        {refundQuantity ? <><p>{refundStatus} · {refundQuantity} {refundAsset}</p>
          {row.refundBalanceUsd && <p>{t(row.refundState === 'refunded' ? 'splitBalanceReturned' : 'splitBalanceOriginal')} · {row.refundBalanceUsd} USD</p>}
          {row.refundTonHash && <p className="chain-address">{t('baseOrderRefundHash')}<br/>{row.refundTonHash}</p>}
          {row.refundBaseHash && <p className="chain-address">{t('baseOrderRefundHash')}<br/>{row.refundBaseHash}</p>}
          {row.refundSolSignature && <p className="chain-address">{t('solOrderRefundSignature')}<br/>{row.refundSolSignature}</p>}
          <p>{t('solOrderRefundTerms')}</p></> : <p>{refundStatus} · {row.refundAmountUsd} USD</p>}
        <p>{t('balanceRefundId')} · {row.refundIdx}</p></section>}
        {(row.paidMethod === 'balance' || (row.refundBalanceUsd && row.refundState === 'refunded')) && <Link to="/balance">{t('orderBill')}</Link>}
        <CheckoutReturn key={refresh} row={row} code={code}/>
      </>}
      {row.solPaidUsdc && <p>{t('merchantTokenPaid', { total: row.solPaidUsdc, fee: row.solChargedFeeUsdc, asset: 'USDC' })}</p>}
      {row.solTokenAssetId?.startsWith(solanaTestUSDTPrefix) && row.solPaidToken && <p className="chain-address">
        {t('merchantTokenPaid', { total: row.solPaidToken, fee: row.solChargedFeeToken, asset: t('merchantTestUsdt') })}<br/>{row.solTokenAssetId.slice(solanaTestUSDTPrefix.length)}
      </p>}
      {row.solTxSignature && <p className="chain-address">{t('solDepositTransaction')} · {row.solTxSignature}</p>}
      {row.solAttemptStatus === 'failed' && !row.solFailureFeeCapUsd && <p role="status">{t('merchantSolFailed')}</p>}
      {row.solFailureFeeCapUsd && <p>{t('solReserveReceipt', {cap:row.solFailureFeeCapUsd,charged:row.solFailureFeeChargedUsd ?? '—'})} · {t(row.solAttemptStatus === 'expired_unpaid' && row.solFailureFeeOutcome === 'not_executed' ? 'combinedSolExpiredUnpaid' : 'solGas_' + (row.solFailureFeeOutcome || 'pending'))}</p>}
      {row.solNetworkFee && <p>{t('solDepositActualFee')} · {row.solNetworkFee} SOL</p>}
      {row.combinedTonBalanceUsd && <p>{t('combinedBalanceShare')} · {row.combinedTonBalanceUsd} USD</p>}
      {!stale && (row.combinedTonReservedQuoteIdx || row.combinedTonUsdtReservedQuoteIdx) && TonSplitReceipt && identity.credential && <Suspense fallback={null}>
        <TonSplitReceipt key={row.combinedTonReservedQuoteIdx ?? row.combinedTonUsdtReservedQuoteIdx} row={row} userIdx={identity.credential.idx} refresh={reload}/>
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
      {!stale && (row.combinedSolReservedQuoteIdx || row.combinedUsdcReservedQuoteIdx || row.combinedTokenReservedQuoteIdx) && CombinedReceipt && identity.credential && <Suspense fallback={null}><CombinedReceipt userIdx={identity.credential.idx} row={row} refresh={reload}/></Suspense>}
      {!stale && combinedBaseIdx && BaseSplitReceipt && identity.credential && <Suspense fallback={null}>
        <BaseSplitReceipt key={combinedBaseIdx} row={row} userIdx={identity.credential.idx} refresh={reload}/>
      </Suspense>}
      {row.state === 'open' && checkResult && <p role="status">{t('orderCheckResult')}</p>}
      {fromPayments && row.state === 'open' && !hasOriginalPayment(row) && <p role="status">{t('resultReservationEnded')}</p>}
      {!fromPayments && !stale && row.state === 'open' && !hasOriginalPayment(row) && !checkResult && (busy || Date.now() < row.expiresAt) && <CheckoutWrite.Provider value={write}>
        <fieldset className="checkout-options" disabled={busy}>
          <div className="checkout-methods" role="group" aria-label={t('checkoutMethods')}>
            {row.methods.map(v => <button type="button" key={v} aria-label={t('order_' + v)} disabled={busy} aria-pressed={v === selectedMethod}
              onClick={() => { if (mini && v !== 'balance') void showAppGuide(t, 'pay'); else setMethod(v); }}>
              {t(v === 'balance' ? 'order_balance' : 'checkoutTab_' + v)}
            </button>)}
          </div>
          {selectedMethod === 'balance' || !selectedMethod ? <>
            {budget && <BalanceSummary amount={row.amountUsd} available={budget.balance} problem={problem}/>}
            {problem === 'transferRestricted' && <p>{new Date(budget!.policy.restrictedUntil).toLocaleString()}</p>}
            {!canBalance && <p role="status">{t('orderReadOnly')}</p>}
            {canBalance && !budget && error === undefined && <p role="status">{t('common:loading')}</p>}
            <Button block color="primary" disabled={!canBalance || busy || !budget || !!problem || Date.now() >= row.expiresAt} onClick={() => void confirm()}>{t('confirmPayment')}</Button>
          </> : !networks.length ? <>
            <p role="status">{t(selectedMethod === 'combined' ? 'checkoutNoSplit' : 'checkoutNoChain')}</p>
            <Button block color="primary" disabled>{t('confirmPayment')}</Button>
          </> : selectedMethod !== 'combined' ? chainOptions :
            available === undefined ? error === undefined && <p role="status">{t('common:loading')}</p> :
              <CheckoutSplit total={row.amountUsd} available={available}
                useChain={canChain ? () => setMethod('chain') : undefined}
                useBalance={canBalance ? () => setMethod('balance') : undefined}>
                {chainOptions}
              </CheckoutSplit>}
        </fieldset>
      </CheckoutWrite.Provider>}
    </> : error === undefined && <p role="status">{t('common:loading')}</p>}
    {query}
    {identity.credential && <Link className="result-action" to={paymentHistory}>{t('resultOpen')}</Link>}
  </section></main></>;
}
