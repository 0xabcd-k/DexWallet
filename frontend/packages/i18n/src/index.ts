import { createInstance } from 'i18next';
export { I18nextProvider, useTranslation } from 'react-i18next';
export { LanguageControl } from './language-control';
export { formatAmount, formatTime } from './format';

export const SUPPORTED_LANGUAGES = ['zh-CN', 'en'] as const;
export type Language = typeof SUPPORTED_LANGUAGES[number];
export type AppName = 'user' | 'merchant' | 'admin';
export function languageKey(app: AppName): string { return `dexwallet:${app}:language`; }
export function normalizeLanguage(input: string | undefined): Language | undefined {
  if (!input) return;
  try {
    const locale = new Intl.Locale(input);
    if (locale.language === 'en') return 'en';
    if (locale.language !== 'zh') return;
    if (locale.script) return locale.script === 'Hans' ? 'zh-CN' : undefined;
    if (locale.region === 'CN' || locale.region === 'SG') return 'zh-CN';
  } catch { /* Unsupported or malformed language candidate. */ }
}
export function selectLanguage(preferred?: string, telegram?: string, browser: readonly string[] = []): Language {
  for (const candidate of [preferred, telegram, ...browser]) {
    const matched = normalizeLanguage(candidate);
    if (matched) return matched;
  }
  return 'en';
}
export const common = {
  en: {
    language: 'Language', languageZh: '简体中文', languageEn: 'English', back: 'Back', home: 'Home', settings: 'Settings',
    unavailable: 'Coming soon', unavailableBody: 'This feature is not available yet.',
    loading: 'Loading…', retry: 'Try again', empty: 'No items yet', noMatches: 'No matching items',
    notFound: 'Page not found', notFoundBody: 'Use the navigation to return to an available page.',
    pageError: 'Unable to display this page', unknown: 'Unavailable',
    startupError: 'Unable to restore this Telegram session. Reopen the app from Telegram.',
    devTitle: 'Development checks', request: 'Check API connection', cancel: 'Cancel request',
    connected: 'API connection available', draft: 'Sample input', details: 'Interaction sample',
    time: 'Time', amount: 'Amount', filter: 'Filter', page: 'Page',
  },
  'zh-CN': {
    language: '语言', languageZh: '简体中文', languageEn: 'English', back: '返回', home: '首页', settings: '设置',
    unavailable: '暂未开放', unavailableBody: '此功能将在后续版本开放。',
    loading: '加载中…', retry: '重试', empty: '暂无内容', noMatches: '没有符合条件的内容',
    notFound: '页面不存在', notFoundBody: '请通过导航返回可用页面。',
    pageError: '暂时无法显示此页面', unknown: '暂不可用',
    startupError: '无法恢复 Telegram 启动信息，请从 Telegram 重新打开应用。',
    devTitle: '开发检查', request: '检查 API 连接', cancel: '取消请求',
    connected: 'API 连接正常', draft: '示例输入', details: '交互样例',
    time: '时间', amount: '金额', filter: '筛选', page: '页码',
  },
};
export const errors = {
  en: {
    "WITHDRAWAL_TEST_USDT_ACCOUNT_REQUIRED": "Use a wallet with an existing associated account for this Solana Devnet test USDT mint.",
    "WITHDRAWAL_NILE_ACCOUNT_REQUIRED": "This wallet is not activated on TRON Nile. Enter an activated receiving address.",
    "WITHDRAWAL_USDC_ACCOUNT_REQUIRED": "This receiving wallet needs an existing USDC associated token account on Solana Devnet.",
    "TRANSACTION_RESTRICTED": "New transactions of this type are restricted. You can still check existing requests.",
    "PAYMENT_RESTRICTED": "Payments are restricted after identity replacement. Check the restriction end time.",
    "TRANSFER_AMOUNT_LIMIT": "Amount is outside your per-transfer limits.",
    "TRANSFER_DAILY_LIMIT": "Daily outgoing limit exceeded.",
    "INSUFFICIENT_BALANCE": "Insufficient available balance.",
    "WITHDRAWAL_BUDGET_TOO_LOW": "The USD limit must cover the network costs and leave an amount to withdraw.",
    "TRANSFER_REQUEST_CONFLICT": "Request key parameters differ. Keep the original payment information and check its result.",
    "TRANSFER_OUTCOME_UNKNOWN": "Payment outcome is unknown. Check the original payment.",
    "TRANSFER_BUSY": "Transfer is busy. Retry using the original request key.",
    MERCHANT_REGISTRATION_IN_USE: 'Another merchant already uses this enterprise registration. Check the jurisdiction and registration number.',
    "TRANSFER_RECIPIENT_UNAVAILABLE": "Recipient account is unavailable.",
    "TASK_NOT_MEMBER": "Follow the channel before claiming. In the sample, membership comes from the configured mock.",
    "TASK_CONTEXT_CHANGED": "The task or account context changed. Review the current rewards before confirming again.",
    "TASK_INVITATION_INVALID": "This invitation is unavailable. Check its task and inviter.",
    "TASK_INVITATION_REQUIRED_FIRST": "Complete your first task before creating invitations.",
    "TASK_REQUEST_CONFLICT": "The request key belongs to different claim details. Check the original result.",
    "TASK_OUTCOME_UNKNOWN": "Claim outcome is unknown. Check or retry the original request.",
    "TASK_BUSY": "The claim is busy. Retry the original request later.",
    "TASK_HISTORY_UNKNOWN": "Historical task rewards need reconciliation. Contact the platform.",
    "REWARD_TRANSFER_PRO_REQUIRED": "Pro is required for reward transfers.",
    "REWARD_TRANSFER_MINIMUM": "Transfer at least $2.00.",
    "REWARD_TRANSFER_REQUEST_CONFLICT": "Request parameters differ. Recover the original application.",
    "REWARD_TRANSFER_OUTCOME_UNKNOWN": "Outcome unknown. Check or retry the original application.",
    "REWARD_RISK_UNAVAILABLE": "Unable to obtain a risk decision. Retry the original application later.",
    "DRAW_UNAVAILABLE": "Draws are currently paused or unavailable. Check your original result if a request is pending.",
    "DRAW_VERSION_CHANGED": "Prize rules changed. Review the new rules before drawing again.",
    "DRAW_REQUEST_CONFLICT": "This draw request has different parameters. Recover the original request.",
    "DRAW_OUTCOME_UNKNOWN": "The draw outcome is unknown. Query or retry the original request.",
    "DRAW_BUSY": "This draw is busy. Retry the same request shortly.",
    "TASK_TELEGRAM_REQUIRED": "Bind Telegram before checking this task.",
    "TASK_UNAVAILABLE": "The task has changed or is unavailable. Refresh its details.",
    "TASK_ALREADY_COMPLETED": "This Telegram account has already used its attempt.",
    "TASK_BINDING_CHANGED": "Your identity changed. Refresh eligibility and check again.",
    "TASK_VERIFICATION_UNAVAILABLE": "Unable to verify membership now. No attempt was consumed. Try again later.",
    "IDENTITY_HISTORY_UNKNOWN": "Previous identity history needs verification. Contact the platform before binding.",

    generic: 'Unable to confirm the outcome. Check the current state or sign in again before retrying.', network: 'Unable to connect. Check your connection.',
    timeout: 'The request timed out. Its result may still be pending.', protocol: 'The server returned an unexpected response.',
    http: 'The service is temporarily unavailable.', cancelled: 'Request cancelled.',
    INVALID_ARGUMENT: 'Check the information you entered.', UNAUTHENTICATED: 'Your session has expired.',
    PERMISSION_DENIED: 'You do not have access to this action.', NOT_FOUND: 'The requested item was not found.',
    METHOD_NOT_ALLOWED: 'This action is not supported.', CONFLICT: 'The item has changed. Refresh and check its status.',
    UNPROCESSABLE: 'This action cannot be completed in the current state.', RATE_LIMITED: 'Too many requests. Try again later.',
    INTERNAL_ERROR: 'Unable to confirm the outcome. Check the current state or sign in again before retrying.', SERVICE_UNAVAILABLE: 'The service is temporarily unavailable.',
    REQUEST_TIMEOUT: 'The request timed out. Its result may still be pending.', PAYLOAD_TOO_LARGE: 'The submitted content is too large.',
    AUTH_PROOF_INVALID: 'The verification code or Telegram authorization is invalid or expired.',
    IDENTITY_OCCUPIED: 'This identity is linked to another account.',
    ANOTHER_IDENTITY_REQUIRED: 'Link another sign-in method first.',
    IDENTITY_ALREADY_BOUND: 'This sign-in method is already linked. Use the replacement option.',
  },
  'zh-CN': {
    "WITHDRAWAL_TEST_USDT_ACCOUNT_REQUIRED": "请使用已开通该 Solana Devnet 测试 USDT 关联账户的收款钱包。",
    "WITHDRAWAL_NILE_ACCOUNT_REQUIRED": "这个钱包尚未在 TRON Nile 激活，请输入已激活的收款地址。",
    "WITHDRAWAL_USDC_ACCOUNT_REQUIRED": "收款钱包尚未开通 Solana Devnet USDC 关联账户，请使用已开户的收款钱包。",
    "TRANSACTION_RESTRICTED": "此类新交易已受限，仍可查询原单。",
    "PAYMENT_RESTRICTED": "换绑后付款暂时受限，请查看限制到期时间。",
    "TRANSFER_AMOUNT_LIMIT": "金额不符合当前单笔限额。",
    "TRANSFER_DAILY_LIMIT": "已超过每日转出限额。",
    "INSUFFICIENT_BALANCE": "可用余额不足。",
    "WITHDRAWAL_BUDGET_TOO_LOW": "美元支出上限不足以覆盖本次费用并留下可到账金额。",
    "TRANSFER_REQUEST_CONFLICT": "原请求号参数不一致，请保留原付款信息并查询。",
    "TRANSFER_OUTCOME_UNKNOWN": "付款结果待确认，请查询原单。",
    "TRANSFER_BUSY": "转账处理中，请沿用原请求号重试。",
    MERCHANT_REGISTRATION_IN_USE: '其他商户已使用此企业登记信息，请核对登记地和登记号。',
    "TRANSFER_RECIPIENT_UNAVAILABLE": "收款账户不可用。",
    "TASK_NOT_MEMBER": "请先满足关注条件；样例的成员状态由 mock 配置提供。",
    "TASK_CONTEXT_CHANGED": "任务或账户上下文已变化，请核对当前收益后重新确认。",
    "TASK_INVITATION_INVALID": "邀请已失效或邀请者暂不可用，请核对任务及邀请信息。",
    "TASK_INVITATION_REQUIRED_FIRST": "完成首次任务后才能生成邀请。",
    "TASK_REQUEST_CONFLICT": "原请求号对应的领奖信息不同，请查询原结果。",
    "TASK_OUTCOME_UNKNOWN": "领奖结果待确认，请查询或重试原请求。",
    "TASK_BUSY": "领奖处理中，请稍后沿用原请求重试。",
    "TASK_HISTORY_UNKNOWN": "历史任务奖励需要核对，请联系平台处理。",
    "REWARD_TRANSFER_PRO_REQUIRED": "需要 Pro 才能申请转入。",
    "REWARD_TRANSFER_MINIMUM": "转入金额最低为 $2.00。",
    "REWARD_TRANSFER_REQUEST_CONFLICT": "申请参数冲突，请恢复原申请。",
    "REWARD_TRANSFER_OUTCOME_UNKNOWN": "结果待核实，请查询或重试原申请。",
    "REWARD_RISK_UNAVAILABLE": "暂时无法取得风控结果，请稍后重试原申请。",
    "DRAW_UNAVAILABLE": "抽奖当前暂停或未开放，如有未确认请求，请查询原结果。",
    "DRAW_VERSION_CHANGED": "奖表已变更，请查看最新规则后再次确认。",
    "DRAW_REQUEST_CONFLICT": "抽奖请求参数冲突，请恢复原请求。",
    "DRAW_OUTCOME_UNKNOWN": "抽奖结果待核实，请查询或重试原请求。",
    "DRAW_BUSY": "抽奖正在处理中，请稍后重试原请求。",
    "TASK_TELEGRAM_REQUIRED": "请先绑定 Telegram 再检查任务。",
    "TASK_UNAVAILABLE": "任务已变更或暂不可用，请刷新详情。",
    "TASK_ALREADY_COMPLETED": "该 Telegram 账户已使用本任务的参与次数。",
    "TASK_BINDING_CHANGED": "绑定身份已变化，请刷新资格后重新检查。",
    "TASK_VERIFICATION_UNAVAILABLE": "暂时无法核验关注状态，未消耗次数，请稍后重试。",
    "IDENTITY_HISTORY_UNKNOWN": "历史绑定记录需核实，请联系平台处理后再绑定。",

    generic: '无法确认操作结果，请先查询状态或重新登录，再决定是否重试。', network: '无法连接，请检查网络。',
    timeout: '请求超时，处理结果可能仍在确认中。', protocol: '服务返回的数据不符合预期。',
    http: '服务暂时不可用。', cancelled: '请求已取消。',
    INVALID_ARGUMENT: '请检查填写的信息。', UNAUTHENTICATED: '登录状态已失效。',
    PERMISSION_DENIED: '你没有此操作的权限。', NOT_FOUND: '未找到所请求的内容。',
    METHOD_NOT_ALLOWED: '暂不支持此操作。', CONFLICT: '内容状态已变化，请刷新后确认。',
    UNPROCESSABLE: '当前状态无法执行此操作。', RATE_LIMITED: '请求过于频繁，请稍后再试。',
    INTERNAL_ERROR: '无法确认操作结果，请先查询状态或重新登录，再决定是否重试。', SERVICE_UNAVAILABLE: '服务暂时不可用。',
    REQUEST_TIMEOUT: '请求超时，处理结果可能仍在确认中。', PAYLOAD_TOO_LARGE: '提交内容过大。',
    AUTH_PROOF_INVALID: '验证码或 Telegram 授权无效或已过期。',
    IDENTITY_OCCUPIED: '该身份已绑定其他账户。',
    ANOTHER_IDENTITY_REQUIRED: '请先绑定另一种登录方式。',
    IDENTITY_ALREADY_BOUND: '已绑定该登录方式，请使用换绑功能。',
  },
};
export function errorTranslationKey(error: { kind: string; code?: string | undefined }): string {
  const key = error.code ?? error.kind;
  return Object.hasOwn(errors.en, key) ? `errors:${key}` : 'errors:generic';
}
export async function createAppI18n(app: AppName, appResources: Record<Language, Record<string, string>>, telegramLanguage?: string) {
  let preferred: string | undefined;
  try { preferred = localStorage.getItem(languageKey(app)) ?? undefined; } catch { /* Memory-only mode. */ }
  const instance = createInstance();
  await instance.init({
    lng: selectLanguage(preferred, telegramLanguage, navigator.languages),
    fallbackLng: 'en', supportedLngs: [...SUPPORTED_LANGUAGES], load: 'currentOnly',
    defaultNS: 'app', fallbackNS: 'common', interpolation: { escapeValue: false },
    resources: {
      en: { common: common.en, errors: errors.en, app: appResources.en },
      'zh-CN': { common: common['zh-CN'], errors: errors['zh-CN'], app: appResources['zh-CN'] },
    },
  });
  const updateDocument = () => { document.documentElement.lang = instance.resolvedLanguage ?? 'en'; };
  updateDocument();
  instance.on('languageChanged', updateDocument);
  return instance;
}
