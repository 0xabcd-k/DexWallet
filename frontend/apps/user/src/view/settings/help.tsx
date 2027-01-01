import { useLayoutEffect, useState, type MouseEvent } from 'react';
import { Link, useLocation } from 'react-router';
import { postEvent, retrieveLaunchParams, supports } from '@tma.js/bridge';
import { useTranslation } from '@dexwallet/i18n';
import { useAuth } from '../../auth/context';
import { businessIdPattern } from '../records/filters';
import { showAppGuide } from '../transfers/app-download';
import './help.less';

function Questions() {
  const { t } = useTranslation();
  const { user, error, launch } = useAuth();
  const ready = user && !error;
  return <section className="settings-section help-questions">
    <h2>{t('helpQuestions')}</h2>
    <details>
      <summary className="settings-item">{t('helpPayment')}</summary>
      <p>{t('helpPaymentBody')}</p>
      {ready && <div>
        <Link to="/records?view=orders">{t('historyOrders')}</Link>
        <Link to="/records">{t('records')}</Link>
      </div>}
    </details>
    <details>
      <summary className="settings-item">{t('helpRewards')}</summary>
      <p>{t('helpRewardsBody')}</p>
      {ready && <div>
        <Link to="/task-completions">{t('claimResult')}</Link>
        <Link to="/reward-transfer-history">{t('rtHistory')}</Link>
      </div>}
    </details>
    <details>
      <summary className="settings-item">{t('helpAccount')}</summary>
      <p>{t('helpAccountBody')}</p>
    </details>
    <details>
      <summary className="settings-item">{t('helpWallet')}</summary>
      <p>{t(import.meta.env.NATIVE_APP ? 'helpWalletApp' : 'helpWalletBody')}</p>
      {import.meta.env.NATIVE_APP && ready && <div>
        <Link to="/records?view=chain">{t('historyChain')}</Link>
        <Link to="/wallet-connections">{t('nativeWallets')}</Link>
      </div>}
      {launch.mode === 'telegram' && <button type="button" onClick={() => void showAppGuide(t, 'wallet')}>{t('settingsUseApp')}</button>}
    </details>
  </section>;
}

function CopyButton({ text, label }: { text: string; label: string }) {
  const { t } = useTranslation();
  const [result, setResult] = useState<{ value: string; copied: boolean }>();
  async function copy() {
    try {
      await navigator.clipboard.writeText(text);
      setResult({ value: text, copied: true });
    } catch {
      setResult({ value: text, copied: false });
    }
  }
  return <>
    <button type="button" disabled={!text.trim()} onClick={() => void copy()}>{t(label)}</button>
    {result?.value === text && <small role="status">{t(result.copied ? 'copied' : 'helpCopyManual')}</small>}
  </>;
}

function openTelegram(event: MouseEvent<HTMLAnchorElement>) {
  try {
    if (supports('web_app_open_tg_link', retrieveLaunchParams().tgWebAppVersion)) {
      postEvent('web_app_open_tg_link', { path_full: event.currentTarget.pathname });
      event.preventDefault();
    }
  } catch {
    // The direct t.me link is also usable without a Mini App bridge.
  }
}

function Feedback() {
  const { t } = useTranslation();
  const { launch, session, user } = useAuth();
  const { state } = useLocation();
  const [draft, edit] = useState(() => {
    if (!session.credential || state?.generation !== session.generation || typeof state.reference !== 'string') return '';
    const request = state.request === true;
    const valid = request ? /^[A-Za-z0-9_-]{16,64}$/ : businessIdPattern;
    return valid.test(state.reference) ? t(request ? 'recordsRequest' : 'entryBusinessId') + ' · ' + state.reference + '\n' : '';
  });
  const email = import.meta.env.APP_SUPPORT_EMAIL;
  const telegram = import.meta.env.APP_SUPPORT_TELEGRAM;
  return <section className="settings-section help-feedback">
    <h2>{t('helpChannels')}</h2>
    {user?.supportEnabled && <p>{t('helpWithChat')}</p>}
    {(email || telegram || !user?.supportEnabled) && <p>{t(email || telegram ? 'helpSend' : 'helpUnavailable')}</p>}
    {email && <div className="help-contact">
      <a href={`mailto:${email}`} referrerPolicy="no-referrer">
        <strong>{t('email')}</strong><span>{email}</span>
      </a>
      <CopyButton text={email} label="helpCopyEmail"/>
    </div>}
    {telegram && <div className="help-contact">
      <a href={`https://t.me/${telegram}`} target="_blank" rel="noopener noreferrer" referrerPolicy="no-referrer"
        onClick={launch.mode === 'telegram' ? openTelegram : undefined}>
        <strong>{t('telegram')}</strong><span>@{telegram}</span>
      </a>
      <CopyButton text={`@${telegram}`} label="helpCopyTelegram"/>
    </div>}
    <p className="settings-warning">{t('helpPrivacy')}</p>
    <label htmlFor="feedback-draft">{t('helpDraft')}</label>
    <textarea id="feedback-draft" rows={4} value={draft} onChange={e => edit(e.target.value)}
      autoComplete="off" spellCheck={false} placeholder={t('helpPrompt')} aria-describedby="draft-note"/>
    <p id="draft-note">{t('helpLocal')}</p>
    <div className="help-copy"><CopyButton text={draft} label="helpCopy"/></div>
  </section>;
}

export default function Help() {
  const { t } = useTranslation();
  const { session } = useAuth();
  useLayoutEffect(() => { window.scrollTo(0, 0); }, []);
  return <section className="settings-page help-page">
    <h1>{t('helpTitle')}</h1>
    <Questions/>
    <Feedback key={session.generation}/>
  </section>;
}
