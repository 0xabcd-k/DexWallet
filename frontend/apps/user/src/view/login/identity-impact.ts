import { Dialog } from 'antd-mobile';
import { ApiError, decodeData } from '@dexwallet/api-client';
import type { IdentityApproval, IdentityImpactData, IdentityImpactRequest } from '@dexwallet/api-contract/platform';
import type { useTranslation } from '@dexwallet/i18n';
import { showAppGuide } from '../transfers/app-download';
import { userRequest } from '../../api/account';
import { session, type Session } from '../../auth/session';
type Translate = ReturnType<typeof useTranslation>['t'];

export async function approveIdentity(input: IdentityImpactRequest, ticket: Session, t: Translate, allowReplacement = true): Promise<IdentityApproval | undefined> {
  // Hash navigation can finish before the old form's effect cleanup runs.
  const source = window.location.hash;
  const impact = await userRequest('/v1/user/identities/impact', decodeData<IdentityImpactData>, { method: 'POST', body: input }, ticket);
  if (window.location.hash !== source) return;
  if (!Number.isSafeInteger(impact.revision) || impact.revision < 0 || typeof impact.replacement !== 'boolean') throw new ApiError('protocol');
  if (impact.replacement && !allowReplacement) {
    await showAppGuide(t, 'identity');
    return;
  }
  if (impact.replacement && !await Dialog.confirm({ title: t('replacementTitle'), content: [input.email, t('replacementWarning')].filter(Boolean).join(' · '), confirmText: t('confirm'), cancelText: t('cancel') })) return;
  if (window.location.hash !== source) return;
  if (!session.matches(ticket)) throw new ApiError('cancelled');
  return { expectedRevision: impact.revision, expectedReplacement: impact.replacement };
}
