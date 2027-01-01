import { useEffect, useLayoutEffect, useRef, type ReactNode } from 'react';
import { Link, useBlocker, useLocation } from 'react-router';
import { useTranslation } from '@dexwallet/i18n';
import type { TaskData } from '@dexwallet/api-contract/platform';
import { useAuth } from '../../auth/context';
import { Avatar } from './avatar';
import backIcon from './icons/back.svg';
import { taskSource } from './visit';
import './stage.less';

// Keep the task list cursor when a receipt is opened through the completion history.
export function useTaskOrigin() {
  const location = useLocation();
  return { from: location.pathname + location.search, taskParent: location.state };
}

export function TaskStage({ title, children, back }: { title?: string; children: ReactNode; back?: string | (() => void) | undefined }) {
  const { t } = useTranslation();
  const { user } = useAuth();
  const location = useLocation();
  const source = taskSource(location.state);
  const from = back ?? source;
  const name = user?.nickname || t('defaultNickname');
  const stage = useRef<HTMLElement>(null);
  useLayoutEffect(() => {
    stage.current?.closest('main')?.scrollTo(0, 0);
  }, [title, location.key]);
  return <section ref={stage} className={title ? 'task-stage' : 'task-stage poster-stage'}>
    <header className="stage-header">
      {typeof from === 'function'
        ? <button type="button" onClick={from} aria-label={t('back')} className="stage-back task-text"><img src={backIcon} alt="" /></button>
        : from && <Link to={from} state={location.state?.taskParent ?? location.state?.returnState} replace aria-label={t('back')} className="stage-back"><img src={backIcon} alt="" /></Link>}
      {title && <h1>{title}</h1>}
      <Link to="/settings" state={{ from: location.pathname + location.search, taskSource: source }}
        className="stage-account" aria-label={t('common:settings')}>
        {!title && <div><strong>{name}</strong><small>idx {user?.idx}</small></div>}
        <Avatar key={user?.avatarUrl} name={name} url={user?.avatarUrl} />
      </Link>
    </header>
    {children}
  </section>;
}

// Confirmation and rules occupy the current screen. Back dismisses them without leaving the form.
export function StagePanel({ title, className, close, children }: {
  title: string; className: string; close: () => void; children: ReactNode;
}) {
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

  return <section ref={panel} tabIndex={-1} role="dialog" aria-label={title} className={className}>
    {children}
  </section>;
}

export function TaskCard({ task, status, tone }: {
  task: TaskData; status: string; tone?: 'success' | 'danger' | 'muted' | undefined;
}) {
  const { t } = useTranslation();
  return <div className="stage-card task-identity">
    <div><span>{t('taskChannel')}</span><span className={`stage-tag ${tone ?? ''}`}>{status}</span></div>
    <h2>{task.title}</h2>
    <p>{task.description}</p>
  </div>;
}

export function RewardLines({ usd, points, progress }: { usd: string; points: string; progress: string }) {
  const { t, i18n } = useTranslation();
  const count = (value: string) => BigInt(value).toLocaleString(i18n.resolvedLanguage);
  return <dl className="task-amounts">
    {usd !== '0.00' && <><dt>{t('rewardCash')}</dt><dd>${usd}</dd></>}
    {points !== '0' && <><dt>{t('taskPoints')}</dt><dd>★ {count(points)}</dd></>}
    {progress !== '0' && <><dt>{t('claimProDelta')}</dt><dd>+{count(progress)}</dd></>}
  </dl>;
}
