import { useEffect, useRef, useState } from 'react';
import { Link, useLocation } from 'react-router';
import type { TaskInvitationData } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { createInvitation } from '../../api/task-rewards';
import { Failure, useAuth } from '../../auth/context';
import inviteIcon from './icons/reward-invite.svg';

function invitationLink(invite: TaskInvitationData, telegram: boolean) {
  if (telegram && invite.telegramUrl) return invite.telegramUrl;
  if (invite.url) return invite.url;
  // Only a browser has a shareable web origin. A packaged WebView points at its own local server.
  if (import.meta.env.NATIVE_APP) return invite.telegramUrl;
  const target = new URL(window.location.href);
  target.search = '';
  target.hash = `/tasks/${invite.taskIdx}?invitationIdx=${invite.idx}`;
  return target.href;
}

export function TaskInvite({ idx, title, compact = false, disabled = false }: {
  idx: string; title: string; compact?: boolean; disabled?: boolean;
}) {
  const { t } = useTranslation();
  const { launch, session } = useAuth();
  const location = useLocation();
  const modal = useRef<HTMLDialogElement>(null);
  const input = useRef<HTMLInputElement>(null);
  const request = useRef<AbortController>();
  const [link, setLink] = useState<string>();
  const [error, setError] = useState<unknown>();
  const [copy, setCopy] = useState<'ready' | 'copied' | 'manual'>('ready');
  useEffect(() => () => request.current?.abort(), []);

  async function open() {
    if (request.current || disabled) return;
    const controller = new AbortController();
    request.current = controller;
    setLink(undefined); setError(undefined); setCopy('ready');
    modal.current?.showModal();
    try {
      const invite = await createInvitation(idx, controller.signal);
      if (controller.signal.aborted) return;
      if (invite.taskIdx !== idx || invite.inviterIdx !== session.credential?.idx || !/^0\d{16,19}$/.test(invite.idx)) {
        throw new Error('Mismatched task invitation');
      }
      setLink(invitationLink(invite, launch.mode === 'telegram'));
    } catch (failure) {
      if (!controller.signal.aborted) setError(failure);
    }
  }

  async function copyLink() {
    const controller = request.current;
    if (!link || !controller) return;
    try {
      await navigator.clipboard.writeText(link);
      if (!controller.signal.aborted) setCopy('copied');
    } catch {
      if (controller.signal.aborted) return;
      input.current?.focus();
      input.current?.select();
      setCopy('manual');
    }
  }

  return <>
    <button className="task-invite" disabled={disabled} aria-haspopup="dialog" onClick={() => void open()}>
      {compact ? <img src={inviteIcon} alt="" width="12" height="12" /> : <span aria-hidden="true">★</span>}
      {t(compact ? 'taskInvite' : 'claimCreateInvite')}
    </button>
    <dialog className="task-share" ref={modal} aria-label={t('claimInviteLink')} onClose={() => {
      request.current?.abort(); request.current = undefined;
    }}>
      <header><strong>{t('claimInviteLink')}</strong>
        <button aria-label={t('taskClose')} onClick={() => modal.current?.close()}>×</button>
      </header>
      <h2>{title}</h2>
      <p>{t('taskLinkNote')}</p>
      {error !== undefined ? <Failure error={error} /> : link === undefined ? <p role="status">{t('common:loading')}</p> : link ? <>
        <input ref={input} aria-label={t('claimInviteLink')} value={link} readOnly onFocus={event => event.currentTarget.select()} />
        <button className="share-copy" onClick={() => void copyLink()}>{t(copy === 'copied' ? 'copied' : 'copyLink')}</button>
        {copy === 'manual' && <p role="status">{t('taskCopyManual')}</p>}
      </> : <p role="status">{t('taskShareUnavailable')}</p>}
      <Link to="/invitations" state={{ from: location.pathname + location.search }}>{t('inviteResults')}</Link>
    </dialog>
  </>;
}
