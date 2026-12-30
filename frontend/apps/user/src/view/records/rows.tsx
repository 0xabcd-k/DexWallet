import { formatAmount, formatTime, useTranslation } from '@dexwallet/i18n';
import type { AccountEntry } from '@dexwallet/api-contract/platform';
import { AccountKind } from '../../api/balances';
import { BusinessReference } from './business-reference';
import { DepositCreditReceipt } from './deposit-credit-receipt';

export const kindNames: Record<string, string> = { [AccountKind.usd]: 'usdBalance', [AccountKind.reward]: 'rewardCash', [AccountKind.points]: 'taskPoints' };
const sourceNames: Record<string, string> = { reward_transfer: 'rtTitle', point_draw: 'drawTitle', transfer: 'entryTransfer', deposit: 'entryDeposit', reward: 'entryReward', withdrawal: 'entryWithdrawal', combined_ton_return: 'combinedReturnGas', combined_base_return: 'combinedReturnGas', combined_sol_return: 'combinedReturnGas', combined_return_ata: 'combinedReturnStorage', combined_ton_principal: 'combinedPrincipalHold', combined_base_principal: 'combinedPrincipalHold', combined_sol_principal: 'combinedPrincipalHold', combined_sol_failure: 'combinedFailureHoldTitle', ton_merchant_failure: 'tonMerchantFailureHold', ton_merchant_change: 'tonMerchantChangeHold', ton_deposit_gas_fee: 'entryTonGasFee', base_deposit_gas_fee: 'entryBaseGasFee', base_gas_fee: 'entryBaseGasFee', sol_gas_fee: 'entrySolGasFee', sol_shortfall_fee: 'entrySolShortfallFee', base_shortfall_fee: 'entryBaseShortfallFee', ton_shortfall_fee: 'entryTonShortfallFee', withdrawal_fee: 'entryWithdrawalFee', payment: 'entryPayment', merchant_refund: 'entryMerchantRefund', merchant_sol_refund: 'entryMerchantRefund', merchant_base_refund: 'entryMerchantRefund', merchant_ton_refund: 'entryMerchantRefund' };

export function StatementRows({ entries, onFollow, compact, masked = false }: { entries: AccountEntry[]; compact: 'balance' | 'home' | 'none'; masked?: boolean; onFollow: (to: string) => void }) {
  const { t, i18n } = useTranslation();
  return <ol className="records-list" aria-label={t('accountEntries')}>
    {entries.map(entry => {
      const unit = entry.unit === 'POINT' ? t('pointsUnit') : entry.unit;
      const reserved = entry.activity === 'held' || entry.activity === 'released';
      const activityLabel = entry.activity === 'held' ? 'entryHeld' : entry.activity === 'released' ? 'entryReleased' : entry.activity === 'consumed' ? 'entryConsumed' : entry.direction === 'in' ? 'entryIn' : 'entryOut';
      const title = t(entry.businessType === 'reward_transfer' && entry.action === 'reject' ? 'rt_rejected' : sourceNames[entry.businessType] ?? 'entryChange');
      const time = <time dateTime={entry.createdAt}>{formatTime(Date.parse(entry.createdAt), i18n.resolvedLanguage === 'zh-CN' ? 'zh-CN' : 'en')}</time>;
      const reference = <BusinessReference type={entry.businessType} idx={entry.businessIdx} token={entry.merchantOrderToken} onFollow={onFollow} />;
      const amount = <p className={`record-amount record-${reserved ? 'hold' : entry.direction}`}><span>{t(activityLabel)}</span> {masked ? '••••••' : <>{reserved ? '' : entry.direction === 'in' ? '+' : '−'}{formatAmount(entry.amount, unit)}</>}</p>;
      const receipt = !masked && entry.depositSource && entry.depositAssetId &&
        <DepositCreditReceipt source={entry.depositSource} assetId={entry.depositAssetId} amount={entry.amount} />;
      if (compact !== 'none') return <li key={entry.idx}><article>
        <svg viewBox="0 0 24 24" className={`record-${reserved ? 'hold' : entry.direction}`} aria-hidden="true">
          <path d={reserved ? 'M12 4a8 8 0 1 0 0 16 8 8 0 1 0 0-16m0 4v4l3 2' :
            entry.direction === 'in' ? 'M18 6 6 18M6 8v10h10' : 'M6 18 18 6M8 6h10v10'}/>
        </svg>
        <strong>{title}</strong>{amount}
        <div>{time}{compact === 'home' && <> · {t(kindNames[entry.kind]!)}</>}</div>
        <div className="wallet-reference">{reference}</div>
        {compact === 'balance' && receipt}
      </article></li>;
      return <li key={entry.idx}><article>
        <div className="record-title"><strong>{title}</strong><span>{t(kindNames[entry.kind]!)}</span></div>
        {amount}
        <dl><dt>{t(entry.balancePart === 'held' ? 'entryHeldAfter' : 'entryBalanceAfter')}</dt><dd>{formatAmount(entry.balanceAfter, unit)}</dd>
          <dt>{t('entryBusinessId')}</dt><dd>{reference}</dd>
          <dt>{t('common:time')}</dt><dd>{time}</dd></dl>
        {receipt}
      </article></li>;
    })}
  </ol>;
}
