import { useEffect, useRef, useState } from 'react';
import { Button } from 'antd-mobile';
import { useTranslation } from '@dexwallet/i18n';
import type { WithdrawalChannelData, WithdrawalData } from '@dexwallet/api-contract/platform';
import { solanaTestUSDTPrefix } from '../../api/solana-assets';
import { nativeCatalog } from '../../app/native/local-wallet/bridge';
import { nativeTonAsset, testJettonAsset, testJettonMaster } from '../../app/native/chain-transfer/ton-deposit-asset';
import { nileDepositUSDTContract } from '../../api/tron-assets';
import { jettonSuccessRule, withdrawalOrder, readWithdrawalChannel, previewTonWithdrawal, previewTonUsdtWithdrawal, previewBaseWithdrawal, previewNileWithdrawal, withdrawalNileTRX, withdrawalNileUSDT, withdrawalBaseUSDC, withdrawalBaseETH, withdrawalSOL, withdrawalUSDC } from '../../api/withdrawals';
import { Failure } from '../../auth/context';
import { WithdrawalReceipt, WithdrawalHistory } from './history';

type Action = 'quote' | 'confirm' | 'cancel' | 'lookup';
const validTotal = /^(0|[1-9]\d{0,17})(\.\d{1,2})?$/;

function canConfirm(asset: string, channel?: WithdrawalChannelData) {
  if (!channel) return false;
  switch (asset) {
    case nativeTonAsset: return channel.tonEnabled;
    case testJettonAsset: return channel.tonUsdtEnabled;
    case withdrawalNileUSDT: return channel.nileUsdtEnabled;
    case withdrawalNileTRX: return channel.nileTrxEnabled;
    case withdrawalBaseUSDC: return channel.baseUsdcEnabled;
    case withdrawalBaseETH: return channel.baseEthEnabled;
    case withdrawalSOL: return channel.available;
    case withdrawalUSDC: return channel.available && channel.usdcEnabled;
    default: return channel.available && asset === channel.testUsdtAssetId;
  }
}

export default function AppWithdrawal({ userIdx, onChanged }: { userIdx: string; onChanged: () => void }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const [row, setRow] = useState<WithdrawalData>();
  const [asset, setAsset] = useState(withdrawalSOL);
  type Preview = Awaited<ReturnType<typeof previewBaseWithdrawal>> & Partial<Pick<Awaited<ReturnType<typeof previewTonWithdrawal>>, 'ton'>> & Partial<Pick<Awaited<ReturnType<typeof previewTonUsdtWithdrawal>>, 'jetton'>>;
  const [preview, setPreview] = useState<Preview>();
  const [publicKey, setPublicKey] = useState('');
  const [keyMismatch, setKeyMismatch] = useState(false);
  const [address, setAddress] = useState('');
  const [total, setTotal] = useState('');
  const [busy, setBusy] = useState(false);
  const [known, setKnown] = useState(false);
  const [saved, setSaved] = useState('');
  const [error, setError] = useState<unknown>();
  const [channel, setChannel] = useState<WithdrawalChannelData>();
  const [now, setNow] = useState(Date.now);
  const [revision, setRevision] = useState(0);
  const active = useRef<AbortController>();
  const key = 'dexwallet:withdrawal:last:' + userIdx;

  useEffect(() => () => active.current?.abort(), []);
  useEffect(() => {
    if (!open) return;
    const controller = new AbortController();
    const { signal } = controller;
    setError(undefined);
    // Load recovery information even when the channel is currently disabled.
    nativeCatalog.get({ key }).then(({ value }) => {
      if (!signal.aborted) { setSaved(value ?? ''); setKnown(true); }
    }, e => { if (!signal.aborted) setError(e); });
    readWithdrawalChannel(signal).then(c => {
      if (!signal.aborted) {
        setChannel(c);
        setPreview(undefined);
        setAsset(prior => {
          if (prior === nativeTonAsset && c.tonPreviewEnabled || prior === testJettonAsset && c.tonUsdtPreviewEnabled) return prior;
          if (prior === withdrawalNileUSDT && c.nileUsdtEnabled) return prior;
          if (prior === withdrawalNileTRX && c.nileTrxPreviewEnabled) return prior;
          if (prior === withdrawalBaseUSDC && c.baseUsdcPreviewEnabled) return prior;
          if (!c.available) {
            if (c.baseUsdcEnabled && !c.baseEthEnabled) return withdrawalBaseUSDC;
            if (c.nileUsdtEnabled && !c.baseEthEnabled && !c.nileTrxEnabled) return withdrawalNileUSDT;
            if (c.baseEthPreviewEnabled) return withdrawalBaseETH;
            if (c.baseUsdcPreviewEnabled) return withdrawalBaseUSDC;
            if (c.nileTrxPreviewEnabled) return withdrawalNileTRX;
            return c.tonPreviewEnabled ? nativeTonAsset : withdrawalSOL;
          }
          if (prior === nativeTonAsset || prior === testJettonAsset || prior === withdrawalNileUSDT || prior === withdrawalNileTRX || prior === withdrawalBaseUSDC || prior === withdrawalBaseETH && !c.baseEthPreviewEnabled || prior === withdrawalUSDC && !c.usdcEnabled ||
              prior.startsWith(solanaTestUSDTPrefix) && prior !== c.testUsdtAssetId) return withdrawalSOL;
          return prior;
        });
      }
    }, e => { if (!signal.aborted) setError(e); });
    return () => controller.abort();
  }, [key, open]);
  useEffect(() => {
    const expiry = row?.status === 'quoted' ? row.expiresAt : preview?.expiresAt;
    if (!expiry) return;
    const update = () => setNow(Date.now());
    update();
    const timer = setTimeout(update, Math.max(0, expiry - Date.now()));
    document.addEventListener('visibilitychange', update);
    return () => { clearTimeout(timer); document.removeEventListener('visibilitychange', update); };
  }, [row, preview]);

  const base = asset === withdrawalBaseETH || asset === withdrawalBaseUSDC;
  const nileToken = asset === withdrawalNileUSDT;
  const nile = nileToken || asset === withdrawalNileTRX;
  const jetton = asset === testJettonAsset;
  const ton = asset === nativeTonAsset || jetton;
  const previewChannel = channel?.tonPreviewEnabled || channel?.baseEthPreviewEnabled || channel?.baseUsdcPreviewEnabled || channel?.nileTrxPreviewEnabled;
  const previewOnly = (jetton ? !channel?.tonUsdtEnabled : ton && !channel?.tonEnabled) || asset === withdrawalNileTRX && !channel?.nileTrxEnabled || asset === withdrawalBaseUSDC && !channel?.baseUsdcEnabled || asset === withdrawalBaseETH && !channel?.baseEthEnabled;
  const payoutSymbol = jetton ? 'USDT' : ton ? 'TON' : nileToken ? 'USDT' : nile ? 'TRX' : asset === withdrawalBaseUSDC ? 'USDC' : 'ETH';
  const feeSymbol = ton ? 'TON' : nile ? 'TRX' : 'ETH';

  async function run(action: Action, idx = row?.idx ?? saved) {
    if (active.current) return;
    const controller = new AbortController();
    const { signal } = controller;
    active.current = controller;
    setBusy(true);
    setError(undefined);
    try {
      let expectedRecipient = base ? address.toLowerCase() : address;
      if (action === 'quote' && ton) {
        const { matchesTonWithdrawalKey, rawTonWithdrawalAddress } = await import('../../app/native/chain-transfer/ton-withdrawal-address');
        if (publicKey && !matchesTonWithdrawalKey(address, publicKey)) { if (!signal.aborted) setKeyMismatch(true); return; }
        if (!previewOnly) expectedRecipient = rawTonWithdrawalAddress(address);
      }
      if (action === 'quote' && previewOnly) {
        setPreview(undefined);
        const estimate = base ? await previewBaseWithdrawal(asset, address, total, signal)
          : jetton ? await previewTonUsdtWithdrawal(address, total, publicKey, signal)
          : ton ? await previewTonWithdrawal(address, total, publicKey, signal)
          : await previewNileWithdrawal(address, total, signal);
        if (!signal.aborted) setPreview(estimate);
        return;
      }
      let result: WithdrawalData;
      if (action === 'quote') {
        result = await withdrawalOrder('/quote', signal, { assetId: asset, recipient: address, totalUsd: total, ...(ton && publicKey ? {publicKey} : {}) });
        const [dollars, cents = ''] = total.split('.');
        if (result.status !== 'quoted' || result.assetId !== asset || result.recipient !== expectedRecipient || result.totalUsd !== dollars + '.' + cents.padEnd(2, '0')) {
          throw new TypeError('Unexpected withdrawal quote');
        }
        if (signal.aborted) return;
        await nativeCatalog.set({ key, value: result.idx });
        if (!signal.aborted) setSaved(result.idx);
      } else {
        const path = '/' + encodeURIComponent(idx);
        result = action === 'lookup' ? await withdrawalOrder(path, signal, undefined, idx)
          : await withdrawalOrder(path + '/' + action, signal, action === 'confirm' ? { failureFeeRule: row?.failureFeeRule, storageFundingRule: row?.storageFundingRule } : {}, idx);
      }
      if (signal.aborted) return;
      setRow(result);
      if (result.status !== 'quoted') {
        onChanged();
        setRevision(v => v + 1);
      }
    } catch (e) { if (!signal.aborted) setError(e); }
    finally { if (!signal.aborted) setBusy(false); active.current = undefined; }
  }

  async function reset() {
    setBusy(true);
    try {
      await nativeCatalog.set({ key, value: '' });
      setRow(undefined);
      setSaved('');
      setError(undefined);
    } catch (e) { setError(e); }
    finally { setBusy(false); }
  }

  return <>
    <Button block onClick={() => setOpen(!open)}>{t('wdTitle')}</Button>
    {open && <section>
      {error !== undefined && <Failure error={error}/>}
      {channel && !channel.available && !previewChannel && <p role="status">{t('wdUnavailable')}</p>}
      {!row && !saved && channel && (channel.available || previewChannel) && <>
        <p>{t('wdLimits', { min: channel.minUsd, max: channel.maxUsd })}</p>
        {channel.usdcEnabled || channel.testUsdtAssetId || previewChannel ? <label>{t('wdAsset')}<select value={asset} disabled={busy} onChange={e => { setPreview(undefined); setAsset(e.target.value); setPublicKey(''); setKeyMismatch(false); setError(undefined); }}>
          {channel.available && <option value={withdrawalSOL}>{t('wdNetwork', {symbol:'SOL'})}</option>}
          {channel.tonUsdtPreviewEnabled && <option value={testJettonAsset}>{t('wdTonUSDTNetwork')}</option>}
          {channel.tonPreviewEnabled && <option value={nativeTonAsset}>{t('wdTonNetwork')}</option>}
          {channel.nileUsdtEnabled && <option value={withdrawalNileUSDT}>{t('wdNileUsdtNetwork')}</option>}
          {channel.nileTrxPreviewEnabled && <option value={withdrawalNileTRX}>{t('wdNileNetwork')}</option>}
          {channel.baseEthPreviewEnabled && <option value={withdrawalBaseETH}>{t('wdBaseNetwork')}</option>}
          {channel.baseUsdcPreviewEnabled && <option value={withdrawalBaseUSDC}>{t('wdBaseUsdcNetwork')}</option>}
          {channel.usdcEnabled && <option value={withdrawalUSDC}>{t('wdNetwork', {symbol:'USDC'})}</option>}
          {channel.testUsdtAssetId && <option value={channel.testUsdtAssetId}>{t('wdNetwork', {symbol:'USDT'})}</option>}
        </select></label> : <p>{t('wdNetwork', {symbol:'SOL'})}</p>}
        {jetton && <p>{t('wdTokenContract')} · {testJettonMaster}</p>}
        {nileToken && <p>{t('wdTokenContract')} · {nileDepositUSDTContract}</p>}
        {asset === channel.testUsdtAssetId && <p>{t('solTokenMint')} · {asset.slice(solanaTestUSDTPrefix.length)}</p>}
        <label>{t('wdRecipient')}<input value={address} disabled={busy} onChange={e => { setPreview(undefined); setAddress(e.target.value.trim()); setKeyMismatch(false); }}/></label>
        {ton && <>
          <label>{t('wdTonPublicKey')}<input value={publicKey} disabled={busy} maxLength={64} onChange={e => { setPublicKey(e.target.value.trim()); setPreview(undefined); setKeyMismatch(false); }}/></label>
          {keyMismatch && <p role="alert">{t('wdTonKeyMismatch')}</p>}
        </>}
        <label>{t(base || nile || ton ? 'wdBaseTotal' : 'wdTotal')}<input inputMode="decimal" value={total} disabled={busy} onChange={e => { setPreview(undefined); setTotal(e.target.value); }}/></label>
        <Button disabled={busy || (!previewOnly && !known) || !address || !validTotal.test(total)} onClick={() => void run('quote')}>{t(previewOnly ? 'wdBasePreview' : 'wdQuote', {symbol: payoutSymbol})}</Button>
        {(base || nile || ton) && preview && (now >= preview.expiresAt ? <p role="status">{t('wdBaseExpired')}</p> :
          <dl>
            {preview.firstReceiptFeeUsd && <><dt>{t('wdFirstReceiptGas')}</dt><dd>${preview.firstReceiptFeeUsd}</dd></>}
            {preview.ton && <>
              <dt>{t('wdTonSent')}</dt><dd>{preview.ton.sent} TON</dd>
              <dt>{t('wdTonRecipientFee')}</dt><dd>{preview.ton.recipientFee} TON</dd>
            </>}
            <dt>{t(ton && !jetton ? 'wdTonGain' : 'wdNet', {symbol:payoutSymbol})}</dt><dd>{preview.net} {payoutSymbol}</dd>
            <dt>{t(ton && !jetton ? 'wdTonPlatformFee' : 'wdBaseEstimate')}</dt><dd>{preview.fee} {feeSymbol}</dd>
            {preview.jetton?.funding && <><dt>{t(preview.jetton.first ? 'wdJettonFirstFunding' : 'wdJettonFunding')}</dt><dd>{preview.jetton.funding} TON · ${preview.jetton.fundingUsd}</dd></>}
            <dt>{t(jetton ? 'wdJettonBudget' : 'wdBaseFeeCap')}</dt><dd>{preview.budget} {feeSymbol}</dd>
            <dt>{t('wdBaseDebit')}</dt><dd>${preview.estimatedDebitUsd}</dd>
            {preview.jetton && <><dt>{t('wdAssetRate')}</dt><dd>1 USDT = ${preview.jetton.usdRate}</dd></>}
            {preview.usdPerUsdc && <><dt>{t('wdAssetRate')}</dt><dd>1 USDC = ${preview.usdPerUsdc}</dd></>}
            <dt>{t('depositRate')}</dt><dd>1 {feeSymbol} = ${preview.nativeRate} · {t(preview.rateSource === 'kraken' ? 'depositSourceKraken' : 'depositSourceTest')}</dd>
          </dl>)}
        {preview?.ton && preview.ton.state !== 'active' && now < preview.expiresAt && <p>{t('wdTonDeploy')}</p>}
        {previewOnly && <p>{t(jetton ? 'wdJettonPreviewTerms' : ton ? 'wdTonTerms' : nile ? 'wdNileTerms' : 'wdBaseTerms', {symbol:payoutSymbol})}</p>}
      </>}
      {row && <>
        <WithdrawalReceipt row={row}/>
        {row.status === 'quoted' && <>
          <p>{t('wdExpiry')} · {new Date(row.expiresAt).toLocaleTimeString()}</p>
          <Button color="primary" disabled={busy || !canConfirm(row.assetId, channel) || (row.assetId === testJettonAsset && row.storageFundingRule !== jettonSuccessRule) || now >= row.expiresAt} onClick={() => void run('confirm')}>{t('wdConfirm')}</Button>
        </>}
        {['ready', 'pending_review'].includes(row.status) && <Button disabled={busy} onClick={() => void run('cancel')}>{t('wdCancel')}</Button>}
        {!error && <Button disabled={busy} onClick={() => void reset()}>{t('wdNew')}</Button>}
      </>}
      {(saved || row) && <Button disabled={busy} onClick={() => void run('lookup')}>{t('wdOpen')}</Button>}
    </section>}
    <WithdrawalHistory revision={revision} onOpen={r => { if (!busy) { setOpen(true); void run('lookup', r.idx); } }}/>
  </>;
}
