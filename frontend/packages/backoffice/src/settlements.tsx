import { useEffect, useState } from 'react';
import { Link, useSearchParams } from 'react-router';
import { Alert, Button, Checkbox, Input, Space, Tag } from 'antd';
import { ApiError, decodeData, decodeItems } from '@dexwallet/api-client';
import type {
  ApplySolSettlementRequest, ApproveSolSettlementRequest, ConfirmSolSettlementRequest, MerchantFundsData,
  QuoteSolSettlementRequest, RejectSolSettlementRequest, RequestSolPayoutRequest, RequoteSolSettlementRequest, SolSettlementData,
} from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { Failure, useAuth } from './auth';
import { QueueBack } from './queue-focus';
import { Paging } from './paging';

const path = '/sol-settlements';
// These four operations wait for a live chain simulation before committing.
const settlementPreflightTimeoutMs = 30_000;
type Entry = SolSettlementData;
const tonUsdt = 'ton-testnet:usdt:0:f418a04cf196ebc959366844a6cdf53a6fd6fff1eadafc892f05210bba31593e';
const tonNative = 'ton-testnet:ton';
const nileTrx = 'tron-nile:trx';
const nileUsdt = 'tron-nile:usdt:TYGk3YPGFa7ZLhXfDBd5QzN9Ms9DmPC9tn';
const baseEth = 'base-sepolia:eth';
const baseUsdc = 'base-sepolia:usdc';
const devnetUsdc = 'solana-devnet:usdc';
const testUsdtPrefix = 'solana-devnet:usdt:';

function isTon(row: Entry | MerchantFundsData) {
  return row.assetId === tonNative || row.assetId === tonUsdt;
}

function isNile(row: Entry) {
  return row.assetId === nileTrx || row.assetId === nileUsdt;
}

function isTestUsdt(row: Entry) {
  return row.assetId === tonUsdt || row.assetId === nileUsdt || isDevnetTestUsdt(row);
}

function isDevnetTestUsdt(row: Entry) {
  return row.assetId.startsWith(testUsdtPrefix) && row.assetId.length > testUsdtPrefix.length;
}

function isSolanaToken(row: Entry) {
  return row.assetId === devnetUsdc || isDevnetTestUsdt(row);
}

function isBase(row: Entry) {
  return row.assetId === baseEth || row.assetId === baseUsdc;
}

function isUsdc(row: Entry) {
  return row.assetId === devnetUsdc || row.assetId === baseUsdc;
}

function gasFor(row: Entry) {
  if (isTon(row)) {
    return { symbol: 'TON', rate: row.usdPerTon, cap: row.feeCapTon, used: row.usedFeeTon,
      actual: row.networkFeeTon, requested: row.requestFeeTon };
  }
  if (isNile(row)) {
    return { symbol: 'TRX', rate: row.usdPerTrx, cap: row.feeCapTrx, used: row.usedFeeTrx,
      actual: row.networkFeeTrx, requested: row.requestFeeTrx };
  }
  return isBase(row)
    ? { symbol: 'ETH', rate: row.usdPerEth, cap: row.feeCapEth, used: row.usedFeeEth, actual: row.networkFeeEth, requested: row.requestFeeEth }
    : { symbol: 'SOL', rate: row.usdPerSol, cap: row.feeCapSol, used: row.usedFeeSol, actual: row.networkFeeSol, requested: row.requestFeeSol };
}

function matchesPolicy(row: Entry) {
  if (row.assetId === tonUsdt) {
    return row.feePolicy === 'ton_usdt_actual_shared_v1' && Boolean(row.netTestUsdt && row.usdPerTestUsdt
      && row.usdPerTon && row.feeCapTon && row.estimatedFeeTon && row.estimatedFundingTon);
  }
  if (row.assetId === tonNative) {
    return row.feePolicy === 'ton_actual_shared_v1' && Boolean(row.usdPerTon && row.sentTon && row.estimatedGainTon
      && row.recipientFeeTon && row.estimatedFeeTon && row.feeCapTon);
  }
  if (row.assetId === nileUsdt) {
    return row.feePolicy === 'nile_usdt_actual_shared_v1'
      && Boolean(row.netTestUsdt && row.usdPerTestUsdt && row.usdPerTrx && row.feeCapTrx && row.estimatedFeeTrx
        && row.estimatedEnergyTrx && row.estimatedBandwidthTrx && row.energyLimitTrx);
  }
  if (row.assetId === nileTrx) {
    return row.feePolicy === 'nile_trx_actual_shared_v1'
      && Boolean(row.netTrx && row.usdPerTrx && row.feeCapTrx && row.estimatedFeeTrx);
  }
  if (row.assetId === baseUsdc) return row.feePolicy === 'base_usdc_actual_shared_v1';
  if (row.assetId === baseEth) return row.feePolicy === 'base_eth_actual_shared_v1';
  if (isDevnetTestUsdt(row)) return row.feePolicy === 'test_usdt_actual_shared_v1';
  if (row.assetId === devnetUsdc) return row.feePolicy === 'usdc_actual_shared_v1';
  return row.assetId === 'solana-devnet:sol' && row.feePolicy === 'sol_actual_shared_v1';
}

type Consent = { gas: boolean; funding: boolean };
const unchecked: Consent = { gas: false, funding: false };

function needsFunding(row: Entry) {
  return isSolanaToken(row) && row.fundingCapSol !== '0';
}

function needsTonFunding(row: Entry) {
  return row.assetId === tonUsdt && Boolean(row.estimatedFundingTon && row.estimatedFundingTon !== '0');
}

function authorized(row: Entry, consent: Consent) {
  return consent.gas && matchesPolicy(row) && (!(needsFunding(row) || needsTonFunding(row)) || consent.funding);
}

function feeTerms(row: Entry) {
  return { feePolicy: row.feePolicy, ...(needsFunding(row) && { fundingCapSol: row.fundingCapSol }),
    ...(needsTonFunding(row) && { estimatedFundingTon: row.estimatedFundingTon }) };
}

function useExpired(until: number) {
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    if (!until || until <= Date.now()) return;
    const timer = window.setTimeout(() => setNow(Date.now()), until - Date.now() + 1);
    return () => window.clearTimeout(timer);
  }, [until]);
  return until <= Math.max(now, Date.now());
}

function GasConsent({ row, checked, disabled, change }: {
  row: Entry; checked: Consent; disabled: boolean; change: (v: Consent) => void;
}) {
  const { t } = useTranslation();
  return <>
    <p>{t(row.assetId === tonUsdt ? 'stJettonTerms' : row.assetId === tonNative ? 'stTonTerms' : row.assetId === nileUsdt ? 'stNileUsdtTerms' : row.assetId === nileTrx ? 'stTrxTerms'
      : row.assetId === baseUsdc ? 'stBaseUsdcTerms' : row.assetId === baseEth ? 'stEthTerms'
      : isSolanaToken(row) ? 'stTokenTerms' : 'stGasTerms')}</p>
    <Checkbox checked={checked.gas} disabled={disabled}
      onChange={e => change({ ...checked, gas: e.target.checked })}>{t('stConsent')}</Checkbox>
    {(needsFunding(row) || needsTonFunding(row)) && <Checkbox checked={checked.funding} disabled={disabled}
      onChange={e => change({ ...checked, funding: e.target.checked })}>
      {needsTonFunding(row) ? <>{t('stJettonConsent')} · {row.estimatedFundingTon} TON</>
        : <>{t('stFundingConsent')} · {row.fundingCapSol} SOL</>}
    </Checkbox>}
  </>;
}

function Destination({ row }: { row: Entry | MerchantFundsData }) {
  const { t } = useTranslation();
  return <dl className="merchant-summary">
    <dt>{t('saNetwork')}</dt><dd>{row.network}</dd>
    <dt>{t('saAsset')}</dt><dd>{row.assetId}</dd>
    <dt>{t('stDestination')}</dt><dd>{row.address} · v{row.addressVersion}</dd>
  </dl>;
}

function Terms({ row }: { row: Entry }) {
  const { t } = useTranslation();
  const gas = gasFor(row);
  const ton = row.assetId === tonNative;
  const net = ton ? (row.state === 'settled' ? row.actualGainTon : row.estimatedGainTon) + ' TON'
    : row.assetId === nileTrx ? row.netTrx + ' TRX'
    : row.assetId === baseEth ? row.netEth + ' ETH'
    : isTestUsdt(row) ? row.netTestUsdt + ' ' + t('stTestUsdt')
    : isUsdc(row) ? row.netUsdc + ' USDC' : row.netSol + ' SOL';
  return <>
    <Destination row={row}/>
    <dl className="merchant-summary">
      <dt>{t('stAmount')}</dt><dd>{row.amountUsd} USD</dd>
      {isUsdc(row) && <><dt>{t('stUsdcRate')}</dt><dd>{row.usdPerUsdc} USD</dd></>}
      {isTestUsdt(row) && <><dt>{t('stTestUsdtRate')}</dt><dd>{row.usdPerTestUsdt} USD</dd></>}
      <dt>{t(isTon(row) ? 'stTonRate' : isNile(row) ? 'stTrxRate' : isBase(row) ? 'stEthRate' : 'stRate')}</dt><dd>{gas.rate} USD</dd>
      <dt>{t(row.assetId === tonUsdt ? 'stJettonCap' : ton || isBase(row) || isNile(row) ? 'stNetworkCap' : 'stFee')}</dt><dd>{gas.cap} {gas.symbol}</dd>
      {ton && <>
        <dt>{t('stTonSent')}</dt><dd>{row.sentTon} TON</dd>
        <dt>{t('stTonRecipientFee')}</dt><dd>{row.recipientFeeTon} TON</dd>
        {row.state === 'settled' && <><dt>{t('stTonEstimate')}</dt><dd>{row.estimatedGainTon} TON</dd></>}
      </>}
      {row.assetId === tonUsdt && <>
        {needsTonFunding(row) && <><dt>{t('stJettonFunding')}</dt><dd>{row.estimatedFundingTon} TON</dd></>}
        {row.actualFundingTon && row.actualFundingTon !== '0' && <><dt>{t('stFunded')}</dt><dd>{row.actualFundingTon} TON</dd></>}
      </>}
      {isTon(row) && <>
        <dt>{t('stTonFee')}</dt><dd>{row.estimatedFeeTon} TON</dd>
        {row.payoutSignature && <><dt>{t('stTonStorage')}</dt><dd>{row.platformStorageTon} TON</dd></>}
      </>}
      {row.assetId === nileUsdt && <>
        <dt>{t('stEnergyCap')}</dt><dd>{row.energyLimitTrx} TRX</dd>
        <dt>{t('stEnergyEstimate')}</dt><dd>{row.estimatedEnergyTrx} TRX</dd>
        <dt>{t('stBandwidthEstimate')}</dt><dd>{row.estimatedBandwidthTrx} TRX</dd>
      </>}
      {isNile(row) && <>
        <dt>{t('stTrxEstimate')}</dt><dd>{row.estimatedFeeTrx} TRX</dd>
        {row.firstReceiptFeeTrx && row.firstReceiptFeeTrx !== '0' && <>
          <dt>{t(row.assetId === nileUsdt ? 'stNileUsdtFirstReceipt' : 'stTrxFirstReceipt')}</dt><dd>{row.firstReceiptFeeTrx} TRX</dd>
        </>}
      </>}
      {row.assetId === baseUsdc && row.firstReceiptFeeEth && row.firstReceiptFeeEth !== '0' && <>
        <dt>{t('stBaseFirstReceipt')}</dt><dd>{row.firstReceiptFeeEth} ETH</dd>
      </>}
      {needsFunding(row) && <>
        <dt>{t('stFundingCap')}</dt><dd>{row.fundingCapSol} SOL</dd>
        {row.closedAt > 0 && <><dt>{t('stFunded')}</dt><dd>{row.fundedSol} SOL</dd></>}
      </>}
      <dt>{t(ton ? (row.state === 'settled' ? 'stTonGain' : 'stTonEstimate') : row.state === 'settled' ? 'stDelivered' : 'stNet')}</dt>
      <dd><strong>{net}</strong></dd>
      {(row.payoutSignature || row.chargedUsd !== '0.00' || gas.actual !== '0') && <>
        <dt>{t('stCharged')}</dt><dd>{row.chargedUsd} USD</dd>
        <dt>{t(row.closedAt || row.state === 'rejected' ? 'stReleased' : 'stRemaining')}</dt>
        <dd>{remainingUsd(row)} USD</dd>
        <dt>{t('stNetworkFee')}</dt><dd>{gas.actual} {gas.symbol}</dd>
        <dt>{t('stUsedFee')}</dt><dd>{gas.used} {gas.symbol}</dd>
      </>}
      {row.payoutSignature && <><dt>{t(isTon(row) ? 'stTonBodyHash' : isBase(row) || isNile(row) ? 'stHash' : 'stSignature')}</dt><dd>{row.payoutSignature}</dd></>}
      {row.closedAt > 0 && <><dt>{t('stClosed')}</dt><dd>{new Date(row.closedAt).toLocaleString()}</dd></>}
      <dt>{t('stUntil')}</dt><dd>{new Date(row.expiresAt).toLocaleString()}</dd>
    </dl>
    {needsFunding(row) && row.state === 'quoted' && <Alert type="info" title={t('stFundingHint')}/>}
  </>;
}

// The API returns canonical USD amounts with exactly two fractional digits.
function cents(usd: string) {
  const [whole = '0', fraction = ''] = usd.split('.');
  return BigInt(whole) * 100n + BigInt(fraction.padEnd(2, '0'));
}

function remainingUsd(row: Entry) {
  const remaining = cents(row.amountUsd) - cents(row.chargedUsd);
  return `${remaining / 100n}.${String(remaining % 100n).padStart(2, '0')}`;
}

function Application({ funds, reload }: { funds: MerchantFundsData; reload: () => void }) {
  const { client } = useAuth(), { t } = useTranslation();
  const [tonPublicKey, setTonPublicKey] = useState('');
  const [amount, setAmount] = useState(''), [quote, setQuote] = useState<Entry>();
  const [error, setError] = useState<unknown>(), [busy, setBusy] = useState(false);
  const [consent, setConsent] = useState(unchecked), [uncertain, setUncertain] = useState(false);
  const expired = useExpired(quote?.expiresAt ?? 0);
  const minimum = cents(funds.minimumUsd), available = cents(funds.availableUsd);
  const requested = /^(0|[1-9]\d{0,17})(\.\d{1,2})?$/.test(amount) ? cents(amount) : undefined;
  const valid = requested !== undefined && requested >= minimum && requested <= available;
  const invalid = Boolean(amount) && !valid;
  async function estimate() {
    if (!valid || busy || uncertain) return;
    setBusy(true); setQuote(undefined); setError(undefined);
    try {
      const row = await client.request(path + '/quote', decodeData<Entry>, {
        method: 'POST', timeoutMs: settlementPreflightTimeoutMs, body: { addressVersion: funds.addressVersion, amountUsd: amount,
          ...(isTon(funds) && tonPublicKey && { tonPublicKey }) } satisfies QuoteSolSettlementRequest,
      });
      setQuote(row); setConsent(unchecked);
    } catch (e) { setError(e); } finally { setBusy(false); }
  }
  async function apply() {
    if (!quote?.settlementIdx || busy || (!uncertain && Date.now() >= quote.expiresAt)) return;
    if (quote.reviewEnabled && !authorized(quote, consent)) return;
    const body: ApplySolSettlementRequest = quote.reviewEnabled ? feeTerms(quote) : {};
    setBusy(true); setError(undefined);
    try {
      await client.request(path + '/' + encodeURIComponent(quote.settlementIdx) + '/apply', decodeData<Entry>,
        { method: 'POST', body });
      reload();
    } catch (e) {
      setError(e);
      if (e instanceof ApiError && e.kind === 'business' && e.status && e.status < 500) {
        setQuote(undefined); setUncertain(false);
      } else {
        setUncertain(true);
      }
    } finally { setBusy(false); }
  }
  return <div className="bo-form">
    <h2>{t('saEffective')}</h2>
    {funds.addressVersion ? <Destination row={funds}/> : <p>{t('saNoCurrent')}</p>}
    <Link to="/settlement-addresses">{t('saTitle')}</Link>
    {!funds.canQuote ? <p>{t('stDisabled')}</p> : <>
      <p>{t('stMin')} · {funds.minimumUsd} USD</p>
      {available < minimum ? <p>{t('stShort')}</p> : <>
        <p>{t('stHint')}</p>
        {!funds.canApply && <Alert type="info" title={t('stReadOnly')}/>}
        <form onSubmit={e => { e.preventDefault(); void estimate(); }}>
          <label>{t('stAmount')}<Input inputMode="decimal" maxLength={21} disabled={busy || uncertain}
            aria-invalid={invalid} aria-describedby={invalid ? 'settlement-error' : undefined} status={invalid ? 'error' : ''}
            value={amount} onChange={e => { setAmount(e.target.value); setQuote(undefined); setError(undefined); }}/></label>
          {isTon(funds) && <label>{t('stTonPublicKey')}
            <Input autoComplete="off" value={tonPublicKey} disabled={busy || uncertain} maxLength={64}
              pattern="[a-fA-F0-9]{64}" onChange={e => {
                setTonPublicKey(e.target.value); setQuote(undefined); setConsent(unchecked); setError(undefined);
              }}/>
          </label>}
          {invalid && <span role="alert" id="settlement-error">
            {requested === undefined ? t('stFormat') : requested > available ? t('stOver') : t('stUnder')}
          </span>}
          <Button htmlType="submit" disabled={!valid || busy || uncertain}>{t('stPreview')}</Button>
        </form>
        {quote && <>
          <Terms row={quote}/>
          {expired && !uncertain && <p role="status">{t('stExpired')}</p>}
          {uncertain && <Alert type="warning" title={t('stUnknown')}/>}
          {quote.reviewEnabled && <GasConsent row={quote} checked={consent} disabled={busy || uncertain} change={setConsent}/>}
          {funds.canApply && quote.settlementIdx && <Button type="primary"
            disabled={busy || (expired && !uncertain) || (quote.reviewEnabled && !authorized(quote, consent))}
            onClick={() => void apply()}>{t('stApply')}</Button>}
        </>}
        {error !== undefined && <Failure error={error}/>}
      </>}
    </>}
  </div>;
}

function MerchantRequote({ row, reload }: { row: Entry; reload: () => void }) {
  const { client } = useAuth(), { t } = useTranslation();
  const [draft, setDraft] = useState<Entry>(), [consent, setConsent] = useState(unchecked);
  const [busy, setBusy] = useState(false), [error, setError] = useState<unknown>();
  const expired = useExpired(draft?.expiresAt ?? 0);
  const url = path + '/' + encodeURIComponent(row.settlementIdx);
  async function estimate() {
    setBusy(true); setError(undefined); setDraft(undefined); setConsent(unchecked);
    try {
      const result = await client.request(url + '/requote', decodeData<Entry>, {
        method: 'POST', timeoutMs: settlementPreflightTimeoutMs, body: { previousQuoteIdx: row.quoteIdx } satisfies RequoteSolSettlementRequest,
      });
      setDraft(result);
    } catch (e) { setError(e); } finally { setBusy(false); }
  }
  async function confirm() {
    if (!draft || !authorized(draft, consent) || Date.now() >= draft.expiresAt) return;
    setBusy(true); setError(undefined);
    try {
      await client.request(url + '/confirm', decodeData<Entry>, {
        method: 'POST', body: { quoteIdx: draft.quoteIdx, ...feeTerms(draft) } satisfies ConfirmSolSettlementRequest,
      });
      reload();
    } catch (e) { setError(e); } finally { setBusy(false); }
  }
  return <>
    <p>{t('stRequoteHint')}</p>
    <Button disabled={busy} onClick={() => void estimate()}>{t('stRequote')}</Button>
    {draft && <>
      <h3>{t('stNewTerms')}</h3>
      <Terms row={draft}/>
      {expired ? <p role="status">{t('stExpired')}</p> : <>
        <GasConsent row={draft} checked={consent} disabled={busy} change={setConsent}/>
        <Button type="primary" disabled={busy || !authorized(draft, consent)}
          onClick={() => void confirm()}>{t('stConfirm')}</Button>
      </>}
    </>}
    {error !== undefined && <Failure error={error}/>}
  </>;
}

function AdminReview({ row, reload, expired }: { row: Entry; reload: () => void; expired: boolean }) {
  const { client } = useAuth(), { t } = useTranslation();
  const [reason, setReason] = useState(''), [busy, setBusy] = useState(false), [error, setError] = useState<unknown>();
  const canAdvance = row.reviewEnabled && !!row.quoteIdx && matchesPolicy(row) && !expired;
  async function submit(action: 'approve' | 'request-payout' | 'reject') {
    const quoteIdx = row.quoteIdx;
    const body = action === 'approve' ? { quoteIdx, reason } satisfies ApproveSolSettlementRequest
      : action === 'request-payout' ? { quoteIdx } satisfies RequestSolPayoutRequest
        : { reason, ...(quoteIdx && { quoteIdx, expectedState: row.state }),
          ...(row.payoutSignature && { payoutSignature: row.payoutSignature }) } satisfies RejectSolSettlementRequest;
    setBusy(true); setError(undefined);
    try {
      await client.request(path + '/' + encodeURIComponent(row.settlementIdx) + '/' + action,
        decodeData<Entry>, { method: 'POST', body, ...(action !== 'reject' && { timeoutMs: settlementPreflightTimeoutMs }) });
      reload();
    } catch (e) { setError(e); } finally { setBusy(false); }
  }
  return <>
    {canAdvance && row.state === 'approved' && <>
      <p>{t('stRequestHint')}</p>
      <Button type="primary" disabled={busy} onClick={() => void submit('request-payout')}>{t('stRequest')}</Button>
    </>}
    <label>{t('moReviewReason')}<Input.TextArea maxLength={512} disabled={busy} value={reason}
      onChange={e => setReason(e.target.value)}/></label>
    {canAdvance && row.state === 'pending' && <Button type="primary" disabled={busy || !reason.trim()}
      onClick={() => void submit('approve')}>{t('stApprove')}</Button>}
    {row.state === 'requested' && <p>{t('stUnsigned')}</p>}
    <Button danger disabled={busy || !reason.trim()} onClick={() => void submit('reject')}>{t(row.state === 'retry_ready' ? 'stStopRetry' : 'stReject')}</Button>
    {error !== undefined && <Failure error={error}/>}
  </>;
}

const statuses = {
  pending: 'rf_pending', rejected: 'rf_rejected', approved: 'stApproved', requested: 'stRequested', quoted: 'stNewTerms',
  paying: 'stPaying', fee_review: 'stFeeReview', retry_ready: 'stRetryReady', settled: 'stSettled', failed: 'stFailed',
};

export function RecordDetails({ row, admin, reload, expanded }: { row: Entry; admin: boolean; expanded: boolean; reload?: () => void }) {
  const { t } = useTranslation();
  const expired = useExpired(row.expiresAt);
  const unsigned = row.state === 'pending' || row.state === 'approved' || (row.state === 'requested' && expired);
  const canRequote = unsigned || row.state === 'retry_ready';
  const gas = gasFor(row);
  const exhausted = row.state === 'retry_ready' && gas.used === gas.cap;
  const needsConsent = canRequote && (!row.quoteIdx || expired || exhausted);
  const color = row.state === 'settled' ? 'green' : row.state === 'failed' ? 'red'
    : row.state === 'requested' || row.state === 'paying' ? 'blue' : row.state === 'rejected' ? 'default' : 'gold';
  return <details open={expanded} className="bo-settlement">
    <summary><Tag color={color}>{t(statuses[row.state])}</Tag>
      {needsConsent && row.reviewEnabled && <Tag color="orange">{t('stNeedsConsent')}</Tag>}
      <strong>{row.amountUsd} USD</strong> · {new Date(row.submittedAt).toLocaleString()} · {t('stId')} {row.settlementIdx}</summary>
    <div className="bo-form">
      <p>{t('moMerchantId')} {row.merchantIdx}</p>
      <Terms row={row}/>
      {row.reviewReason && <p>{t('moReviewReason')} · {row.reviewReason}</p>}
      {row.requestedAt > 0 && <p>{t(isNile(row) ? 'stTrxRequest' : 'stRequestedAt')} · {new Date(row.requestedAt).toLocaleString()} · {gas.requested} {gas.symbol}</p>}
      {needsConsent &&
        <Alert type="warning" title={t(exhausted ? 'stExhausted' : !row.quoteIdx ? 'stNoConsent' : 'stNeedsRefresh')}/>}
      {reload && admin && canRequote && <AdminReview row={row} expired={expired} reload={reload}/>}
      {reload && !admin && row.reviewEnabled && canRequote &&
        <MerchantRequote row={row} reload={reload}/>}
    </div>
  </details>;
}

type Totals = Pick<MerchantFundsData, 'availableUsd' | 'payableUsd' | 'refundHeldUsd' | 'settlementHeldUsd' | 'incomeUsd'>;

export function FundsTotals({ funds }: { funds: Totals }) {
  const { t } = useTranslation();
  return <dl className="bo-funds">
    {Object.entries({ stAvailable: funds.availableUsd, stPayable: funds.payableUsd, stRefund: funds.refundHeldUsd,
      stHeld: funds.settlementHeldUsd, stIncome: funds.incomeUsd }).map(([label, value]) =>
      <div key={label}><dt>{t(label)}</dt><dd>{value} USD</dd></div>)}
  </dl>;
}

export function Settlements() {
  const { client, session } = useAuth(), { t } = useTranslation();
  const admin = client.realm === 'admin';
  const [params] = useSearchParams();
  const idx = params.get(admin ? 'focusIdx' : 'settlementIdx') || '';
  const [page, setPage] = useState(1), [refresh, setRefresh] = useState(0);
  const [funds, setFunds] = useState<MerchantFundsData>(), [rows, setRows] = useState<Entry[]>(), [error, setError] = useState<unknown>();
  useEffect(() => {
    const c = new AbortController(), options = { signal: c.signal };
    setFunds(undefined); setRows(undefined); setError(undefined);
    void Promise.all([
      admin ? undefined : client.request('/funds', decodeData<MerchantFundsData>, options),
      client.request(path + (idx ? (admin ? '?page=1&focusIdx=' : '?page=1&settlementIdx=') + encodeURIComponent(idx) : '?page=' + page), decodeItems<Entry>(), options),
    ]).then(([data, items]) => {
      if (!c.signal.aborted) { setFunds(data); setRows(items); }
    }, e => { if (!c.signal.aborted) setError(e); });
    return () => c.abort();
  }, [client, session.generation, admin, idx, page, refresh]);
  function reload() { setPage(1); setRefresh(n => n + 1); }
  return <section className="desktop-page">
    <div className="bo-order-bar">
      <h1>{t(admin ? 'stQueue' : 'stTitle')}</h1>
      <Space size="large">
        {!admin && <Link to="/settlements/statement">{t('fsTitle')}</Link>}
        <Button onClick={reload}>{t('opRefresh')}</Button>
      </Space>
    </div>
    {admin && idx && <QueueBack/>}
    {error !== undefined ? <Failure error={error}/> : !rows ? <p role="status">{t('common:loading')}</p> : <>
      {funds && <>
        <FundsTotals funds={funds}/>
        {idx ? <Link to="/settlements">{t('fsAllSettlements')}</Link> : <Application funds={funds} reload={reload}/>}
        <h2>{t('stHistory')}</h2>
      </>}
      {admin && <p>{t('stReviewHint')}</p>}
      {rows.length ? rows.map(row => <RecordDetails expanded={!!idx} key={row.settlementIdx} row={row} admin={admin} reload={reload}/>) : <p>{t('stEmpty')}</p>}
      {!idx && <Paging page={page} count={rows.length} busy={false} onPage={setPage}/>}
    </>}
  </section>;
}
