import { useState } from 'react';
import type { MerchantCheckoutData } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { cents } from '../../api/transfers';
import { formatCents } from '../../api/reward-transfers';
import { explorerLink } from '../payment/explorer';
import { Progress, ResultSummary, TransactionInfo, type Step } from '../payment/result';
import { ReviewPage } from '../payment/review';
import { balanceShare } from './summary';

export function PaymentDetail({ row, uncertain, refundStatus }: { row: MerchantCheckoutData; uncertain: boolean; refundStatus: string }) {
  const { t, i18n } = useTranslation();
  const [open, show] = useState(false);
  const paid = row.state === 'paid' && !!row.paymentIdx;
  const unpaid = !paid && !uncertain && (row.solAttemptStatus === 'expired_unpaid' ||
    [row.solFailureFeeOutcome, row.basePaymentGasOutcome, row.tonFailureOutcome].includes('not_executed'));
  const failed = !paid && !uncertain && [row.solAttemptStatus, row.baseState, row.tonPaymentState].includes('failed');
  const tone = paid ? 'done' : failed || unpaid ? 'failed' : 'waiting';
  const title = t(paid ? 'order_paid' : unpaid ? 'resultUnpaid' : failed ? 'resultChainFailed' : uncertain ? 'resultAwaiting' : 'resultPaymentPending');
  const time = paid && row.paidAt ? new Date(row.paidAt).toLocaleString(i18n.resolvedLanguage) : undefined;
  const network = row.solTxSignature || row.solAttemptStatus ? 'solana-devnet' :
    row.baseHash || row.baseState ? 'base-sepolia' : row.tonDispatchHash || row.tonPaymentState ? 'ton-testnet' : '';
  const hash = row.solTxSignature ?? row.baseHash;
  const balance = balanceShare(row);
  const part = balance && cents(balance);
  const charged = failed ? row.solFailureFeeChargedUsd ?? row.basePaymentChargedUsd ?? row.tonFailureChargedUsd : undefined;
  const steps: Step[] = [{ title, tone, ...(time && { time }) }];
  if (paid && row.refundIdx && row.refundState) {
    steps.push({ title: t('entryMerchantRefund') + ' · ' + refundStatus,
      tone: row.refundState === 'refunded' ? 'done' : row.refundState === 'rejected' ? 'failed' : 'waiting' });
  }
  return <>
    {paid && <p>{t('resultMerchant')}</p>}
    <button className="checkout-detail" onClick={() => show(true)}>{t('resultDetails')} ›</button>
    {open && <ReviewPage title={t('paymentDetails')} back={() => show(false)}>
      <ResultSummary tone={tone} title={title} amount={row.amountUsd + ' USD'}>
        <p><bdi>{row.merchantName}</bdi> · <bdi>{row.title}</bdi></p>
      </ResultSummary>
      <dl className="result-facts">
        <dt>{t('returnOrderNumber')}</dt><dd>{row.idx}</dd>
        {paid && row.paidMethod && <><dt>{t('resultSource')}</dt><dd>{t('order_' + row.paidMethod)}</dd></>}
        {!!part && part < cents(row.amountUsd)! && <>
          <dt>{t('combinedBalanceShare')}</dt><dd>{balance} USD</dd>
          <dt>{t('checkoutRemainder')}</dt><dd>{formatCents(cents(row.amountUsd)! - part)} USD</dd>
        </>}
        {paid && row.feeUsd && <><dt>{t('transferFee')}</dt><dd>{row.feeUsd} USD</dd></>}
        {row.solNetworkFee && <><dt>{t('solDepositActualFee')}</dt><dd>{row.solNetworkFee} SOL</dd></>}
        {row.baseNetworkFeeWei && <><dt>{t('solDepositActualFee')}</dt><dd>{row.baseNetworkFeeWei} wei</dd></>}
        {charged !== undefined && <><dt>{t('resultPaid')}</dt><dd>{charged} USD</dd></>}
        {!paid && !unpaid && charged === undefined && <><dt>{t('resultPaid')}</dt><dd>{t('resultAwaiting')}</dd></>}
      </dl>
      <Progress steps={steps}/>
      <TransactionInfo reference={row.paymentIdx || row.idx} fields={[
        { label: t('returnOrderNumber'), value: row.paymentIdx ? row.idx : undefined, copy: true },
        { label: t('resultDone'), value: time },
        { label: t('resultNetwork'), value: network && t('chainNetwork_' + network) },
        { label: t('resultHash'), value: hash, copy: true, href: explorerLink(network, hash) },
        { label: t('tonMerchantDispatch'), value: row.tonDispatchHash, copy: true },
        { label: t('balanceRefundId'), value: row.refundIdx, copy: true },
        { label: t('baseOrderRefundHash'), value: row.refundBaseHash ?? row.refundSolSignature ?? row.refundTonHash, copy: true },
      ]}/>
    </ReviewPage>}
  </>;
}
