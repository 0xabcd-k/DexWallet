import { useEffect, useRef, useState } from 'react';
import { ApiError } from '@dexwallet/api-client';
import { useTranslation } from '@dexwallet/i18n';
import type { WithdrawalChannelData, WithdrawalData } from '@dexwallet/api-contract/platform';
import { solanaTestUSDTPrefix } from '../../api/solana-assets';
import { nativeCatalog } from '../../app/native/local-wallet/bridge';
import { testJettonAsset, testJettonMaster } from '../../app/native/chain-transfer/ton-deposit-asset';
import { nileDepositUSDTContract } from '../../api/tron-assets';
import { getWithdrawal, withdrawalOrder, readWithdrawalChannel, withdrawalNileUSDT } from '../../api/withdrawals';
import { cents } from '../../api/transfers';
import { Failure } from '../../auth/context';
import { AssetPicker } from '../chain-assets/picker';
import { WithdrawalHistory } from './history';
import { withdrawalChoice, withdrawalNetworks } from './channels';
import { AvailableUSD, useManagedWallet, useWithdrawalFunds } from './funding';
import { previewWithdrawal, WithdrawalPreview, type Preview } from './preview';
import { WithdrawalReview, canReplace, sameWithdrawal } from './review';
import '../chain-assets/style.less';
import './style.less';

type Action = 'quote' | 'confirm' | 'cancel' | 'lookup';
type Destination = 'managed' | 'external';
const recoveryKey = (userIdx: string) => 'dexwallet:withdrawal:last:' + userIdx;

export default function AppWithdrawal({ userIdx, onExit }: { userIdx: string; onExit: () => void }) {
  const { t } = useTranslation();
  const [row, setRow] = useState<WithdrawalData>();
  const [previous, setPrevious] = useState<WithdrawalData>();
  const [fromHistory, setFromHistory] = useState(false);
  const [assetId, setAssetId] = useState('');
  const [preview, setPreview] = useState<Preview>();
  const [destination, setDestination] = useState<Destination>('managed');
  const [externalKey, setExternalKey] = useState('');
  const [keyMismatch, setKeyMismatch] = useState(false);
  const [externalAddress, setExternalAddress] = useState('');
  const [total, setTotal] = useState('');
  const [busy, setBusy] = useState(false);
  const [uncertain, setUncertain] = useState(false);
  const [saved, setSaved] = useState<string>();
  const [error, setError] = useState<unknown>();
  const [startupError, setStartupError] = useState<unknown>();
  const [channel, setChannel] = useState<WithdrawalChannelData>();
  const [refresh, setRefresh] = useState(0);
  const [revision, setRevision] = useState(0);
  const active = useRef<AbortController>();
  const key = recoveryKey(userIdx);

  useEffect(() => () => active.current?.abort(), []);
  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    setStartupError(undefined);
    // Recovery remains available even when prices or new withdrawals are disabled.
    function failed(e: unknown) { if (!signal.aborted) setStartupError(e); }
    void nativeCatalog.get({ key }).then(({ value }) => {
      if (!signal.aborted) setSaved(value ?? '');
    }, failed);
    void readWithdrawalChannel(signal).then(c => {
      if (!signal.aborted) setChannel(c);
    }, failed);
    return () => controller.abort();
  }, [key, refresh]);

  const networks = withdrawalNetworks(channel);
  const choice = withdrawalChoice(networks, assetId);
  const managed = destination === 'managed';
  const source = useManagedWallet(userIdx, !!choice && managed && saved === '');
  const account = source.wallet?.accounts.find(a => a.network === choice?.network.account);
  const address = managed ? account?.address ?? '' : externalAddress;
  const ton = choice?.network.account === 'ton-testnet';
  const publicKey = ton ? (managed ? account?.tonPublicKey ?? '' : externalKey) : '';
  const funds = useWithdrawalFunds(networks.length ? channel : undefined, revision);
  const amountProblem = funds.problem(total);
  const canQuote = !!choice && !!address && !amountProblem && saved === '' && !busy && !keyMismatch;

  function changed() {
    setPreview(undefined);
    setError(undefined);
    setKeyMismatch(false);
  }

  async function run(action: Action, idx = row?.idx ?? saved) {
    if (active.current || (uncertain && action !== 'lookup')) return;
    if (action === 'quote' && !canQuote) return;
    const controller = new AbortController();
    const { signal } = controller;
    active.current = controller;
    setBusy(true);
    setError(undefined);
    try {
      let result: WithdrawalData;
      if (action === 'quote') {
        if (!choice) return;
        setPreview(undefined);
        const { asset, network } = choice;
        let expectedRecipient = network.account === 'base' ? address.toLowerCase() : address;
        if (ton) {
          const { matchesTonWithdrawalKey, rawTonWithdrawalAddress } = await import('../../app/native/chain-transfer/ton-withdrawal-address');
          if (signal.aborted) return;
          if (publicKey && !matchesTonWithdrawalKey(address, publicKey)) { setKeyMismatch(true); return; }
          expectedRecipient = rawTonWithdrawalAddress(address);
        }
        if (!asset.payable) {
          const estimate = await previewWithdrawal(asset.id, address, total, publicKey, signal);
          if (!signal.aborted) setPreview(estimate);
          return;
        }
        result = await withdrawalOrder('/quote', signal, {
          assetId: asset.id, recipient: address, totalUsd: total, ...(publicKey ? { publicKey } : {}),
        });
        if (result.status !== 'quoted' || result.assetId !== asset.id || result.recipient !== expectedRecipient ||
            cents(result.totalUsd) !== cents(total)) throw new TypeError('Unexpected withdrawal quote');
        if (signal.aborted) return;
        await nativeCatalog.set({ key, value: result.idx });
        if (signal.aborted) return;
        setSaved(result.idx);
        setFromHistory(false);
        if (previous && (previous.recipient !== result.recipient || previous.totalUsd !== result.totalUsd || previous.assetId !== result.assetId)) {
          setPrevious(undefined);
        }
      } else {
        if (!idx) return;
        if (action === 'lookup') {
          result = await getWithdrawal(idx, signal);
        } else {
          if (!row || idx !== row.idx || idx !== saved) return;
          if (action === 'confirm' && (row.status !== 'quoted' || Date.now() >= row.expiresAt || funds.problem(row.totalUsd))) return;
          const body = action === 'confirm' ? { failureFeeRule: row.failureFeeRule, storageFundingRule: row.storageFundingRule } : {};
          result = await withdrawalOrder('/' + encodeURIComponent(idx) + '/' + action, signal, body, idx);
        }
        if (row && !sameWithdrawal(row, result)) throw new TypeError('Withdrawal terms changed');
        if (signal.aborted) return;
        if (!row) { setFromHistory(true); setPrevious(undefined); }
        if (idx !== saved && !canReplace(result.status)) {
          await nativeCatalog.set({ key, value: idx });
          if (signal.aborted) return;
          setSaved(idx);
        }
      }
      setUncertain(false);
      setRow(result);
      if (result.status !== 'quoted') setRevision(v => v + 1);
    } catch (e) {
      if (signal.aborted) return;
      if (action === 'confirm' && e instanceof ApiError && e.code === 'INSUFFICIENT_BALANCE') {
        // The hold was rejected. Reload available USD before another confirmation.
        funds.retry();
      } else if (action === 'confirm' || action === 'cancel') setUncertain(true);
      setError(e);
    } finally {
      if (!signal.aborted) setBusy(false);
      active.current = undefined;
    }
  }

  async function edit() {
    if (busy || uncertain || !row || (row.status !== 'quoted' && !canReplace(row.status))) return;
    setBusy(true);
    try {
      if (saved) await nativeCatalog.set({ key, value: '' });
      const replace = row.status === 'requote' || row.status === 'expired' || row.status === 'quoted' && Date.now() >= row.expiresAt;
      setPrevious(replace ? row : undefined);
      // A recovered address has no proof of local ownership. Never label it as managed.
      if (fromHistory && (replace || row.status === 'quoted')) {
        const original = withdrawalChoice(networks, row.assetId);
        setDestination('external'); setExternalAddress(original ? row.recipient : ''); setExternalKey('');
        setAssetId(original?.asset.id ?? ''); setTotal(row.totalUsd);
      }
      if (row.status !== 'quoted' && !replace) {
        setTotal(''); setExternalAddress(''); setExternalKey(''); setDestination('managed'); setAssetId('');
      }
      setRow(undefined); setSaved(''); changed();
    } catch (e) { setError(e); }
    finally { setBusy(false); }
  }

  if (row) return <WithdrawalReview row={row} previous={previous} funds={funds} channel={channel} busy={busy} uncertain={uncertain}
    error={error} edit={() => void edit()} exit={onExit} run={action => void run(action)}/>;

  return <>
    {startupError !== undefined && <><Failure error={startupError}/>
      <button className="wd-link" disabled={busy} onClick={() => setRefresh(n => n + 1)}>{t('common:retry')}</button></>}
    {(!channel || saved === undefined) && startupError === undefined && <p role="status">{t('common:loading')}</p>}
    {saved && <div className="wd-pending">
      <small>{t('wdOrder')}</small><bdi>{saved}</bdi>
      <button className="wd-primary" disabled={busy} onClick={() => void run('lookup')}>{t(busy ? 'common:loading' : 'wdOpen')}</button>
    </div>}
    {channel && !networks.length && <p className="wd-notice" role="status">{t('wdUnavailable')}</p>}
    {saved === '' && channel && choice && <>
      <AvailableUSD funds={funds} busy={busy}/>
      <div className="wd-amount">
        <label htmlFor="withdraw-amount">{t('wdAmount')}</label>
        <input id="withdraw-amount" inputMode="decimal" autoComplete="off" maxLength={21} disabled={busy}
          placeholder="0.00" value={total} onChange={e => { changed(); setTotal(e.target.value); }}/>
        <b>USD</b>
        <button type="button" disabled={busy || !funds.maximum} onClick={() => {
          if (funds.maximum) { changed(); setTotal(funds.maximum); }
        }}>{t('wdMax')}</button>
      </div>
      <small>{t('wdLimits', { min: channel.minUsd, max: channel.maxUsd })} {t('wdIncludesFees')}</small>
      {total && amountProblem && amountProblem !== 'wdBalanceMissing' && <p role="alert">{t(amountProblem)}</p>}
      <div className="asset-page">
        <AssetPicker networks={networks} current={choice} disabled={busy} onChange={next => {
          changed(); setAssetId(next.asset.id); setExternalKey('');
        }}/>
      </div>
      {choice.asset.origin === 'test_fixture' && <small className="wd-token">
        {t(choice.network.account === 'solana' ? 'solTokenMint' : 'wdTokenContract')} · {choice.asset.id === testJettonAsset
          ? testJettonMaster : choice.asset.id === withdrawalNileUSDT ? nileDepositUSDTContract : choice.asset.id.slice(solanaTestUSDTPrefix.length)}
      </small>}
      <fieldset className="wd-method" disabled={busy}>
        <legend>{t('wdDestination')}</legend>
        {(['managed', 'external'] as const).map(value => <label key={value}>
          <input type="radio" name="withdraw-destination" checked={destination === value} onChange={() => {
            changed(); setDestination(value);
          }}/>
          {t(value === 'managed' ? 'wdManaged' : 'wdExternal')}
        </label>)}
      </fieldset>
      {managed ? <div className="wd-target">
        {source.loading ? <p role="status">{t('common:loading')}</p> : address ? <>
          <small>{source.wallet?.name}</small><bdi>{address}</bdi>
        </> : <>
          <p role="status">{t('wdNoAddress')}</p>
          {source.error !== undefined && <Failure error={source.error}/>}
          <button type="button" onClick={source.retry}>{t('common:retry')}</button>
        </>}
      </div> : <>
        <label className="wd-field">{t('wdExternalAddress')}
          <textarea rows={2} value={externalAddress} disabled={busy} autoCapitalize="none" autoComplete="off" spellCheck={false}
            onChange={e => { changed(); setExternalAddress(e.target.value.trim()); setExternalKey(''); }}/>
        </label>
        {ton && <label className="wd-field">{t('wdTonPublicKey')}
          <input value={externalKey} disabled={busy} maxLength={64} onChange={e => { changed(); setExternalKey(e.target.value.trim()); }}/>
        </label>}
      </>}
      {keyMismatch && <p role="alert">{t('wdTonKeyMismatch')}</p>}
      <button className="wd-primary" disabled={!canQuote} onClick={() => void run('quote')}>
        {t(busy ? 'common:loading' : choice.asset.payable ? 'wdQuote' : 'wdBasePreview', { symbol: choice.asset.symbol })}
      </button>
      {!choice.asset.payable && <WithdrawalPreview asset={choice.asset} preview={preview}/>}
    </>}
    {error !== undefined && <Failure error={error}/>}
    <WithdrawalHistory revision={revision} {...(saved === '' && !busy ? { onOpen: (r: WithdrawalData) => void run('lookup', r.idx) } : {})}/>
  </>;
}
