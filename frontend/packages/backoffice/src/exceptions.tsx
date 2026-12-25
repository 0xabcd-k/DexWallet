import { useEffect, useState } from 'react';
import { Link, useSearchParams } from 'react-router';
import { Button, Checkbox, Drawer, Popconfirm, Table, Tag } from 'antd';
import { decodeData } from '@dexwallet/api-client';
import type { AdminExceptionItem as Item, AdminExceptionsData, CreditSolDepositData, CreditSolDepositRequest, MatchReceiptData, MatchReceiptRequest, PrepareBaseSupplementRequest, PrepareSolSupplementRequest, PrepareTonSupplementRequest, ReviewSolShortfallRequest, ReviewBaseShortfallRequest, ReviewTonShortfallRequest, ReviewSurplusRequest } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { Failure, useAuth } from './auth';
import { EvidenceAssignment } from './evidence-assignment';
import { utcTime } from './order-list';
import { Paging } from './paging';
import { Facts } from './review-facts';

const labels: Record<Item['kind'], string> = {
  receipt: 'exReceipt', sol_credit: 'exCredit', withdrawal: 'workKind_withdrawal', settlement: 'workKind_settlement',
  out_sol: 'workKind_sol_refund', out_base: 'workKind_base_refund', out_ton: 'workKind_ton_refund',
};

function MatchReceipt({ row, onMatched }: { row: Item; onMatched: (result: MatchReceiptData) => void }) {
  const { t } = useTranslation();
  const { client } = useAuth();
  const [reason, setReason] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const split = row.canAllocate;
  const supplement = row.canPrepareSupplement;
  const [partner, setPartner] = useState('');
  const secondEventIdx = partner.trim();
  const ready = reason.trim() !== '' && !busy && error === undefined &&
    (!supplement || (/^0\d{16,19}$/.test(secondEventIdx) && secondEventIdx !== row.idx));
  async function match() {
    if (!ready || !(supplement || split || row.canMatch) || !row.requestIdx) return;
    setBusy(true);
    const terms: MatchReceiptRequest = {
      signature: row.signature, requestIdx: row.requestIdx, revision: row.revision, reason: reason.trim(),
    };
    const body: PrepareBaseSupplementRequest | PrepareSolSupplementRequest | PrepareTonSupplementRequest | MatchReceiptRequest = supplement ? { ...terms, secondEventIdx } : terms;
    const prepare = row.network === 'ton-testnet' ? '/prepare-ton-supplement' : row.network === 'base-sepolia' ? '/prepare-base-supplement' : '/prepare-sol-supplement';
    const action = supplement ? prepare : split ? '/allocate' : '/match';
    try {
      onMatched(await client.request('/exceptions/' + row.idx + action, decodeData<MatchReceiptData>, { method: 'POST', body }));
    } catch (e) { setError(e); setBusy(false); }
  }
  return <>
    <p>{t(supplement ? 'exPairHelp' : split ? 'exAllocateHelp' : 'exMatchHelp')}</p>
    <form onSubmit={e => e.preventDefault()}>
      {supplement && <label className="pr-wide">{t('exSecondEvent')}
        <input required maxLength={20} value={partner} disabled={busy} onChange={e => setPartner(e.target.value)}/>
      </label>}
      <label className="pr-wide">{t('boReason')}
        <textarea rows={2} maxLength={512} required value={reason} disabled={busy} onChange={e => setReason(e.target.value)}/>
      </label>
      <Popconfirm title={t(supplement ? 'exPairConfirm' : split ? 'exAllocateConfirm' : 'exMatchConfirm', {
        event: row.idx, second: secondEventIdx, request: row.requestIdx, principal: row.expectedQuantity, excess: row.excessQuantity, asset: row.assetId,
      })}
        okText={t('boConfirm')} cancelText={t('boCancel')} onConfirm={match} disabled={!ready}>
        <Button type="primary" loading={busy} disabled={!ready}>{t(supplement ? 'exPair' : split ? 'exAllocate' : 'exMatch')}</Button>
      </Popconfirm>
    </form>
    {error !== undefined && <><Failure error={error}/><p>{t('prRefresh')}</p></>}
  </>;
}

function SurplusReturn({ row: r, refresh }: { row: Item; refresh: () => void }) {
  const { t } = useTranslation();
  const { client } = useAuth();
  const [fault, setFault] = useState<ReviewSurplusRequest['responsibility']>();
  const [reason, setReason] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const prefix = 'solana-devnet:usdt:';
  const mint = r.assetId?.startsWith(prefix) ? r.assetId.slice(prefix.length) : undefined;
  const baseUsdc = r.assetId === 'base-sepolia:usdc';
  const base = r.assetId === 'base-sepolia:eth' || baseUsdc;
  const jetton = r.assetId?.startsWith('ton-testnet:usdt:');
  const ton = jetton || r.assetId === 'ton-testnet:ton';
  const gas = ton ? 'TON' : base ? 'ETH' : 'SOL';
  const symbol = jetton ? t('srTestUsdt') : ton ? 'TON' : baseUsdc || r.assetId === 'solana-devnet:usdc' ? 'USDC' : base ? 'ETH' : mint ? t('srTestUsdt') : 'SOL';
  const failed = r.returnState === 'fee_review';
  const ready = r.canReviewReturn && !!fault && !!reason.trim() && !busy && error === undefined;
  async function review() {
    if (!ready || !fault || !r.requestIdx || (failed && !r.returnSignature)) return;
    const body: ReviewSurplusRequest = {
      requestIdx: r.requestIdx, signature: r.signature, revision: r.revision,
      ...(r.returnKind ? { returnKind: r.returnKind } : {}),
      ...(failed && r.returnSignature ? { returnSignature: r.returnSignature } : {}),
      responsibility: fault, reason: reason.trim(),
    };
    setBusy(true);
    try {
      await client.request('/exceptions/' + r.idx + '/review-return', decodeData<MatchReceiptData>, { method: 'POST', body });
      refresh();
    } catch (e) { setError(e); setBusy(false); }
  }
  return <article className="pr-wide">
    <h2>{t(r.returnKind ? 'exReturn_' + r.returnKind : 'exSolTitle', { symbol, network: ton ? 'TON Testnet' : base ? 'Base Sepolia' : 'Devnet' })}</h2>
    <Facts rows={[
      [t('exStatus'), t('exSolState_' + (r.returnState ?? 'unreviewed'))],
      [t('exSolWallet'), r.sender], [t('exSolMint'), mint], [t('exJettonMaster'), jetton ? r.assetId?.slice('ton-testnet:usdt:'.length) : undefined], [t('exSolPending', { symbol }), r.liabilityQuantity],
      [t('exSolFault'), r.returnResponsibility && t('exSolFault_' + r.returnResponsibility)],
      [t(ton ? 'exTonBody' : base ? 'exBaseHash' : 'exSolSignature'), r.returnSignature], [t('exSolFee', { gas }), r.returnFee], [t(jetton ? 'exJettonFunding' : 'exSolFunding'), r.returnFunding], [t('exSolCharged', { symbol }), r.returnCharged],
    ]}/>
    {r.canReviewReturn && <>
      {!failed && r.returnKind === 'underpaid' && <p>{t('exUnderRefundHelp')}</p>}
      <p>{t(failed ? 'exSolReviewFee' : r.returnKind ? 'exWholeHelp' : 'exSolHelp')}</p>
      <fieldset disabled={busy}>
        <legend>{t(failed ? 'exSolFailureFault' : r.returnKind ? 'exWholeFault' : 'exSolFault')}</legend>
        {(['payer', 'platform'] as const).map(value => <label key={value}>
          <input type="radio" name="surplusFault" checked={fault === value}
            disabled={value === 'payer' && r.returnResponsibility === 'platform'} onChange={() => setFault(value)}/>
          {t('exSolFault_' + value)}
        </label>)}
      </fieldset>
      <label className="pr-wide">{t('exSolEvidence')}
        <textarea rows={3} maxLength={512} required value={reason} disabled={busy} onChange={e => setReason(e.target.value)}/>
      </label>
      <Popconfirm title={t(failed ? 'exSolFailureConfirm' : 'exSolConfirm', { event: r.idx, symbol, gas, amount: r.liabilityQuantity,
        wallet: r.sender, fault: fault ? t('exSolFault_' + fault) : '', signature: r.returnSignature, fee: r.returnFee })}
        okText={t('boConfirm')} cancelText={t('boCancel')} onConfirm={review} disabled={!ready}>
        <Button type="primary" loading={busy} disabled={!ready}>{t('exSolSubmit')}</Button>
      </Popconfirm>
      {error !== undefined && <><Failure error={error}/><p>{t('prRefresh')}</p></>}
    </>}
  </article>;
}

function ShortfallReview({ row, refresh }: { row: Item; refresh: () => void }) {
  const { t } = useTranslation();
  const { client } = useAuth();
  const [fault, setFault] = useState<'payer' | 'platform'>();
  const [reason, setReason] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const base = row.network === 'base-sepolia';
  const ton = row.network === 'ton-testnet';
  const symbol = ton ? row.assetId === 'ton-testnet:ton' ? 'TON' : t('srTestUsdt') : row.assetId === 'base-sepolia:eth' ? 'ETH' : row.assetId === 'base-sepolia:usdc' || row.assetId === 'solana-devnet:usdc' ? 'USDC' : row.receiptMint ? t('srTestUsdt') : 'SOL';
  const failed = row.shortfallState === 'fee_review';
  const ready = !!fault && !!reason.trim() && !busy && !error && (!failed || !!row.shortfallSignature);
  async function review() {
    if (!ready || !row.requestIdx || !fault) return;
    setBusy(true);
    const body: ReviewSolShortfallRequest | ReviewBaseShortfallRequest | ReviewTonShortfallRequest = {
      requestIdx: row.requestIdx, signature: row.signature, revision: row.revision, reason: reason.trim(), responsibility: fault,
      ...(row.shortfallIdx ? { previousIdx: row.shortfallIdx } : {}),
      ...(failed && row.shortfallSignature ? { txSignature: row.shortfallSignature } : {}),
    };
    try {
      await client.request('/exceptions/' + row.idx + (ton ? '/review-ton-shortfall' : base ? '/review-base-shortfall' : '/review-sol-shortfall'), decodeData<MatchReceiptData>, { method: 'POST', body });
      refresh();
    } catch (e) { setError(e); setBusy(false); }
  }
  return <article className="pr-wide">
    <h2>{t('exShortfall', { symbol })}</h2>
    <Facts rows={[
      [t('exStatus'), t('exShortfall_' + (row.shortfallState ?? 'new'))],
      [t('exShortfallAmount', { symbol }), row.shortQuantity], [t('exShortfallTx'), row.shortfallSignature],
    ]}/>
    {row.canReviewShortfall && <>
      <p>{t(failed ? 'exShortfallFailure' : 'exShortfallHelp')}</p>
      <fieldset disabled={busy}>
        <legend>{t('exShortfallFault')}</legend>
        {(['payer', 'platform'] as const).map(f => <label key={f}>
          <input type="radio" name="shortfallFault" checked={fault === f} onChange={() => setFault(f)}/>
          {t('exSolFault_' + f)}
        </label>)}
      </fieldset>
      <label className="pr-wide">{t('exShortfallReason')}
        <textarea rows={3} maxLength={512} value={reason} disabled={busy} onChange={e => setReason(e.target.value)}/>
      </label>
      <Popconfirm title={t(failed ? 'exShortfallFeeConfirm' : 'exShortfallConfirm', {
        amount: row.shortQuantity, symbol, fault: fault && t('exSolFault_' + fault), signature: row.shortfallSignature,
      })} okText={t('boConfirm')} cancelText={t('boCancel')} onConfirm={review} disabled={!ready}>
        <Button loading={busy} disabled={!ready}>{t(failed ? 'exSolSubmit' : 'exShortfallOffer')}</Button>
      </Popconfirm>
      {error !== undefined && <><Failure error={error}/><p>{t('prRefresh')}</p></>}
    </>}
  </article>;
}

function DepositCredit({ row: r, onCredited }: { row: Item; onCredited: (data: CreditSolDepositData) => void }) {
  const { t } = useTranslation();
  const { client } = useAuth();
  const [reason, setReason] = useState('');
  const [error, setError] = useState<unknown>();
  const [busy, setBusy] = useState(false);
  const ready = r.canCredit && !!r.depositOrderIdx && !!r.userIdx && !!r.amountUsd && !!reason.trim() && !busy && error === undefined;
  async function credit() {
    if (!ready || !r.depositOrderIdx || !r.userIdx || !r.amountUsd) return;
    const body: CreditSolDepositRequest = {
      orderIdx: r.depositOrderIdx, signature: r.signature, revision: r.revision,
      userIdx: r.userIdx, amountUsd: r.amountUsd, reason: reason.trim(),
    };
    setBusy(true);
    try {
      onCredited(await client.request('/exceptions/' + r.idx + '/credit-sol-deposit', decodeData<CreditSolDepositData>, { method: 'POST', body }));
    } catch (e) { setError(e); setBusy(false); }
  }
  return <article className="pr-wide">
    <h2>{t('exCreditTerms')}</h2>
    <Facts rows={[
      [t('exCreditOrder'), r.depositOrderIdx], [t('exCreditPayer'), r.payerIdx], [t('exCreditRecipient'), r.userIdx],
      [t('exCreditRate'), r.usdPerCoin], [t('exCreditSolRate'), r.gasUsdPerCoin],
      [t('exCreditFee'), r.feeSol], [t('exCreditFeeUsd'), r.gasUsd], [t('exCreditNet'), r.amountUsd],
    ]}/>
    {r.canCredit ? <>
      <p>{t('exCreditHelp')}</p>
      <label className="pr-wide">{t('exCreditReason')}
        <textarea rows={3} maxLength={512} required value={reason} disabled={busy} onChange={e => setReason(e.target.value)}/>
      </label>
      <Popconfirm title={t('exCreditConfirm', { order: r.depositOrderIdx, user: r.userIdx, amount: r.amountUsd })}
        okText={t('boConfirm')} cancelText={t('boCancel')} onConfirm={credit} disabled={!ready}>
        <Button type="primary" disabled={!ready} loading={busy}>{t('exCreditSubmit')}</Button>
      </Popconfirm>
      {error !== undefined && <><Failure error={error}/><p>{t('prRefresh')}</p></>}
    </> : <p>{t('exCreditBlocked')}</p>}
  </article>;
}

function CaseDetails({ row: r, asOf, refresh, onMatched, onCredited }: {
  row: Item; asOf: number; refresh: () => void; onMatched: (result: MatchReceiptData) => void;
  onCredited: (data: CreditSolDepositData) => void;
}) {
  const { t } = useTranslation();
  const receipt = r.kind === 'receipt';
  return <div className="payment-review">
    <div className="pr-grid">
      <article className="pr-wide">
        <h2>{t(labels[r.kind])}</h2>
        <Facts rows={[
          [t('exStatus'), r.issues.map(issue => t('exIssue_' + issue)).join(' · ')],
          [t('workRecord'), r.idx], [t('orNo'), r.orderNo], [t('moMerchantId'), r.merchantIdx], [t('boRewardUser'), r.userIdx],
          [t('workReference'), r.signature], [t('prNetwork'), r.network], [t('prSlot'), r.slot?.toString()],
          [t('prLocation'), r.eventKind && r.eventKind + ' · ' + r.position],
          [t('prObserved'), utcTime(r.createdAt)], [t('exIncluded'), r.includedAt ? utcTime(r.includedAt) : undefined],
          [t('prSender'), r.sender], [t(receipt || r.kind === 'sol_credit' ? 'prReceiver' : 'exTo'), r.recipient],
          [t('exPending'), r.liabilityQuantity], [t('exAllocated'), r.allocatedQuantity],
          [t('exReceiptMint'), r.receiptMint],
          [t('exShort'), r.shortQuantity], [t('exPartner'), r.supplementPartnerIdx],
          [t('exExcess'), r.canAllocate ? r.excessQuantity : undefined],
          [t('workAsset'), r.assetId], [t(receipt || r.kind === 'sol_credit' ? 'exReceived' : 'workAmount'), r.quantity ?? (r.amountUsd && r.amountUsd + ' USD')],
        ]}/>
      </article>
      {r.kind === 'sol_credit' && <DepositCredit key={r.idx + r.revision} row={r} onCredited={onCredited}/>}
      {r.expectedAssetId && <article className="pr-wide">
        <h2>{t('exTerms')}</h2>
        <Facts rows={[
          [t('exRequest'), r.requestIdx],
          [t('workAsset'), r.expectedAssetId], [t('exExpected'), r.expectedQuantity ?? (r.expectedAtoms && r.expectedAtoms + ' ' + t('exAtoms'))],
          [t('exFrom'), r.expectedSender], [t('exStart'), r.opensAt ? utcTime(r.opensAt) : undefined],
          [t('prExpires'), r.expiresAt ? utcTime(r.expiresAt) : undefined], [t('exMatched'), r.matchedEventIdx],
        ]}/>
        {receipt && (r.canMatch || r.canAllocate || r.canPrepareSupplement) && r.requestIdx && <MatchReceipt row={r} onMatched={onMatched}/>}
      </article>}
      {receipt && (r.canReviewShortfall || r.shortfallState) && <ShortfallReview key={r.idx + r.revision} row={r} refresh={refresh}/>}
      {receipt && (r.canReviewReturn || r.returnState) && <SurplusReturn row={r} refresh={refresh}/>}
      <article className="pr-wide">
        <h2>{t('prFollow')}</h2>
        {r.revision > 0 && <Facts rows={[
          [t('opRevision'), String(r.revision)], [t('prOperator'), r.operator], [t('prOwner'), r.owner],
          [t('prMissing'), r.missingEvidence], [t('prNext'), r.nextCheckAt ? utcTime(r.nextCheckAt) : undefined],
        ]}/>}
        <EvidenceAssignment path={'/exceptions/' + r.idx} target={{ kind: r.kind }} refresh={refresh}
          asOf={asOf} signature={r.signature} revision={r.revision} ownerName={r.owner} evidence={r.missingEvidence}/>
      </article>
    </div>
  </div>;
}

export function Exceptions() {
  const { t } = useTranslation();
  const { client, session } = useAuth();
  const [params, setParams] = useSearchParams();
  const group = params.get('scope');
  const scope = group === 'payout' || group === 'credit' ? group : 'receipt';
  const [credited, setCredited] = useState<CreditSolDepositData>();
  const eventIdx = scope === 'receipt' ? params.get('eventIdx') : null;
  const due = params.get('dueOnly') === 'true';
  const n = Number(params.get('page'));
  const page = Number.isInteger(n) && n > 0 && n <= 1000000 ? n : 1;
  const [version, reload] = useState(0);
  const [data, setData] = useState<AdminExceptionsData>();
  const [row, setRow] = useState<Item>();
  const [matched, setMatched] = useState<MatchReceiptData & { split: boolean; supplement: boolean }>();
  const [error, setError] = useState<unknown>();
  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    setData(undefined); setError(undefined); setRow(undefined);
    const query = new URLSearchParams({ scope, dueOnly: String(due), page: String(page) });
    if (eventIdx) query.set('eventIdx', eventIdx);
    void client.request('/exceptions?' + query, decodeData<AdminExceptionsData>, { signal }).then(
      d => { if (!signal.aborted) setData(d); },
      e => { if (!signal.aborted) setError(e); },
    );
    return () => controller.abort();
  }, [client, session.generation, scope, due, page, eventIdx, version]);

  const change = (group: string, dueOnly: boolean, p = 1) => setParams({ scope: group, page: String(p), dueOnly: String(dueOnly) });
  const refresh = () => { setCredited(undefined); setMatched(undefined); reload(v => v + 1); };
  function onMatched(result: MatchReceiptData) {
    setMatched({ ...result, split: row?.canAllocate === true, supplement: row?.canPrepareSupplement === true });
    setRow(undefined);
    reload(v => v + 1);
  }
  return <section className="merchant-dashboard workbench">
    <header className="md-bar">
      <h1>{t('exTitle')}</h1>
      <div className="md-actions">
        <Link to="/reconciliation?book=receipts">{t('rrTitle')}</Link>
        <Link to="/overview?scope=payment">{t('exPayments')}</Link>
        <Button disabled={!data && error === undefined} onClick={refresh}>{t('opRefresh')}</Button>
      </div>
    </header>
    {scope === 'credit' && credited && <div role="status" className="md-paused">
      {t('exCreditResult', { order: credited.orderIdx, user: credited.userIdx, amount: credited.amountUsd, voucher: credited.voucherIdx, at: utcTime(credited.creditedAt) })}
    </div>}
    {scope === 'receipt' && matched && <div role="status" className="md-paused">
      {t(matched.supplement ? 'exPairResult' : matched.split ? 'exAllocatedResult' : 'exMatchedResult', { event: matched.eventIdx, request: matched.requestIdx })}
    </div>}
    {scope === 'receipt' && data && <section className="md-orders">
      <div className="md-bar">
        <h2>{t('exLiabilities')}</h2>
        <div className="md-meta">{t('mdUpdated', { time: utcTime(data.asOf) })}</div>
      </div>
      <p>{t('exLiabilityHelp')}</p>
      {data.liabilities.length === 0 ? <p>{t('exNone')}</p> : <dl className="ex-totals">
        {data.liabilities.map(b => <div key={b.network + '/' + b.assetId}>
          <dt>{b.assetId}</dt><dd><strong>{b.quantity}</strong> <small>{t('exEvents', { total: b.eventCount })}</small></dd>
        </div>)}
      </dl>}
    </section>}
    <section className="md-orders">
      <div className="md-bar">
        <div className="md-tabs">
          <button aria-pressed={scope === 'receipt'} onClick={() => change('receipt', due)}>{t('exReceipt')}</button>
          <button aria-pressed={scope === 'credit'} onClick={() => change('credit', due)}>{t('exCredit')}</button>
          <button aria-pressed={scope === 'payout'} onClick={() => change('payout', due)}>{t('exPayout')}</button>
        </div>
        <Checkbox checked={due} onChange={e => change(scope, e.target.checked)}>{t('exDue')}</Checkbox>
      </div>
      {eventIdx && <p>{t('rrEvent')} <code>{eventIdx}</code> · <Link to="/exceptions?scope=receipt">{t('rrClearEvent')}</Link></p>}
      <p>{t(scope === 'receipt' ? 'exReceiptHelp' : scope === 'credit' ? 'exCreditListHelp' : 'exPayoutHelp')}</p>
      {error !== undefined ? <Failure error={error}/> : !data ? <p role="status">{t('common:loading')}</p> : <>
        <Table<Item> dataSource={data.items} rowKey={r => r.kind + ':' + r.idx + ':' + r.signature} pagination={false}
          scroll={{ x: 850 }} locale={{ emptyText: t(page > 1 ? 'workPastEnd' : 'exEmpty') }} columns={[
            { title: t('workTarget'), width: 220, render: (_, r) => <>
              <strong>{t(labels[r.kind])}</strong><div>{r.depositOrderIdx ?? r.orderNo ?? r.idx}</div>
              <div className="bo-order-sub">{utcTime(r.createdAt)}</div>
            </> },
            { title: t('workAmount'), width: 200, render: (_, r) => <>
              <strong>{r.liabilityQuantity ?? r.quantity ?? (r.amountUsd && r.amountUsd + ' USD')}</strong>
              <div className="bo-order-sub">{r.assetId}</div>
              {r.kind === 'sol_credit' && r.amountUsd && <small>{t('exCreditNet')} · {r.amountUsd}</small>}
              {r.allocatedQuantity && <small>{t('exPending')}</small>}
            </> },
            { title: t('exStatus'), render: (_, r) => <>
              {r.issues.map(issue => <Tag key={issue} color="gold">{t('exIssue_' + issue)}</Tag>)}
              {r.returnState && <Tag color="blue">{t('exSolState_' + r.returnState)}</Tag>}
            </> },
            { title: t('prFollow'), width: 200, render: (_, r) => r.nextCheckAt ? <>
              <div>{r.owner}</div>
              <Tag color={r.nextCheckAt <= data.asOf ? 'orange' : 'blue'}>{t(r.nextCheckAt <= data.asOf ? 'prDue' : 'prScheduled')}</Tag>
              <div className="bo-order-sub">{utcTime(r.nextCheckAt)}</div>
            </> : t('prUnassigned') },
            { title: t('workView'), width: 110, render: (_, r) =>
              <Button type="link" onClick={() => { setMatched(undefined); setCredited(undefined); setRow(r); }}>{t('prOpen')}</Button> },
          ]}/>
        <Paging busy={false} count={data.items.length} page={page} hasMore={data.hasMore} onPage={p => change(scope, due, p)}/>
        <Drawer open={!!row} onClose={() => setRow(undefined)} title={t('prOpen')} size="large">
          {row && <CaseDetails row={row} asOf={data.asOf} refresh={refresh} onMatched={onMatched}
            onCredited={result => { setCredited(result); setRow(undefined); reload(v => v + 1); }}/>}
        </Drawer>
      </>}
    </section>
  </section>;
}
