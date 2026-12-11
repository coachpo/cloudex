"use client";

import { useT } from "@/components/i18n-provider";
import { useEffect, useRef, useState } from "react";
import { useIsMutating, useMutation, useQueryClient } from "@tanstack/react-query";
import { Button } from "@/components/ui/button";
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription,
  AlertDialogFooter, AlertDialogHeader, AlertDialogTitle, AlertDialogTrigger } from "@/components/ui/alert-dialog";
import { Notice } from "./shared";
import { idempotencyKey, mutationOutcomeUnknown, repositoryCredentialKey, submitWorkspaceOperation, workspaceState, wsPath,
  type Accepted, type Workspace } from "@/lib/api";
import { grantBindingQuery, grantsQuery } from "@/lib/grants";

type Kind = "start" | "stop" | "rebuild" | "reset" | "delete";
type LifecycleRequest = Readonly<{
  kind: Kind;
  key: string;
  body: Readonly<{confirm: string; purge: boolean}>;
}>;
export type LifecycleReceipt = { key: string; kind: Kind; result: Accepted };
export type LifecycleFeedback = {
  failure?: { kind: Exclude<Kind, "delete">; reason: string };
  onSubmit: (key: string) => void;
  onQueued: (receipt: LifecycleReceipt) => void;
};
const labels = { start: "start", stop: "stop", rebuild: "rebuild", reset: "resetProject", delete: "deleteWorkspace" } as const;
const effects = {
  stop: "stopEffects",
  rebuild: "rebuildEffects",
  reset: "resetEffects",
  delete: "deleteEffects",
} as const;

export function Lifecycle({workspace, busy, failure: latestFailure, onSubmit, onQueued, destructive = false, startBlocked = false}:
  LifecycleFeedback & {workspace: Workspace; busy: boolean; destructive?: boolean; startBlocked?: boolean}) {
  const { t } = useT();
  const client = useQueryClient();
  const savingCredential = useIsMutating({ mutationKey: repositoryCredentialKey(workspace.id) }) > 0;
  const bindingKey = grantBindingQuery(workspace.id).queryKey;
  const savingGrant = useIsMutating({ mutationKey: bindingKey }) > 0;
  const [purge,setPurge] = useState(false);
  const mutation = useMutation({
    mutationFn: ({kind, body, key}: LifecycleRequest) =>
      submitWorkspaceOperation(wsPath(body.confirm) + (kind === "delete" ? "" : "/" + kind),
        kind === "delete" ? "DELETE" : "POST", body, key, body.confirm),
    onSuccess: (result, {kind, key}) => {
      onQueued({ key, kind, result });
      client.invalidateQueries({queryKey:["workspaces"]});
      client.invalidateQueries({queryKey:["access",workspace.id]});
      client.invalidateQueries({queryKey: bindingKey});
      if (kind === "delete") client.invalidateQueries({queryKey: grantsQuery.queryKey});
      // Stay pending until the page has read the queued operation. Until then
      // the actions look idle, and another click would be refused as busy.
      return Promise.all([
        client.invalidateQueries({queryKey:["operations"]}),
        client.invalidateQueries({queryKey:["workspace",workspace.id]}),
      ]);
    },
  });
  const actions = useRef<HTMLDivElement>(null);
  const focusedAction = useRef<HTMLElement | null>(null);
  const state = workspaceState(workspace);
  const request = mutation.variables;
  const failure = latestFailure && destructive === (latestFailure.kind === "reset") ? latestFailure : undefined;
  // An unverified Start can also report the same error in the Workspace status.
  const startErrorAlreadyShown = failure?.kind === "start" && failure.reason === workspace.error;
  const uncertainRequest = mutationOutcomeUnknown(mutation.error) ? request : undefined;
  const disabled = busy || mutation.isPending || !!uncertainRequest;
  const awaitingCredential = (kind: Kind) => (savingGrant || savingCredential) && (kind === "rebuild" || kind === "reset");
  useEffect(() => {
    // Start and Stop replace each other when the state changes. Keep keyboard
    // focus on the action that took the place of the one that had it.
    const replaced = focusedAction.current?.isConnected === false && document.activeElement === document.body;
    focusedAction.current = null;
    if (replaced) actions.current?.querySelector<HTMLElement>("button")?.focus();
  }, [state]);
  function submit(request: LifecycleRequest) {
    onSubmit(request.key);
    mutation.mutate(request);
  }
  function queue(kind: Kind) {
    if (disabled || awaitingCredential(kind)) return;
    submit({
      kind,
      key: idempotencyKey(),
      body: {confirm: workspace.id, purge: kind === "delete" && purge},
    });
  }
  // Triggers stay focusable while unavailable, so focus can return to them.
  const confirm = (kind: Exclude<Kind,"start">) => <AlertDialog key={kind} onOpenChange={open=>{if(open)setPurge(false);}}>
    <AlertDialogTrigger asChild><Button type="button" variant={destructive ? "destructive" : "outline"} className="aria-disabled:opacity-50"
      aria-disabled={disabled || awaitingCredential(kind)}
      onClick={event => { if (disabled || awaitingCredential(kind)) event.preventDefault(); }}>{t(labels[kind])}</Button></AlertDialogTrigger>
    <AlertDialogContent>
      <AlertDialogHeader><AlertDialogTitle>{t("lifecycleConfirm", { action: t(labels[kind]), name: workspace.name })}</AlertDialogTitle>
        <AlertDialogDescription>{t(effects[kind])}</AlertDialogDescription></AlertDialogHeader>
      {kind==="delete" && <label className="label-inline rounded-md border border-border bg-[var(--sunken)] px-3 py-2"><input type="checkbox" checked={purge} onChange={e=>setPurge(e.target.checked)}/>
        {t("purgeWorkspace")}</label>}
      <AlertDialogFooter><AlertDialogCancel>{t("keepWorkspace")}</AlertDialogCancel>
        <AlertDialogAction variant={destructive ? "danger" : "default"} disabled={disabled || awaitingCredential(kind)} onClick={()=>queue(kind)}>{t(labels[kind])}</AlertDialogAction>
      </AlertDialogFooter>
    </AlertDialogContent>
  </AlertDialog>;
  return <div className="grid gap-3">
    <div className="actions" ref={actions} onFocus={event => { focusedAction.current = event.target; }}>
      {destructive ? <>{confirm("reset")}{confirm("delete")}</> : <>
        {(state==="running" || state==="paused") && confirm("stop")}
        {state==="stopped" && !!workspace.generation &&
          <Button type="button" variant="outline" className="aria-disabled:opacity-50" aria-disabled={disabled || startBlocked}
            onClick={()=>{ if (!startBlocked) queue("start"); }}>{t("start")}</Button>}
        {confirm("rebuild")}
      </>}
    </div>
    {mutation.error && <Notice error={mutation.error}
      retry={uncertainRequest && !awaitingCredential(uncertainRequest.kind) ? ()=>submit(uncertainRequest) : undefined}/>}
    {failure && !startErrorAlreadyShown && <Notice heading={t("lifecycleFailed", { action: t(labels[failure.kind]) })} error={new Error(failure.reason)}/>}
  </div>;
}
