import { useEffect, useRef, useState } from 'react';
import { Link, useNavigate, useSearchParams } from 'react-router';
import { Button } from 'antd-mobile';
import { useTranslation } from '@dexwallet/i18n';
import type { ChainAsset, ChainNetwork, ChainTransferPreviewData } from '@dexwallet/api-contract/platform';
import { Failure, RequireAuth, useAuth } from '../../auth/context';
import { CHAIN_RECEIVE_PREFIX, receiveFields } from '../../app/chain-intent';
import { useViewingWallets } from '../../app/native/chain-assets/use-wallets';
import { addressFor, type ViewingWallet } from '../../app/native/chain-assets/wallets';
import { assetSelection, type AssetSelection } from '../../app/native/chain-assets/selection';
import { atomicAmount, previewChainTransfer, resolveChainTarget } from '../../app/native/chain-transfer/api';
import { AssetActionBoundary, useChainCatalog } from './sources';
import { readPending } from '../transfers/pending';
import { AssetPicker } from '../chain-assets/picker';
import { ChainReview, ReferenceAmount } from './review';
import { TransferTabs } from '../transfers/payment-entry';
import '../chain-assets/style.less';
import './style.less';

export default function ChainTransfer({ embeddedRequest }: { embeddedRequest?: string }) {
  const auth = useAuth();
  return <RequireAuth><PreparationPage embeddedRequest={embeddedRequest} key={auth.session.credential?.idx} userIdx={auth.session.credential?.idx ?? ''}/></RequireAuth>;
}
function PreparationPage({ userIdx, embeddedRequest }: { userIdx: string; embeddedRequest: string | undefined }) {
  const navigate = useNavigate();
  const { t } = useTranslation(), auth = useAuth(), [params] = useSearchParams();
  const source = useViewingWallets(userIdx), catalog = useChainCatalog();
  const [pending, setPending] = useState(false), [storageError, setStorageError] = useState(false);
  useEffect(() => { try { setPending(!!readPending(localStorage, `${auth.session.credential!.issuer}:${userIdx}`)); } catch { setStorageError(true); } }, [auth.session.credential, userIdx]);
  const selection = embeddedRequest === undefined ? assetSelection(params, 'transfer') : undefined;
  const request = embeddedRequest ?? params.get('request') ?? '';
  return <section className={embeddedRequest === undefined ? 'pay-entry' : undefined}>
    {embeddedRequest === undefined && <TransferTabs chain disabled={false} select={next => {
      if (!next) void navigate('/pay?manual=1', { replace: true });
    }}/>}
    {pending || storageError ? <><p role="alert">{t(storageError ? 'paymentStorageUnavailable' : 'chainExistingPayment')}</p><Link to="/pay?manual=1">{t('recoverTransfer')}</Link></> : <>
      {catalog.loading && <p role="status">{t('common:loading')}</p>}
      {catalog.error !== undefined && <><Failure error={catalog.error}/><Button onClick={catalog.retry}>{t('common:retry')}</Button></>}
      <AssetActionBoundary selection={selection} source={source} catalog={catalog}>
        {!catalog.loading && catalog.networks.length > 0 && <PreparationForm key={params.toString()} initial={selection ?? undefined} networks={catalog.networks} wallets={source.wallets} request={request}/>}
      </AssetActionBoundary>
      {(source.error !== undefined || source.connectionError) && <><p role="alert">{t('nativeConnectionFailed')}</p>
        <Button onClick={source.refresh}>{t('common:retry')}</Button></>}
    </>}
  </section>;
}
export function PreparationForm({ networks, wallets, request, initial, resolve = resolveChainTarget, preview = previewChainTransfer }: {
  networks: ChainNetwork[]; wallets: ViewingWallet[]; request: string; initial?: AssetSelection | undefined; resolve?: typeof resolveChainTarget; preview?: typeof previewChainTransfer;
}) {
  const { t } = useTranslation();
  const isCode = request.startsWith(CHAIN_RECEIVE_PREFIX), code = receiveFields(request);
  const [networkID, setNetworkID] = useState(initial?.network ?? ''), [assetID, setAssetID] = useState(initial?.asset ?? ''), [address, setAddress] = useState(isCode ? '' : request);
  const [amount, setAmount] = useState(''), [review, setReview] = useState<ChainTransferPreviewData>();
  const [error, setError] = useState<unknown>(), [busy, setBusy] = useState(false);
  const [resolved, setResolved] = useState(!isCode), [revision, setRevision] = useState(0);
  const attempt = useRef<{ version: number; controller?: AbortController }>({ version: 0 });
  const network = networks.find(n => n.id === networkID), asset = network?.assets.find(a => a.id === assetID);
  function invalidate() { attempt.current.version++; attempt.current.controller?.abort(); setBusy(false); setReview(undefined); setError(undefined); }
  useEffect(() => {
    if (!isCode || !networks.length || !code) return;
    let active = true; const controller = new AbortController(); setBusy(true); setResolved(false); setError(undefined);
    void resolve({ receiveCode: request }, networks, controller.signal).then(target => {
      if (active) { setNetworkID(target.network); setAssetID(target.assetId); setAddress(target.address); setResolved(true); }
    }, e => { if (active) setError(e); }).finally(() => { if (active) setBusy(false); });
    return () => { active = false; controller.abort(); };
  // The request is immutable for this keyed form. No repeated resolution on keystrokes.
  }, [request, isCode, networks, resolve, revision]);
  useEffect(() => () => { attempt.current.version++; attempt.current.controller?.abort(); }, []);
  async function prepare() {
    if (!network || !asset || busy) return;
    invalidate(); setBusy(true); const version = attempt.current.version, controller = new AbortController(); attempt.current.controller = controller;
    try { const result = await preview({ network: network.id, assetId: asset.id, address: address.trim(), amount }, networks, controller.signal); if (attempt.current.version === version) setReview(result); }
    catch (e) { if (attempt.current.version === version) setError(e); }
    finally { if (attempt.current.version === version) setBusy(false); }
  }
  const validAmount = !!asset && (atomicAmount(amount, asset.decimals) ?? 0n) > 0n;
  return <>
    {isCode && !code ? <p role="alert">{t('invalidReceiveLink')}</p> : <>
      {isCode && !resolved && error !== undefined && <Button onClick={() => setRevision(n => n + 1)}>{t('common:retry')}</Button>}
      <form className="pay-fields" onSubmit={e => { e.preventDefault(); if (resolved && validAmount && address.trim()) void prepare(); }}>
        <div className="asset-page">
          <AssetPicker current={{ network, asset }} networks={networks} disabled={isCode} onChange={next => {
            invalidate(); setAmount('');
            setNetworkID(next.network.id);
            setAssetID(network === next.network ? next.asset.id : '');
          }}/>
        </div>
        {network?.testnet && <p className="pay-warning">{t('chainTestnet')} {asset?.origin === 'test_fixture' && t('chainFixture')}</p>}
        {asset?.contract && <p className="pay-contract">{t('chainIdentity')} · <bdi>{asset.contract}</bdi></p>}
        <label htmlFor="chain-transfer-address">{t('chainRecipientAddress')}</label>
        <textarea id="chain-transfer-address" value={address} readOnly={isCode} autoComplete="off" autoCapitalize="off"
          spellCheck={false} onChange={e => { invalidate(); setAddress(e.target.value); }} rows={3}/>
        {isCode && <p className="pay-hint">{t('chainTargetFixed')}</p>}
        <label htmlFor="chain-transfer-amount">{t('payQuantity')}</label>
        <div className="pay-field">
          <input id="chain-transfer-amount" aria-label={t('chainTransferQuantity', { symbol: asset?.symbol ?? '' })}
            value={amount} inputMode="decimal" disabled={!asset} placeholder="0.00" autoComplete="off"
            onChange={e => { invalidate(); setAmount(e.target.value); }}/>
          <strong>{asset?.symbol}</strong>
        </div>
        {asset && validAmount && <ReferenceAmount asset={asset} amount={amount}/>}
        <p className="pay-hint">{t('chainPreparationScope')}</p>
        <button type="submit" className="pay-next" disabled={busy || !resolved || !network || !asset || !validAmount || !address.trim()}>{t('payNext')}</button>
      </form>
    </>}
    {busy && <p role="status">{t('common:loading')}</p>}{error !== undefined && <Failure error={error}/>}
    {review && network && asset && <ChainReview review={review} network={network} asset={asset}
      wallets={wallets.flatMap(w => {
        const address = addressFor(w, network);
        return address ? [{ id: w.id, name: w.name, source: w.source, address }] : [];
      })}
      suggested={initial?.network === network.id && initial.asset === asset.id ? initial.wallet : ''}
      back={invalidate} refresh={signal => preview({ network: network.id, assetId: asset.id,
        address: review.target.address, amount: review.amount }, networks, signal)}/>}
  </>;
}
