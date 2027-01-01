import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from 'react';
import { useOverlayBack } from '../../app/payment-navigation';
import { Link, useLocation } from 'react-router';
import { useTranslation } from '@dexwallet/i18n';
import { useAuth } from '../../auth/context';
import { useChat } from './use-chat';
import './style.less';

function Headset() {
  return <svg aria-hidden="true" viewBox="0 0 24 24">
    <path d="M3 13v-1a9 9 0 0 1 18 0v4a5 5 0 0 1-5 5h-3"/>
    <rect x="3" y="11" width="4.5" height="7" rx="2"/>
    <rect x="16.5" y="11" width="4.5" height="7" rx="2"/>
    <path d="M11 21h2"/>
  </svg>;
}

function Panel({ close, children }: { close: () => void; children: ReactNode }) {
  const { t } = useTranslation();
  const dialog = useRef<HTMLDialogElement>(null);
  useOverlayBack();
  useLayoutEffect(() => {
    const node = dialog.current!;
    node.showModal();
    return () => node.close();
  }, []);
  return <dialog className="support-panel" ref={dialog} aria-labelledby="support-title"
    onKeyDown={event => { if (event.key === 'Escape') event.stopPropagation(); }}
    onCancel={close} onClick={event => { if (event.target === event.currentTarget) close(); }}>
    <div className="support-inner">
      <header>
        <Headset/><h2 id="support-title">{t('supportTitle')}</h2>
        <button data-support-close aria-label={t('supportMinimize')} onClick={close}>
          <svg aria-hidden="true" viewBox="0 0 24 24"><path d="m6 9 6 6 6-6"/></svg>
        </button>
      </header>
      {children}
    </div>
  </dialog>;
}

function Messages({ chat }: { chat: ReturnType<typeof useChat> }) {
  const { t, i18n } = useTranslation();
  const list = useRef<HTMLDivElement>(null);
  const nearEnd = useRef(true);
  const previous = useRef<{ height: number; top: number }>();
  const last = chat.thread?.messages.at(-1);
  function onScroll() {
    const node = list.current!;
    nearEnd.current = node.scrollHeight - node.scrollTop - node.clientHeight < 32;
    if (nearEnd.current && last) chat.markSeen(last.idx);
  }
  useEffect(() => {
    const node = list.current!;
    if (previous.current && !chat.older) {
      const { height, top } = previous.current;
      node.scrollTop = top + node.scrollHeight - height;
      previous.current = undefined;
    } else if (!chat.older && (nearEnd.current || last?.sender === 'customer')) {
      node.scrollTop = node.scrollHeight;
      if (last) chat.markSeen(last.idx);
    }
  }, [last?.idx, chat.older]);
  const date = new Intl.DateTimeFormat(i18n.resolvedLanguage, { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' });
  return <>
    <div className="support-thread" role="log" aria-label={t('supportTitle')} ref={list} onScroll={onScroll}>
      {chat.thread?.more && <button className="support-earlier" disabled={chat.older} onClick={() => {
        previous.current = { height: list.current!.scrollHeight, top: list.current!.scrollTop };
        void chat.loadEarlier();
      }}>{t('supportEarlier')}</button>}
      {!chat.thread && !chat.error && <p role="status">{t('common:loading')}</p>}
      {chat.thread?.messages.length === 0 && <div className="support-empty">
        <Headset/><strong>{t('supportWelcome')}</strong><p>{t('supportHint')}</p>
      </div>}
      {chat.thread?.messages.map(m => <div key={m.idx} className={'support-msg ' + m.sender}>
        <div dir="auto">{m.content}</div>
        <time dateTime={new Date(m.createdAt).toISOString()}>{m.sender === 'agent' && t('supportTitle') + ' · '}{date.format(m.createdAt)}</time>
      </div>)}
      {chat.thread?.resolved && <p role="status">{t('supportResolved')}</p>}
    </div>
    {chat.error && <p role="alert">{t('supportHistoryError')} <button onClick={chat.refresh}>{t('supportRefresh')}</button></p>}
    <form onSubmit={event => { event.preventDefault(); void chat.send(); }}>
      <p>{t('helpPrivacy')}</p>
      {chat.failed && <p role="alert">{t('supportFailed')}</p>}
      {chat.tooLong && <p role="alert">{t('supportLong')}</p>}
      <div>
        <textarea rows={2} value={chat.draft} onChange={event => chat.setDraft(event.target.value)}
          readOnly={chat.sending} aria-label={t('supportText')} placeholder={t('supportText')} autoComplete="off" spellCheck={false}/>
        <button type="submit" disabled={!chat.canSend} aria-label={t(chat.failed ? 'supportRetrySend' : 'supportSend')}>
          <svg aria-hidden="true" viewBox="0 0 24 24">{chat.failed
            ? <path d="M20 11a8 8 0 1 0-2 6M20 4v7h-7"/>
            : <path d="M12 20V4m-7 7 7-7 7 7"/>}</svg>
        </button>
      </div>
    </form>
  </>;
}

export default function SupportWidget() {
  const { t } = useTranslation();
  const { user, session, loading } = useAuth();
  const { pathname, search } = useLocation();
  const [open, setOpen] = useState(false);
  const close = () => setOpen(false);
  const account = session.credential;
  const chat = useChat(open, account ? account.issuer + ':' + account.idx : undefined, !!user?.supportEnabled);
  const login = pathname === '/login' ? pathname + search : '/login?returnTo=' + encodeURIComponent(pathname + search);
  return <>
    <button className="support-fab" aria-haspopup="dialog" aria-expanded={open}
      aria-label={t(chat.unread ? 'supportNew' : 'supportOpen')} onClick={() => setOpen(true)}>
      <Headset/><span>{t('supportOpen')}</span>{chat.unread && <i/>}
    </button>
    {open && <Panel close={close}>
      {!account ? <div className="support-empty"><p>{t('supportSignIn')}</p><Link to={login} onClick={close}>{t('signIn')}</Link></div>
        : loading ? <p role="status">{t('common:loading')}</p>
        : user?.supportEnabled ? <Messages chat={chat}/>
        : <div className="support-empty"><p>{t('supportOffline')}</p><Link to="/settings/help" onClick={close}>{t('helpTitle')}</Link></div>}
    </Panel>}
  </>;
}
