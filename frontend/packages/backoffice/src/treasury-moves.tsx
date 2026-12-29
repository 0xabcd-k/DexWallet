import { useState } from 'react';
import { Button, Input } from 'antd';
import { decodeData } from '@dexwallet/api-client';
import type { AdminTreasuryData, AdminTreasuryMovesData, ApplyTreasuryMoveRequest, ReviewTreasuryMoveRequest, TreasuryMove, TreasuryWallet } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { randomToken } from '@dexwallet/session';
import { Failure, useAuth } from './auth';
import { utcTime } from './order-list';
import { AuditLink } from './audit-filters';

export const movePath = '/reconciliation/treasury/moves';

function payout(w: TreasuryWallet) {
  return w.roles.includes('withdrawal') || w.roles.includes('settlement');
}

type MovePanelProps = { report: AdminTreasuryData; data: AdminTreasuryMovesData; reload: () => void };

function MoveForm({ report, reload }: Pick<MovePanelProps, 'report' | 'reload'>) {
  const { t } = useTranslation();
  const { client } = useAuth();
  const [draft, setDraft] = useState<ApplyTreasuryMoveRequest>(() => ({
    requestKey: randomToken(), purpose: 'sweep', assetId: '', sender: '', recipient: '', quantity: '', reason: '',
  }));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const targets = report.wallets.filter(payout);
  const sources = draft.purpose === 'sweep' ? report.wallets.filter(w => !payout(w) &&
    (w.roles.includes('collection') || w.roles.includes('registered'))) : targets;
  const available = sources.find(w => w.address === draft.sender)?.balances.filter(b => b.quantity !== '') ?? [];
  const change = (patch: Partial<ApplyTreasuryMoveRequest>) => {
    setDraft({ ...draft, ...patch, requestKey: randomToken() });
    setError(undefined);
  };
  async function apply() {
    setError(undefined);
    setBusy(true);
    try {
      await client.request(movePath, decodeData<TreasuryMove>, { method: 'POST', body: draft });
      reload();
    } catch (e) { setError(e); } finally { setBusy(false); }
  }
  const canApply = draft.sender && draft.recipient && draft.assetId && draft.quantity && draft.reason.trim();
  return <fieldset disabled={busy}>
    <legend>{t('tmNew')}</legend>
    <div className="md-tabs">
      {(['sweep', 'rebalance'] as const).map(purpose => <button key={purpose} aria-pressed={draft.purpose === purpose}
        onClick={() => change({ purpose, sender: '', recipient: '', assetId: '', quantity: '' })}>{t('tm_' + purpose)}</button>)}
    </div>
    {!report.endpointConfigured || !targets.length || !sources.length || (draft.purpose === 'rebalance' && targets.length < 2) ?
      <p>{t('tmNoRoute')}</p> : <>
      <div className="tm-fields">
        <label>{t('tmFrom')}<select value={draft.sender} onChange={e => change({ sender: e.target.value, recipient: '', assetId: '', quantity: '' })}>
          <option value="">—</option>{sources.map(w => <option key={w.address}>{w.address}</option>)}
        </select></label>
        <label>{t('tmTo')}<select value={draft.recipient} disabled={!draft.sender} onChange={e => change({ recipient: e.target.value })}>
          <option value="">—</option>{targets.filter(w => w.address !== draft.sender).map(w => <option key={w.address}>{w.address}</option>)}
        </select></label>
        <label>{t('tmAsset')}<select disabled={!available.length} value={draft.assetId} onChange={e => change({ assetId: e.target.value, quantity: '' })}>
          <option value="">—</option>{available.map(b => <option value={b.assetId} key={b.assetId}>{b.assetId} · {b.quantity}</option>)}
        </select></label>
        <label>{t('tmQuantity')}<Input inputMode="decimal" maxLength={39} value={draft.quantity} onChange={e => change({ quantity: e.target.value })}/></label>
      </div>
      <label>{t('tmReason')}<Input.TextArea maxLength={512} rows={2} value={draft.reason} onChange={e => change({ reason: e.target.value })}/></label>
      <Button type="primary" loading={busy} disabled={!canApply} onClick={() => void apply()}>{t('tmApply')}</Button>
      {error !== undefined && <Failure error={error}/>}
    </>}
  </fieldset>;
}

function MoveCard({ row, reload }: { row: TreasuryMove; reload: () => void }) {
  const { t } = useTranslation();
  const { client } = useAuth();
  const [reason, setReason] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  async function decide(decision: ReviewTreasuryMoveRequest['decision']) {
    if (row.state !== 'pending' && row.state !== 'approved') return;
    const body: ReviewTreasuryMoveRequest = { expectedState: row.state, reason, decision };
    setBusy(true);
    setError(undefined);
    try {
      await client.request(movePath + '/' + row.idx + '/review', decodeData<TreasuryMove>, { method: 'POST', body });
      reload();
    } catch (e) { setError(e); } finally { setBusy(false); }
  }
  const ton = row.network === 'ton-testnet';
  const base = row.network === 'base-sepolia';
  const nile = row.network === 'tron-nile';
  const sol = row.network === 'solana-devnet';
  return <article>
    <div className="md-bar">
      <strong>{t('tm_' + row.purpose)} · {row.quantity} {row.assetId}</strong>
      <b>{t('tmState_' + row.state)}</b>
    </div>
    <small>{row.idx} · {utcTime(row.createdAt)} · {t('tmBy')} {row.applicantIdx}</small> <AuditLink fields={{ targetRealm: 'treasury_move', targetIdx: row.idx }}/>
    <p><code>{row.sender}</code> → <code>{row.recipient}</code></p>
    {ton && <>
      <div>{t('tmTonBudget')} <b>{row.feeCapTon} TON</b></div>
      <div>{t('tmTonEstimate')} <b>{row.estimatedFeeTon} TON</b></div>
      {row.estimatedGainTon && <div>{t('tmTonEstimateGain')} <b>{row.estimatedGainTon} TON</b></div>}
      {row.estimatedFundingTon && <div>{t('tmTonEstimateFunding')} <b>{row.estimatedFundingTon} TON</b></div>}
    </>}
    {nile && <>
      <div>{t('tmNileBudget')} <b>{row.feeCapTrx} TRX</b></div>
      {row.energyLimitTrx && <div>{t('tmNileEnergy')} <b>{row.energyLimitTrx} TRX</b></div>}
      <div>{t('tmNileEstimate')} <b>{row.estimatedFeeTrx} TRX</b></div>
      {row.firstReceiptFeeTrx && <div>{t('tmNileExtra')} <b>{row.firstReceiptFeeTrx} TRX</b></div>}
    </>}
    {base && <div>{t('tmBaseBudget')} <b>{row.feeEth} ETH</b></div>}
    {sol && <div>{t('tmGas')} <b>{row.feeSol} SOL</b></div>}
    {sol && row.fundingSol !== '0' && <div>{t('tmFunding')} <b>{row.fundingSol} SOL</b></div>}
    {row.signature && <p>{t(ton ? 'tmTonBody' : nile ? 'tmNileTx' : base ? 'tmHash' : 'tmSignature')} · <code>{row.signature}</code></p>}
    {row.finishedAt > 0 && <>
      {ton && <>
        <div>{t('tmTonActual')} <b>{row.actualFeeTon} TON</b></div>
        {row.actualGainTon && <div>{t('tmTonGain')} <b>{row.actualGainTon} TON</b></div>}
        {row.fundedTon && <div>{t('tmTonFunded')} <b>{row.fundedTon} TON</b></div>}
        <div>{t('tmTonStorage')} <b>{row.storageTon} TON</b></div>
      </>}
      {!ton && <div>{t('tmActual')} <b>{nile ? row.actualFeeTrx + ' TRX' : base ? row.actualFeeEth + ' ETH' : row.actualFeeSol + ' SOL'}</b></div>}
      {sol && (row.fundingSol !== '0' || row.fundedSol !== '0') && <div>{t('tmFunded')} <b>{row.fundedSol} SOL</b></div>}
      <small>{t('tmFinal')} · {utcTime(row.finishedAt)}</small>
    </>}
    <p>{row.reason}</p>
    {row.reviewerIdx && <p>{t('tmReviewed')} {row.reviewerIdx} · {utcTime(row.reviewedAt)} · {row.reviewReason}</p>}
    {row.cancelReason && <p>{t('tmCancelled')} · {utcTime(row.updatedAt)} · {row.cancelReason}</p>}
    {(row.canCancel || row.canReview) && <>
      <label>{t(row.canReview ? 'tmReviewReason' : 'tmCancelReason')}
        <Input.TextArea disabled={busy} rows={2} maxLength={512} value={reason} onChange={e => setReason(e.target.value)}/>
      </label>
      {row.canReview && <small>{t(ton ? 'tmTonRecheck' : nile ? 'tmNileRecheck' : base ? 'tmBaseRecheck' : 'tmRecheck')}</small>}
      <div className="md-actions">
        {row.canReview && <>
          <Button type="primary" disabled={!reason.trim() || busy} onClick={() => void decide('approve')}>{t('tmApprove')}</Button>
          <Button disabled={!reason.trim() || busy} onClick={() => void decide('reject')}>{t('tmReject')}</Button>
        </>}
        {row.canCancel && <Button disabled={!reason.trim() || busy} onClick={() => void decide('cancel')}>{t('tmCancel')}</Button>}
      </div>
      {error !== undefined && <Failure error={error}/>}
    </>}
  </article>;
}

export function TreasuryMovePanel({ data, report, reload }: MovePanelProps) {
  const { t } = useTranslation();
  return <>
    {data.enabled ? <MoveForm report={report} reload={reload}/> : <p>{t('tmDisabled')}</p>}
    {data.items.length === 0 && <p>{t('tmEmpty')}</p>}
    {data.items.map(row => <MoveCard key={row.idx} row={row} reload={reload}/>)}
  </>;
}
