import './coin-icon.less';
import { useState } from 'react';
import { Popup } from 'antd-mobile';
import { useTranslation } from '@dexwallet/i18n';
import type { ChainAsset } from '@dexwallet/api-contract/platform';

export function AssetIcon({ symbol }: { symbol: string }) {
  const shapes: Record<string, React.ReactNode> = {
    TON: <path fill="none" stroke="white" strokeWidth="2" strokeLinejoin="round" d="M6.5 11Q5 8 8 8h16q3 0 1.5 3L16 26zM16 8v18"/>,
    ETH: <path d="M16 3 8 16l8 4 8-4zM8 17.5 16 29l8-11.5-8 4z"/>,
    SOL: <g transform="skewX(-18) translate(5 0)"><path fill="#75f6b6" d="M7 8h18v4H7z"/><path fill="#66b8ef" d="M7 14h18v4H7z"/><path fill="#b07bff" d="M7 20h18v4H7z"/></g>,
    TRX: <path d="M6 6 26 12 15 27zM6 6l12 10 8-4m-11 15 3-11 3-6" fill="none" stroke="white" strokeWidth="1.5" strokeLinejoin="round"/>,
    USDT: <><path d="M7 7h18v4h-7v14h-4V11H7z"/><ellipse cx="16" cy="15" rx="11" ry="2" stroke="white" fill="none"/></>,
    USDC: <><path d="M11 6a11 11 0 0 0 0 20M21 6a11 11 0 0 1 0 20" fill="none" stroke="white" strokeWidth="1.6"/><text x="16" y="22" textAnchor="middle" fontSize="18">$</text></>,
  };
  return <svg className="coin-icon" data-symbol={symbol} viewBox="0 0 32 32" aria-hidden="true">{shapes[symbol]}</svg>;
}

type PickerAsset = Pick<ChainAsset, 'id' | 'symbol' | 'origin'>;
type PickerNetwork = { id: string; assets: PickerAsset[] };

export function AssetPicker<N extends PickerNetwork>({ networks, current, onChange, disabled }: {
  networks: N[]; current: { network: N | undefined; asset: N['assets'][number] | undefined };
  disabled?: boolean; onChange: (next: { network: N; asset: N['assets'][number] }) => void;
}) {
  const { t } = useTranslation();
  const [panel, setPanel] = useState<'network' | 'asset'>();
  const { network, asset } = current;
  const chain = (n: N) => t('chainNetwork_' + n.id);
  const close = () => setPanel(undefined);
  const choices = panel === 'network' ? networks.map(n => ({ network: n, asset: n.assets[0]! })) :
    network ? network.assets.map(a => ({ network, asset: a })) : [];
  const title = t(panel === 'network' ? 'chainChooseNetwork' : 'chainChooseAsset');
  return <div className="asset-pickers">
    <button type="button" aria-haspopup="dialog" disabled={disabled} aria-label={network ? t('assetChain') + ' ' + chain(network) : t('chainChooseNetwork')} onClick={() => setPanel('network')}>
      <small>{t('assetChain')}</small><strong>{network ? chain(network) : t('paySelect')}</strong>
    </button>
    <button type="button" aria-haspopup="dialog" disabled={disabled || !network} aria-label={asset ? t('chainToken') + ' ' + asset.symbol : t('chainChooseAsset')} onClick={() => setPanel('asset')}>
      <small>{t('chainToken')}</small><strong>{asset ? <><AssetIcon symbol={asset.symbol}/>{asset.symbol}</> : t('paySelect')}</strong>
    </button>
    <Popup visible={!!panel} onMaskClick={close} onClose={close} showCloseButton bodyClassName="asset-options">
      {panel && <div role="dialog" aria-label={title}>
        <h2>{title}</h2>
        {choices.map(option => {
          const n = option.network, a = option.asset;
          const active = panel === 'network' ? n === network : a === asset;
          return <button type="button" key={a.id} aria-pressed={active} onClick={() => {
            close();
            if (!active) onChange(option);
          }}>
            <AssetIcon symbol={a.symbol}/>
            <span>{panel === 'network' ? chain(n) : a.symbol}
              {panel === 'asset' && a.origin === 'test_fixture' && <small>{t('chainFixture')}</small>}
            </span>
            {active && <span aria-hidden="true">✓</span>}
          </button>;
        })}
      </div>}
    </Popup>
  </div>;
}
