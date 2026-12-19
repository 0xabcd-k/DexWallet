import { useState } from 'react';
import { Button, Checkbox, Input, Popconfirm } from 'antd';
import { decodeData } from '@dexwallet/api-client';
import type {
  MerchantTestUsdtRefundPreviewData, ApplyTestUsdtRefundRequest, ApplySolRefundRequest, ApplyUsdcRefundRequest, MerchantUsdcRefundPreviewData, AuthorizeSolRefundFeeRequest, SolRefundFeePreviewData, MerchantOrderData, MerchantSolRefundPreviewData, SolRefundData,
} from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { Failure, useAuth } from './auth';
import { ChainRefundQueue } from './chain-refund-queue';
import { useQuoteExpiry } from './refund-quote';

type RefundTerms = Partial<Record<'balanceUsd' | 'principalSol' | 'principalUsdc' | 'principalTestUsdt' | 'testUsdtAssetId' | 'refundUsdPerTestUsdt' | 'principalUsd' | 'refundUsdPerSol' | 'refundUsdPerUsdc' |
  'feeCapSol' | 'feeCapUsd' | 'fundingCapSol' | 'fundingCapUsd' | 'chargedFundingUsd', string | undefined>>;

function quantity(terms: RefundTerms, testToken: string) {
  if (terms.principalTestUsdt) return terms.principalTestUsdt + ' ' + testToken;
  return terms.principalUsdc ? terms.principalUsdc + ' USDC' : terms.principalSol + ' SOL';
}

function Terms(props: RefundTerms) {
  const { t } = useTranslation();
  const { principalUsd, refundUsdPerSol, refundUsdPerUsdc, feeCapSol, feeCapUsd, fundingCapSol, fundingCapUsd, chargedFundingUsd } = props;
  return <>
    {props.balanceUsd && <div><dt>{t('srBalance')}</dt><dd>{props.balanceUsd} USD</dd></div>}
    <div><dt>{t('srPrincipal')}</dt><dd>{quantity(props, t('srTestUsdt'))} · {principalUsd} USD</dd></div>
    {props.testUsdtAssetId && <div><dt>{t('srTokenId')}</dt><dd>{props.testUsdtAssetId}</dd></div>}
    {props.refundUsdPerTestUsdt && <div><dt>{t('srTokenRate')}</dt><dd>{props.refundUsdPerTestUsdt} USD/{t('srTestUsdt')}</dd></div>}
    {refundUsdPerUsdc && <div><dt>{t('srTokenRate')}</dt><dd>{refundUsdPerUsdc} USD/USDC</dd></div>}
    <div><dt>{t('srRate')}</dt><dd>{refundUsdPerSol} USD/SOL</dd></div>
    <div><dt>{t('srCap')}</dt><dd>{feeCapSol} SOL · {feeCapUsd} USD</dd></div>
    {fundingCapSol && fundingCapSol !== '0' && <>
      <div><dt>{t('srFundingCap')}</dt><dd>{fundingCapSol} SOL · {fundingCapUsd} USD</dd></div>
      {chargedFundingUsd && <div><dt>{t('srStoragePaid')}</dt><dd>{chargedFundingUsd} USD</dd></div>}
    </>}
  </>;
}

function FundingConsent({ checked, onChange }: { checked: boolean; onChange: (v: boolean) => void }) {
  const { t } = useTranslation();
  return <>
    <p>{t('srFundingPolicy')}</p>
    <Checkbox checked={checked} onChange={e => onChange(e.target.checked)}>{t('srFundingConsent')}</Checkbox>
  </>;
}

function Execution({ signature, gas, charged }: { signature: string | undefined; gas: string | undefined; charged: string | undefined }) {
  const { t } = useTranslation();
  if (!signature) return null;
  return <>
    <div><dt>{t('srPayout')}</dt><dd>{signature}</dd></div>
    {gas && <div><dt>{t('srUsed')}</dt><dd>{gas} SOL</dd></div>}
    {charged && <div><dt>{t('srCharged')}</dt><dd>{charged} USD</dd></div>}
  </>;
}

function RetryFee({ order, path, reload }: { order: MerchantOrderData; path: string; reload: () => void }) {
  const { t } = useTranslation(), { client } = useAuth();
  const [quote, setQuote] = useState<SolRefundFeePreviewData>();
  const [busy, setBusy] = useState(false), [error, setError] = useState<unknown>();
  const [accepted, setAccepted] = useState(false);
  const expired = useQuoteExpiry(quote?.expiresAt);
  async function preview() {
    setBusy(true); setError(undefined); setQuote(undefined); setAccepted(false);
    try {
      const v = await client.request(path + '-preview', decodeData<SolRefundFeePreviewData>, { method: 'POST' });
      if (v.refundIdx !== order.refundIdx || v.payoutSignature !== order.refundSolSignature || v.refundUsdPerSol !== order.refundUsdPerSol) {
        reload();
        return;
      }
      setQuote(v);
    } catch (e) { setError(e); } finally { setBusy(false); }
  }
  async function authorize() {
    if (busy || !quote?.quoteIdx || quote.expiresAt <= Date.now() || (quote.addedFundingSol && !accepted)) return;
    const body: AuthorizeSolRefundFeeRequest = {
      quoteIdx: quote.quoteIdx, refundIdx: quote.refundIdx, payoutSignature: quote.payoutSignature,
      refundUsdPerSol: quote.refundUsdPerSol, addedSol: quote.addedSol, addedUsd: quote.addedUsd,
      feeCapSol: quote.feeCapSol, feeCapUsd: quote.feeCapUsd,
      ...(quote.addedFundingSol && { addedFundingSol: quote.addedFundingSol, addedFundingUsd: quote.addedFundingUsd,
        fundingCapSol: quote.fundingCapSol, fundingCapUsd: quote.fundingCapUsd }),
    };
    setBusy(true); setError(undefined);
    try {
      await client.request(path, decodeData<MerchantOrderData>, { method: 'POST', body });
      reload();
    } catch (e) { setError(e); } finally { setBusy(false); }
  }
  return <>
    <Button aria-busy={busy} disabled={busy} onClick={preview}>{t('srRetryQuote')}</Button>
    {quote && <>
      <dl className="merchant-summary">
        <div><dt>{t('srRemaining')}</dt><dd>{quote.remainingSol} SOL</dd></div>
        <div><dt>{t('srRetryFee')}</dt><dd>{quote.retryFeeSol} SOL</dd></div>
        <div><dt>{t('srAdded')}</dt><dd>{quote.addedSol} SOL · {quote.addedUsd} USD</dd></div>
        <div><dt>{t('srNewCap')}</dt><dd>{quote.feeCapSol} SOL · {quote.feeCapUsd} USD</dd></div>
        {quote.addedFundingSol && <>
          <div><dt>{t('srAddedFunding')}</dt><dd>{quote.addedFundingSol} SOL · {quote.addedFundingUsd} USD</dd></div>
          <div><dt>{t('srFundingCap')}</dt><dd>{quote.fundingCapSol} SOL · {quote.fundingCapUsd} USD</dd></div>
        </>}
        <div><dt>{t('srAvailable')}</dt><dd>{quote.availableUsd} USD</dd></div>
        <div><dt>{t('srUntil')}</dt><dd>{new Date(quote.expiresAt).toLocaleString()}</dd></div>
      </dl>
      {expired ? <p role="status">{t('srExpired')}</p> :
        quote.addedSol === '0' && !quote.addedFundingSol ? <p role="status">{t('srCovered')}</p> :
        !quote.quoteIdx ? <p role="status">{t('srShort', { amount: quote.shortfallUsd })}</p> : <>
          <p>{t('srIncreasePolicy')}</p>
          {quote.addedFundingSol && <FundingConsent checked={accepted} onChange={setAccepted}/>}
          <Popconfirm key={quote.quoteIdx} title={t(quote.addedFundingSol ? 'srBudgetConfirm' : 'srIncreaseConfirm')}
            description={order.orderNo + ' · +' + quote.addedSol + ' SOL · +' + quote.addedUsd + ' USD' + (quote.addedFundingSol ? ' · ' + t('srAddedFunding') + ' +' + quote.addedFundingUsd + ' USD' : '')}
            okText={t('srIncreaseOK')} cancelText={t('boCancel')} onConfirm={authorize}>
            <Button type="primary" disabled={busy || (!!quote.addedFundingSol && !accepted)}>{t(quote.addedFundingSol ? 'srBudgetIncrease' : 'srIncrease')}</Button>
          </Popconfirm>
        </>}
    </>}
    {error !== undefined && <Failure error={error}/>}
  </>;
}

type Quote = MerchantSolRefundPreviewData | MerchantUsdcRefundPreviewData | MerchantTestUsdtRefundPreviewData;

function TestUsdtEstimate({ quote }: { quote: MerchantTestUsdtRefundPreviewData }) {
  const { t } = useTranslation();
  const token = t('srTestUsdt');
  return <>
    <p>{t('srEstimateOnly')}</p>
      <dl className="merchant-summary">
        <div><dt>{t('srWallet')}</dt><dd>{quote.walletHint}</dd></div>
        <div><dt>{t('srTokenId')}</dt><dd>{quote.testUsdtAssetId}</dd></div>
        <div><dt>{t('srOriginal')}</dt><dd>{quote.paidTestUsdt} {token} · {quote.originalUsdPerTestUsdt} USD/{token}</dd></div>
        <div><dt>{t('srOriginalFee')}</dt><dd>{quote.originalFeeTestUsdt} {token}</dd></div>
        <div><dt>{t('srOriginalPrincipal')}</dt><dd>{quote.principalTestUsdt} {token} · {quote.principalValueUsd} USD</dd></div>
        <div><dt>{t('srTokenRate')}</dt><dd>{quote.refundUsdPerTestUsdt} USD/{token}</dd></div>
        <div><dt>{t('srRate')}</dt><dd>{quote.refundUsdPerSol} USD/SOL</dd></div>
        <div><dt>{t('srNetworkEstimate')}</dt><dd>{quote.networkFeeSol} SOL · {quote.networkFeeUsd} USD</dd></div>
        {quote.fundingSol !== '0' && <div><dt>{t('srReserveEstimate')}</dt><dd>{quote.fundingSol} SOL · {quote.fundingUsd} USD</dd></div>}
        <div><dt>{t('srUntil')}</dt><dd>{new Date(quote.expiresAt).toLocaleString()}</dd></div>
      </dl>
  </>;
}

export function MerchantSolRefund({ order, reload }: { order: MerchantOrderData; reload: () => void }) {
  const { t } = useTranslation(), { client } = useAuth();
  const [reason, setReason] = useState(''), [busy, setBusy] = useState(false), [error, setError] = useState<unknown>();
  const [quote, setQuote] = useState<Quote>();
  const [accepted, setAccepted] = useState(false);
  const expired = useQuoteExpiry(quote?.expiresAt);
  const base = '/orders/' + encodeURIComponent(order.orderNo);
  const combined = order.paidMethod === 'combined';
  const usdc = order.usdcRefundPreviewAvailable || !!order.refundUsdc;
  const testUsdt = !!order.testUsdtRefundAssetId;
  const combinedAsset = usdc ? 'USDC' : 'SOL';
  const estimateOnly = combined && quote && !quote.executionEnabled;
  const showStage = (!combined && !testUsdt) || order.refundState || quote?.executionEnabled;
  const canPreview = order.solRefundPreviewAvailable || order.usdcRefundPreviewAvailable ||
    (testUsdt && (!order.refundState || order.refundState === 'rejected'));
  const path = base + (testUsdt ? '/test-usdt-refund' : usdc ? '/usdc-refund' : '/sol-refund');
  const needsFunding = !!quote && 'fundingSol' in quote && quote.fundingSol !== '0';
  if (!canPreview && !order.refundSol && !order.refundUsdc && !order.refundTestUsdt) return null;
  async function preview() {
    setBusy(true); setError(undefined); setQuote(undefined); setAccepted(false);
    try {
      const v = await client.request(path + '-preview', decodeData<Quote>, { method: 'POST' });
      if (v.orderNo !== order.orderNo || v.paymentIdx !== order.paymentIdx ||
        combined !== ('balanceUsd' in v && !!v.balanceUsd) ||
        (testUsdt ? !('testUsdtAssetId' in v) || v.testUsdtAssetId !== order.testUsdtRefundAssetId :
          usdc ? !('principalUsdc' in v) : !('principalSol' in v))) {
        reload();
        return;
      }
      setQuote(v);
    } catch (e) { setError(e); } finally { setBusy(false); }
  }
  async function apply() {
    if (busy || !quote?.quoteIdx || quote.expiresAt <= Date.now() || !reason.trim() || (needsFunding && !accepted)) return;
    if (!quote.principalUsd || !quote.feeCapUsd) return;
    if (combined && (!quote.executionEnabled || !('balanceUsd' in quote && quote.balanceUsd))) return;
    const terms = {
      ...('balanceUsd' in quote && quote.balanceUsd && { balanceUsd: quote.balanceUsd }),
      quoteIdx: quote.quoteIdx, paymentIdx: quote.paymentIdx, reason: reason.trim(),
      principalUsd: quote.principalUsd, refundUsdPerSol: quote.refundUsdPerSol,
      feeCapSol: quote.networkFeeSol, feeCapUsd: quote.feeCapUsd,
    };
    let body: ApplySolRefundRequest | ApplyUsdcRefundRequest | ApplyTestUsdtRefundRequest;
    if ('principalTestUsdt' in quote) {
      if (!quote.executionEnabled || !quote.fundingCapUsd) return;
      body = { ...terms, testUsdtAssetId: quote.testUsdtAssetId, principalTestUsdt: quote.principalTestUsdt,
        refundUsdPerTestUsdt: quote.refundUsdPerTestUsdt, fundingCapSol: quote.fundingSol, fundingCapUsd: quote.fundingCapUsd };
    } else if ('principalUsdc' in quote) {
      body = { ...terms, principalUsdc: quote.principalUsdc, refundUsdPerUsdc: quote.refundUsdPerUsdc, fundingCapSol: quote.fundingSol, fundingCapUsd: quote.fundingCapUsd };
    } else {
      body = { ...terms, principalSol: quote.principalSol };
    }
    setBusy(true); setError(undefined);
    try {
      await client.request(path, decodeData<MerchantOrderData>, { method: 'POST', body });
      reload();
    } catch (e) { setError(e); } finally { setBusy(false); }
  }
  return <section className="bo-form">
    <h2>{combined ? t('srCombinedTitle', { asset: combinedAsset }) : t(testUsdt ? 'srTestUsdtTitle' : usdc ? 'srUsdcTitle' : 'srTitle')}</h2>
    {(order.refundSol || order.refundUsdc || order.refundTestUsdt) && <dl className="merchant-summary">
      <div><dt>{t('rfId')}</dt><dd>{order.refundIdx}</dd></div>
      <div><dt>{t('rfState')}</dt><dd>{t('rf_' + order.refundState)}</dd></div>
      <Terms balanceUsd={order.refundBalanceUsd} principalTestUsdt={order.refundTestUsdt} testUsdtAssetId={order.testUsdtRefundAssetId} refundUsdPerTestUsdt={order.refundUsdPerTestUsdt}
        principalUsdc={order.refundUsdc} refundUsdPerUsdc={order.refundUsdPerUsdc} fundingCapSol={order.refundFundingCapSol}
        fundingCapUsd={order.refundFundingCapUsd} chargedFundingUsd={order.refundChargedFundingUsd} principalSol={order.refundSol} principalUsd={order.refundChainUsd ?? order.refundAmountUsd} feeCapSol={order.refundFeeCapSol}
        feeCapUsd={order.refundFeeCapUsd} refundUsdPerSol={order.refundUsdPerSol}/>
      <Execution signature={order.refundSolSignature} gas={order.refundMerchantGasSol} charged={order.refundChargedFeeUsd}/>
      <div><dt>{t('rfReason')}</dt><dd>{order.refundReason}</dd></div>
      {order.reviewReason && <div><dt>{t('moReviewReason')}</dt><dd>{order.reviewReason}</dd></div>}
    </dl>}
    {combined && <p>{t('srCombinedTerms', { asset: combinedAsset })}</p>}
    {showStage && (!order.refundSolSignature || order.refundState === 'paying') && <p>{t('srStage')}</p>}
    {order.refundEnabled && order.refundSolSignature && (order.refundState === 'exhausted' || order.refundState === 'retry_ready') &&
      <RetryFee order={order} path={base + '/sol-refund-fee'} reload={reload}/>}
    {canPreview && <Button aria-busy={busy} disabled={busy} onClick={preview}>{t(testUsdt ? 'srTestUsdtPreview' : usdc ? 'srUsdcPreview' : 'srPreview')}</Button>}
    {quote && ('principalTestUsdt' in quote && !quote.executionEnabled ?
      (expired ? <p role="status">{t('srExpired')}</p> : <TestUsdtEstimate quote={quote}/>) : <>
      <dl className="merchant-summary">
        <div><dt>{t('srWallet')}</dt><dd>{quote.walletHint}</dd></div>
        {'principalTestUsdt' in quote ? <>
          <div><dt>{t('srOriginal')}</dt><dd>{quote.paidTestUsdt} {t('srTestUsdt')} · {quote.originalUsdPerTestUsdt} USD/{t('srTestUsdt')}</dd></div>
          <div><dt>{t('srSpent')}</dt><dd>{quote.originalFeeTestUsdt} {t('srTestUsdt')}</dd></div>
          <Terms {...quote} feeCapSol={quote.networkFeeSol} fundingCapSol={quote.fundingSol}/>
        </> : 'principalUsdc' in quote ? <>
          <div><dt>{t('srOriginal')}</dt><dd>{quote.paidUsdc} USDC · {quote.originalUsdPerUsdc} USD/USDC</dd></div>
          <div><dt>{t('srSpent')}</dt><dd>{quote.originalFeeUsdc} USDC</dd></div>
          <Terms {...quote} feeCapSol={quote.networkFeeSol} fundingCapSol={quote.fundingSol}/>
        </> : <>
          <div><dt>{t('srOriginal')}</dt><dd>{quote.paidSol} SOL · {quote.originalUsdPerSol} USD/SOL</dd></div>
          <div><dt>{t('srSpent')}</dt><dd>{quote.originalGasSol} SOL</dd></div>
          <Terms {...quote} feeCapSol={quote.networkFeeSol}/>
        </>}
        <div><dt>{t('srFeeValue')}</dt><dd>{quote.networkFeeUsd} USD</dd></div>
        <div><dt>{t('srTotal')}</dt><dd>{quote.estimatedDebitUsd} USD</dd></div>
        <div><dt>{t('rfAvailable')}</dt><dd>{quote.availableUsd} USD</dd></div>
        <div><dt>{t('srUntil')}</dt><dd>{new Date(quote.expiresAt).toLocaleString()}</dd></div>
      </dl>
      <p>{estimateOnly ? t('srCombinedProposal', { asset: combinedAsset }) : t('srPolicy')}</p>
      {needsFunding && (estimateOnly || !quote.quoteIdx || expired ? <p>{t('srFundingPolicy')}</p> : <FundingConsent checked={accepted} onChange={setAccepted}/>)}
      {expired ? <p role="status">{t('srExpired')}</p> : estimateOnly ? <>
        <p role="status">{t('srEstimateOnly')}</p>
        {quote.shortfallUsd !== '0.00' && <p>{t('srShort', { amount: quote.shortfallUsd })}</p>}
      </> : !quote.quoteIdx ?
        <p role="status">{quote.principalUsd === '0.00' ? t('srMinimum') : t('srShort', { amount: quote.shortfallUsd })}</p> : <>
        <label>{t('rfReason')}<Input.TextArea maxLength={512} disabled={busy} value={reason} onChange={e => setReason(e.target.value)}/></label>
        <Popconfirm key={quote.quoteIdx} title={t('srConfirm')}
          description={<>
            {order.orderNo}<br/>
            {'balanceUsd' in quote && quote.balanceUsd && <>{t('srBalance')} · {quote.balanceUsd} USD<br/></>}
            {quantity(quote, t('srTestUsdt'))} → {quote.walletHint}<br/>
            {t('srTotal')} · {quote.estimatedDebitUsd} USD
          </>}
          okText={t('rfSubmit')} cancelText={t('boCancel')} onConfirm={apply}>
          <Button type="primary" disabled={!reason.trim() || busy || (needsFunding && !accepted)}>{t('rfApply')}</Button>
        </Popconfirm>
      </>}
    </>)}
    {error !== undefined && <Failure error={error}/>}
  </section>;
}

export function SolRefundQueue() {
  const { t } = useTranslation();
  return <ChainRefundQueue<SolRefundData> queue="/sol-refunds" title={t('srQueue')}
    quantity={row => (row.balanceUsd ? row.balanceUsd + ' USD + ' : '') + quantity(row, t('srTestUsdt'))} details={row => <>
      <div><dt>{t('srSignature')}</dt><dd>{row.paymentSignature}</dd></div>
      <Terms {...row}/>
      <Execution signature={row.payoutSignature} gas={row.merchantGasSol} charged={row.chargedFeeUsd}/>
    </>}/>;
}
