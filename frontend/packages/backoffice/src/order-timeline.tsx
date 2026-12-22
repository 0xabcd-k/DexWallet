import type { MerchantOrderEvent } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';
import { utcTime } from './order-list';

const refundNotificationVersion = 2;

export function OrderTimeline({ events }: { events: MerchantOrderEvent[] }) {
  const { t } = useTranslation();
  return <section className="bo-timeline">
    <h2>{t('omTimeline')}</h2>
    <ol>{events.map((event, i) => {
      const notice = t(event.eventVersion === refundNotificationVersion ? 'omRefundNotice' : 'omPaymentNotice');
      const failed = event.kind === 'refund_rejected' ||
        (event.kind === 'delivery_attempt' && event.outcome !== 'accepted' && event.outcome !== 'sending');
      return <li key={i} data-failed={failed}>
        <time dateTime={new Date(event.at).toISOString()}>{utcTime(event.at)}</time>
        <span>{t('omEvent_' + event.kind, { notice, attempt: event.attempt, outcome: event.outcome && t('wh_' + event.outcome) })}</span>
      </li>;
    })}</ol>
  </section>;
}
