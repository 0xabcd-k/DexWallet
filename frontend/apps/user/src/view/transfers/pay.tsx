import { showAppGuide } from './app-download';
import { lazy, Suspense, useEffect, useRef, useState } from 'react';
import { Link, useSearchParams } from 'react-router';
import { BalanceSummary, ReviewAmount, ReviewPage } from '../payment/review';
import { paymentHistory } from '../payment/result';
import { ApiError } from '@dexwallet/api-client';
import { useTranslation } from '@dexwallet/i18n';
import type { CurrentUserData, TransferData, TransferPolicyData } from '@dexwallet/api-contract/platform';
import { AccountKind, getBalances } from '../../api/balances';
import { cents, findTransfer, getTransferPolicy, resolveTarget, submitTransfer } from '../../api/transfers';
import { Failure, useAuth } from '../../auth/context';
import { session, type Session } from '../../auth/session';
import { clearPending, confirmPending, preparePending, readPending, type PendingTransfer } from './pending';
import { PaymentEntry } from './payment-entry';
import { TransferResult } from './detail';
import './style.less';
const BeneficiaryDeposit = import.meta.env.NATIVE_APP ? lazy(() => import('../chain-transfer/deposit').then(m => ({ default: m.BeneficiaryDeposit }))) : undefined;
interface Review { target: CurrentUserData; policy: TransferPolicyData; balance: string; amount: string; ticket: Session }
// These reject a new operation before commit. Unknown recovery never discards
// its saved key even when a subsequent request is rejected.
const definiteRejections = new Set(['PAYMENT_RESTRICTED', 'TRANSACTION_RESTRICTED', 'TRANSFER_AMOUNT_LIMIT', 'TRANSFER_DAILY_LIMIT', 'INSUFFICIENT_BALANCE', 'TRANSFER_RECIPIENT_UNAVAILABLE', 'INVALID_ARGUMENT']);
export default function Pay() { const auth = useAuth(); return <Payment key={auth.session.generation} />; }
function Payment() {
  const auth = useAuth(); const { t, i18n } = useTranslation(); const [params, setParams] = useSearchParams();
  const code = params.get('code') ?? '';
  const invalidLink = [...params.keys()].some(k => k !== 'code' && k !== 'manual') || params.getAll('code').length > 1 || (params.has('code') && (!code || params.has('manual')));
  const owner = `${auth.session.credential!.issuer}:${auth.session.credential!.idx}`;
  const [chainFunding, setChainFunding] = useState(false);
  const [review, setReview] = useState<Review>(); const [pending, setPending] = useState<PendingTransfer>();
  const [result, setResult] = useState<TransferData>(); const [error, setError] = useState<unknown>();
  const [busy, setBusy] = useState(false); const [storageError, setStorageError] = useState(false);
  const [checkedPending, setCheckedPending] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [rejected, setRejected] = useState<PendingTransfer>();
  const [queryFailed, setQueryFailed] = useState(false);
  const [missing, setMissing] = useState(false);
  const [now, setNow] = useState(Date.now());
  const active = useRef(true); const running = useRef(false); const targetVersion = useRef(0);
  useEffect(() => {
    active.current = true;
    try { const saved = readPending(localStorage, owner); if (saved) { setPending(saved); void recover(saved); } }
    catch { setStorageError(true); }
    setCheckedPending(true);
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => { active.current = false; clearInterval(timer); };
  }, []);
  useEffect(() => { targetVersion.current++; setReview(undefined); setError(undefined); }, [params]);
  function complete(data: TransferData, saved: PendingTransfer) {
    confirmPending(localStorage, owner, saved, data);
    if (active.current) { setPending(undefined); setResult(data); setReview(undefined); }
  }
  async function recover(saved: PendingTransfer) {
    if (running.current) return; running.current = true; setBusy(true); setError(undefined);
    setMissing(false); setQueryFailed(false);
    try { const data = await findTransfer(saved.requestKey, session.capture()); complete(data, saved); }
    catch (e) {
      if (!active.current) return;
      if (e instanceof ApiError && e.code === 'NOT_FOUND') setMissing(true);
      else setQueryFailed(true);
    }
    finally { running.current = false; if (active.current) setBusy(false); }
  }
  async function preview(recipientIdx: string, amount: string) {
    if (running.current) return; running.current = true; setBusy(true); setError(undefined); setReview(undefined);
    setChainFunding(false);
    const ticket = session.capture(); const version = targetVersion.current;
    try {
      const [target, policy, accounts] = await Promise.all([resolveTarget({ recipientIdx }, ticket), getTransferPolicy(ticket), getBalances(new AbortController().signal)]);
      const balance = accounts.find(a => a.kind === AccountKind.usd)!.balance;
      if (active.current && session.matches(ticket) && version === targetVersion.current) setReview({ target, policy, balance, amount, ticket });
    } catch (e) { if (active.current && version === targetVersion.current) setError(e); }
    finally { running.current = false; if (active.current) setBusy(false); }
  }
  const value = review && cents(review.amount);
  const expired = review && now >= Date.parse(review.policy.resetAt);
  const restriction = review?.policy.restrictedUntil && now < Date.parse(review.policy.restrictedUntil);
  const problem = !review ? '' : value === undefined || value <= 0n ? 'invalidTransferAmount'
    : review.policy.transferRestricted ? 'transactionRestricted' : restriction ? 'transferRestricted' : expired ? 'reviewExpired'
    : value < (cents(review.policy.plan.minAmount) ?? 0n) || value > (cents(review.policy.plan.maxAmount) ?? 0n) ? 'transferAmountLimit'
    : value > (cents(review.policy.remainingToday) ?? 0n) ? 'transferDailyLimit'
    : value > (cents(review.balance) ?? 0n) ? 'transferInsufficient' : '';
  async function confirm() {
    if (!review || problem || Date.now() >= Date.parse(review.policy.resetAt) || running.current || !session.matches(review.ticket)) return;
    running.current = true; setBusy(true); setError(undefined);
    setMissing(false);
    let saved = pending; const recovering = !!pending;
    try {
      if (!saved) {
        let prepared;
        try { prepared = await preparePending(owner, review.target.idx, review.amount); }
        catch { setStorageError(true); return; }
        saved = prepared.request; setPending(saved);
        if (prepared.existing) { setReview(undefined); return; }
      }
      if (!session.matches(review.ticket)) return;
      setSubmitting(true); setReview(undefined);
      const data = await submitTransfer(saved, review.ticket);
      complete(data, saved);
    } catch (e) {
      if (saved && !recovering && e instanceof ApiError && definiteRejections.has(e.code ?? '')) {
        try { clearPending(localStorage, owner, saved.requestKey); setPending(undefined); setRejected(saved); } catch { setStorageError(true); }
      }
      if (active.current) { setReview(undefined); setError(e); }
    } finally {
      running.current = false;
      if (active.current) { setBusy(false); setSubmitting(false); }
    }
  }
  if (!checkedPending) return <p role="status">{t('common:loading')}</p>;
  if (result) return <TransferResult receipt={{ data: result }}>
    <button className="review-link" onClick={() => { setResult(undefined); setParams({ manual: '1' }); }}>{t('anotherTransfer')}</button>
  </TransferResult>;
  if (rejected) return <TransferResult receipt={{ original: rejected, status: 'failed' }}><Failure error={error}/></TransferResult>;
  if (pending && !review) return <TransferResult receipt={{ original: pending, status: submitting ? 'submitting' : 'pending' }}>
    {storageError && <p role="alert">{t('paymentStorageUnavailable')}</p>}
    {queryFailed && <p role="alert">{t('resultQueryFailed')}</p>}
    {missing && error !== undefined && <Failure error={error}/>}
    {!submitting && <button className="review-primary" disabled={busy} onClick={() => void recover(pending)}>{t(busy ? 'resultChecking' : 'recoverTransfer')}</button>}
    {missing && <button className="review-link" disabled={busy || storageError} onClick={() => void preview(pending.recipientIdx, pending.amount)}>{t('reviewOriginal')}</button>}
  </TransferResult>;
  return <section className="pay-entry">
    {!pending && (invalidLink ? <p role="alert">{t('invalidReceiveLink')}</p> : !storageError &&
      <PaymentEntry key={params.toString()} code={code} manual={params.has('manual')} busy={busy} chainFunding={chainFunding && !!review}
        review={(user, amount) => void preview(user.idx, amount)}/>)}
    <Link className="result-action" to={paymentHistory}>{t('resultOpen')}</Link>
    {storageError && <p role="alert">{t('paymentStorageUnavailable')}</p>}
    {error !== undefined && <Failure error={error} />}{busy && <p role="status">{t('common:loading')}</p>}
    {review && <ReviewPage title={t('reviewPayment')} busy={busy} back={() => setReview(undefined)}>
      <ReviewAmount amount={review.amount} unit="USD">{chainFunding && <p>{t('beneficiaryGross')}</p>}</ReviewAmount>
      <div className="review-target">
        <span aria-hidden="true">{Array.from(review.target.nickname || t('defaultNickname'))[0]}</span>
        <div><small>{t('recipient')}</small><bdi>{review.target.nickname || t('defaultNickname')}</bdi>
          <small>idx · <bdi>{review.target.idx}</bdi></small></div>
      </div>
      {storageError && <p role="alert">{t('paymentStorageUnavailable')}</p>}
      {!chainFunding && <>
        <BalanceSummary amount={review.amount} available={review.balance} problem={problem}/>
        {problem === 'transferRestricted' && <p>{new Date(review.policy.restrictedUntil).toLocaleString(i18n.resolvedLanguage)}</p>}
        <details className="review-limits" open={problem === 'transferAmountLimit' || problem === 'transferDailyLimit'}>
          <summary>{t('reviewLimits')}</summary>
          <p>{t('limitSummary', { min: review.policy.plan.minAmount, max: review.policy.plan.maxAmount, remaining: review.policy.remainingToday })}</p>
          <p>{t('limitReset', { time: new Date(review.policy.resetAt).toLocaleString(i18n.resolvedLanguage) })}</p>
        </details>
        <button className="review-primary" disabled={busy || !!problem || storageError} onClick={() => void confirm()}>{t(busy ? 'common:loading' : 'confirmPayment')}</button>
      </>}
      {!BeneficiaryDeposit && !pending && auth.launch.mode === 'telegram' &&
        <button className="review-link" disabled={busy} onClick={() => void showAppGuide(t, 'beneficiary')}>{t('beneficiaryPayWallet')}</button>}
      {BeneficiaryDeposit && !pending && <div><Suspense fallback={null}><BeneficiaryDeposit
        userIdx={auth.session.credential!.idx} beneficiaryIdx={review.target.idx} beneficiaryName={review.target.nickname} target={review.amount}
        selected={chainFunding} disabled={busy || !!restriction || !value || value <= 0n} onSelect={() => setChainFunding(true)} onClose={() => setReview(undefined)}/>
      </Suspense></div>}
      <button className="review-link" disabled={busy} onClick={() => setReview(undefined)}>{t(pending ? 'cancel' : 'reviewEdit')}</button>
    </ReviewPage>}
  </section>;
}
