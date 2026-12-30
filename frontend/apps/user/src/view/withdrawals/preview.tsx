import { useTranslation } from '@dexwallet/i18n';
import { previewBaseWithdrawal, previewNileWithdrawal, previewTonWithdrawal, previewTonUsdtWithdrawal, withdrawalBaseETH, withdrawalBaseUSDC, withdrawalNileTRX } from '../../api/withdrawals';
import { nativeTonAsset, testJettonAsset } from '../../app/native/chain-transfer/ton-deposit-asset';
import { useSecondsLeft } from '../payment/use-seconds-left';
import type { WithdrawalAsset } from './channels';

export type Preview = Awaited<ReturnType<typeof previewBaseWithdrawal>> & Partial<Pick<Awaited<ReturnType<typeof previewTonWithdrawal>>, 'ton'>> & Partial<Pick<Awaited<ReturnType<typeof previewTonUsdtWithdrawal>>, 'jetton'>>;

export function previewWithdrawal(id: string, address: string, total: string, publicKey: string, signal: AbortSignal): Promise<Preview> {
  switch (id) {
    case withdrawalBaseETH:
    case withdrawalBaseUSDC: return previewBaseWithdrawal(id, address, total, signal);
    case withdrawalNileTRX: return previewNileWithdrawal(address, total, signal);
    case nativeTonAsset: return previewTonWithdrawal(address, total, publicKey, signal);
    case testJettonAsset: return previewTonUsdtWithdrawal(address, total, publicKey, signal);
    default: throw new TypeError('Unknown withdrawal preview channel');
  }
}

export function WithdrawalPreview({ asset, preview }: { asset: WithdrawalAsset; preview: Preview | undefined }) {
  const { t } = useTranslation();
  const seconds = useSecondsLeft(preview?.expiresAt);
  const payoutSymbol = asset.symbol;
  const jetton = asset.id === testJettonAsset, ton = jetton || asset.id === nativeTonAsset;
  const nile = asset.id === withdrawalNileTRX;
  const feeSymbol = ton ? 'TON' : nile ? 'TRX' : 'ETH';
  return <>
    <p className="wd-notice">{t(jetton ? 'wdJettonPreviewTerms' : ton ? 'wdTonTerms' : nile ? 'wdNileTerms' : 'wdBaseTerms', { symbol: payoutSymbol })}</p>
    {preview && (seconds ? <>
      <small>{t('wdSeconds', { seconds })}</small>
      <dl className="review-facts">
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
      </dl>
      {preview.ton && preview.ton.state !== 'active' && <p>{t('wdTonDeploy')}</p>}
    </> : <p role="status">{t('wdBaseExpired')}</p>)}
  </>;
}
