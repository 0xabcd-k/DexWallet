import { useEffect, useRef, useState } from 'react';
import { Link } from 'react-router';
import { ApiError } from '@dexwallet/api-client';
import { useTranslation } from '@dexwallet/i18n';
import type { DrawStateData, DrawRequest, DrawResultData } from '@dexwallet/api-contract/platform';
import { getDrawState, createDraw, drawByRequest, drawCost, verifyDrawReceipt } from '../../api/draws';
import { Failure, useAuth } from '../../auth/context';
import { readDraw, prepareDraw, clearDraw } from './pending';
import { DrawPanel, DrawScreen, Points } from './screen';
import credited from './icons/credited.svg';
import rulesIcon from './icons/rules.svg';
import historyIcon from './icons/all.svg';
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
  const { t } = useTranslation();
  const userIdx = useAuth().session.credential!.idx;
  const [state, setState] = useState<DrawStateData>();
  const [revision, setRevision] = useState(0);
  const [loadError, setLoadError] = useState<unknown>();
  const [error, setError] = useState<unknown>();
  const [pending, setPending] = useState<DrawRequest>();
  const [result, setResult] = useState<DrawResultData>();
  const [animate, setAnimate] = useState(false);
  const [operationType, setOperationType] = useState<'new' | 'recover'>();
  const busy = !!operationType;
  const [panel, setPanel] = useState<'confirm' | 'rules'>();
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
    verifyDrawReceipt(data, request, state);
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
  async function run(type: 'new' | 'recover', work: (controller: AbortController) => Promise<void>) {
    if (operation.current && !operation.current.signal.aborted) return;
    const controller = new AbortController(); operation.current = controller; setOperationType(type); setError(undefined);
    try { await work(controller); } catch (e) { if (!controller.signal.aborted) setError(e); }
    finally { if (!controller.signal.aborted) setOperationType(undefined); controller.abort(); }
  }

  const cost = BigInt(drawCost);
  const points = state ? BigInt(state.points) : undefined;
  const locked = busy || animate;
  const canDraw = state?.available && !locked && !pending && !result && !refreshing && points !== undefined && points >= cost;
  const settled = result && !animate ? result : undefined;
  const showRules = state?.available && (!settled || settled.versionIdx === state.versionIdx);
  const phase = animate ? 'drawSpinning' : busy ? 'drawSending' : settled ? 'drawSettled' : 'drawReady';

  function submit() {
    setPanel(undefined);
    if (!canDraw || !state) return;
    void run('new', async controller => {
      const saved = await prepareDraw(userIdx, state.versionIdx);
      if (controller.signal.aborted) return;
      setPending(saved.request);
      if (!saved.existing) await execute(saved.request, 'new', controller);
    });
  }

  const failures = <>
    {error !== undefined && <Failure error={error} />}
    {loadError !== undefined && <Failure error={loadError} />}
  </>;
  const history = <Link className="task-primary" to="/draw-history">{t('drawViewHistory')}</Link>;
  const refreshButton = <button className="task-text" disabled={locked || refreshing} onClick={refresh}>{t('refreshBalances')}</button>;

  if (pending && operationType !== 'new') {
    return <DrawScreen title={t('drawResult')} back="/rewards">
      <h2 className="draw-headline" role="status">{t(busy ? 'drawSending' : 'drawCheckNeeded')}</h2>
      <p>{t('drawPending')}</p>
      <dl className="draw-fields">
        <dt>{t('drawInput')}</dt><dd><Points value={drawCost} /></dd>
      </dl>
      {error !== undefined && <Failure error={error} />}
      <div className="stage-actions">
        <div className="draw-tools">
          <button className="task-text" disabled={busy} onClick={() => void run('recover', c => execute(pending, 'retry', c))}>{t('drawRetry')}</button>
          <Link to="/draw-history">{t('drawViewHistory')}</Link>
        </div>
        <button className="task-primary" disabled={busy} onClick={() => void run('recover', c => execute(pending, 'lookup', c))}>{t('drawLookup')}</button>
      </div>
    </DrawScreen>;
  }

  if (!result && !state?.available) {
    return <DrawScreen title={t('drawTitle')} back="/rewards">
      {state ? <>
        <h2 className="draw-headline">{t('drawUnavailable')}</h2>
        <p>{t('drawPausedHint')}</p>
      </> : refreshing && <p role="status">{t('common:loading')}</p>}
      {failures}
      <div className="stage-actions">{refreshButton}{history}</div>
    </DrawScreen>;
  }
  if (!result && points !== undefined && points < cost) {
    return <DrawScreen title={t('drawTitle')} back="/rewards">
      <div className="draw-shortfall">
        <span className="draw-label">{t('drawNotEnough')}</span>
        <h2>{t('drawMissing')} <Points value={cost - points} icon="shortfall" /></h2>
        <p>{t('drawRequired')} <Points value={cost} icon="needed" /></p>
      </div>
      <dl className="draw-fields">
        <dt>{t('drawCurrent')}</dt><dd><Points value={points} /></dd>
        <dt>{t('drawRequired')}</dt><dd><Points value={cost} /></dd>
      </dl>
      {failures}
      <div className="stage-actions">
        <div className="draw-tools">{refreshButton}<Link to="/draw-history">{t('drawViewHistory')}</Link></div>
        <Link className="task-primary" to="/tasks" state={{ from: '/draws' }}>{t('drawTasks')}</Link>
      </div>
    </DrawScreen>;
  }

  if (panel && state?.available && (panel === 'rules' || canDraw)) {
    return <DrawPanel state={state} close={() => setPanel(undefined)} submit={panel === 'confirm' ? submit : undefined} />;
  }

  return <DrawScreen title={t(settled ? 'drawResult' : 'drawTitle')} back={settled ? () => setResult(undefined) : '/rewards'}>
    <section className="draw-play" aria-label={t('drawMachine')}>
      <header className="draw-summary">
        <div>
          <span className="draw-label">{t(settled ? 'drawWon' : 'drawAvailable')}</span>
          {settled ? <div className="draw-win">
            <strong>+${settled.rewardUsd}</strong>
            {!refreshing && points !== undefined && <small>{t('drawRemaining')} <Points value={points} icon="remaining" /></small>}
          </div> : <strong>{points !== undefined && <Points value={points} icon="points" />}</strong>}
        </div>
        {showRules && <button className="draw-rules" aria-label={t('drawRules')} disabled={locked || refreshing}
          aria-haspopup="dialog" onClick={() => setPanel('rules')}>{t('drawRulesShort')}<img alt="" src={rulesIcon} /></button>}
      </header>
      <div className={settled ? 'draw-cabinet settled' : 'draw-cabinet'}>
        <header><h2>{t('drawMachine')}</h2><span role="status">{t(phase)}</span></header>
        <Reels values={result?.symbols} spinning={animate} />
        <div className="draw-lights" aria-hidden="true"><i/><i/><i/></div>
        <div className="draw-readout" aria-live="polite">
          {settled ? <Link to={`/draws/${settled.idx}`} state={{ from: '/draws' }} aria-label={t('drawRecord')}>
            <strong>{t(`drawPrize_${settled.prizeCode}`)}</strong>
            <span><img alt="" src={credited} />{t('drawCreditedTo')}</span>
          </Link> : locked ? <strong>···</strong> : state?.available && <>
            <span>{t('drawRange')}</span><strong>{prizeRange(state)}</strong>
          </>}
        </div>
      </div>
      {settled ? history : <button type="button" className="task-primary draw-submit" disabled={!canDraw} aria-haspopup="dialog"
        aria-label={locked ? t(phase) : t('drawOnce', { points: drawCost })} onClick={() => setPanel('confirm')}>
        {locked ? t(phase) : <>{t('drawStart')}<Points value={cost} icon="cost" /></>}
      </button>}
    </section>
    {failures}
    <header className="draw-section">
      <h2>{t('drawRecent')}</h2><Link to="/draw-history">{t('drawAll')}<img alt="" src={historyIcon} /></Link>
    </header>
    {!locked && <DrawRows key={revision} recent />}
    <div className="draw-tools">
      {state && !refreshing && <Link to="/records?kind=reward_usd" state={{ from: '/draws' }}>{t('rewardCash')} ${state.rewardUsd}</Link>}
      {refreshButton}
    </div>
  </DrawScreen>;
}
