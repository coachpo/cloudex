import { useT } from "@/components/i18n-provider";
import { grantChannel, grantName, grantStatusLabels, type ManagedGrant } from "@/lib/grants";

export function bindingName(grant: ManagedGrant) {
  const name = grantName(grant);
  const identity = grant.channel === "chatgpt" ? grant.client_id : grant.upstream_user_id || grant.subject;
  return [name, grantChannel(grant.channel), identity !== name && identity, grant.upstream_workspace_id].filter(Boolean).join(" · ");
}

export function GrantOptions({ grants, selected }: { grants: ManagedGrant[]; selected: string }) {
  const { t } = useT();
  return <>
    <option value="">{t("grantBindingUnbound")}</option>
    {selected && !grants.some(grant => grant.id === selected) &&
      <option value={selected} disabled>{t("grantUnavailable")}</option>}
    {grants.map(grant => <option key={grant.id} value={grant.id} disabled={grant.status !== "active"}>
      {bindingName(grant)}{grant.status === "active" ? "" : " · " + t(grantStatusLabels[grant.status])}
    </option>)}
  </>;
}
