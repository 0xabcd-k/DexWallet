import { useEffect, useState } from 'react';
import { Link } from 'react-router';
import { Alert, Button, Checkbox, Input, Space, Tag } from 'antd';
import { ApiError, decodeData, decodeItems } from '@dexwallet/api-client';
import type {
  ApplySolSettlementRequest, ApproveSolSettlementRequest, ConfirmSolSettlementRequest, MerchantFundsData,
  QuoteSolSettlementRequest, RejectSolSettlementRequest, RequestSolPayoutRequest, RequoteSolSettlementRequest, SolSettlementData,
} from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { Failure, useAuth } from './auth';
import { Paging } from './paging';

const path = '/sol-settlements';
type Entry = SolSettlementData;
const gasPolicy = 'sol_actual_shared_v1';

function useExpired(until: number) {
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    if (!until || until <= Date.now()) return;
    const timer = window.setTimeout(() => setNow(Date.now()), until - Date.now() + 1);
    return () => window.clearTimeout(timer);
  }, [until]);
  return until <= Math.max(now, Date.now());
}

function GasConsent({ checked, disabled, change }: { checked: boolean; disabled: boolean; change: (v: boolean) => void }) {
  const { t } = useTranslation();
  return <>
    <p>{t('stGasTerms')}</p>
    <Checkbox checked={checked} disabled={disabled} onChange={e => change(e.target.checked)}>{t('stConsent')}</Checkbox>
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
  return <>
    <Destination row={row}/>
    <dl className="merchant-summary">
      <dt>{t('stAmount')}</dt><dd>{row.amountUsd} USD</dd>
      <dt>{t('stRate')}</dt><dd>{row.usdPerSol} USD</dd>
      <dt>{t('stFee')}</dt><dd>{row.feeCapSol} SOL</dd>
      <dt>{t(row.state === 'settled' ? 'stDelivered' : 'stNet')}</dt><dd><strong>{row.netSol} SOL</strong></dd>
      {(row.payoutSignature || row.chargedUsd !== '0.00' || row.networkFeeSol !== '0') && <>
        <dt>{t('stCharged')}</dt><dd>{row.chargedUsd} USD</dd>
        <dt>{t(row.closedAt || row.state === 'rejected' ? 'stReleased' : 'stRemaining')}</dt>
        <dd>{remainingUsd(row)} USD</dd>
        <dt>{t('stNetworkFee')}</dt><dd>{row.networkFeeSol} SOL</dd>
        <dt>{t('stUsedFee')}</dt><dd>{row.usedFeeSol} SOL</dd>
      </>}
      {row.payoutSignature && <><dt>{t('stSignature')}</dt><dd>{row.payoutSignature}</dd></>}
      {row.closedAt > 0 && <><dt>{t('stClosed')}</dt><dd>{new Date(row.closedAt).toLocaleString()}</dd></>}
      <dt>{t('stUntil')}</dt><dd>{new Date(row.expiresAt).toLocaleString()}</dd>
    </dl>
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
  const [amount, setAmount] = useState(''), [quote, setQuote] = useState<Entry>();
  const [error, setError] = useState<unknown>(), [busy, setBusy] = useState(false);
  const [consent, setConsent] = useState(false), [uncertain, setUncertain] = useState(false);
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
        method: 'POST', body: { addressVersion: funds.addressVersion, amountUsd: amount } satisfies QuoteSolSettlementRequest,
      });
      setQuote(row); setConsent(false);
    } catch (e) { setError(e); } finally { setBusy(false); }
  }
  async function apply() {
    if (!quote?.settlementIdx || busy || (!uncertain && Date.now() >= quote.expiresAt)) return;
    if (quote.reviewEnabled && (!consent || quote.feePolicy !== gasPolicy)) return;
    const body: ApplySolSettlementRequest = quote.reviewEnabled ? { feePolicy: gasPolicy } : {};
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
          {invalid && <span role="alert" id="settlement-error">
            {requested === undefined ? t('stFormat') : requested > available ? t('stOver') : t('stUnder')}
          </span>}
          <Button htmlType="submit" disabled={!valid || busy || uncertain}>{t('stPreview')}</Button>
        </form>
        {quote && <>
          <Terms row={quote}/>
          {expired && !uncertain && <p role="status">{t('stExpired')}</p>}
          {uncertain && <Alert type="warning" title={t('stUnknown')}/>}
          {quote.reviewEnabled && <GasConsent checked={consent} disabled={busy || uncertain} change={setConsent}/>}
          {funds.canApply && quote.settlementIdx && <Button type="primary"
            disabled={busy || (expired && !uncertain) || (quote.reviewEnabled && (!consent || quote.feePolicy !== gasPolicy))}
            onClick={() => void apply()}>{t('stApply')}</Button>}
        </>}
        {error !== undefined && <Failure error={error}/>}
      </>}
    </>}
  </div>;
}

function MerchantRequote({ row, reload }: { row: Entry; reload: () => void }) {
  const { client } = useAuth(), { t } = useTranslation();
  const [draft, setDraft] = useState<Entry>(), [consent, setConsent] = useState(false);
  const [busy, setBusy] = useState(false), [error, setError] = useState<unknown>();
  const expired = useExpired(draft?.expiresAt ?? 0);
  const url = path + '/' + encodeURIComponent(row.settlementIdx);
  async function estimate() {
    setBusy(true); setError(undefined); setDraft(undefined); setConsent(false);
    try {
      const result = await client.request(url + '/requote', decodeData<Entry>, {
        method: 'POST', body: { previousQuoteIdx: row.quoteIdx } satisfies RequoteSolSettlementRequest,
      });
      setDraft(result);
    } catch (e) { setError(e); } finally { setBusy(false); }
  }
  async function confirm() {
    if (!draft || !consent || draft.feePolicy !== gasPolicy || Date.now() >= draft.expiresAt) return;
    setBusy(true); setError(undefined);
    try {
      await client.request(url + '/confirm', decodeData<Entry>, {
        method: 'POST', body: { quoteIdx: draft.quoteIdx, feePolicy: gasPolicy } satisfies ConfirmSolSettlementRequest,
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
        <GasConsent checked={consent} disabled={busy} change={setConsent}/>
        <Button type="primary" disabled={busy || !consent || draft.feePolicy !== gasPolicy}
          onClick={() => void confirm()}>{t('stConfirm')}</Button>
      </>}
    </>}
    {error !== undefined && <Failure error={error}/>}
  </>;
}

function AdminReview({ row, reload, expired }: { row: Entry; reload: () => void; expired: boolean }) {
  const { client } = useAuth(), { t } = useTranslation();
  const [reason, setReason] = useState(''), [busy, setBusy] = useState(false), [error, setError] = useState<unknown>();
  const canAdvance = row.reviewEnabled && !!row.quoteIdx && row.feePolicy === gasPolicy && !expired;
  async function submit(action: 'approve' | 'request-payout' | 'reject') {
    const quoteIdx = row.quoteIdx;
    const body = action === 'approve' ? { quoteIdx, reason } satisfies ApproveSolSettlementRequest
      : action === 'request-payout' ? { quoteIdx } satisfies RequestSolPayoutRequest
        : { reason, ...(quoteIdx && { quoteIdx, expectedState: row.state }),
          ...(row.payoutSignature && { payoutSignature: row.payoutSignature }) } satisfies RejectSolSettlementRequest;
    setBusy(true); setError(undefined);
    try {
      await client.request(path + '/' + encodeURIComponent(row.settlementIdx) + '/' + action,
        decodeData<Entry>, { method: 'POST', body });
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

function RecordDetails({ row, admin, reload }: { row: Entry; admin: boolean; reload: () => void }) {
  const { t } = useTranslation();
  const expired = useExpired(row.expiresAt);
  const unsigned = row.state === 'pending' || row.state === 'approved' || (row.state === 'requested' && expired);
  const canRequote = unsigned || row.state === 'retry_ready';
  const exhausted = row.state === 'retry_ready' && row.usedFeeSol === row.feeCapSol;
  const needsConsent = canRequote && (!row.quoteIdx || expired || exhausted);
  const color = row.state === 'settled' ? 'green' : row.state === 'failed' ? 'red'
    : row.state === 'requested' || row.state === 'paying' ? 'blue' : row.state === 'rejected' ? 'default' : 'gold';
  return <details className="bo-settlement">
    <summary><Tag color={color}>{t(statuses[row.state])}</Tag>
      {needsConsent && row.reviewEnabled && <Tag color="orange">{t('stNeedsConsent')}</Tag>}
      <strong>{row.amountUsd} USD</strong> · {new Date(row.submittedAt).toLocaleString()} · {t('stId')} {row.settlementIdx}</summary>
    <div className="bo-form">
      <p>{t('moMerchantId')} {row.merchantIdx}</p>
      <Terms row={row}/>
      {row.reviewReason && <p>{t('moReviewReason')} · {row.reviewReason}</p>}
      {row.requestedAt > 0 && <p>{t('stRequestedAt')} · {new Date(row.requestedAt).toLocaleString()} · {row.requestFeeSol} SOL</p>}
      {needsConsent &&
        <Alert type="warning" title={t(exhausted ? 'stExhausted' : !row.quoteIdx ? 'stNoConsent' : 'stNeedsRefresh')}/>}
      {admin && canRequote && <AdminReview row={row} expired={expired} reload={reload}/>}
      {!admin && row.reviewEnabled && canRequote &&
        <MerchantRequote row={row} reload={reload}/>}
    </div>
  </details>;
}

export function Settlements() {
  const { client, session } = useAuth(), { t } = useTranslation();
  const admin = client.realm === 'admin';
  const [page, setPage] = useState(1), [refresh, setRefresh] = useState(0);
  const [funds, setFunds] = useState<MerchantFundsData>(), [rows, setRows] = useState<Entry[]>(), [error, setError] = useState<unknown>();
  useEffect(() => {
    const c = new AbortController(), options = { signal: c.signal };
    setFunds(undefined); setRows(undefined); setError(undefined);
    void Promise.all([
      admin ? undefined : client.request('/funds', decodeData<MerchantFundsData>, options),
      client.request(path + '?page=' + page, decodeItems<Entry>(), options),
    ]).then(([data, items]) => {
      if (!c.signal.aborted) { setFunds(data); setRows(items); }
    }, e => { if (!c.signal.aborted) setError(e); });
    return () => c.abort();
  }, [client, session.generation, admin, page, refresh]);
  function reload() { setPage(1); setRefresh(n => n + 1); }
  return <section className="desktop-page">
    <Space><h1>{t(admin ? 'stQueue' : 'stTitle')}</h1><Button onClick={reload}>{t('opRefresh')}</Button></Space>
    {error !== undefined ? <Failure error={error}/> : !rows ? <p role="status">{t('common:loading')}</p> : <>
      {funds && <>
        <dl className="bo-funds">
          {Object.entries({ stAvailable: funds.availableUsd, stPayable: funds.payableUsd, stRefund: funds.refundHeldUsd,
            stHeld: funds.settlementHeldUsd, stIncome: funds.incomeUsd }).map(([label, value]) =>
            <div key={label}><dt>{t(label)}</dt><dd>{value} USD</dd></div>)}
        </dl>
        <Application funds={funds} reload={reload}/>
        <h2>{t('stHistory')}</h2>
      </>}
      {admin && <p>{t('stReviewHint')}</p>}
      {rows.length ? rows.map(row => <RecordDetails key={row.settlementIdx} row={row} admin={admin} reload={reload}/>) : <p>{t('stEmpty')}</p>}
      <Paging page={page} count={rows.length} busy={false} onPage={setPage}/>
    </>}
  </section>;
}
