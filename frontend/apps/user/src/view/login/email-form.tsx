import { useEffect, useRef, useState } from 'react';
import { Button } from 'antd-mobile';
import { useTranslation } from '@dexwallet/i18n';
import type { EmailLoginRequest, ChallengeData } from '@dexwallet/api-contract/platform';
import { authenticate, sendEmail } from '../../api/account';
import { Failure } from '../../auth/context';
import { approveIdentity } from './identity-impact';
import { session } from '../../auth/session';

const CODE_RESEND_MS = 60_000;

const CODE_LENGTH = 6;

function CodeInput({ value, change, disabled }: { value: string; change: (code: string) => void; disabled: boolean }) {
  const { t } = useTranslation();
  const [caret, setCaret] = useState(0);
  return <div className="code-cells">
    {Array.from({ length: CODE_LENGTH }, (_, i) =>
      <span key={i} aria-hidden="true" data-active={i === Math.min(caret, CODE_LENGTH - 1)}>{value[i] || '—'}</span>)}
    <input id="email-code" aria-label={t('verificationCode')} value={value} autoFocus
      onChange={event => {
        const code = event.target.value.replace(/\D/g, '').slice(0, CODE_LENGTH);
        change(code);
        setCaret(event.target.selectionStart ?? code.length);
      }}
      onClick={event => {
        // Align touch selection with the six visible cells, including when editing a full code.
        const input = event.currentTarget;
        const bounds = input.getBoundingClientRect();
        const index = Math.min(value.length, Math.floor((event.clientX - bounds.left) * CODE_LENGTH / bounds.width));
        if (index >= 0 && index < CODE_LENGTH) input.setSelectionRange(index, Math.min(index + 1, value.length));
      }}
      onSelect={event => setCaret(event.currentTarget.selectionStart ?? value.length)}
      inputMode="numeric" autoComplete="one-time-code" disabled={disabled}/>
  </div>;
}

interface EmailProps {
  onPending?: (pending: boolean) => void;
  onChallenge?: (open: boolean) => void;
  purpose?: 'bind' | 'replace';
  onSuccess: () => void;
}

export default function EmailForm({ purpose, onSuccess, onPending, onChallenge }: EmailProps) {
  const { t, i18n } = useTranslation();
  const [email, setEmail] = useState(''); const [code, setCode] = useState('');
  const [challenge, setChallenge] = useState<(ChallengeData & { email: string; sentAt: number }) | undefined>();
  const [now, setNow] = useState(Date.now()); const [busy, setBusy] = useState(false); const [error, setError] = useState<unknown>();
  const active = useRef(true);
  useEffect(() => { active.current = true; return () => { active.current = false; }; }, []);
  useEffect(() => { if (!challenge) return; const timer = window.setInterval(() => setNow(Date.now()), 1000); return () => clearInterval(timer); }, [challenge]);
  const remaining = Math.max(0, Math.ceil(((challenge?.sentAt ?? 0) + CODE_RESEND_MS - now) / 1000));
  const expired = !!challenge && challenge.expiresAt * 1000 <= now;
  async function send() {
    if (busy || remaining > 0 || !email.trim()) return;
    setBusy(true); setError(undefined);
    try {
      const address = email.trim(); const locale = i18n.resolvedLanguage === 'zh-CN' ? 'zh-CN' : 'en';
      const result = await sendEmail(purpose ? { email: address, locale, purpose } : { email: address, locale });
      if (!active.current) return;
      setChallenge({ ...result, email: address, sentAt: Date.now() }); setCode(''); setNow(Date.now()); onChallenge?.(true);
    } catch (failure) { if (active.current) setError(failure); } finally { if (active.current) setBusy(false); }
  }
  async function verify() {
    if (busy || !challenge || challenge.expiresAt * 1000 <= Date.now() || code.length !== CODE_LENGTH) return;
    onPending?.(true); setBusy(true); setError(undefined);
    try {
      const input: EmailLoginRequest = { email: challenge.email, challenge: challenge.challenge, code };
      const ticket = purpose ? session.capture() : await session.begin(session.capture());
      if (!ticket) return;
      const approval = purpose ? await approveIdentity({ identity: 'email', purpose, email: input.email }, ticket, t) : undefined;
      if (!active.current || (purpose && !approval)) return;
      await authenticate('email', purpose ? { ...input, purpose, ...approval! } : input, ticket);
      if (active.current) onSuccess();
    }
    catch (failure) { if (active.current) setError(failure); } finally { if (active.current) { onPending?.(false); setBusy(false); } }
  }
  return <form className={challenge ? 'auth-form auth-code' : 'auth-form'} onSubmit={event => {
    event.preventDefault();
    void (challenge ? verify() : send());
  }}>
    {challenge ? <>
      {!purpose && <h2>{t('checkEmail')}</h2>}
      <p role="status">{t('codeSent', { email: challenge.email })}</p>
      <div className="code-heading">
        <label htmlFor="email-code">{t('codeLabel')}</label>
        <Button type="button" disabled={busy} onClick={() => {
          setChallenge(undefined); setCode(''); setError(undefined); onChallenge?.(false);
        }}>{t('changeEmail')}</Button>
      </div>
      <CodeInput key={challenge.challenge} value={code} change={next => { setCode(next); setError(undefined); }} disabled={busy || expired} />
      {!expired && error !== undefined && <Failure error={error}/>}
      {expired ? <p role="alert">{t('codeExpired')}</p> : <p className="muted">{t(error ? 'codeRules' : 'codeHint')}</p>}
      <Button className="code-resend" type="button" disabled={busy || remaining > 0} onClick={() => { void send(); }}>
        {remaining ? t('resendIn', { count: remaining }) : t('resendCode')}
      </Button>
      <Button color="primary" type="submit" loading={busy} disabled={busy || code.length !== CODE_LENGTH || expired}>
        {t(purpose ? 'confirmBinding' : 'signIn')}
      </Button>
    </> : <>
      <label htmlFor="email-address">{t('email')}</label>
      <input id="email-address" type="email" value={email} maxLength={512} autoComplete="email" disabled={busy}
        onChange={event => { setEmail(event.target.value); setError(undefined); }}/>
      <Button color="primary" type="submit" loading={busy} disabled={busy || !email.trim()}>{t('sendCode')}</Button>
      {error !== undefined && <Failure error={error}/>}
    </>}
  </form>;
}
