import { useEffect, useRef, useState } from 'react';
import { Link } from 'react-router';
import { ApiError } from '@dexwallet/api-client';
import { useTranslation } from '@dexwallet/i18n';
import type { DrawStateData, DrawRequest, DrawResultData } from '@dexwallet/api-contract/platform';
import { getDrawState, createDraw, drawByRequest, drawCost, drawTotalWeight } from '../../api/draws';
import { Failure, useAuth } from '../../auth/context';
import { readDraw, prepareDraw, clearDraw } from './pending';
import { TaskScreen } from '../tasks/screen';
import { DrawRows } from './history';
import { Reels, revealDuration } from './reels';
import './style.less';

export { DrawDetail, DrawHistory } from './history';
const reviewCodes = new Set(['DRAW_VERSION_CHANGED', 'INSUFFICIENT_BALANCE']);

function prizeRange(state: DrawStateData) {
  const amounts = state.prizes.filter(p => p.weight > 0).map(p => p.rewardUsd)
    .sort((a, b) => a.length - b.length || a.localeCompare(b));
  const first = amounts[0], last = amounts.at(-1);
  if (!first || !last) return;
  return first === last ? `$${first}` : `$${first} – $${last}`;
}

export default function Draws() { const auth = useAuth(); return <DrawPage key={auth.session.generation} />; }
function DrawPage() {
  const { t } = useTranslation(); const auth = useAuth(); const userIdx = auth.session.credential!.idx;
  const [state, setState] = useState<DrawStateData>(); const [revision, setRevision] = useState(0); const [loadError, setLoadError] = useState<unknown>();
  const [error, setError] = useState<unknown>(); const [pending, setPending] = useState<DrawRequest>();
  const [result, setResult] = useState<DrawResultData>(); const [animate, setAnimate] = useState(false); const [busy, setBusy] = useState(false);
  const confirm = useRef<HTMLDialogElement>(null);
  const rules = useRef<HTMLDialogElement>(null);
  const [refreshing, setRefreshing] = useState(true);
  function refresh() {
    setRefreshing(true);
    setRevision(n => n + 1);
  }
  useEffect(() => {
    if (!animate) return;
    const timer = window.setTimeout(() => {
      setAnimate(false);
      refresh();
    }, revealDuration);
    return () => window.clearTimeout(timer);
  }, [animate]);
  const operation = useRef<AbortController | undefined>(undefined);
  useEffect(() => {
    const controller = new AbortController(); setLoadError(undefined);
    void getDrawState(controller.signal).then(
      data => { if (!controller.signal.aborted) setState(data); },
      error => { if (!controller.signal.aborted) { setState(undefined); setLoadError(error); } },
    ).finally(() => { if (!controller.signal.aborted) setRefreshing(false); });
    return () => controller.abort();
  }, [revision]);
  useEffect(() => {
    try { setPending(readDraw(localStorage, userIdx)); } catch (e) { setError(e); }
    return () => operation.current?.abort();
  }, [userIdx]);
  async function accept(data: DrawResultData, request: DrawRequest, controller: AbortController, reveal: boolean) {
    if (data.versionIdx !== request.versionIdx) throw new Error('Mismatched draw result');
    if (controller.signal.aborted) return;
    await clearDraw(userIdx, request.requestKey);
    if (controller.signal.aborted) return;
    setPending(undefined);
    setResult(data);
    setError(undefined);
    if (reveal && !window.matchMedia('(prefers-reduced-motion: reduce)').matches) setAnimate(true);
    else refresh();
  }
  async function execute(request: DrawRequest, action: 'new' | 'retry' | 'lookup', controller: AbortController) {
    try {
      const result = action === 'lookup' ? await drawByRequest(request.requestKey, controller.signal) : await createDraw(request, controller.signal);
      await accept(result, request, controller, action === 'new');
    } catch (e) {
      if (controller.signal.aborted) return; setError(e);
      // These refusals are definitive under the backend's user lock. Query the
      // original key before allowing the user to review and confirm a new version.
      if (action !== 'lookup' && e instanceof ApiError && reviewCodes.has(e.code ?? '')) {
        try { await accept(await drawByRequest(request.requestKey, controller.signal), request, controller, false); }
        catch (lookupError) {
          if (controller.signal.aborted) return;
          if (lookupError instanceof ApiError && lookupError.code === 'NOT_FOUND') {
            await clearDraw(userIdx, request.requestKey);
            if (!controller.signal.aborted) { setPending(undefined); setState(undefined); refresh(); }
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

  const cost = BigInt(drawCost);
  const points = state ? BigInt(state.points) : undefined;
  const locked = busy || animate;
  const canDraw = state?.available && !locked && !pending && !refreshing && points !== undefined && points >= cost;
  const settled = result && !animate ? result : undefined;
  const phase = animate ? 'drawSpinning' : busy ? 'drawSending' : pending ? 'drawCheckNeeded' : settled ? 'drawSettled'
    : !state ? undefined : state.available ? 'drawReady' : 'drawOff';

  function submit() {
    confirm.current?.close();
    if (!canDraw || !state) return;
    void run(async controller => {
      const saved = await prepareDraw(userIdx, state.versionIdx);
      if (controller.signal.aborted) return;
      setResult(undefined);
      setPending(saved.request);
      if (!saved.existing) await execute(saved.request, 'new', controller);
    });
  }

  return <TaskScreen from="/rewards"><section className="draw-page">
    <h1>{t('drawTitle')}</h1>
    <div className="draw-balances">
      <div><span>{t('taskPoints')}</span><strong><b aria-hidden="true">☆</b> {state?.points ?? '—'}</strong></div>
      <div><span>{t('rewardCash')}</span><strong>{state ? `$${state.rewardUsd}` : '—'}</strong></div>
    </div>
    <section className="draw-cabinet" aria-label={t('drawMachine')}>
      <header><h2>{t('drawMachine')}</h2><span role="status">{phase && t(phase)}</span></header>
      <Reels values={result?.symbols} spinning={animate} />
      <div className="draw-readout" aria-live="polite">
        {settled ? <>
          <strong className="draw-amount">+${settled.rewardUsd}</strong>
          <Link to={`/draws/${settled.idx}`} state={{ from: '/draws' }} aria-label={t('drawRecord')}>
            {t(`drawPrize_${settled.prizeCode}`)} · {t('drawCreditedTo')} ›
          </Link>
        </> : locked || pending ? <strong>···</strong> : state?.available ? <>
          <strong>{prizeRange(state)}</strong><small>{t('drawRange')}</small>
        </> : state && <p>{t('drawUnavailable')}</p>}
      </div>
    </section>
    {pending && !busy ? <div className="draw-pending">
      <p>{t('drawPending')}</p>
      <button className="task-primary" onClick={() => void run(c => execute(pending, 'lookup', c))}>{t('drawLookup')}</button>
      <button onClick={() => void run(c => execute(pending, 'retry', c))}>{t('drawRetry')}</button>
    </div> :
      <button type="button" className="task-primary" disabled={!canDraw} aria-haspopup="dialog"
        aria-label={locked ? t(animate ? 'drawSpinning' : 'drawSending') : t('drawOnce', { points: drawCost })}
        onClick={() => confirm.current?.showModal()}>
        {locked ? t(animate ? 'drawSpinning' : 'drawSending') : <>{t('drawStart')} · {drawCost} ☆</>}
      </button>}
    {state?.available && !pending && !locked && points !== undefined && points < cost &&
      <p>{t('drawShortfall', { points: String(cost - points) })} <Link to="/tasks">{t('tasks')}</Link></p>}
    {error !== undefined && <Failure error={error} />}
    {loadError !== undefined && <Failure error={loadError} />}
    {!state && loadError === undefined && <p role="status">{t('common:loading')}</p>}
    <div className="draw-actions">
      {state?.available && <button aria-haspopup="dialog" onClick={() => rules.current?.showModal()}>{t('drawRules')}</button>}
      <button disabled={locked || refreshing} onClick={refresh}>{t('refreshBalances')}</button>
    </div>
    <header><h2>{t('drawRecent')}</h2><Link to="/draw-history">{t('drawAll')} ›</Link></header>
    <DrawRows key={revision} recent />
    {state?.available && <>
      <dialog ref={confirm} aria-labelledby="draw-confirm">
        <h2 id="draw-confirm">{t('drawSpend', { points: drawCost })}</h2>
        <dl className="draw-fields">
          <dt>{t('drawAfter')}</dt><dd>☆ {points !== undefined && points >= cost && String(points - cost)}</dd>
          <dt>{t('drawInto')}</dt><dd>{t('rewardCash')}</dd>
          <dt>{t('drawVersion')}</dt><dd>{state.versionName}</dd>
        </dl>
        <button className="task-primary" disabled={!canDraw} onClick={submit}>{t('drawConfirm')}</button>
        <button onClick={() => confirm.current?.close()}>{t('cancel')}</button>
      </dialog>
      <dialog ref={rules} aria-labelledby="draw-rules">
        <header><h2 id="draw-rules">{t('drawRules')}</h2>
          <button aria-label={t('taskClose')} onClick={() => rules.current?.close()}>×</button>
        </header>
        <table><thead><tr><th>{t('drawPrize')}</th><th>{t('rewardCash')}</th><th>{t('drawProbability')}</th></tr></thead>
          <tbody>{state.prizes.map(prize => <tr key={prize.code}><td><Reels values={prize.symbols} compact />
            {t(`drawPrize_${prize.code}`)}</td><td>${prize.rewardUsd}</td><td>{prize.weight * 100 / drawTotalWeight}%</td></tr>)}</tbody>
        </table>
        <p>{t('drawRuleVersion', { version: state.versionName, rtp: state.rtp })}</p>
        <p>{t('drawNotice')}</p>
        <p>{t('drawCredited', { points: drawCost })}</p>
      </dialog>
    </>}
  </section></TaskScreen>;
}
