import { useEffect, useRef, useState } from 'react';
import { Link, Navigate, useLocation } from 'react-router';
import { ApiError } from '@dexwallet/api-client';
import { useTranslation } from '@dexwallet/i18n';
import type { ClaimPreviewData, TaskCompletionData } from '@dexwallet/api-contract/platform';
import { claimByRequest, getClaimPreview, submitClaim, type ClaimSubmission } from '../../api/task-rewards';
import { Failure, useAuth } from '../../auth/context';
import { clearClaim, prepareClaim } from './pending';
import { CompletionResult } from './results';
import { TaskInvite } from './invite';
import { useTaskVisit } from './visit';
import { TaskFlow } from './poster';
import { TaskStage, RewardLines, useTaskOrigin } from './stage';

// These responses require a fresh context. Busy/network/verification failures
// retain the original request; they must never silently create a second claim.
const reviewCodes = new Set(['TASK_CONTEXT_CHANGED', 'TASK_BINDING_CHANGED', 'TASK_INVITATION_INVALID', 'TASK_ALREADY_COMPLETED']);
export function ClaimPanel({ idx, invitationIdx, original, refresh }: {
  idx: string; invitationIdx: string; original: ClaimSubmission | undefined; refresh: () => void;
}) {
  const userIdx = useAuth().session.credential!.idx;
  const { t } = useTranslation();
  const [preview, setPreview] = useState<ClaimPreviewData>();
  const [previewError, setPreviewError] = useState<unknown>();
  const [error, setError] = useState<unknown>();
  const [pending, setPending] = useState(original);
  const [result, setResult] = useState<TaskCompletionData>();
  const [confirmed, setConfirmed] = useState(false);
  const [busy, setBusy] = useState(false);
  const visit = useTaskVisit(preview);
  const operation = useRef<AbortController>();
  const location = useLocation();
  const origin = useTaskOrigin();
  const taskIdx = result?.taskIdx ?? idx;

  useEffect(() => {
    if (pending) return;
    const controller = new AbortController();
    setPreviewError(undefined);
    // After settlement only the original task's current invitation permission is relevant.
    void getClaimPreview(taskIdx, result ? '' : invitationIdx, controller.signal).then(
      data => { if (!controller.signal.aborted) setPreview(data); },
      failure => { if (!controller.signal.aborted) setPreviewError(failure); },
    );
    return () => controller.abort();
  }, [taskIdx, invitationIdx, pending, result]);
  useEffect(() => () => operation.current?.abort(), []);

  async function accept(data: TaskCompletionData, request: ClaimSubmission, controller: AbortController) {
    if (data.taskIdx !== request.idx || data.mode !== request.mode || data.participantStage !== request.expectedParticipantStage) throw new Error('Mismatched claim result');
    if (controller.signal.aborted) return;
    await clearClaim(userIdx, request.requestKey);
    if (!controller.signal.aborted) { setPending(undefined); setResult(data); setError(undefined); }
  }
  async function execute(request: ClaimSubmission, lookup: boolean, controller: AbortController) {
    try { await accept(await (lookup ? claimByRequest(request.requestKey, controller.signal) : submitClaim(request, controller.signal)), request, controller); }
    catch (e) {
      if (controller.signal.aborted) return;
      setError(e);
      if (!lookup && e instanceof ApiError && reviewCodes.has(e.code ?? '')) {
        // Look for a committed result before releasing the old confirmation.
        try { await accept(await claimByRequest(request.requestKey, controller.signal), request, controller); return; }
        catch (lookupError) {
          if (controller.signal.aborted) return;
          if (lookupError instanceof ApiError && lookupError.code === 'NOT_FOUND') {
            await clearClaim(userIdx, request.requestKey);
            if (!controller.signal.aborted) { setConfirmed(false); setPending(undefined); }
          }
        }
      }
    }
  }
  async function run(work: (controller: AbortController) => Promise<void>) {
    if (operation.current && !operation.current.signal.aborted) return;
    const controller = new AbortController(); operation.current = controller; setBusy(true); setError(undefined);
    try { await work(controller); } catch (e) { if (!controller.signal.aborted) setError(e); }
    finally { if (!controller.signal.aborted) setBusy(false); controller.abort(); }
  }
  async function claim(controller: AbortController) {
    if (!preview || !preview.task.claimAvailable || (preview.mode === 'help' && !confirmed)) return;
    const saved = await prepareClaim(userIdx, { idx, mode: preview.mode, invitationIdx: preview.invitationIdx, expectedTaskRevision: preview.taskRevision, expectedIdentityRevision: preview.identityRevision, expectedParticipantStage: preview.participantStage });
    if (controller.signal.aborted) return;
    visit.forget();
    setPreview(undefined);
    setPending(saved.request);
    if (!saved.existing) await execute(saved.request, false, controller);
  }

  if (pending) return <TaskStage title={t('taskVerification')}>
    <div className="stage-card" role="status">
      <span className="stage-tag">{t('claimAwaiting')}</span>
      <h2>{t(busy ? 'claimChecking' : 'claimUnconfirmed')}</h2>
      <p>{t('claimPending')}</p>
      <p>{t('taskReference', { idx: pending.idx })}</p>
      {pending.idx !== idx && <Link to={`/tasks/${pending.idx}${pending.invitationIdx ? `?invitationIdx=${pending.invitationIdx}` : ''}`}>
        {t('claimOriginal')}
      </Link>}
    </div>
    {error !== undefined && <Failure error={error} />}
    <div className="stage-actions">
      <button className="task-primary" disabled={busy} onClick={() => void run(c => execute(pending, true, c))}>{t('claimLookup')}</button>
      <button className="task-text" disabled={busy} onClick={() => void run(c => execute(pending, false, c))}>{t('claimRetry')}</button>
    </div>
  </TaskStage>;

  const history = <Link to={`/task-completions?taskIdx=${taskIdx}`} state={origin}>{t('claimHistory')}</Link>;
  const invite = preview?.canInvite && <TaskInvite idx={taskIdx} title={preview.task.title} disabled={busy} />;
  if (result) return <>
    <CompletionResult data={result} invite={invite} />
    <div className="task-links">{history}<Link to="/tasks">{t('taskAll')}</Link></div>
  </>;

  const selfLink = invitationIdx && <Link to={`/tasks/${idx}`} state={location.state} replace>{t('claimSelfInstead')}</Link>;
  if (previewError !== undefined) {
    const invalid = previewError instanceof ApiError && previewError.code === 'TASK_INVITATION_INVALID';
    return <TaskStage title={t(invalid ? 'taskInvalidInvitation' : 'taskRequirements')}>
      <div className="stage-card stage-notice">
        <span className="stage-symbol danger" aria-hidden="true">!</span>
        <Failure error={previewError} />
        {invalid && <p>{t('taskInvitationNotice')}</p>}
      </div>
      <div className="stage-actions">
        {!invalid && <button className="task-primary" onClick={refresh}>{t('common:retry')}</button>}
        {selfLink}
        <Link to="/tasks" className="stage-secondary">{t('taskAll')}</Link>
        {history}
      </div>
    </TaskStage>;
  }
  if (!preview) return <p role="status">{t('common:loading')}</p>;
  if (invitationIdx && preview.mode === 'self') return <Navigate to={`/tasks/${idx}`} replace state={location.state} />;

  const onlyHelping = preview.mode === 'help' && preview.participantStage === 'returning';
  const claimLabel = onlyHelping ? 'claimHelpOnly' : preview.mode === 'help' ? 'claimHelp' : 'claimSubmit';
  return <section aria-label={t('claimPanel')}>
    {error !== undefined && <Failure error={error} />}
    <TaskFlow task={preview.task} preview={preview} refresh={refresh}>
      <div className="stage-card claim-panel">
        <span className="stage-tag success">{t(onlyHelping ? 'claimHelpOnly' : 'claimReady')}</span>
        {!onlyHelping && <>
          <h2>{t('claimEstimate')}</h2>
          <p>{t(preview.participantStage === 'first' ? 'claimFirstNotice' : 'claimEstimateNotice')}</p>
          <RewardLines usd={preview.rewardUsd} points={preview.taskPoints} progress={preview.proDelta} />
        </>}
        {onlyHelping && <p>{t('taskOnlyHelp')}</p>}
        {preview.commissionPoints !== '0' && <p>{t('claimCommission')} +{preview.commissionPoints}</p>}
        {preview.mode === 'help' && <label className="claim-confirm">
          <input type="checkbox" checked={confirmed} onChange={e => setConfirmed(e.target.checked)} />
          {t(preview.participantStage === 'first' ? 'claimFirstHelpConfirm' : 'claimOldHelpConfirm')}
        </label>}
      </div>
      <div className="stage-actions">
        <button className="task-primary" disabled={busy || !preview.task.claimAvailable || (preview.mode === 'help' && !confirmed)}
          onClick={() => void run(claim)}>{t(claimLabel)}</button>
      </div>
    </TaskFlow>
    <div className="task-links">{selfLink}{invite}{history}</div>
  </section>;
}
