import { useState, type ClipboardEvent } from 'react';
import { Button } from 'antd-mobile';
import { useTranslation } from '@dexwallet/i18n';
import type { ListedWallet } from '../../app/native/local-wallet/repository';
import type { MnemonicScheme, TonVersion, WalletAccount } from '../../app/native/local-wallet/crypto';

function blockCopy(event: ClipboardEvent) { event.preventDefault(); }
const privateInput = {
  autoComplete: 'off', autoCapitalize: 'none', autoCorrect: 'off', spellCheck: false,
  onCopy: blockCopy, onCut: blockCopy, 'data-private': true,
};

export function WalletOverviewCard({ record, busy, open }: {
  record: ListedWallet; busy: boolean; open: (page: 'backup' | 'addresses' | 'remove' | 'recover') => void;
}) {
  const { t } = useTranslation();
  const ready = record.available && record.state === 'ready';
  const status = !record.available ? 'localMissing' : !ready ? 'localPending' : record.backedUp ? 'localBackedUp' : 'localNeedsBackup';
  return <article className="wallet-stack">
    <div className="wallet-panel">
      <h3 dir="auto">{record.name}</h3>
      <p className={ready && record.backedUp ? 'wallet-verified' : 'wallet-attention'}>{t(status)}</p>
      <small>{t(record.scheme === 'bip39' ? 'localBip39' : 'localTonNative')} · TON {record.tonVersion.toUpperCase()}</small>
    </div>
    {ready ? <div className="wallet-panel wallet-row">
      <div><strong>{t('localBackup')}</strong><small>{t(record.backedUp ? 'backupRevisit' : 'backupSoon')}</small></div>
      <Button disabled={busy} aria-label={t('localBackup')} onClick={() => open('backup')}>{t(record.backedUp ? 'walletView' : 'backupGo')}</Button>
    </div> : <Button disabled={busy} onClick={() => open('recover')}>{t(record.available ? 'localRecover' : 'recoveryHelp')}</Button>}
    <div className="wallet-panel wallet-row">
      <div><strong>{t('walletYourAddresses')}</strong><small>{t('firstAccountAddresses')}</small></div>
      <Button disabled={busy} aria-label={t('walletYourAddresses')} onClick={() => open('addresses')}>{t('walletView')}</Button>
    </div>
    <Button disabled={busy} onClick={() => open('remove')}>{t('localRemove')}</Button>
    <small>{t('removeAccessOnly')}</small>
  </article>;
}

export function ImportFields({ scheme, setScheme, tonVersion, setTonVersion, words, setWords, busy }: {
  scheme: MnemonicScheme; setScheme: (scheme: MnemonicScheme) => void;
  tonVersion: TonVersion; setTonVersion: (version: TonVersion) => void;
  words: string; setWords: (value: string) => void; busy: boolean;
}) {
  const { t } = useTranslation();
  return <>
    <fieldset disabled={busy} className="wallet-stack" aria-label={t('localScheme')}>
      {(['bip39', 'ton'] as const).map(type => <label className="wallet-choice" key={type}>
        <span>{t(type === 'ton' ? 'phraseTon' : 'phraseGeneral')}</span>
        <input type="radio" name="scheme" value={type} checked={type === scheme} onChange={() => setScheme(type)}/>
        <small>{t(type === 'ton' ? 'phraseTonLimit' : 'phraseGeneralLimit')}</small>
      </label>)}
    </fieldset>
    <label className="wallet-field">{t('localMnemonic')}
      <textarea {...privateInput} rows={4} maxLength={512} placeholder={t('phraseInOrder')} dir="ltr"
        value={words} onChange={e => setWords(e.target.value)} disabled={busy}/>
    </label>
    <label className="wallet-panel wallet-row">
      <span>{t('localTonVersion')}</span>
      <select value={tonVersion} disabled={busy} onChange={e => setTonVersion(e.target.value === 'v4r2' ? 'v4r2' : 'v5r1')}>
        <option value="v5r1">V5R1</option><option value="v4r2">V4R2</option>
      </select>
    </label>
    <small>{t('localImportLimits')}</small>
  </>;
}

export function Addresses({ accounts, scheme, tonVersion }: {
  accounts: WalletAccount[]; scheme: MnemonicScheme; tonVersion: TonVersion;
}) {
  const { t } = useTranslation();
  return <>
    <small>{t(scheme === 'bip39' ? 'localBip39' : 'localTonNative')} · TON {tonVersion.toUpperCase()}</small>
    <dl className="wallet-stack local-addresses">
      {accounts.map(account => <div className="wallet-panel" key={account.network}>
        <dt>{t(`localNetwork_${account.network}`)}{account.network.startsWith('ton-') && ' · ' + tonVersion.toUpperCase()}</dt>
        <dd dir="ltr" data-testid={`address-${account.network}`}>{account.address}</dd>
        <dd>{account.path === 'ton-native' ? t('localTonDerivation') : account.path}</dd>
        {account.tonPublicKey && <><dt>{t('localTonPublicKey')}</dt><dd dir="ltr">{account.tonPublicKey}</dd></>}
      </div>)}
    </dl>
  </>;
}

export function RecoveryWords({ words, next, hide, busy }: {
  words: string; next: () => void; hide: () => void; busy: boolean;
}) {
  const { t } = useTranslation();
  const list = words.split(' ');
  return <>
    <small>{t('backupInOrder', { count: list.length })}</small>
    <ol className="mnemonic-words" dir="ltr" data-private="true" onCopy={blockCopy} onContextMenu={e => e.preventDefault()}>
      {list.map((word, i) => <li key={i}>{word}</li>)}
    </ol>
    <small>{t('backupNoShare')}</small>
    <Button color="primary" disabled={busy} onClick={next}>{t('localStartCheck')}</Button>
    <Button disabled={busy} onClick={hide}>{t('localHide')}</Button>
  </>;
}

export function CheckWords({ positions, busy, confirm, review }: {
  positions: number[]; busy: boolean; confirm: (answers: string[]) => void; review: () => void;
}) {
  const { t } = useTranslation();
  const [answers, setAnswers] = useState<string[]>([]);
  return <form className="wallet-stack" autoComplete="off" onSubmit={e => { e.preventDefault(); confirm(answers); }}>
    <small>{t('localConfirmBackup')}</small>
    <h2>{t('backupPositions')}</h2>
    <p>{t('localCheckHint')}</p>
    {positions.map((position, i) => <label key={position} className="wallet-field">
      {t('localWordNumber', { number: position + 1 })}
      <input {...privateInput} dir="ltr" disabled={busy} value={answers[i] ?? ''} onChange={e => {
        const next = [...answers]; next[i] = e.target.value; setAnswers(next);
      }}/>
    </label>)}
    <Button color="primary" type="submit" disabled={busy || positions.some((_, i) => !answers[i]?.trim())}>{t('localConfirmBackup')}</Button>
    <Button type="button" disabled={busy} onClick={review}>{t('backupReview')}</Button>
  </form>;
}

export function Removal({ record, busy, cancel, remove }: {
  record: ListedWallet; busy: boolean; cancel: () => void; remove: () => void;
}) {
  const { t } = useTranslation();
  const [accepted, setAccepted] = useState(false);
  return <>
    <small><bdi>{record.name}</bdi> · TON {record.tonVersion.toUpperCase()}</small>
    <h2>{t('removeTitle')}</h2>
    <p>{t('removeAccessOnly')}</p>
    <p className="wallet-reminder">{t('removeBackupRisk')}</p>
    <label className="wallet-choice">
      <span>{t('localRemoveAccept')}</span>
      <input type="checkbox" checked={accepted} disabled={busy} onChange={e => setAccepted(e.target.checked)}/>
      <small>{t('removeRestore')}</small>
    </label>
    <Button color="primary" disabled={busy || !accepted} onClick={() => { setAccepted(false); remove(); }}>{t('localConfirmRemove')}</Button>
    <Button disabled={busy} onClick={cancel}>{t('localCancel')}</Button>
  </>;
}
