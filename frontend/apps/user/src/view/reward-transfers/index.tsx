import { useEffect, useRef, useState } from 'react';
import { Link, useLocation, useNavigate } from 'react-router';
import { useTranslation } from '@dexwallet/i18n';
import type { RewardTransferStateData, RewardTransferRequest } from '@dexwallet/api-contract/platform';
import {
  canApply, formatCents, getRewardTransferState, MinimumRewardCents, rewardTransferByRequest,
  submitRewardTransfer, usdCents,
} from '../../api/reward-transfers';
import { safeReturn } from '../../app/navigation';
import { Failure, useAuth } from '../../auth/context';
import { StagePanel } from '../tasks/stage';
import { Blockers } from './entry';
import { readRewardTransfer, prepareRewardTransfer, clearRewardTransfer } from './pending';
import { TransferAccounts, TransferAmount, TransferScreen } from './screen';

export { RewardTransferDetail, RewardTransferHistory } from './history';

export default function RewardTransfers() {
  const { session } = useAuth();
  return <TransferPage key={session.generation} userIdx={session.credential!.idx} />;
}

function TransferPage({ userIdx }: { userIdx: string }) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const location = useLocation();
  const from = safeReturn(location.state, '/rewards');
  const [state, setState] = useState<RewardTransferStateData>();
  const [revision, setRevision] = useState(0);
  const [loadError, setLoadError] = useState<unknown>();
  const [amount, setAmount] = useState('');
  const [confirming, setConfirming] = useState(false);
  const [error, setError] = useState<unknown>();
  const [pending, setPending] = useState<RewardTransferRequest>();
  const [busy, setBusy] = useState(false);
  const operation = useRef<AbortController>();

  useEffect(() => {
    const controller = new AbortController();
    setState(undefined);
    setLoadError(undefined);
    try {
      // A lost response must remain recoverable even if new applications are unavailable.
      const saved = readRewardTransfer(localStorage, userIdx);
      setPending(saved);
      if (!saved) {
        void getRewardTransferState(controller.signal).then(
          data => { if (!controller.signal.aborted) setState(data); },
          failure => { if (!controller.signal.aborted) setLoadError(failure); },
        );
      }
    } catch (failure) { setLoadError(failure); }
    return () => controller.abort();
  }, [revision, userIdx]);

  useEffect(() => () => operation.current?.abort(), []);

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
        if (!confirming || !allowed || cents === undefined) return;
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
        void navigate(`/reward-transfers/${data.idx}`, {
          replace: true, state: { from, taskParent: location.state?.taskParent, expectedAmount: original.amount },
        });
      }
    } catch (failure) {
      // A lookup miss cannot rule out an earlier in-flight risk evaluation. Retain its key and amount.
      if (!signal.aborted) setError(failure);
    } finally {
      operation.current = undefined;
      if (!signal.aborted) { setConfirming(false); setBusy(false); }
    }
  }

  const cents = usdCents(amount);
  const balance = state && usdCents(state.rewardUsd);
  const amountIssue = !amount ? undefined : cents === undefined ? 'rtInvalid'
    : cents < MinimumRewardCents ? 'rtTooSmall' : balance !== undefined && cents > balance ? 'rtInsufficient' : undefined;
  const allowed = !busy && !pending && state && canApply(state) && cents !== undefined && !amountIssue;
  const history = <Link to="/reward-transfer-history" state={{ from: '/reward-transfers' }}>{t('rtHistory')}</Link>;

  if (pending) {
    return <TransferScreen title={t('rtDetail')} back={from}>
      <div className="rt-summary">
        <h2 className="pending_review" role="status">{t(busy ? 'rtProcessing' : 'rtUnknown')}</h2>
        {!busy && <p>{t('rtRecoveryHint')}</p>}
      </div>
      <dl className="rt-fields">
        <dt>{t('rtRequested')}</dt><dd>${pending.amount}</dd>
        <dt>{t('rtDestination')}</dt><dd>{t('rtOwnUsd')}</dd>
      </dl>
      {error !== undefined && <Failure error={error} />}
      <div className="stage-actions">
        <nav>{history}<button className="task-text" disabled={busy} onClick={() => void run('retry')}>{t('rtRetry')}</button></nav>
        <Link className="rt-secondary" to="/rewards">{t('rtReturn')}</Link>
        <button className="task-primary" disabled={busy} onClick={() => void run('lookup')}>{t('rtLookup')}</button>
      </div>
    </TransferScreen>;
  }

  if (confirming && state && cents !== undefined) {
    const title = t('rtConfirm');
    const edit = () => { if (!operation.current) setConfirming(false); };
    return <TransferScreen title={title} back={edit}>
      <StagePanel title={title} close={edit} className="rt-confirm">
        <div className="rt-summary">
          <span>{t('rtTitle')}</span>
          <TransferAmount amount={formatCents(cents)} />
        </div>
        <TransferAccounts fee={state.fee} showSource />
        <p>{t('rtConfirmBody')}</p>
        <div className="stage-actions">
          <button className="task-text rt-secondary" disabled={busy} onClick={edit}>{t('rtEdit')}</button>
          <button className="task-primary" disabled={!allowed} onClick={() => void run('submit')}>{t('rtSubmit')}</button>
        </div>
      </StagePanel>
    </TransferScreen>;
  }

  return <TransferScreen title={t('rtWithdrawal')} back={from}>
    {state && <>
      <section className="rt-balance">
        <label htmlFor="rt-amount">{t('rtAmount')}</label>
        <div className="rt-input" style={{ fontSize: `clamp(16px, ${110 / Math.max(amount.length, 4)}cqi, 38px)` }}>
          <span aria-hidden="true">$</span>
          <input id="rt-amount" inputMode="decimal" value={amount} placeholder="0.00" autoComplete="off"
            onChange={event => setAmount(event.target.value)} disabled={busy} aria-invalid={!!amountIssue}
            aria-describedby={amountIssue ? 'rt-issue' : undefined} />
          <button className="task-text" disabled={busy} onClick={() => setAmount(state.rewardUsd)}>{t('rtAll')}</button>
        </div>
        <div className="rt-available">
          <span>{t('rtAvailable')} ${state.rewardUsd}</span>
          {usdCents(state.pendingUsd)! > 0n && <span>{t('rtInFlight')} ${state.pendingUsd}</span>}
        </div>
      </section>
      {amountIssue && <p id="rt-issue" role="alert">{t(amountIssue, { amount: state.minimumAmount })}</p>}
      {!canApply(state) && <Blockers state={state} showTasks />}
      <TransferAccounts fee={state.fee} />
    </>}
    {error !== undefined && <Failure error={error} />}
    {loadError !== undefined && <Failure error={loadError} />}
    {!state && loadError === undefined && <p role="status">{t('common:loading')}</p>}
    <div className="stage-actions">
      <nav>{history}<button className="task-text" disabled={busy} onClick={() => setRevision(n => n + 1)}>{t('refreshBalances')}</button></nav>
      {state && <button className="task-primary" aria-haspopup="dialog" disabled={!allowed} onClick={() => setConfirming(true)}>
        {t('rtNext')}
      </button>}
    </div>
  </TransferScreen>;
}
