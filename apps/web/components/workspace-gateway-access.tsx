"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import Link from "next/link";
import { useT } from "@/components/i18n-provider";
import { Button } from "@/components/ui/button";
import { change, wsPath, type GrantBinding } from "@/lib/api";
import { gatewayCheckPath, grantBindingQuery, type GatewayCheckStatus } from "@/lib/grants";
import type { MessageKey } from "@/lib/i18n";
import { Loading, Notice, Status } from "./shared";

const readinessLabels = {
  unbound: "grantBindingUnbound",
  pending: "grantBindingPending",
  ready: "grantCredentialInstalled",
  unavailable: "grantUnavailable",
} satisfies Record<GrantBinding["readiness"], MessageKey>;

const resultLabels = {
  reachable: "gatewayCheckReachable",
  not_ready: "gatewayCheckNotReady",
  host_unavailable: "gatewayCheckHost",
  runtime_unavailable: "gatewayCheckRuntime",
  dns_failed: "gatewayCheckDNS",
  tls_failed: "gatewayCheckTLS",
  route_failed: "gatewayCheckRoute",
  auth_failed: "gatewayCheckAuth",
  connection_failed: "gatewayCheckConnection",
  gateway_error: "gatewayCheckResponse",
} satisfies Record<GatewayCheckStatus, MessageKey>;

function GatewayCheck({ id }: { id: string }) {
  const { t } = useT();
  const client = useQueryClient();
  const check = useMutation({
    mutationFn: () => change<{ status: GatewayCheckStatus }>(gatewayCheckPath(id), "POST"),
    onSuccess: ({ status }) => {
      if (status === "not_ready") {
        void client.invalidateQueries({ queryKey: grantBindingQuery(id).queryKey, exact: true });
      }
    },
  });

  return <div className="view-grid">
    <div className="actions">
      <Button type="button" variant="outline" size="sm" disabled={check.isPending} onClick={() => check.mutate()}>
        {t(check.isPending ? "gatewayChecking" : "gatewayCheck")}
      </Button>
    </div>
    {check.error && <Notice error={check.error}/>}
    <div role="status" className={check.data ? "muted" : "sr-only"}>
      {check.data && t(resultLabels[check.data.status] ?? "gatewayCheckResponse")}
    </div>
  </div>;
}

export function WorkspaceGatewayAccess({ id, generation, running }: { id: string; generation: number; running: boolean }) {
  const { t } = useT();
  const query = useQuery(grantBindingQuery(id));
  const binding = query.data;
  const ready = binding?.readiness === "ready";

  return <section className="panel view-grid" aria-labelledby="workspace-gateway-access">
    <div className="section-head mb-0">
      <h2 id="workspace-gateway-access">{t("grantBindingHeading")}</h2>
      {binding && !query.error && <Status state={ready ? "succeeded" : binding.readiness} label={t(readinessLabels[binding.readiness])}/>}
    </div>
    {query.error ? <Notice error={query.error} retry={() => query.refetch()}/> : !binding ? <Loading label={t("loading")}/> : <>
      {binding.reason === "gateway_not_configured" && <p className="muted">{t("grantGatewayDisabled")}</p>}
      <Link className="link" href={wsPath(id) + "/settings#workspace-grant"}>
        {t(binding.readiness === "unbound" ? "grantBindingChoose" : "grantBindingManage")}
      </Link>
      {ready && running && <GatewayCheck key={`${id}:${generation}:${binding.binding_revision}`} id={id}/>}
    </>}
  </section>;
}
