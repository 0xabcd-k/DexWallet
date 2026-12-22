import { Table } from 'antd';
import type { MerchantAttemptData } from '@dexwallet/api-contract/platform';
import { useTranslation } from '@dexwallet/i18n';

export function DeliveryAttempts({ rows, date }: { rows: MerchantAttemptData[] | undefined; date: (ms: number) => string }) {
  const { t } = useTranslation();
  return <Table size="small" loading={!rows} rowKey="attempt" pagination={false} scroll={{ x: 710 }} dataSource={rows} columns={[
      { title: '#', dataIndex: 'attempt' }, { title: t('whVersion'), dataIndex: 'endpointVersion' },
      { title: t('whStarted'), dataIndex: 'startedAt', render: date }, { title: t('whFinished'), dataIndex: 'finishedAt', render: date },
      { title: t('whOutcome'), render: (_, r) => t('wh_' + r.outcome) }, { title: 'HTTP', render: (_, r) => r.httpStatus || '—' },
    ]}/>;
}
