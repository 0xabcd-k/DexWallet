import { decodeData } from '@dexwallet/api-client';
import type { SupportHistoryData, SupportMessage, SupportSendRequest, SupportStatusData } from '@dexwallet/api-contract/platform';
import { userRequest } from './account';

const messages = '/v1/user/support/messages';

export function supportHistory(signal: AbortSignal | undefined, before?: number) {
  return userRequest(before ? messages + '?before=' + before : messages, decodeData<SupportHistoryData>, signal ? { signal } : {});
}
export function sendToSupport(body: SupportSendRequest) {
  return userRequest(messages, decodeData<SupportMessage>, { method: 'POST', body });
}
export function supportStatus(signal: AbortSignal) {
  return userRequest('/v1/user/support/status', decodeData<SupportStatusData>, { signal });
}
