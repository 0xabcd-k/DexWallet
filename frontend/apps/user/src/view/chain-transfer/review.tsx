import { useEffect, useRef, useState } from 'react';
import type { ChainAsset, ChainAssetBalance, ChainNetwork, ChainTransferPreviewData } from '@dexwallet/api-contract/platform';
import { formatAmount, useTranslation } from '@dexwallet/i18n';
import { getQuantities } from '../../app/native/chain-assets/api';
import { atomicAmount } from '../../app/native/chain-transfer/api';
import { Failure } from '../../auth/context';
import { displayUSD } from '../chain-assets/reference';
import { ReviewAmount, ReviewPage } from '../payment/review';
import { WalletSelection, type PaymentWallet } from '../payment/wallet';

export function ReferenceAmount({ amount, asset }: { amount: string; asset: ChainAsset }) {
  const { t } = useTranslation();
  const rate = asset.referenceUnitUsd;
  const until = Date.parse(asset.referenceValidUntil ?? '');
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    if (!Number.isFinite(until) || now >= until) return;
    const timer = window.setTimeout(() => setNow(Date.now()), Math.min(until - Date.now(), 2147483647));
    return () => clearTimeout(timer);
  }, [now, until]);
  const quantity = atomicAmount(amount, asset.decimals);
  if (!quantity || !(until > now) || typeof rate !== 'string' || rate.length > 150 || !/^(0|[1-9]\d*)(\.\d+)?$/.test(rate) || !/[1-9]/.test(rate)) {
    return <p className="pay-estimate">{t('assetPriceMissing')}</p>;
  }
  const scale = asset.decimals + (rate.split('.')[1]?.length ?? 0);
  const total = (quantity * BigInt(rate.replace('.', ''))).toString().padStart(scale + 1, '0');
  const usd = scale ? total.slice(0, -scale) + '.' + total.slice(-scale) : total;
  return <p className="pay-estimate">{displayUSD(usd)}</p>;
}

function WalletFunds({ network, address, asset, amount }: {
  network: ChainNetwork; address: string; asset: ChainAsset; amount: string;
}) {
  const { t } = useTranslation();
  const [items, setItems] = useState<ChainAssetBalance[]>(), [error, setError] = useState<unknown>();
  useEffect(() => {
    if (!network.enabled) return;
    const controller = new AbortController(), { signal } = controller;
    void getQuantities(network, address, signal).then(
      rows => { if (!signal.aborted) setItems(rows); },
      e => { if (!signal.aborted) setError(e); },
    );
    return () => controller.abort();
  }, [network, address]);

  if (error !== undefined) return <Failure error={error}/>;
  if (network.enabled && !items) return <p role="status">{t('common:loading')}</p>;
  const native = network.assets.find(a => a.origin === 'native');
  function line(current: ChainAsset) {
    const balance = items?.find(r => r.assetId === current.id && r.status === 'ok');
    const units = balance && atomicAmount(balance.quantity, current.decimals);
    const insufficient = current === asset && units !== undefined && units < atomicAmount(amount, asset.decimals)!;
    return <>
      <dt>{t('reviewAvailable', { symbol: current.symbol })}</dt>
      <dd className={insufficient ? 'review-low' : ''}>
        {balance ? formatAmount(balance.quantity, current.symbol) : t('reviewBalanceUnavailable')}
        {insufficient && <small role="alert">{t('transferInsufficient')}</small>}
      </dd>
    </>;
  }
  return <dl className="review-facts">{line(asset)}{native && native.id !== asset.id && line(native)}</dl>;
}

export function ChainReview({ review, network, asset, wallets, suggested, back, refresh }: {
  review: ChainTransferPreviewData; network: ChainNetwork; asset: ChainAsset;
  wallets: PaymentWallet[]; suggested: string; back: () => void;
  refresh: (signal: AbortSignal) => Promise<ChainTransferPreviewData>;
}) {
  const { t } = useTranslation();
  const [choosing, setChoosing] = useState(false), [selected, setSelected] = useState('');
  const [temporary, setTemporary] = useState<PaymentWallet>();
  const [busy, setBusy] = useState(false), [error, setError] = useState<unknown>();
  const running = useRef<AbortController>();
  useEffect(() => () => running.current?.abort(), []);
  useEffect(() => {
    const connection = temporary?.connection;
    if (!connection) return;
    const stop = connection.subscribe(() => {
      if (connection.getSnapshot().wallet?.account.address !== temporary.address) {
        setTemporary(undefined);
        setSelected(id => id === temporary.id ? '' : id);
      }
    });
    return () => { stop(); connection.dispose(); };
  }, [temporary]);
  const sources = temporary ? [...wallets.filter(w => w.source !== 'external'), temporary] : wallets;
  const wallet = sources.find(w => w.id === selected);
  const networkName = t(`chainNetwork_${network.id}`);
  async function recheck() {
    if (running.current) return;
    const controller = new AbortController();
    running.current = controller;
    setBusy(true); setError(undefined);
    try {
      // The preview contract currently returns CHANNEL_NOT_OPEN, never a gas estimate.
      await refresh(controller.signal);
    } catch (e) { if (!controller.signal.aborted) setError(e); }
    finally {
      running.current = undefined;
      if (!controller.signal.aborted) setBusy(false);
    }
  }

  if (choosing) return <WalletSelection wallets={sources} network={networkName} selected={wallet?.id ?? suggested}
    tonNetwork={network.family === 'ton' && import.meta.env.TON_MANIFEST_URL ? network.id : undefined}
    cancel={() => setChoosing(false)} useWallet={(next, connected) => {
      if (connected) setTemporary(connected);
      setSelected(next.id); setChoosing(false); setError(undefined);
    }}
    externalDetails={w => <WalletFunds key={w.address} network={network} address={w.address} asset={asset} amount={review.amount}/>}>
    <b>{formatAmount(review.amount, asset.symbol)}</b>
    <small>{t('chainRecipientAddress')}</small><bdi>{review.target.address}</bdi>
  </WalletSelection>;
  return <ReviewPage title={t('reviewPayment')} back={back}>
    <ReviewAmount amount={review.amount} unit={asset.symbol}><ReferenceAmount asset={asset} amount={review.amount}/></ReviewAmount>
    <div className="source-context">
      <b>{networkName}{asset.origin === 'test_fixture' && ` · ${t('chainFixture')}`}</b>
      <small>{t('chainRecipientAddress')}</small><bdi>{review.target.address}</bdi>
    </div>
    {wallet ? <>
      <div className="review-source">
        <button type="button" className="review-link" disabled={busy} onClick={() => setChoosing(true)}>{t('reviewChangeWallet')}</button>
        <small>{t('chainFromAddress')}</small><b>{wallet.name} · {t(wallet.source === 'external' ? 'chainExternal' : 'chainLocal')}</b>
        <bdi>{wallet.address}</bdi>
      </div>
      {!busy && <WalletFunds key={wallet.address} network={network} address={wallet.address} asset={asset} amount={review.amount}/>}
      <p className="review-note">{t('chainNoQuote')}</p>
      {error !== undefined && <Failure error={error}/>}
      <button type="button" className="review-link" disabled={busy} onClick={() => void recheck()}>{t(busy ? 'common:loading' : 'reviewRecheck')}</button>
      <button type="button" className="review-primary" disabled>{t('confirmPayment')}</button>
    </> : <>
      <p className="review-note">{t('chainSameAsset')}</p>
      <button type="button" className="review-primary" onClick={() => setChoosing(true)}>{t('chainChooseWallet')}</button>
    </>}
    <p className="review-note">{t('chainNotOpen')}</p>
  </ReviewPage>;
}
