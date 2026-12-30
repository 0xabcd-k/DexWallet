import { useEffect, useRef, useState } from 'react';
import { Link, useNavigate } from 'react-router';
import { useTranslation } from '@dexwallet/i18n';
import type { RewardTransferStateData, RewardTransferRequest } from '@dexwallet/api-contract/platform';
import {
  canApply, formatCents, getRewardTransferState, MinimumRewardCents, rewardTransferByRequest,
  submitRewardTransfer, usdCents,
} from '../../api/reward-transfers';
import { Failure, useAuth } from '../../auth/context';
import { TaskScreen } from '../tasks/screen';
import { Blockers } from './entry';
import { readRewardTransfer, prepareRewardTransfer, clearRewardTransfer } from './pending';
import './style.less';

export { RewardTransferDetail, RewardTransferHistory } from './history';

export default function RewardTransfers() {
  const { session } = useAuth();
  return <TaskScreen from="/rewards">
    <TransferPage key={session.generation} userIdx={session.credential!.idx} />
  </TaskScreen>;
}

function TransferPage({ userIdx }: { userIdx: string }) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const [state, setState] = useState<RewardTransferStateData>();
  const [revision, setRevision] = useState(0);
  const [loadError, setLoadError] = useState<unknown>();
  const [amount, setAmount] = useState('');
  const [error, setError] = useState<unknown>();
  const [pending, setPending] = useState<RewardTransferRequest>();
  const [busy, setBusy] = useState(false);
  const operation = useRef<AbortController>();
  const confirm = useRef<HTMLDialogElement>(null);

  useEffect(() => {
    const controller = new AbortController();
    setState(undefined);
    setLoadError(undefined);
    void getRewardTransferState(controller.signal).then(
      data => { if (!controller.signal.aborted) setState(data); },
      failure => { if (!controller.signal.aborted) setLoadError(failure); },
    );
    return () => controller.abort();
  }, [revision]);

  useEffect(() => {
    try { setPending(readRewardTransfer(localStorage, userIdx)); } catch (failure) { setError(failure); }
    return () => operation.current?.abort();
  }, [userIdx]);

  async function run(action: 'submit' | 'lookup' | 'retry') {
    if (operation.current) return;
    const controller = new AbortController();
    const { signal } = controller;
    operation.current = controller;
    setBusy(true);
    setError(undefined);
    try {
      let original = pending;
      if (action === 'submit') {
        confirm.current?.close();
        if (!allowed || cents === undefined) return;
        const saved = await prepareRewardTransfer(userIdx, formatCents(cents));
        if (signal.aborted) return;
        original = saved.request;
        setPending(original);
        if (saved.existing) return;
      }
      if (!original) return;
      const data = action === 'lookup'
        ? await rewardTransferByRequest(original.requestKey, signal)
        : await submitRewardTransfer(original, signal);
      if (signal.aborted) return;
      if (data.userIdx !== userIdx || usdCents(data.amount) !== usdCents(original.amount)) {
        throw new Error('Mismatched reward transfer');
      }
      await clearRewardTransfer(userIdx, original.requestKey);
      if (!signal.aborted) {
        void navigate(`/reward-transfers/${data.idx}`, { replace: true, state: { from: '/rewards' } });
      }
    } catch (failure) {
      // A lookup miss cannot rule out an earlier in-flight risk evaluation. Retain its key and amount.
      if (!signal.aborted) setError(failure);
    } finally {
      operation.current = undefined;
      if (!signal.aborted) setBusy(false);
    }
  }

  const cents = usdCents(amount);
  const balance = state && usdCents(state.rewardUsd);
  const amountIssue = !amount ? undefined : cents === undefined ? 'rtInvalid'
    : cents < MinimumRewardCents ? 'rtTooSmall' : balance !== undefined && cents > balance ? 'rtInsufficient' : undefined;
  const allowed = !busy && !pending && state && canApply(state) && cents !== undefined && !amountIssue;

  return <section className="rt-page">
    <h1>{t('rtTitle')}</h1>
    {state && <section className="rt-balance">
      <span>{t('rewardCash')}</span><strong>${state.rewardUsd}</strong>
      <p>{t('rtInFlight')} · ${state.pendingUsd}</p>
    </section>}
    {pending ? <section className="rt-recover" role="status">
      <h2>{t('rtUnknown')}</h2>
      <p>{t('rtPendingRequest', { amount: pending.amount })}</p>
      <button className="task-primary" disabled={busy} onClick={() => void run('lookup')}>{t('rtLookup')}</button>
      <button disabled={busy} onClick={() => void run('retry')}>{t('rtRetry')}</button>
    </section> : state && <>
      <label htmlFor="rt-amount">{t('rtAmount')}</label>
      <div className="rt-input">
        <span>$</span>
        <input id="rt-amount" inputMode="decimal" value={amount} placeholder="0.00" autoComplete="off"
          onChange={event => setAmount(event.target.value)} disabled={busy} maxLength={21} aria-invalid={!!amountIssue} />
        <button disabled={busy} onClick={() => setAmount(state.rewardUsd)}>{t('rtAll')}</button>
      </div>
      {amountIssue && <p role="alert">{t(amountIssue, { amount: state.minimumAmount })}</p>}
      <p>{t('rtMinimum', { amount: state.minimumAmount })}</p>
      <Blockers state={state} />
      <dl>
        <dt>{t('rtDestination')}</dt><dd>{t('rtOwnUsd')}</dd>
        <dt>{t('rtFee')}</dt><dd>${state.fee}</dd>
      </dl>
      <button className="task-primary" aria-haspopup="dialog" disabled={!allowed} onClick={() => confirm.current?.showModal()}>
        {t('rtSubmit')}
      </button>
      <dialog className="rt-dialog" ref={confirm} aria-labelledby="rt-confirm">
        <div>
          <h2 id="rt-confirm">{t('rtConfirm')}</h2>
          <strong className="rt-amount">${cents !== undefined && formatCents(cents)}</strong>
          <dl>
            <dt>{t('rtDestination')}</dt><dd>{t('rtOwnUsd')}</dd>
            <dt>{t('rtFee')}</dt><dd>${state.fee}</dd>
          </dl>
          <p>{t('rtConfirmBody')}</p>
          <button className="task-primary" disabled={!allowed} onClick={() => void run('submit')}>{t('rtSubmit')}</button>
          <button onClick={() => confirm.current?.close()}>{t('cancel')}</button>
        </div>
      </dialog>
    </>}
    {error !== undefined && <Failure error={error} />}
    {loadError !== undefined && <Failure error={loadError} />}
    {!state && !pending && loadError === undefined && <p role="status">{t('common:loading')}</p>}
    <nav><Link to="/reward-transfer-history" state={{ from: '/reward-transfers' }}>{t('rtHistory')}</Link>
      <button disabled={busy} onClick={() => setRevision(n => n + 1)}>{t('refreshBalances')}</button>
    </nav>
  </section>;
}
