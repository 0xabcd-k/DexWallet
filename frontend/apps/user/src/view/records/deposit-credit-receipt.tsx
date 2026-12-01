import type { AccountEntry } from '@dexwallet/api-contract/platform';
import { formatAmount, useTranslation } from '@dexwallet/i18n';
import { paymentAsset, type BeneficiaryNetwork } from '../../api/deposit-assets';

const networks = new Map<string, BeneficiaryNetwork>([
  ['solana-devnet', 'solana'], ['base-sepolia', 'base'], ['tron-nile', 'tron'], ['ton-testnet', 'ton'],
]);

export function DepositAsset({ assetId }: { assetId: string }) {
  const { t } = useTranslation();
  const [networkId = ''] = assetId.split(':', 1);
  const network = networks.get(networkId);
  const asset = network && paymentAsset(network, assetId);
  if (!asset) return <>{assetId}</>;
  return <>{t('chainNetwork_' + networkId)} · {asset.symbol}
    {asset.contract && <> · {t('chainFixture')}<br />{asset.contract}</>}</>;
}

export function DepositCreditReceipt({ source, assetId, amount }: {
  source: NonNullable<AccountEntry['depositSource']>; assetId: string; amount: string;
}) {
  const { t } = useTranslation();
  return <details className="deposit-credit-receipt">
    <summary>{t('depositCreditReceipt')}</summary>
    <dl>
      <dt>{t('depositCreditSource')}</dt><dd>{t(source === 'self' ? 'depositCreditSelf' : 'depositCreditOther')}</dd>
      <dt>{t('depositCreditAmount')}</dt><dd>{formatAmount(amount, 'USD')}</dd>
      <dt>{t('depositCreditAsset')}</dt><dd><DepositAsset assetId={assetId}/></dd>
    </dl>
  </details>;
}
