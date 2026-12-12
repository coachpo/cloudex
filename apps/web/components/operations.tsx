"use client";

import { useT } from "@/components/i18n-provider";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { History } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Empty, Notice, Status } from "./shared";
import { statusName, type MessageKey, type Translate } from "@/lib/i18n";
import { cancelOperation, markWorkspaceDeleted, stamp, wsPath, type Operation } from "@/lib/api";
import { grantsQuery } from "@/lib/grants";

const verbs: Record<string, MessageKey | undefined> = {
  create: "create", start: "start", stop: "stop", rebuild: "rebuild", reset: "resetData", delete: "delete",
  "purge-retained-volumes": "purgeRetainedVolumes",
};

export function operationName(t: Translate, type: string) {
  const key = verbs[type];
  return key ? t(key) : statusName(t, type);
}

const cancellable = (op: Operation) => op.status === "queued" && op.attempts === 0;

export function Operations({ rows, names, canCancel = false }: {rows: Operation[]; names?: Map<string,string>; canCancel?: boolean}) {
  const { locale, t } = useT();
  const client = useQueryClient();
  const router = useRouter();
  const cancel = useMutation({
    mutationFn: (o: Operation) => cancelOperation(o.id),
    onSettled: async (result, _error, o) => {
      // Cancelling an undispatched create also cancels the workspace.
      if (o.type === "create") {
        void client.invalidateQueries({queryKey:["workspaces"]});
        void client.invalidateQueries({queryKey:grantsQuery.queryKey});
        if (result) {
          await markWorkspaceDeleted(client, o.workspace_id);
          router.replace("/workspaces");
        } else void client.invalidateQueries({queryKey:["workspace",o.workspace_id]});
      }
      // Lost acknowledgements and dispatch races also need a fresh operation state.
      await client.invalidateQueries({queryKey:["operations"]});
    },
  });
  if (!rows.length) return <Empty icon={History}>{t("noOperations")}</Empty>;
  return <>
    <ol className="operations">{rows.map(o => <li key={o.id} data-state={o.status}>
      <div className="op-row"><strong>{operationName(t, o.type)}
        {names && <span className="muted font-normal"> · <Link className="link" href={wsPath(o.workspace_id)}>
          {names.get(o.workspace_id) ?? <code>{o.workspace_id.slice(0,8)}</code>}</Link></span>}</strong>
        <Status state={o.status}/></div>
      <div className="op-meta"><span>{o.target_generation > 0 ? t("generationNumber", { number: o.target_generation.toLocaleString(locale) }) + " · " : ""}{stamp(locale, o.created_at)}</span>
        {canCancel && cancellable(o) &&
          <Button variant="outline" size="xs" disabled={cancel.isPending} onClick={() => cancel.mutate(o)}>{t("cancel")}</Button>}
      </div>
      {o.type === "delete" && o.status === "succeeded" && typeof o.purge === "boolean" &&
        <p className="small muted">{t(o.purge ? "volumesPurgedOnDelete" : "volumesRetainedOnDelete")}</p>}
      {o.error && <p className="op-error">{o.error}</p>}
    </li>)}</ol>
    {cancel.error && rows.some(o => o.id === cancel.variables.id && cancellable(o)) && <Notice error={cancel.error}/>}
  </>;
}
