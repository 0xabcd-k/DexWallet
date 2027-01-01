import { useEffect, useRef, useState } from 'react';
import { Link, useNavigate } from 'react-router';
import { useTranslation } from '@dexwallet/i18n';
import type { RewardTransferStateData } from '@dexwallet/api-contract/platform';
import { canApply, formatCents, getRewardTransferState, MinimumRewardCents, usdCents } from '../../api/reward-transfers';
import { Failure, useAuth } from '../../auth/context';
import { readRewardTransfer } from './pending';
import './style.less';

export function Blockers({ state, showTasks }: { state: RewardTransferStateData; showTasks?: boolean }) {
  const { t } = useTranslation();
  const shortfall = MinimumRewardCents - usdCents(state.rewardUsd)!;
  return <div className="rt-blockers">
    {!state.pro && <p>{t('rtProRequired')}</p>}
    {shortfall > 0n && <p>{t('rtShortfall', { available: state.rewardUsd, amount: formatCents(shortfall) })}</p>}
    {state.restricted && <p role="alert">{t('transactionRestricted')}</p>}
    {!state.available && <p>{t('rtUnavailable')}</p>}
    {showTasks && (!state.pro || shortfall > 0n) && <Link to="/tasks" state={{ from: '/rewards' }}>{t('tasks')} ›</Link>}
  </div>;
}

export function RewardWithdrawalButton() {
  const { t } = useTranslation();
  const { session } = useAuth();
  const navigate = useNavigate();
  const modal = useRef<HTMLDialogElement>(null);
  const request = useRef<AbortController>();
  const [checking, setChecking] = useState(false);
  const [blocked, setBlocked] = useState<RewardTransferStateData>();
  const [error, setError] = useState<unknown>();
  useEffect(() => () => request.current?.abort(), []);

  async function check() {
    if (request.current) return;
    const controller = new AbortController();
    request.current = controller;
    setChecking(true);
    setError(undefined);
    try {
      // Recovery remains available after a previously submitted withdrawal reduced the reward balance.
      const pending = readRewardTransfer(localStorage, session.credential!.idx);
      const state = pending ? undefined : await getRewardTransferState(controller.signal);
      if (controller.signal.aborted) return;
      if (state && !canApply(state)) {
        setBlocked(state);
        modal.current?.showModal();
      } else {
        void navigate('/reward-transfers');
      }
    } catch (failure) {
      if (!controller.signal.aborted) setError(failure);
    } finally {
      request.current = undefined;
      if (!controller.signal.aborted) setChecking(false);
    }
  }

  return <>
    <button className="rt-withdraw" disabled={checking} onClick={() => void check()}>
      {checking ? t('common:loading') : t('rtWithdraw')}
    </button>
    {error !== undefined && <Failure error={error} />}
    <dialog className="rt-dialog" ref={modal} aria-labelledby="rt-eligibility" onClick={event => {
      if (event.target === event.currentTarget) modal.current?.close();
    }}>
      <div>
        <h2 id="rt-eligibility">{t('rtRequirements')}</h2>
        {blocked && <>
          <p>{t('rtMinimum', { amount: blocked.minimumAmount })}</p>
          <Blockers state={blocked} />
        </>}
        <button className="rt-withdraw" onClick={() => modal.current?.close()}>{t('rtDismiss')}</button>
      </div>
    </dialog>
  </>;
}
