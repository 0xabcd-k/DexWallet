import { useEffect, useState } from 'react';
import { useSearchParams } from 'react-router';
import { Button, Tag } from 'antd';
import { ApiError, decodeData } from '@dexwallet/api-client';
import type { AdminPaymentReviewData as Detail, AssignPaymentReviewData, AssignPaymentReviewRequest } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { Failure, useAuth } from './auth';
import { utcTime } from './order-list';
import { QueueBack } from './queue-focus';

const idxFormat = /^0[0-9]{16,19}$/;
const usd = (amount?: string) => amount ? amount + ' USD' : undefined;

function Facts({ rows }: { rows: [string, string | undefined][] }) {
  return <dl>{rows.map(([label, value]) => value && <div key={label}><dt>{label}</dt><dd>{value}</dd></div>)}</dl>;
}

function Evidence({ row }: { row: Detail }) {
  const { t } = useTranslation();
  const receipt = !!row.eventIdx;
  const asset = row.assetId || row.expectedAssetId;
  const reference = asset?.startsWith('ton-testnet:')
    ? t(receipt ? 'prTonBody' : 'prTonDispatch')
    : asset?.startsWith('base-sepolia:')
      ? t(receipt ? 'prBaseReturn' : 'prBaseTx')
      : t(receipt ? 'prReturnSignature' : 'prSignature');
  return <>
    <article>
      <h2>{t('prOrder')}</h2>
      <Facts rows={[
        [t('orNo'), row.orderNo], [t('workRecord'), row.orderIdx], [t('prMerchant'), row.merchantName],
        [t('moMerchantId'), row.merchantIdx], [t('boRewardUser'), row.userIdx],
        [t('prCreated'), utcTime(row.createdAt)], [t('prExpires'), utcTime(row.expiresAt)],
      ]}/>
    </article>
    <article>
      <h2>{t('prFunds')}</h2>
      <Facts rows={[
        [t('prTotal'), usd(row.amountUsd)], [t('prBalance'), usd(row.balanceUsd)],
        [t('prExpected'), row.expectedQuantity], [t('prAsset'), row.expectedAssetId ?? (receipt ? undefined : row.assetId)],
        [t('prHeld'), usd(row.principalHeldUsd)], [t('prFailure'), usd(row.failureHeldUsd)],
        [t('prChange'), usd(row.changeHeldUsd)], [t('prReturnFee'), usd(row.returnHeldUsd)],
        [t('prFunding'), usd(row.fundingHeldUsd)],
      ]}/>
      <p>{t('prFundsHelp')}</p>
    </article>
    {receipt && <article>
      <h2>{t('workKind_receipt')}</h2>
      <Facts rows={[
        [t('prReceived'), row.quantity && row.quantity + ' ' + row.assetId],
        [t('prReceipt'), row.receiptSignature], [t('prEvent'), row.eventIdx],
        [t('prLocation'), row.eventKind + ' #' + (row.position ?? 0)], [t('prNetwork'), row.network],
        [t('prSlot'), String(row.slot ?? 0)], [t('prObserved'), row.observedAt ? utcTime(row.observedAt) : undefined],
        [t('prSender'), row.sender], [t('prReceiver'), row.receiver],
        [t('prCheck'), t('workReceiptState', { context: row.receiptState ?? "" })],
        [t('prLiability'), row.responsibility], [t('workReason'), row.reason],
      ]}/>
      <p>{t('workReceiptHelp')}</p>
    </article>}
    <article className={receipt ? '' : 'pr-wide'}>
      <h2>{t(receipt ? 'prReturn' : 'prPayment')}</h2>
      <Facts rows={[
        [t('prQuote'), row.quoteIdx], [t('prWallet'), row.wallet], [t('prRecipient'), row.recipient],
        [t('prState'), row.executionState], [reference, row.signature || t('prUnsigned')],
        [t('prHeight'), row.lastValidHeight?.toString()], [t('prChecked'), row.checkedSlot?.toString()],
        [t('prReviewAfter'), row.reviewAfter ? utcTime(row.reviewAfter) : undefined],
      ]}/>
      <p>{t(receipt ? 'prReturnHelp' : 'workPaymentHelp')}</p>
    </article>
  </>;
}

function Handoff({ row, path, refresh }: { row: Detail; path: string; refresh: () => void }) {
  const { t } = useTranslation(), { client } = useAuth();
  const last = row.history.at(-1);
  const [owner, setOwner] = useState(last?.owner ?? '');
  const [missing, setMissing] = useState(last?.missingEvidence ?? '');
  const [next, setNext] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const nextCheckAt = Date.parse(next + 'Z');
  const valid = owner.trim() && missing.trim() && nextCheckAt > row.asOf && nextCheckAt <= Date.UTC(9999, 11, 31, 23, 59);
  async function submit() {
    if (busy || !valid || error || !row.signature || !row.canAssign) return;
    const body: AssignPaymentReviewRequest = {
      ...(row.eventIdx ? { eventIdx: row.eventIdx } : { quoteIdx: row.quoteIdx }),
      signature: row.signature, revision: last?.revision ?? 0, owner: owner.trim(),
      missingEvidence: missing.trim(), nextCheckAt,
    };
    setBusy(true);
    try {
      await client.request(path + '/assign', decodeData<AssignPaymentReviewData>, { method: 'POST', body });
      refresh();
    } catch (e) { setError(e); setBusy(false); }
  }
  return <article className="pr-wide">
    <div className="md-bar">
      <h2>{t('prFollow')}</h2>
      {row.canAssign && <Tag color="gold">{t(!last ? 'prUnassigned' : last.nextCheckAt <= row.asOf ? 'prDue' : 'prScheduled')}</Tag>}
    </div>
    {row.canAssign && row.signature ? <>
      <p>{t('prHandoffHelp')}</p>
      <form onSubmit={e => { e.preventDefault(); void submit(); }}>
        <label>{t('prOwner')}<input value={owner} required maxLength={96} onChange={e => setOwner(e.target.value)}/></label>
        <label>{t('prNext')}<input type="datetime-local" required value={next} onChange={e => setNext(e.target.value)}/></label>
        <label className="pr-wide">{t('prMissing')}<textarea value={missing} required maxLength={512} rows={2}
          onChange={e => setMissing(e.target.value)}/></label>
        <Button type="primary" htmlType="submit" loading={busy} disabled={!valid || !!error}>{t('prSave')}</Button>
        {next && !(nextCheckAt > row.asOf) && <p role="alert">{t('prFuture')}</p>}
      </form>
      {error !== undefined && <><Failure error={error}/><p>{t('prRefresh')}</p></>}
    </> : <p>{t('prReadOnly')}</p>}
    {row.history.length > 0 && <>
      <h3>{t('prHistory')}</h3>
      <ol>{row.history.slice().reverse().map(note => <li key={note.revision}>
        <strong>{t('opRevision')} {note.revision} · {note.owner}</strong>
        <div>{t('prNext')} · {utcTime(note.nextCheckAt)}</div>
        <p>{note.missingEvidence}</p>
        <small>{t('prOperator')} · {note.operator} · {utcTime(note.createdAt)}</small>
      </li>)}</ol>
    </>}
  </article>;
}

export function PaymentReview() {
  const [params] = useSearchParams();
  const { session } = useAuth();
  const order = params.get('orderIdx') ?? '', quote = params.get('quoteIdx') ?? '', event = params.get('eventIdx') ?? '';
  const valid = idxFormat.test(order) && (event ? !quote && idxFormat.test(event) : /^[0-9a-f]{32}$/.test(quote));
  const path = '/payment-reviews/' + order;
  const query = event ? '?eventIdx=' + event : '?quoteIdx=' + quote;
  return <ReviewPage key={session.generation + path + query + String(valid)} path={path} query={query} valid={valid}/>;
}

function ReviewPage({ path, query, valid }: { path: string; query: string; valid: boolean }) {
  const { client } = useAuth(), { t } = useTranslation();
  const [revision, setRevision] = useState(0);
  const [row, setRow] = useState<Detail>(), [error, setError] = useState<unknown>();
  function refresh() {
    setRow(undefined); setError(undefined); setRevision(v => v + 1);
  }
  useEffect(() => {
    if (!valid) return;
    const c = new AbortController();
    void client.request(path + query, decodeData<Detail>, { signal: c.signal }).then(
      d => { if (!c.signal.aborted) setRow(d); }, e => { if (!c.signal.aborted) setError(e); });
    return () => c.abort();
  }, [client, path, query, valid, revision]);
  return <section className="merchant-dashboard payment-review">
    <header className="md-bar">
      <div><QueueBack workOnly/><h1>{t('prTitle')}</h1>
        {row && <div className="md-meta">{t('mdUpdated', { time: utcTime(row.asOf) })}</div>}
      </div>
      {valid && <Button disabled={!row && error === undefined} onClick={refresh}>{t('opRefresh')}</Button>}
    </header>
    {!valid ? <p role="alert">{t('workInvalid')}</p> :
      error instanceof ApiError && error.code === 'NOT_FOUND' ? <p role="status">{t('prInactive')}</p> :
      error !== undefined ? <Failure error={error}/> : !row ? <p role="status">{t('common:loading')}</p> :
      <div className="pr-grid"><Evidence row={row}/><Handoff row={row} path={path} refresh={refresh}/></div>}
  </section>;
}
