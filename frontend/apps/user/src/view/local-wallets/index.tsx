import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { Link, useLocation } from 'react-router';
import { Button } from 'antd-mobile';
import { App } from '@capacitor/app';
import { useTranslation } from '@dexwallet/i18n';
import { RequireAuth, useAuth } from '../../auth/context';
import { nativeVault, nativeCatalog, type NativeWalletVault, type PrivacyState } from '../../app/native/local-wallet/bridge';
import { createWalletRepository, type CatalogPort, type ListedWallet, type WalletRecord } from '../../app/native/local-wallet/repository';
import { createMaterial, deriveAccounts, importMaterial, normalizeWords, WalletError, walletErrorCode, type WalletMaterial, type WalletAccount, type MnemonicScheme, type TonVersion } from '../../app/native/local-wallet/crypto';
import { WalletScreen } from './screen';
import { Addresses, CheckWords, ImportFields, RecoveryWords, Removal, WalletOverviewCard } from './steps';

export default function LocalWallets() {
  const auth = useAuth();
  return <RequireAuth><WalletManager key={auth.session.credential?.idx} userIdx={auth.session.credential?.idx ?? ''}/></RequireAuth>;
}
function WalletTools() {
  const { t } = useTranslation();
  const location = useLocation();
  const state = { from: '/local-wallets', walletSource: location.state };
  return <nav className="wallet-tools" aria-label={t('settingsWallets')}>
    <h2>{t('walletExternalAccess')}</h2>
    <Link to="/wallet-connections" state={state}><strong>{t('walletManageConnection')}</strong><small>{t('walletConnectionHint')}</small></Link>
    <h2>{t('walletToolsHeading')}</h2>
    <Link to="/chain-assets" state={state}><strong>{t('chainAssets')}</strong><small>{t('settingsAssetsBody')}</small></Link>
    <Link to="/sol-supplements" state={state}><strong>{t('supplementTitle')}</strong><small>{t('settingsSupplementBody')}</small></Link>
    <Link to="/sol-surplus" state={state}><strong>{t('surplusTitle')}</strong><small>{t('settingsSurplusBody')}</small></Link>
  </nav>;
}

type Page = 'list' | 'create' | 'import' | 'addresses' | 'backup' | 'remove' | 'recover';
interface Preview { material: WalletMaterial; accounts: WalletAccount[] }
interface Backup extends Preview { record: WalletRecord; phase: 'reveal' | 'check'; positions: number[] }
export function WalletManager({ userIdx, vault = nativeVault, catalog = nativeCatalog }: { userIdx: string; vault?: NativeWalletVault; catalog?: CatalogPort }) {
  const { t } = useTranslation();
  const [token] = useState(() => crypto.randomUUID());
  const repository = useMemo(() => createWalletRepository(userIdx, token, catalog, vault), [userIdx, token, catalog, vault]);
  const [privacy, setPrivacy] = useState<PrivacyState>();
  const [wallets, setWallets] = useState<ListedWallet[]>();
  const [mode, setMode] = useState<Page>('list');
  const [name, setName] = useState('');
  const [words, setWords] = useState('');
  const [scheme, setScheme] = useState<MnemonicScheme>('bip39');
  const [tonVersion, setTonVersion] = useState<TonVersion>('v5r1');
  const [preview, setPreview] = useState<Preview>();
  const [backup, setBackup] = useState<Backup>();
  const [selectedId, setSelectedId] = useState<string>();
  const selected = wallets?.find(record => record.walletId === selectedId);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [notice, setNotice] = useState<string>();
  const lifetime = useRef({ mounted: false, active: false, epoch: 0, busy: false });
  const hideSecrets = useCallback(() => {
    lifetime.current.epoch++; setWords(''); setPreview(undefined); setBackup(undefined);
  }, []);
  function go(page: Page, record?: WalletRecord) {
    hideSecrets(); setError(undefined); setNotice(undefined);
    setSelectedId(record?.walletId); setMode(page);
    if (page === 'list') {
      setName(''); setScheme('bip39'); setTonVersion('v5r1');
    }
  }
  const refresh = useCallback(async () => {
    try {
      const items = await repository.list();
      if (lifetime.current.mounted) setWallets(items);
    } catch (failure) {
      if (lifetime.current.mounted) {
        hideSecrets(); setMode('list'); setSelectedId(undefined); setWallets(undefined);
      }
      throw failure;
    }
  }, [repository, hideSecrets]);
  useEffect(() => {
    const life = lifetime.current; life.mounted = true;
    let active = true;
    let listener: Awaited<ReturnType<NativeWalletVault['addListener']>> | undefined;
    const changed = (state: PrivacyState) => {
      if (!active || state.token !== token) return;
      life.active = state.active; hideSecrets(); setPrivacy(state);
    };
    const visible = () => { if (document.visibilityState === 'hidden') hideSecrets(); };
    document.addEventListener('visibilitychange', visible);
    void (async () => {
      const handle = await vault.addListener('privacyChange', changed);
      if (!active) { await handle.remove(); return; }
      listener = handle;
      const state = await vault.protect({ token });
      if (!active) return;
      changed(state); await refresh();
    })().catch(e => { if (active) setError(walletErrorCode(e)); });
    return () => {
      active = false; life.mounted = false; life.active = false; life.epoch++;
      document.removeEventListener('visibilitychange', visible);
      void listener?.remove();
      void vault.unprotect({ token }).catch(() => {});
    };
  }, [vault, token, refresh, hideSecrets]);
  useLayoutEffect(() => {
    if (privacy?.active) void vault.acknowledge({ token, revision: privacy.revision }).catch(e => setError(walletErrorCode(e)));
  }, [privacy, token, vault]);
  async function run(action?: () => Promise<void>) {
    if (lifetime.current.busy) return;
    lifetime.current.busy = true; setBusy(true); setError(undefined); setNotice(undefined);
    try { await action?.(); }
    catch (e) { if (lifetime.current.mounted) setError(walletErrorCode(e)); }
    finally {
      if (lifetime.current.mounted) {
        try { await refresh(); } catch (e) { setError(walletErrorCode(e)); }
        setBusy(false);
      }
      lifetime.current.busy = false;
    }
  }
  function shown(epoch: number) {
    return lifetime.current.mounted && lifetime.current.active && lifetime.current.epoch === epoch && document.visibilityState !== 'hidden';
  }
  async function save(material: WalletMaterial, accounts: WalletAccount[]) {
    try {
      await repository.save(name, material, accounts);
    } catch (failure) {
      // A missing native reply may still have left a recoverable wallet.
      if (lifetime.current.mounted) {
        if (['VAULT_CANCELLED', 'VAULT_DEVICE_LOCK_REQUIRED'].includes(walletErrorCode(failure))) hideSecrets();
        else go('list');
      }
      throw failure;
    }
    if (lifetime.current.mounted) { go('list'); setNotice('localSaved'); }
  }
  async function create() {
    const epoch = lifetime.current.epoch;
    const material = createMaterial(), accounts = await deriveAccounts(material);
    if (!shown(epoch)) throw new WalletError('LOCAL_VIEW_CLOSED');
    await save(material, accounts);
  }
  async function reviewImport() {
    const epoch = lifetime.current.epoch;
    const material = await importMaterial(words, scheme, tonVersion), accounts = await deriveAccounts(material);
    if (!shown(epoch)) throw new WalletError('LOCAL_VIEW_CLOSED');
    setPreview({ material, accounts }); setWords('');
  }
  async function unlock(record: WalletRecord, reveal: boolean) {
    let epoch = -1;
    const data = await repository.unlock(record, () => {
      epoch = lifetime.current.epoch;
      if (!shown(epoch)) throw new WalletError('LOCAL_VIEW_CLOSED');
    });
    const state = await App.getState();
    if (!state.isActive || !shown(epoch)) throw new WalletError('LOCAL_VIEW_CLOSED');
    if (reveal) setBackup({ ...data, record, phase: 'reveal', positions: [] });
    else if (record.state === 'pending') { go('list'); setNotice('localRecovered'); }
  }
  function startCheck() {
    if (!backup) return;
    const total = backup.material.words.split(' ').length, selected = new Set<number>();
    while (selected.size < 3) selected.add(crypto.getRandomValues(new Uint32Array(1))[0]! % total);
    setError(undefined); setBackup({ ...backup, phase: 'check', positions: [...selected].sort((a, b) => a - b) });
  }
  async function confirmBackup(answers: string[]) {
    if (!backup) return;
    const expected = backup.material.words.split(' ');
    if (!backup.positions.every((position, i) => normalizeWords(answers[i] ?? '') === expected[position])) throw new WalletError('LOCAL_BACKUP_MISMATCH');
    await repository.confirmBackup(backup.record);
    if (lifetime.current.mounted) { go('list'); setNotice('localBackupDone'); }
  }
  const errorKey = error && localErrorKey(error);
  const alert = useRef<HTMLParagraphElement>(null);
  useLayoutEffect(() => {
    if (errorKey) alert.current?.scrollIntoView?.({ block: 'nearest' });
  }, [errorKey]);
  const overview = () => go('list');
  const feedback = <>
    {errorKey && <p ref={alert} className="wallet-reminder" role="alert">{t(errorKey)}</p>}
    {notice && <p className="wallet-reminder" role="status">{t(notice)}</p>}
  </>;

  function screen(title: string, body: ReactNode, back?: () => void) {
    return <WalletScreen key={backup?.phase ?? mode} title={t(title)} busy={busy} back={back}>
      <section className="local-wallets wallet-stack">{body}</section>
    </WalletScreen>;
  }

  if (privacy?.active && wallets && errorKey === 'localLockRequired') {
    async function checkLock() {
      const result = await vault.inspect({ userIdx, walletId: selectedId ?? token });
      if (!result.deviceSecure) throw new WalletError('VAULT_DEVICE_LOCK_REQUIRED');
    }
    return screen('lockTitle', <>
      <small>{t('lockLabel')}</small>
      <h2>{t('lockSetup')}</h2>
      <p role="alert">{t('localLockRequired')}</p>
      <Button color="primary" disabled={busy} onClick={() => void vault.openSecuritySettings().catch(e => setError(walletErrorCode(e)))}>
        {t('lockSettings')}
      </Button>
      <Button disabled={busy} onClick={() => void run(checkLock)}>{t('lockCheck')}</Button>
      <small>{t('lockMethod')}</small>
    </>, overview);
  }
  if (privacy?.active && wallets && (mode === 'create' || mode === 'import')) {
    const creating = mode === 'create';
    if (preview) return screen('addressReview', <>
      <Addresses accounts={preview.accounts} scheme={preview.material.scheme} tonVersion={preview.material.tonVersion}/>
      <small>{t('localPreviewHint')}</small>
      <Button color="primary" disabled={busy} onClick={() => void run(() => save(preview.material, preview.accounts))}>{t('localConfirmImport')}</Button>
      <Button disabled={busy} onClick={hideSecrets}>{t('localEditImport')}</Button>
    </>, hideSecrets);
    if (errorKey === 'localInvalidMnemonic') {
      const edit = () => setError(undefined);
      return screen('localImport', <>
        <small>{t('localScheme')}</small>
        <h2>{t('invalidPhraseTitle')}</h2>
        <p>{t(scheme === 'bip39' ? 'localBip39' : 'localTonNative')} · TON {tonVersion.toUpperCase()}</p>
        {feedback}
        <Button color="primary" disabled={busy} onClick={edit}>{t('editWalletInput')}</Button>
      </>, edit);
    }
    if (!wallets.length) return screen(creating ? 'localCreate' : 'localImport', <>
      {creating && <>
        <small>{t('walletAccess')}</small>
        <h2>{t('backupPrepare')}</h2>
        <p>{t('localCreateHint')}</p>
        <div className="wallet-panel">
          <div className="wallet-row"><span>{t('nativeNetwork')}</span><bdi>TON / Base / Solana / TRON</bdi></div>
          <div className="wallet-row"><span>{t('localMnemonic')}</span><bdi>{t('createWordCount')}</bdi></div>
        </div>
      </>}
      {feedback}
      <label className="wallet-field">{t('localName')}
        <input maxLength={40} value={name} onChange={e => setName(e.target.value)} disabled={busy} autoComplete="off"/>
      </label>
      {creating ? <>
        <p className="wallet-reminder">{t('backupSafety')}</p>
        <small>{t('lockMethod')}</small>
        <Button color="primary" disabled={busy || !name.trim()} onClick={() => void run(create)}>{t('localCreateSave')}</Button>
        <Button disabled={busy} onClick={() => go('import')}>{t('importInstead')}</Button>
      </> : <>
        <ImportFields {...{ scheme, setScheme, tonVersion, setTonVersion, words, setWords, busy }}/>
        <Button color="primary" disabled={busy || !words.trim() || !name.trim()} onClick={() => void run(reviewImport)}>{t('localPreview')}</Button>
      </>}
      <Button disabled={busy} onClick={overview}>{t('localCancel')}</Button>
    </>, overview);
  }
  if (privacy?.active && selected) {
    const remove = () => go('remove', selected);
    if (mode === 'remove') return screen('localRemove', <>
      {feedback}
      <Removal record={selected} busy={busy} cancel={overview} remove={() => void run(async () => {
        await repository.remove(selected);
        if (lifetime.current.mounted) { overview(); setNotice('localRemoved'); }
      })}/>
    </>, overview);
    if (mode === 'addresses') return screen('walletYourAddresses', <>
      {feedback}
      <Addresses accounts={selected.accounts} scheme={selected.scheme} tonVersion={selected.tonVersion}/>
      {selected.available && selected.state === 'ready' && !selected.accounts.find(a => a.network === 'ton-testnet')?.tonPublicKey &&
        <Button disabled={busy} onClick={() => void run(() => unlock(selected, false))}>{t('localShowTonKey')}</Button>}
    </>, overview);
    if (!selected.available || errorKey === 'localKeyUnavailable' || errorKey === 'localSecretDamaged') {
      return screen('unreadableWallet', <>
        <small>{t('walletAccess')} · <bdi>{selected.name}</bdi></small>
        <h2>{t('recoveryHelp')}</h2>
        {errorKey ? feedback : <p>{t('localMissing')}</p>}
        <p className="wallet-reminder">{t('restoreAfterRemoval')}</p>
        <Button disabled={busy} onClick={remove}>{t('localRemove')}</Button>
        <Button disabled={busy} onClick={overview}>{t('back')}</Button>
      </>, overview);
    }
    if (mode === 'recover' && selected.state === 'pending') return screen('reviewSave', <>
      <small>{t('walletAccess')} · <bdi>{selected.name}</bdi></small>
      <h2>{t('reviewSaveTitle')}</h2>
      <p>{t('localPending')}</p>
      <p className="wallet-reminder">{t('reviewSaveOnly')}</p>
      {feedback}
      <Button color="primary" disabled={busy} onClick={() => void run(() => unlock(selected, false))}>{t('localRecover')}</Button>
      <Button disabled={busy} onClick={overview}>{t('backToWallet')}</Button>
    </>, overview);
    if (mode === 'backup' && selected.state === 'ready') {
      const reveal = () => { hideSecrets(); void run(() => unlock(selected, true)); };
      if (backup?.phase === 'check') return screen('backupCheckTitle', <>
        {feedback}
        <CheckWords positions={backup.positions} busy={busy} confirm={answers => void run(() => confirmBackup(answers))} review={reveal}/>
      </>, overview);
      if (backup) return screen('localBackup', <RecoveryWords words={backup.material.words} next={startCheck} busy={busy} hide={overview}/>, overview);
      return screen('localBackup', <>
        <small><bdi>{selected.name}</bdi> · TON {selected.tonVersion.toUpperCase()}</small>
        <h2>{t('backupOnPaper')}</h2>
        <p>{t('backupSafety')}</p>
        <div className="wallet-panel"><strong>{t('backupInOrderHint')}</strong><p>{t('backupCheckThree')}</p></div>
        <p className="wallet-reminder">{t('backupPrivacy')}</p>
        {feedback}
        <Button color="primary" disabled={busy} onClick={reveal}>{t('backupUnlock')}</Button>
        <Button disabled={busy} onClick={overview}>{t('backupLater')}</Button>
      </>, overview);
    }
  }
  return screen('settingsWallets', <>
    <small>{t('walletAccess')}</small>
    {feedback}
    {!privacy && !error && <p role="status">{t('localProtecting')}</p>}
    {privacy?.active && !wallets && !error && <p role="status">{t('common:loading')}</p>}
    {privacy?.active && wallets?.length === 0 && <>
      <h2>{t('walletPrepare')}</h2>
      <p>{t('walletPrepareHint')}</p>
      <Button color="primary" disabled={busy} onClick={() => go('create')}>{t('localCreate')}</Button>
      <Button disabled={busy} onClick={() => go('import')}>{t('localImport')}</Button>
      <p className="wallet-reminder">{t('walletDeviceOnly')}</p>
    </>}
    {privacy?.active && wallets?.map(record =>
      <WalletOverviewCard key={record.walletId} record={record} busy={busy} open={page => go(page, record)}/>)}
    {!busy && <WalletTools/>}
    {privacy?.active && <Button disabled={busy} onClick={() => void run()}>{t('localRefresh')}</Button>}
  </>);
}

export function localErrorKey(code: string): string {
  if (code === 'VAULT_CANCELLED') return 'localCancelled';
  if (code === 'VAULT_SETTINGS_UNAVAILABLE') return 'lockSettingsUnavailable';
  if (code === 'VAULT_DEVICE_LOCK_REQUIRED') return 'localLockRequired';
  if (code === 'VAULT_KEY_UNAVAILABLE') return 'localKeyUnavailable';
  if (code === 'VAULT_CORRUPTED' || code === 'LOCAL_INVALID_SECRET') return 'localSecretDamaged';
  if (code === 'LOCAL_INVALID_MNEMONIC') return 'localInvalidMnemonic';
  if (code === 'LOCAL_DUPLICATE' || code === 'VAULT_EXISTS') return 'localDuplicate';
  if (code === 'LOCAL_BACKUP_MISMATCH') return 'localBackupMismatch';
  if (code === 'LOCAL_CATALOG_CORRUPTED') return 'localCatalogDamaged';
  if (code === 'LOCAL_VIEW_CLOSED' || code === 'VAULT_INTERRUPTED') return 'localClosed';
  if (code === 'LOCAL_NAME_REQUIRED') return 'localNameRequired';
  return 'localFailed';
}
