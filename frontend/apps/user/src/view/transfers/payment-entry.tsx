import { lazy, Suspense, useEffect, useRef, useState } from 'react';
import { Button, Dialog, Popup } from 'antd-mobile';
import { useNavigate } from 'react-router';
import { ApiError } from '@dexwallet/api-client';
import type { CurrentUserData } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { cents, resolveTarget } from '../../api/transfers';
import { CHAIN_RECEIVE_PREFIX, isChainInput, receiveFields } from '../../app/chain-intent';
import { orderLinkToken } from '../../app/order-link';
import { isReceiveTarget } from '../../app/telegram/bootstrap';
import { Failure } from '../../auth/context';
import { session } from '../../auth/session';
import { showAppGuide } from './app-download';
import { Scanner } from './scanner';
import './payment-entry.less';

const NativeForm = import.meta.env.NATIVE_APP ? lazy(() => import('../chain-transfer')) : undefined;
const accountID = /^0\d{16,19}$/;
type Destination = { kind: 'order'; code: string; token: string } | { kind: 'chain'; code: string }
  | { kind: 'account'; user: CurrentUserData };

function invalidTarget(error: unknown) {
  return error instanceof ApiError && ['TRANSFER_RECIPIENT_UNAVAILABLE', 'INVALID_ARGUMENT', 'NOT_FOUND'].includes(error.code ?? '');
}

// Only recognize navigation hints here. Pass the original URL, including its
// origin and path, to the corresponding service for authoritative validation.
async function destination(code: string, signal: AbortSignal): Promise<Destination | undefined> {
  if (!code || code.length > 2048) return;
  if (code.startsWith(CHAIN_RECEIVE_PREFIX) && !receiveFields(code)) return;
  if (isChainInput(code)) return { kind: 'chain', code };
  const token = orderLinkToken(code);
  if (token) return { kind: 'order', code, token };
  if (!accountID.test(code) && !isReceiveTarget(code) &&
    !/^https?:\/\/[^\s?#]+(?:#\/pay\?code=|\?startapp=)[A-Za-z0-9_-]+$/.test(code)) return;
  try {
    const user = await resolveTarget(accountID.test(code) ? { recipientIdx: code } : { receiveCode: code }, session.capture(), signal);
    return { kind: 'account', user };
  } catch (e) {
    if (!invalidTarget(e)) throw e;
  }
}

export function TransferTabs({ chain, select, disabled }: { chain: boolean; select: (next: boolean) => void; disabled: boolean }) {
  const { t } = useTranslation();
  return <div className="pay-tabs" role="tablist" aria-label={t('manualTransfer')}>
    <button type="button" role="tab" disabled={disabled} aria-selected={!chain} onClick={() => select(false)}>{t('transferBalance')}</button>
    <button type="button" role="tab" disabled={disabled} aria-selected={chain} onClick={() => select(true)}>{t('transferChain')}</button>
  </div>;
}

export function PaymentEntry({ code, manual, busy, review, chainFunding }: {
  code: string; manual: boolean; busy: boolean; chainFunding: boolean; review: (target: CurrentUserData, amount: string) => void;
}) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const [form, setForm] = useState(manual || !!code);
  const [chain, setChain] = useState(false);
  const [request, setRequest] = useState('');
  const [recipient, setRecipient] = useState('');
  const [amount, setAmount] = useState('');
  const [target, setTarget] = useState<CurrentUserData>();
  const [lookupError, setLookupError] = useState<unknown>();
  const [revision, setRevision] = useState(0);
  const [pasting, setPasting] = useState(false);
  const [text, setText] = useState('');
  const [choices, setChoices] = useState<Destination[]>([]);
  const [reading, setReading] = useState(false);
  const [readError, setReadError] = useState<unknown>();
  const [blocked, setBlocked] = useState(false);
  const read = useRef<AbortController>();
  const clipboard = useRef(0);
  const idx = recipient.trim();
  const valid = target && target.idx === idx && (cents(amount) ?? 0n) > 0n;
  const disabled = busy || reading;

  useEffect(() => {
    if (!form || !accountID.test(idx) || target || chain) return;
    const controller = new AbortController();
    const timer = window.setTimeout(() => {
      void resolveTarget({ recipientIdx: idx }, session.capture(), controller.signal).then(user => {
        if (!controller.signal.aborted) setTarget(user);
      }, error => { if (!controller.signal.aborted) setLookupError(error); });
    }, 250);
    return () => { clearTimeout(timer); controller.abort(); };
  }, [idx, target, chain, form, revision]);

  function selectChain(next: boolean) {
    if (next && !NativeForm) {
      setBlocked(true);
      void showAppGuide(t, 'pay').finally(() => setBlocked(false));
    } else setChain(next);
  }

  function choose(value: Destination) {
    setChoices([]);
    switch (value.kind) {
      case 'order':
        void navigate('/checkout/' + value.token, { state: { orderCode: value.code } });
        break;
      case 'chain':
        if (NativeForm) { setForm(true); setRequest(value.code); }
        selectChain(true);
        break;
      case 'account':
        setRecipient(value.user.idx); setTarget(value.user); setLookupError(undefined);
        setAmount(''); setChain(false); setForm(true);
    }
  }

  async function identify(values: string[]) {
    read.current?.abort();
    const controller = new AbortController();
    read.current = controller;
    setReading(true); setReadError(undefined);
    try {
      const results = await Promise.all([...new Set(values.map(v => v.trim()))].map(value => destination(value, controller.signal)));
      if (controller.signal.aborted) return;
      const found = results.filter((item): item is Destination => !!item);
      if (!found.length) {
        setBlocked(true);
        await Dialog.alert({ title: t('unknownCode'), content: t('unknownCodeHelp'), confirmText: t(form ? 'settingsDismiss' : 'rescan') });
        setBlocked(false);
      } else {
        if (NativeForm || found[0]?.kind !== 'chain' || found.length > 1) setPasting(false);
        if (found.length === 1) choose(found[0]!);
        else setChoices(found);
      }
    } catch (e) {
      if (!controller.signal.aborted) setReadError(e);
    } finally { if (!controller.signal.aborted) setReading(false); }
  }

  useEffect(() => {
    if (code) void identify([code]);
    return () => { read.current?.abort(); clipboard.current++; };
  }, [code]);

  function paste() {
    const version = ++clipboard.current;
    setText(''); setPasting(true); setReadError(undefined);
    void navigator.clipboard?.readText?.().then(value => {
      if (clipboard.current === version) setText(value.trim());
    }).catch(() => { /* The editable field remains available without permission. */ });
  }
  function closePaste() {
    clipboard.current++; read.current?.abort(); setReading(false); setReadError(undefined); setPasting(false);
  }
  const paused = blocked || pasting || reading || !!choices.length || readError !== undefined;
  return <>
    {reading && <p role="status">{t('common:loading')}</p>}
    {readError !== undefined && !pasting && <><Failure error={readError}/><Button onClick={() => {
      if (code) void identify([code]); else setReadError(undefined);
    }}>{t('common:retry')}</Button></>}
    {!form ? <Scanner onScan={values => void identify(values)} paused={paused} onPaste={paste} onManual={() => {
      setReadError(undefined); void navigate('/pay?manual=1', { state: { from: '/pay' } });
    }}/> : <>
      <TransferTabs chain={chain} select={selectChain} disabled={disabled}/>
      {chain && NativeForm ? <Suspense fallback={<p role="status">{t('common:loading')}</p>}>
        <NativeForm embeddedRequest={request}/>
      </Suspense> : <form className="pay-fields" onSubmit={e => {
        e.preventDefault();
        if (valid && !disabled) review(target, amount);
      }}>
        <label htmlFor="transfer-target">{t('payRecipient')}</label>
        <div className="pay-field">
          <input id="transfer-target" inputMode="numeric" autoComplete="off" value={recipient} disabled={disabled}
            aria-label={t('recipientIdx')} placeholder={t('recipientPlaceholder')}
            onPaste={e => {
              const value = e.clipboardData.getData('text').trim();
              if (value && !/^\d+$/.test(value)) {
                e.preventDefault(); setRecipient(''); setTarget(undefined); setLookupError(undefined); void identify([value]);
              }
            }}
            onChange={e => { setRecipient(e.target.value); setTarget(undefined); setLookupError(undefined); }}/>
          <button type="button" disabled={disabled} onClick={paste}>{t('payPaste')}</button>
        </div>
        {target ? <p role="status" className="pay-recipient">{t('payFound', { name: target.nickname || t('defaultNickname') })}</p>
          : lookupError !== undefined ? invalidTarget(lookupError) ? <p role="alert">{t('payNotFound')}</p> : <>
            <Failure error={lookupError}/><Button onClick={() => { setLookupError(undefined); setRevision(n => n + 1); }}>{t('common:retry')}</Button>
          </> : accountID.test(idx) && <p role="status">{t('common:loading')}</p>}
        <label htmlFor="transfer-amount">{t(chainFunding ? 'beneficiaryGross' : 'payAmount')}</label>
        <div className="pay-field">
          <input id="transfer-amount" inputMode="decimal" autoComplete="off" aria-label={t(chainFunding ? 'beneficiaryGross' : 'transferAmount')}
            placeholder="0.00" disabled={disabled} value={amount} onChange={e => setAmount(e.target.value)}/>
          <strong>USD</strong>
        </div>
        {amount && !cents(amount) && <p role="alert">{t('invalidTransferAmount')}</p>}
        <p className="pay-hint">{t('payNextHint')}</p>
        <button className="pay-next" type="submit" disabled={!valid || disabled}>{t('payNext')}</button>
      </form>}
      <button className="pay-rescan" type="button" disabled={disabled} onClick={() => {
        if (manual || code) void navigate('/pay', { replace: true });
        else {
          setForm(false); setChain(false); setRequest(''); setRecipient(''); setTarget(undefined);
          setLookupError(undefined); setReadError(undefined); setAmount('');
        }
      }}>{t('rescan')}</button>
    </>}
    <Popup visible={pasting} onMaskClick={closePaste} bodyClassName="pay-panel">
      <form role="dialog" aria-label={t('pasteTarget')} onSubmit={e => { e.preventDefault(); if (text.trim() && !reading) void identify([text]); }}>
        <h2>{t('pasteTarget')}</h2>
        <textarea aria-label={t('receiveLink')} placeholder={t('pasteHint')} value={text} disabled={reading}
          onChange={e => { clipboard.current++; setText(e.target.value); }}/>
        {readError !== undefined && <Failure error={readError}/>}
        <button className="pay-next" type="submit" disabled={reading || !text.trim()}>{t('payNext')}</button>
        <button type="button" onClick={closePaste}>{t('cancel')}</button>
      </form>
    </Popup>
    <Popup visible={!!choices.length} onMaskClick={() => setChoices([])} bodyClassName="pay-panel">
      <div role="dialog" aria-label={t('chooseCode')}>
        <h2>{t('chooseCode')}</h2><p>{t('codeCount', { count: choices.length })}</p>
        {choices.map((choice, index) => <button key={index} className="pay-choice" type="button" onClick={() => choose(choice)}>
          <strong>{t(choice.kind === 'account' ? 'transferBalance' : choice.kind === 'chain' ? 'transferChain' : 'orderCheckout')}</strong>
          <bdi>{choice.kind === 'account' ? (choice.user.nickname || t('defaultNickname')) + ' · ' + choice.user.idx :
            choice.kind === 'chain' ? choice.code : choice.token}</bdi>
        </button>)}
        <button type="button" onClick={() => setChoices([])}>{t('cancel')}</button>
      </div>
    </Popup>
  </>;
}
