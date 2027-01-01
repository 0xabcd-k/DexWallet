import { useEffect, useRef, type ReactNode } from 'react';
import { useBlocker } from 'react-router';
import { useTranslation } from '@dexwallet/i18n';
import type { DrawStateData } from '@dexwallet/api-contract/platform';
import { drawCost, drawTotalWeight } from '../../api/draws';
import { TaskStage } from '../tasks/stage';
import { Reels } from './reels';
import arrow from './icons/arrow.svg';
import confirm from './icons/confirm.svg';
import cost from './icons/cost.svg';
import needed from './icons/needed.svg';
import points from './icons/points.svg';
import remaining from './icons/remaining.svg';
import shortfall from './icons/shortfall.svg';
import spent from './icons/spent.svg';

const pointIcons = { confirm, cost, needed, points, remaining, shortfall, spent };

export function Points({ value, icon = 'spent' }: { value: string | bigint; icon?: keyof typeof pointIcons }) {
  const { t, i18n } = useTranslation();
  const count = BigInt(value).toLocaleString(i18n.resolvedLanguage);
  const star = <img src={pointIcons[icon]} alt={t('taskPoints')} />;
  return <span className="draw-points">{icon === 'cost' && star}{count}{icon !== 'cost' && star}</span>;
}

export function DrawScreen({ title, back, children }: {
  title: string; back: string | (() => void); children: ReactNode;
}) {
  return <main className="task-detail task-journey draw-page">
    <TaskStage title={title} back={back}>{children}</TaskStage>
  </main>;
}

export function DrawPanel({ state, close, submit }: {
  state: DrawStateData; close: () => void; submit: (() => void) | undefined;
}) {
  const { t, i18n } = useTranslation();
  const title = t(submit ? 'drawConfirmTitle' : 'drawRulesTitle');
  const panel = useRef<HTMLElement>(null);
  useEffect(() => { panel.current?.focus({ preventScroll: true }); }, []);
  const blocker = useBlocker(({ historyAction }) => historyAction === 'POP');
  useEffect(() => {
    if (blocker.state === 'blocked') { blocker.reset(); close(); }
  }, [blocker, close]);
  useEffect(() => {
    function cancel(event: KeyboardEvent) { if (event.key === 'Escape') close(); }
    window.addEventListener('keydown', cancel);
    return () => window.removeEventListener('keydown', cancel);
  }, [close]);

  return <DrawScreen title={title} back={close}>
    <section ref={panel} tabIndex={-1} role="dialog" aria-label={title} className="draw-panel">
      {submit ? <>
        <span className="draw-label">{t('drawSpent')}</span>
        <strong className="draw-cost"><Points value={drawCost} icon="confirm" /></strong>
        <div className="draw-comparison">
          <div>{t('drawCurrent')}<strong>{BigInt(state.points).toLocaleString(i18n.resolvedLanguage)}</strong></div>
          <img src={arrow} alt="" />
          <div>{t('drawAfter')}<strong>{(BigInt(state.points) - BigInt(drawCost)).toLocaleString(i18n.resolvedLanguage)}</strong></div>
        </div>
        <p>{t('drawSpend', { points: drawCost })} {t('drawDestination')}</p>
        <small>{t('drawVersion')} · {state.versionName}</small>
        <div className="stage-actions">
          <button className="task-text" onClick={close}>{t('cancel')}</button>
          <button className="task-primary" onClick={submit}>{t('drawConfirm')}</button>
        </div>
      </> : <>
        <h2>{t('drawRulesShort')}</h2>
        <div className="draw-table">
          <table>
            <thead><tr><th>{t('drawPrize')}</th><th>{t('drawDollars')}</th><th>{t('drawProbability')}</th></tr></thead>
            <tbody>{state.prizes.map(prize => <tr key={prize.code}>
              <td><Reels values={prize.symbols} size="mini" />{t(`drawPrize_${prize.code}`)}</td>
              <td>${prize.rewardUsd}</td><td>{prize.weight * 100 / drawTotalWeight}%</td>
            </tr>)}</tbody>
          </table>
        </div>
        <p>{t('drawCredited', { points: drawCost })}</p>
        <small>{t('drawRuleVersion', { version: state.versionName, rtp: percent(state.rtp) })}</small>
        <small>{t('drawNotice')}</small>
        <div className="stage-actions">
          <button className="task-primary" aria-label={t('taskClose')} onClick={close}>{t('drawBack')}</button>
        </div>
      </>}
    </section>
  </DrawScreen>;
}

// Move the decimal point without rounding the published RTP.
function percent(value: string) {
  const [whole, fraction = ''] = value.split('.');
  const digits = fraction.padEnd(2, '0');
  const remainder = digits.slice(2).replace(/0+$/, '');
  return String(BigInt(whole + digits.slice(0, 2))) + (remainder ? '.' + remainder : '') + '%';
}
