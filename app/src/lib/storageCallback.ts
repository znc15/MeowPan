// Capture the single-use ticket before bootstrap, lazy imports and API requests.
export type Draft = {
  driver: string;
  policyId?: string;
  fields: Record<string, string | boolean>;
  settings?: import('./api').PolicyWriteBody;
};
export type StorageReturn = Partial<Draft> & {
  error?: string;
  ticket?: string;
  authorized: boolean;
};
export const draftKey = 'meowpan_policy_draft';
function readReturn(): StorageReturn | undefined {
  const params = new URLSearchParams(location.search);
  if (location.pathname !== '/admin/storages' || !params.has('oauth_status')) return;
  history.replaceState(history.state, '', location.pathname);
  let draft: Draft | undefined;
  try {
    const raw = sessionStorage.getItem(draftKey);
    sessionStorage.removeItem(draftKey);
    if (raw) draft = JSON.parse(raw);
  } catch {
    draft = undefined;
  }
  const driver = params.get('driver') || draft?.driver;
  const ticket = params.get('oauth_ticket') || undefined;
  const policyId = params.get('policy_id') || draft?.policyId;
  const matches =
    !draft ||
    (draft.driver === driver && (!params.has('policy_id') || draft.policyId === policyId));
  if (!matches || !driver || params.get('oauth_status') !== 'ok' || (!policyId && !ticket)) {
    return {
      ...draft,
      driver: draft?.driver ?? driver,
      error: 'OAuth 授权未完成，请检查客户端配置和回调地址后重试。',
      authorized: false,
    };
  }
  return { ...draft, policyId, driver, ticket, authorized: true };
}
let pending = readReturn();
export function storageCallback() {
  return pending;
}
storageCallback.clear = () => {
  pending = undefined;
};
