import { useEffect, useState } from 'react';
import { Link } from 'react-router';
import { Alert, Button, Input, Space, Tag } from 'antd';
import { ApiError, decodeData, decodeItems } from '@dexwallet/api-client';
import type {
  MerchantFundsData, QuoteSolSettlementRequest, RejectSolSettlementRequest, SolSettlementData,
} from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { Failure, useAuth } from './auth';
import { Paging } from './paging';

const path = '/sol-settlements';
type Entry = SolSettlementData;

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
      <dt>{t('stNet')}</dt><dd><strong>{row.netSol} SOL</strong></dd>
      <dt>{t('stUntil')}</dt><dd>{new Date(row.expiresAt).toLocaleString()}</dd>
    </dl>
  </>;
}

// The API returns canonical USD amounts with exactly two fractional digits.
function cents(usd: string) {
  const [whole = '0', fraction = ''] = usd.split('.');
  return BigInt(whole) * 100n + BigInt(fraction.padEnd(2, '0'));
}

function Application({ funds, reload }: { funds: MerchantFundsData; reload: () => void }) {
  const { client } = useAuth(), { t } = useTranslation();
  const [amount, setAmount] = useState(''), [quote, setQuote] = useState<Entry>();
  const [error, setError] = useState<unknown>(), [busy, setBusy] = useState(false);
  const [expired, setExpired] = useState(false), [uncertain, setUncertain] = useState(false);
  useEffect(() => {
    if (!quote) return;
    const timer = window.setTimeout(() => setExpired(true), Math.max(0, quote.expiresAt - Date.now()));
    return () => window.clearTimeout(timer);
  }, [quote]);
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
      setQuote(row); setExpired(row.expiresAt <= Date.now());
    } catch (e) { setError(e); } finally { setBusy(false); }
  }
  async function apply() {
    if (!quote?.settlementIdx || busy || (!uncertain && Date.now() >= quote.expiresAt)) return;
    setBusy(true); setError(undefined);
    try {
      await client.request(path + '/' + encodeURIComponent(quote.settlementIdx) + '/apply', decodeData<Entry>,
        { method: 'POST', body: {} });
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
          {funds.canApply && quote.settlementIdx && <Button type="primary" disabled={busy || (expired && !uncertain)}
            onClick={() => void apply()}>{t('stApply')}</Button>}
        </>}
        {error !== undefined && <Failure error={error}/>}
      </>}
    </>}
  </div>;
}

function RecordDetails({ row, admin, reload }: { row: Entry; admin: boolean; reload: () => void }) {
  const { client } = useAuth(), { t } = useTranslation();
  const [reason, setReason] = useState(''), [busy, setBusy] = useState(false), [error, setError] = useState<unknown>();
  async function reject() {
    setBusy(true); setError(undefined);
    try {
      await client.request(path + '/' + encodeURIComponent(row.settlementIdx) + '/reject', decodeData<Entry>,
        { method: 'POST', body: { reason } satisfies RejectSolSettlementRequest });
      reload();
    } catch (e) { setError(e); } finally { setBusy(false); }
  }
  return <details className="bo-settlement">
    <summary><Tag color={row.state === 'pending' ? 'gold' : 'default'}>{t(row.state === 'pending' ? 'rf_pending' : 'rf_rejected')}</Tag>
      <strong>{row.amountUsd} USD</strong> · {new Date(row.submittedAt).toLocaleString()} · {t('stId')} {row.settlementIdx}</summary>
    <div className="bo-form">
      <p>{t('moMerchantId')} {row.merchantIdx}</p>
      <Terms row={row}/>
      {row.reviewReason && <p>{t('moReviewReason')} · {row.reviewReason}</p>}
      {admin && row.state === 'pending' && <>
        <label>{t('moReviewReason')}<Input.TextArea maxLength={512} disabled={busy} value={reason}
          onChange={e => setReason(e.target.value)}/></label>
        <Button danger disabled={busy || !reason.trim()} onClick={() => void reject()}>{t('stReject')}</Button>
        {error !== undefined && <Failure error={error}/>}
      </>}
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
