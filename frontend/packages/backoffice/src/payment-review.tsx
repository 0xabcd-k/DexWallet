import { useEffect, useState } from 'react';
import { useSearchParams } from 'react-router';
import { Button, Popconfirm, Tag } from 'antd';
import { ApiError, decodeData } from '@dexwallet/api-client';
import type { AdminPaymentReviewData as Detail, CreditMerchantSolData, CreditMerchantSolRequest } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { Failure, useAuth } from './auth';
import { utcTime } from './order-list';
import { QueueBack } from './queue-focus';
import { EvidenceAssignment } from './evidence-assignment';
import { Facts } from './review-facts';

const idxFormat = /^0[0-9]{16,19}$/;
const usd = (amount?: string) => amount ? amount + ' USD' : undefined;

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
        [t('prTotal'), usd(row.amountUsd)], [t('prBalance'), usd(row.balanceUsd)], [t('prChain'), usd(row.chainUsd)],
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
        [t('prFinalSlot'), row.finalizedSlot?.toString()], [t('prFeeSol'), row.networkFeeSol && row.networkFeeSol + ' SOL'],
        [t('prHeight'), row.lastValidHeight?.toString()], [t('prChecked'), row.checkedSlot?.toString()],
        [t('prReviewAfter'), row.reviewAfter ? utcTime(row.reviewAfter) : undefined],
      ]}/>
      {!row.solCreditState && <p>{t(receipt ? 'prReturnHelp' : 'workPaymentHelp')}</p>}
    </article>
  </>;
}

function MerchantCredit({ row, path, onCredit }: { row: Detail; path: string; onCredit: (data: CreditMerchantSolData) => void }) {
  const { t } = useTranslation();
  const { client } = useAuth();
  const [reason, setReason] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const enabled = row.solCreditState === 'ready' && !!row.signature && !!row.userIdx && !row.eventIdx;
  const ready = enabled && !!reason.trim() && !busy && error === undefined;
  async function submit() {
    if (!ready || !row.signature || !row.userIdx) return;
    const body: CreditMerchantSolRequest = {
      quoteIdx: row.quoteIdx, merchantIdx: row.merchantIdx, userIdx: row.userIdx, amountUsd: row.amountUsd,
      ...(row.balanceUsd ? { balanceUsd: row.balanceUsd } : {}), signature: row.signature, revision: row.history.at(-1)?.revision ?? 0, reason: reason.trim(),
    };
    setBusy(true);
    try {
      onCredit(await client.request(path + '/credit-sol', decodeData<CreditMerchantSolData>, { method: 'POST', body }));
    } catch (e) { setBusy(false); setError(e); }
  }
  return <article className="pr-wide">
    <h2>{t('prCredit')}</h2>
    {!enabled ? <p>{t(row.solCreditState === 'disabled' ? 'prCreditDisabled' : 'prCreditBlocked')}</p> : <>
      <p>{t('prCreditHelp')}</p>
      <form onSubmit={e => e.preventDefault()}>
        <label className="pr-wide">{t('boReason')}
          <textarea rows={2} maxLength={512} required value={reason} disabled={busy} onChange={e => setReason(e.target.value)}/>
        </label>
        <Popconfirm title={t('prCreditConfirm', { order: row.orderNo, name: row.merchantName, merchant: row.merchantIdx, amount: row.amountUsd })}
          okText={t('boConfirm')} cancelText={t('boCancel')} onConfirm={submit} disabled={!ready}>
          <Button type="primary" disabled={!ready} loading={busy}>{t('prCredit')}</Button>
        </Popconfirm>
      </form>
      {error !== undefined && <><Failure error={error}/><p>{t('prRefresh')}</p></>}
    </>}
  </article>;
}

function Handoff({ row, path, refresh }: { row: Detail; path: string; refresh: () => void }) {
  const { t } = useTranslation();
  const last = row.history.at(-1);
  return <article className="pr-wide">
    <div className="md-bar">
      <h2>{t('prFollow')}</h2>
      {row.canAssign && <Tag color="gold">{t(!last ? 'prUnassigned' : last.nextCheckAt <= row.asOf ? 'prDue' : 'prScheduled')}</Tag>}
    </div>
    {row.canAssign && row.signature ? <>
      <EvidenceAssignment path={path} refresh={refresh} target={row.eventIdx ? { eventIdx: row.eventIdx } : { quoteIdx: row.quoteIdx }}
        asOf={row.asOf} signature={row.signature} revision={last?.revision ?? 0}
        ownerName={last?.owner} evidence={last?.missingEvidence}/>
    </> : !row.solCreditState && <p>{t('prReadOnly')}</p>}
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
  const [credited, setCredited] = useState<CreditMerchantSolData>();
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
      {valid && !credited && <Button disabled={!row && error === undefined} onClick={refresh}>{t('opRefresh')}</Button>}
    </header>
    {credited ? <p role="status">{t('prCreditResult', { order: credited.orderIdx, merchant: credited.merchantIdx, amount: credited.amountUsd,
      voucher: credited.voucherIdx, time: utcTime(credited.creditedAt) })}</p> :
      !valid ? <p role="alert">{t('workInvalid')}</p> :
      error instanceof ApiError && error.code === 'NOT_FOUND' ? <p role="status">{t('prInactive')}</p> :
      error !== undefined ? <Failure error={error}/> : !row ? <p role="status">{t('common:loading')}</p> :
      <div className="pr-grid">
        <Evidence row={row}/>
        {row.solCreditState && !row.eventIdx && <MerchantCredit row={row} path={path} onCredit={setCredited}/>}
        {(!row.solCreditState || row.history.length > 0) && <Handoff row={row} path={path} refresh={refresh}/>}
      </div>}
  </section>;
}
