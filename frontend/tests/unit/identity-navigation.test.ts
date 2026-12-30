import { expect, it, vi } from 'vitest';
import { createAppI18n } from '@dexwallet/i18n';
import * as account from '../../apps/user/src/api/account';
import { session } from '../../apps/user/src/auth/session';
import { appResources } from '../../apps/user/src/locales';
import { approveIdentity } from '../../apps/user/src/view/login/identity-impact';

it('leaving settings for assets invalidates a late identity preview', async () => {
  const i18n = await createAppI18n('user', appResources, 'en');
  const previous = location.href;
  try {
    history.replaceState(null, '', '#/settings');
    vi.spyOn(account, 'userRequest').mockResolvedValue({ revision: 1, replacement: false });
    const preview = approveIdentity({ identity: 'email', purpose: 'replace', email: 'example@example.test' }, session.capture(), i18n.t);
    // The hash router has changed the URL, but the old form has not unmounted.
    history.replaceState(null, '', '#/chain-assets');
    expect(await preview).toBeUndefined();
  } finally { history.replaceState(null, '', previous); }
});
