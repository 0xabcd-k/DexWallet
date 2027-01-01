import { useEffect, useState, type ReactNode } from 'react';
import { Link, useLocation, useSearchParams } from 'react-router';
import { useTranslation } from '@dexwallet/i18n';
import type { ChainAsset, ChainNetwork, ChainTargetData } from '@dexwallet/api-contract/platform';
import { useAuth } from '../../auth/context';
import { useViewingWallets } from '../../app/native/chain-assets/use-wallets';
import { addressFor, type ViewingWallet } from '../../app/native/chain-assets/wallets';
import { assetSelection, selectionAvailable, type AssetSelection } from '../../app/native/chain-assets/selection';
import { resolveChainTarget } from '../../app/native/chain-transfer/api';
import { AssetPicker } from '../chain-assets/picker';
import { ReceiveCard } from '../transfers/receive-card';
import { qrImage } from '../transfers/receive-image';
import { useChainCatalog } from './sources';
import '../chain-assets/style.less';

export default function ChainReceive({ tabs }: { tabs: ReactNode }) {
  const { session } = useAuth();
  const source = useViewingWallets(session.credential!.idx);
  const catalog = useChainCatalog();
  const { t } = useTranslation();
  const [params] = useSearchParams();
  const location = useLocation();
  const selection = assetSelection(params, 'receive');

  if (source.loading || catalog.loading) return <ReceiveCard tabs={tabs}/>;
  if (catalog.error !== undefined || !catalog.networks.length) {
    return <ReceiveCard tabs={tabs} failure={t('receiveAddressUnavailable')} retry={catalog.retry}/>;
  }
  if (source.error !== undefined || (source.connectionError && (!source.wallets.length || selection?.wallet.startsWith('external:')))) {
    return <ReceiveCard tabs={tabs} failure={t('receiveAddressUnavailable')} retry={source.refresh}/>;
  }
  if (selection === null || (selection && !selectionAvailable(selection, source.wallets, catalog.networks))) {
    return <ReceiveCard tabs={tabs} failure={<>
      <p>{t(selection === null ? 'invalidReceiveLink' : 'chainSelectionUnavailable')}</p>
      <Link to="/receive?tab=chain" state={location.state} replace>{t('chainChooseAgain')}</Link>
    </>}/>;
  }
  if (!source.wallets.length) return <ReceiveCard tabs={tabs} failure={<>
    <p>{t('chainNoWallet')}</p>
    <Link to="/local-wallets" state={{ from: '/receive?tab=chain', returnState: location.state }}>{t('settingsWallets')}</Link>
  </>}/>;
  return <ChainReceiveForm key={params.toString()} initial={selection} wallets={source.wallets} networks={catalog.networks} tabs={tabs}/>;
}

interface ReceiveProps {
  wallets: ViewingWallet[]; networks: ChainNetwork[]; tabs: ReactNode; initial?: AssetSelection | undefined;
  resolve?: typeof resolveChainTarget; makeQR?: typeof qrImage;
}

export function ChainReceiveForm({ wallets, networks, tabs, initial, resolve = resolveChainTarget, makeQR = qrImage }: ReceiveProps) {
  const { t } = useTranslation();
  const [chosen, setChosen] = useState(initial);
  const wallet = chosen ? wallets.find(w => w.id === chosen.wallet) : wallets.find(w => w.source === 'local') ?? wallets[0];
  const compatible = wallet ? networks.filter(n => addressFor(wallet, n)) : [];
  const network = chosen ? compatible.find(n => n.id === chosen.network) : compatible.find(n => n.enabled) ?? compatible[0];
  const asset = chosen ? network?.assets.find(a => a.id === chosen.asset) : network?.assets[0];
  const address = wallet && network && addressFor(wallet, network);
  if (!wallet || !network || !asset || !address) return <ReceiveCard tabs={tabs} failure={t('chainNoCompatibleWallet')}/>;

  const picker = <div className="asset-page">
    <AssetPicker networks={compatible} current={{ network, asset }}
      onChange={next => setChosen({ wallet: wallet.id, network: next.network.id, asset: next.asset.id })}/>
  </div>;
  return <ChainCode key={JSON.stringify([wallet.id, network.id, asset.id, address])}
    network={network} asset={asset} address={address} networks={networks} resolve={resolve} makeQR={makeQR} tabs={tabs} picker={picker}/>;
}

function ChainCode({ network, asset, address, networks, resolve, makeQR, tabs, picker }: {
  network: ChainNetwork; asset: ChainAsset; address: string; networks: ChainNetwork[];
  resolve: typeof resolveChainTarget; makeQR: typeof qrImage; tabs: ReactNode; picker: ReactNode;
}) {
  const { t } = useTranslation();
  const [result, setResult] = useState<{ target: ChainTargetData; qr: string }>();
  const [failed, setFailed] = useState(false);
  const [revision, setRevision] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    void resolve({ network: network.id, assetId: asset.id, address }, networks, controller.signal).then(async target => {
      const qr = await makeQR(target.receiveCode);
      if (!controller.signal.aborted) setResult({ target, qr });
    }).catch(() => { if (!controller.signal.aborted) setFailed(true); });
    return () => controller.abort();
  }, [network.id, asset.id, address, networks, makeQR, resolve, revision]);
  const name = t('chainNetwork_' + network.id) + ' · ' + asset.symbol;
  const label = asset.origin === 'test_fixture' ? name + ' · ' + t('chainFixture') : name;
  return <>
    <ReceiveCard tabs={tabs} failure={failed && t('receiveAddressUnavailable')} retry={() => { setFailed(false); setRevision(n => n + 1); }}
      code={result && { qr: result.qr, title: t('receiveChain'), name: label, detail: result.target.address,
        address: result.target.address, alt: t('chainReceiveQR', { name: label, address: result.target.address }) }}>
      {picker}
      {result && <div className="receive-address"><span>{t('receiveAddress')}</span><bdi>{result.target.address}</bdi></div>}
    </ReceiveCard>
    {network.testnet && <p className="receive-notice">{t('chainTestnet')} {asset.origin === 'test_fixture' && t('chainFixture')}</p>}
    <p className="receive-note">{t('chainReceiveNote')} {t('chainCodeCompatibility')}</p>
  </>;
}
