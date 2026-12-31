import { useState } from 'react';
import { Popup } from 'antd-mobile';
import { useTranslation } from '@dexwallet/i18n';
import { cents } from '../../api/transfers';
import { formatCents } from '../../api/reward-transfers';
import { useContribution } from './split';

type FeeDetails = {
  orderUsd: string;
  walletTotal: string;
  estimate?: string;
  cap: string;
  failureUsd?: string | undefined;
  changeUsd?: string | undefined;
  executionDeadline?: number | undefined;
  walletPaid?: string | undefined;
};

export function CheckoutFees({ orderUsd, walletTotal, estimate, cap, failureUsd, changeUsd, executionDeadline, walletPaid }: FeeDetails) {
  const { t } = useTranslation();
  const split = useContribution();
  const [open, setOpen] = useState(false);
  const close = () => setOpen(false);
  const title = t('checkoutFees');
  // A successful payment releases the failure reserve. Do not count it as spending.
  const principal = split ? cents(split.balance) : 0n;
  const change = changeUsd ? cents(changeUsd) : 0n;
  const maxUsd = principal !== undefined && change !== undefined ? principal + change : undefined;
  return <>
    {executionDeadline && <p>{t('checkoutExecuteBy')} · {new Date(executionDeadline * 1000).toLocaleString()}</p>}
    <button className="checkout-fees" type="button" aria-haspopup="dialog" onClick={() => setOpen(true)}>{title}</button>
    <Popup visible={open} onClose={close} onMaskClick={close} showCloseButton bodyClassName="checkout-sheet">
      {open && <div role="dialog" aria-label={title} onKeyDown={e => { if (e.key === 'Escape') close(); }}>
        <h2>{title}</h2>
        <dl className="review-facts">
          <dt>{t('historyOrderAmount')}</dt><dd>{orderUsd} USD</dd>
          {split && <><dt>{t('checkoutBalancePart')}</dt><dd>{split.balance} USD</dd>
            <dt>{t('checkoutRemainder')}</dt><dd>{split.remainder} USD</dd></>}
          {estimate && <><dt>{t('checkoutEstimate')}</dt><dd>{estimate}</dd></>}
          <dt>{t('merchantBaseFeeCap')}</dt><dd>{cap}</dd>
          {walletPaid && <><dt>{t('tonMerchantWalletPaid')}</dt><dd>{walletPaid}</dd></>}
          {failureUsd && <><dt>{t('combinedFailureHold')}</dt><dd>{failureUsd} USD</dd></>}
          {changeUsd && <><dt>{t('baseReturnGas')}</dt><dd>{changeUsd} USD</dd></>}
          <dt className="review-total">{t('checkoutWalletMax')}</dt>
          <dd className="review-total">{maxUsd ? formatCents(maxUsd) + ' USD + ' : ''}{walletTotal}</dd>
        </dl>
        <p>{t('checkoutSource')}</p>
        {failureUsd && <p>{t('checkoutFailure')}</p>}
        {changeUsd && <p>{t('checkoutChange')}</p>}
      </div>}
    </Popup>
  </>;
}
