import { useEffect, useRef, useState } from 'react';
import { Link } from 'react-router';
import { Button } from 'antd-mobile';
import { useTranslation } from '@dexwallet/i18n';
import type { BeneficiaryPaymentsData, DepositQuoteData, SolDepositOrderData } from '@dexwallet/api-contract/platform';
import { Failure } from '../../auth/context';
import { nativeCatalog } from '../../app/native/local-wallet/bridge';
import { authorizeSolDeposit, getSolOrder, lastSolQuoteKey } from '../../app/native/chain-transfer/sol-deposit';

export function SolReceipt({ order }: { order: SolDepositOrderData }) {
  const { t } = useTranslation();
  const statuses = { waiting: 'solDepositAccepted', signed: 'solDepositSigned', submitted: 'solDepositSubmitted',
    review: 'solDepositReview', finalized: 'solDepositFinalized', failed: 'solDepositFailed' } as const;
  const label = order.creditedUsd !== undefined ? (order.beneficiaryIdx ? 'beneficiaryCredited' : 'solDepositCredited') : order.state === 'accepted' ? statuses[order.executionState] :
    Date.now() >= order.quoteExpiresAt ? 'solDepositLate' : 'solDepositPending';
  return <><p role="status">{t(label, { idx: order.orderIdx, amount: order.creditedUsd, beneficiary: order.beneficiaryIdx })}</p>
    {order.solFailureFeeCapUsd !== undefined && <p>{t('solReserveReceipt', {cap:order.solFailureFeeCapUsd,charged:order.solFailureFeeChargedUsd ?? '—'})} · {t('solGas_' + (order.solFailureFeeOutcome || 'pending'))}</p>}
    {order.beneficiaryIdx && !order.creditedUsd && <p>{t('recipientIdx')} · {order.beneficiaryIdx}</p>}
    {order.creditedUsd !== undefined && !order.beneficiaryIdx && <Link to="/records?kind=usd_balance">{t('viewAccountEntries')}</Link>}
    {order.txSignature && <dl><dt>{t('solDepositTransaction')}</dt><dd className="chain-address">{order.txSignature}</dd>
      {order.actualFeeLamports !== undefined && <><dt>{t('solDepositActualFee')}</dt><dd>{order.actualFeeLamports} lamports</dd></>}
      {order.actualFundingLamports !== undefined && <><dt>{t('solDepositFunding')}</dt><dd>{order.actualFundingLamports} lamports</dd></>}</dl>}</>;
}

export function SolDepositLookup({ idx, initial, quote, submissionError }: {
  idx: string; initial?: SolDepositOrderData; quote?: DepositQuoteData; submissionError?: unknown;
}) {
  const { t } = useTranslation();
  const [order, setOrder] = useState(initial), [error, setError] = useState<unknown>(), [busy, setBusy] = useState(false);
  const active = useRef<AbortController>();
  useEffect(() => () => active.current?.abort(), []);
  async function lookup() {
    const request = new AbortController();
    active.current = request; setBusy(true); setError(undefined);
    try {
      const o = await getSolOrder(idx, request.signal);
      if (quote && (o.beneficiaryIdx !== quote.beneficiaryIdx || o.assetId !== quote.assetId || o.orderIdx !== quote.solOrderIdx ||
        o.messageSha256 !== quote.messageSha256)) throw new TypeError('Solana order differs from quote');
      if (!request.signal.aborted) setOrder(o);
    } catch (e) { if (!request.signal.aborted) setError(e); }
    finally { if (!request.signal.aborted) setBusy(false); }
  }
  return <>
    {submissionError !== undefined && !order && <><Failure error={submissionError}/><p role="status">{t('topUpUncertain')}</p></>}
    <Button disabled={busy} onClick={() => void lookup()}>{t('solDepositLookup')}</Button>
    {error !== undefined && <Failure error={error}/>}
    {order && <SolReceipt order={order}/>}</>;
}

export function LastSolDeposit({ userIdx, payments }: { userIdx: string; payments?: BeneficiaryPaymentsData['items'] }) {
  const [idx, setIdx] = useState<string>();
  const forOther = payments !== undefined;
  useEffect(() => {
    let active = true;
    void nativeCatalog.get({ key: lastSolQuoteKey(userIdx, forOther) }).then(({ value }) => {
      if (active && value && /^[0-9a-f]{32}$/.test(value)) setIdx(value);
    }).catch(() => {});
    return () => { active = false; };
  }, [userIdx, forOther]);
  return idx && !payments?.some(p => p.quoteIdx === idx) ? <SolDepositLookup key={idx} idx={idx}/> : null;
}

export function SolDepositAuthorization({ local, quote, expired }: {
  local: { userIdx: string; walletId: string }; quote: DepositQuoteData & { deadline: number }; expired: boolean;
}) {
  const { t } = useTranslation();
  const [order, setOrder] = useState<SolDepositOrderData>(), [error, setError] = useState<unknown>(), [busy, setBusy] = useState(false);
  const [submitted, setSubmitted] = useState(false);
  const active = useRef<AbortController>();
  useEffect(() => () => active.current?.abort(), []);
  async function sign() {
    if (submitted || busy || expired || !quote.quoteIdx) return;
    const request = new AbortController();
    active.current = request; setBusy(true); setError(undefined);
    try {
      await nativeCatalog.set({ key: lastSolQuoteKey(local.userIdx, !!quote.beneficiaryIdx), value: quote.quoteIdx });
      request.signal.throwIfAborted();
      const accepted = await authorizeSolDeposit(local.userIdx, local.walletId, quote, quote.deadline, request.signal, () => setSubmitted(true));
      if (!request.signal.aborted) setOrder(accepted);
    } catch (e) { if (!request.signal.aborted) setError(e); }
    finally { if (!request.signal.aborted) setBusy(false); }
  }
  if (order) return <SolDepositLookup idx={order.quoteIdx} initial={order} quote={quote}/>;
  if (submitted) return busy ? <p role="status">{t('common:loading')}</p> :
    <SolDepositLookup idx={quote.quoteIdx!} quote={quote} submissionError={error}/>;
  return <><dl><dt>{t('solDepositTarget')}</dt><dd className="chain-address">{quote.solRecipient}</dd>
    <dt>{t('solDepositSponsor')}</dt><dd className="chain-address">{quote.solFeePayer}</dd></dl>
    <Button color="primary" block disabled={busy || expired} onClick={() => void sign()}>{t('solDepositSign')}</Button>
    {error !== undefined && <><Failure error={error}/><SolDepositLookup idx={quote.quoteIdx!} quote={quote}/></>}</>;
}
