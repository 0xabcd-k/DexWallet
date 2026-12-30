import { useTranslation } from '@dexwallet/i18n';
import type { WithdrawalChannelData, WithdrawalData } from '@dexwallet/api-contract/platform';
import { testJettonAsset } from '../../app/native/chain-transfer/ton-deposit-asset';
import { jettonSuccessRule } from '../../api/withdrawals';
import { Failure } from '../../auth/context';
import { ReviewAmount, ReviewPage } from '../payment/review';
import { useSecondsLeft } from '../payment/use-seconds-left';
import { withdrawalChoice, withdrawalNetworks } from './channels';
import { WithdrawalReceipt, withdrawalSymbols } from './history';
import { AvailableUSD, type useWithdrawalFunds } from './funding';

export function canReplace(status: WithdrawalData['status']) {
  return ['expired', 'requote', 'cancelled', 'rejected', 'completed', 'failed'].includes(status);
}

export function sameWithdrawal(original: WithdrawalData, result: WithdrawalData) {
  return original.idx === result.idx && original.assetId === result.assetId && original.recipient === result.recipient &&
    original.totalUsd === result.totalUsd && original.netQuantity === result.netQuantity &&
    original.feeQuantity === result.feeQuantity && original.feeUsd === result.feeUsd &&
    original.usdPerCoin === result.usdPerCoin && original.gasUsdPerCoin === result.gasUsdPerCoin &&
    original.failureFeeRule === result.failureFeeRule && original.storageFundingRule === result.storageFundingRule;
}

function QuoteComparison({ prior, current }: { prior: WithdrawalData; current: WithdrawalData }) {
  const { t } = useTranslation();
  const { symbol, gas } = withdrawalSymbols(current);
  return <table className="wd-compare">
    <thead><tr><th/><th>{t('wdPrevious')}</th><th>{t('wdUpdated')}</th></tr></thead>
    <tbody>
      <tr><th>{t('wdTotal')}</th><td>${prior.totalUsd}</td><td>${current.totalUsd}</td></tr>
      <tr><th>{t('wdNet', { symbol })}</th>
        <td>{prior.estimatedGainTon ?? prior.netQuantity} {symbol}</td>
        <td>{current.estimatedGainTon ?? current.netQuantity} {symbol}</td>
      </tr>
      <tr><th>{t('wdFee')}</th><td>{prior.estimatedFeeQuantity ?? prior.feeQuantity} {gas}</td>
        <td>{current.estimatedFeeQuantity ?? current.feeQuantity} {gas}</td></tr>
      <tr><th>{t(current.assetId === testJettonAsset ? 'wdJettonBudget' : 'wdBaseFeeCap')}</th>
        <td>{prior.feeQuantity} {gas} · ${prior.feeUsd}</td><td>{current.feeQuantity} {gas} · ${current.feeUsd}</td></tr>
    </tbody>
  </table>;
}

export function WithdrawalReview({ row, previous, channel, funds, busy, uncertain, error, run, edit, exit }: {
  row: WithdrawalData; previous: WithdrawalData | undefined; channel: WithdrawalChannelData | undefined;
  funds: ReturnType<typeof useWithdrawalFunds>; busy: boolean; uncertain: boolean; error: unknown;
  run: (action: 'confirm' | 'lookup' | 'cancel') => void; edit: () => void; exit: () => void;
}) {
  const { t } = useTranslation();
  const quoted = row.status === 'quoted';
  const seconds = useSecondsLeft(quoted ? row.expiresAt : undefined);
  const enabled = withdrawalChoice(withdrawalNetworks(channel), row.assetId)?.asset.payable;
  const problem = funds.problem(row.totalUsd);
  const canConfirm = enabled && seconds > 0 && !problem &&
    (row.assetId !== testJettonAsset || row.storageFundingRule === jettonSuccessRule);
  const title = uncertain ? 'wdUnknown' : !quoted ? 'wdDetail' : previous ? 'wdReconfirm' : 'wdReview';
  return <ReviewPage title={t(title)} busy={busy} back={quoted && !uncertain ? edit : exit}>
    {uncertain ? <p role="status" className="wd-notice">{t('wdCheckOnly')}</p> : <>
      {quoted && <>
        <ReviewAmount amount={row.totalUsd} unit="USD"><p>{t('wdTotal')}</p></ReviewAmount>
        {enabled && <AvailableUSD funds={funds} busy={busy}/>}
        {previous && <QuoteComparison prior={previous} current={row}/>}
      </>}
      <div className="wd-receipt"><WithdrawalReceipt row={row} showTotal={!quoted}/></div>
      {quoted && <>
        <p className="wd-notice" role="status">{t(!enabled ? 'wdUnavailable' : seconds ? 'wdSeconds' : 'wdQuoteExpired', { seconds })}</p>
        {problem && problem !== 'wdBalanceMissing' && <p role="alert">{t(problem)}</p>}
        <small>{t('wdReviewNote')}</small>
        <button className="review-primary" disabled={busy || !canConfirm} onClick={() => run('confirm')}>
          {t(busy ? 'common:loading' : 'wdConfirm')}
        </button>
      </>}
      {(row.status === 'ready' || row.status === 'pending_review') &&
        <button className="review-link" disabled={busy} onClick={() => run('cancel')}>{t('wdCancel')}</button>}
      {['rejected', 'cancelled', 'requote'].includes(row.status) &&
        <p className="wd-restored">{t('wdRestored', { amount: row.totalUsd })}</p>}
      {(quoted || canReplace(row.status)) &&
        <button className="review-link" disabled={busy} onClick={edit}>{t(quoted && seconds ? 'wdEdit' : 'wdNew')}</button>}
    </>}
    {error !== undefined && <Failure error={error}/>}
    {uncertain && <bdi>{row.idx}</bdi>}
    <button className={uncertain || !quoted ? 'review-primary' : 'review-link'} disabled={busy} onClick={() => run('lookup')}>
      {t('wdOpen')}
    </button>
  </ReviewPage>;
}
