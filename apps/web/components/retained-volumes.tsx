"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef } from "react";
import Link from "next/link";
import { useT } from "@/components/i18n-provider";
import { active, api, APIError, byteSize, cancelOperation, hostPath, hostQuery, idempotencyKey, mutationOutcomeUnknown,
  noResponseMessage, stamp, submitWorkspaceOperation, wsPath } from "@/lib/api";
import { Notice, Status } from "./shared";
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription,
  AlertDialogFooter, AlertDialogHeader, AlertDialogTitle, AlertDialogTrigger } from "./ui/alert-dialog";
import { Button } from "./ui/button";

type RetainedVolume = {
  workspace_id: string;
  workspace_name: string;
  deleted_at: string;
  reserved_disk_bytes: number;
  cleanup_operation_id?: string;
  cleanup_status?: string;
  cleanup_can_cancel: boolean;
  cleanup_error?: string;
};

export const retainedVolumesKey = (hostID: string) => ["retained-volumes", hostID] as const;

export function RetainedVolumes({ hostID }: { hostID: string }) {
  const { locale, t } = useT();
  const client = useQueryClient();
  const queryKey = retainedVolumesKey(hostID);
  const path = hostPath(hostID) + "/retained-volumes";
  const requestKeys = useRef(new Map<string, { key: string; previousCleanup?: string }>());
  const heading = useRef<HTMLHeadingElement>(null);
  const cancelTrigger = useRef<HTMLButtonElement>(null);
  const cancelledRowPurgeTrigger = useRef<HTMLButtonElement>(null);
  const volumeRows = useQuery({
    queryKey,
    queryFn: async ({ signal }) => {
      const rows = await api<RetainedVolume[]>(path, { signal });
      if (!Array.isArray(rows)) throw new APIError(200, noResponseMessage);
      return rows;
    },
    // A Workspace deletion can add retained volumes even when the list is empty.
    refetchInterval: query => query.state.data?.some(row => active(row.cleanup_status)) ? 2500 : hostQuery(hostID).refetchInterval,
  });
  const purge = useMutation({
    mutationFn: async (row: RetainedVolume) => {
      const id = row.workspace_id;
      const previous = requestKeys.current.get(id);
      const key = previous && previous.previousCleanup === row.cleanup_operation_id ? previous.key : idempotencyKey();
      requestKeys.current.set(id, { key, previousCleanup: row.cleanup_operation_id });
      try {
        const receipt = await submitWorkspaceOperation(path + "/" + encodeURIComponent(id) + "/purge", "POST", { confirm: id }, key, id);
        requestKeys.current.delete(id);
        return receipt;
      } catch (error) {
        if (error instanceof Error && !mutationOutcomeUnknown(error)) requestKeys.current.delete(id);
        throw error;
      }
    },
    onSuccess: async (receipt, row) => {
      await client.cancelQueries({ queryKey, exact: true });
      client.setQueryData<RetainedVolume[]>(queryKey, rows => rows?.map(current => current.workspace_id === row.workspace_id
        ? { ...current, cleanup_operation_id: receipt.operation_id, cleanup_status: receipt.status, cleanup_can_cancel: false, cleanup_error: undefined }
        : current));
      void client.invalidateQueries({ queryKey: ["operations"] });
    },
    onSettled: async () => {
      await client.invalidateQueries({ queryKey, exact: true });
    },
  });
  const cancel = useMutation({
    mutationFn: ({ operationID }: { operationID: string; workspaceID: string }) => cancelOperation(operationID),
    onSettled: async (result, error, { operationID, workspaceID }) => {
      await client.cancelQueries({ queryKey, exact: true });
      if (result || error instanceof APIError && error.code === "WORKSPACE_BUSY") {
        client.setQueryData<RetainedVolume[]>(queryKey, rows => rows?.map(row =>
          row.workspace_id === workspaceID && row.cleanup_operation_id === operationID
            ? { ...row, cleanup_status: result?.status ?? row.cleanup_status, cleanup_can_cancel: false,
              cleanup_error: result ? undefined : row.cleanup_error }
            : row));
      }
      await Promise.all([
        client.invalidateQueries({ queryKey, exact: true }),
        client.invalidateQueries({ queryKey: ["operations"] }),
      ]);
    },
  });
  useEffect(() => {
    if (cancelTrigger.current?.isConnected === false) {
      cancelTrigger.current = null;
      if (document.activeElement === document.body) (cancelledRowPurgeTrigger.current ?? heading.current)?.focus();
    }
  }, [volumeRows.data]);
  const rows = volumeRows.data ?? [];
  const confirmedGone = volumeRows.isSuccess && purge.variables !== undefined &&
    !rows.some(row => row.workspace_id === purge.variables?.workspace_id);
  useEffect(() => {
    if (confirmedGone) {
      void client.invalidateQueries({ queryKey: ["host-capacity", hostID], exact: true });
      if (document.activeElement === document.body) heading.current?.focus();
    }
  }, [client, confirmedGone, hostID]);

  if (!rows.length && !volumeRows.error && !confirmedGone) return null;
  return <section className="panel" aria-labelledby="retained-volumes-heading">
    <div className="section-head"><h2 ref={heading} tabIndex={-1} id="retained-volumes-heading">{t("retainedVolumes")}</h2></div>
    {volumeRows.error && <Notice error={volumeRows.error} retry={() => volumeRows.refetch()}/>}
    {confirmedGone && purge.variables && <p className="muted wrap-anywhere" role="status">{t("retainedVolumesPurged", { name: purge.variables.workspace_name })} <code>{purge.variables.workspace_id}</code></p>}
    {rows.length > 0 && <ul className="divide-y divide-border">
      {rows.map(row => {
        const mutating = purge.isPending || cancel.isPending;
        const busy = mutating || active(row.cleanup_status);
        const cancellableID = row.cleanup_can_cancel ? row.cleanup_operation_id : undefined;
        const error = purge.variables?.workspace_id === row.workspace_id && purge.variables.cleanup_operation_id === row.cleanup_operation_id
          ? purge.error : undefined;
        const cancellationRequested = cancel.variables?.workspaceID === row.workspace_id;
        const cancelError = cancellationRequested && cancel.variables?.operationID === row.cleanup_operation_id && active(row.cleanup_status)
          ? cancel.error : undefined;
        return <li key={row.workspace_id} className="grid items-start gap-2 py-3 sm:grid-cols-[minmax(0,1fr)_auto]">
          <div className="min-w-0">
            <p className="wrap-anywhere font-medium">{row.workspace_name}</p>
            <Link className="link small wrap-anywhere" href={wsPath(row.workspace_id)}><code>{row.workspace_id}</code></Link>
            <p className="muted">{t("retainedVolumeDisk", { size: byteSize(row.reserved_disk_bytes, locale) })} · {stamp(locale, row.deleted_at)}</p>
          </div>
          <div className="actions">
            {row.cleanup_status && <Status state={row.cleanup_status}/>}
            {cancellableID && <Button type="button" size="sm" variant="outline" aria-disabled={mutating} className="aria-disabled:opacity-50"
              aria-label={t("cancelRetainedCleanupFor", { name: row.workspace_name }) + " " + row.workspace_id} onClick={event => {
                if (!mutating) {
                  cancelTrigger.current = event.currentTarget;
                  cancel.mutate({ workspaceID: row.workspace_id, operationID: cancellableID });
                }
              }}>{t("cancelRetainedCleanup")}</Button>}
            <AlertDialog>
              <AlertDialogTrigger asChild><Button type="button" size="sm" variant="outline" aria-disabled={busy} className="aria-disabled:opacity-50"
                ref={cancellationRequested ? cancelledRowPurgeTrigger : undefined}
                aria-label={t("purgeRetainedVolumesTitle", { name: row.workspace_name }) + " " + row.workspace_id}
                onClick={event => { if (busy) event.preventDefault(); }}>{t("purgeRetainedVolumes")}</Button></AlertDialogTrigger>
              <AlertDialogContent>
                <AlertDialogHeader>
                  <AlertDialogTitle>{t("purgeRetainedVolumesTitle", { name: row.workspace_name })}</AlertDialogTitle>
                  <AlertDialogDescription><code className="block wrap-anywhere">{row.workspace_id}</code>{t("purgeRetainedVolumesEffects")}</AlertDialogDescription>
                </AlertDialogHeader>
                <AlertDialogFooter>
                  <AlertDialogCancel>{t("keepRetainedVolumes")}</AlertDialogCancel>
                  <AlertDialogAction variant="danger" disabled={busy} onClick={() => purge.mutate(row)}>{t("purgeRetainedVolumes")}</AlertDialogAction>
                </AlertDialogFooter>
              </AlertDialogContent>
            </AlertDialog>
          </div>
          {row.cleanup_error && <p className="op-error wrap-anywhere sm:col-span-2">{row.cleanup_error}</p>}
          {error && <div className="sm:col-span-2">{mutationOutcomeUnknown(error)
            ? <p className="notice" role="alert">{t("purgeRetainedVolumesUnconfirmed")}</p>
            : <Notice error={error}/>}</div>}
          {cancelError && <div className="sm:col-span-2">{mutationOutcomeUnknown(cancelError)
            ? <p className="notice" role="alert">{t("retainedCleanupCancellationUnconfirmed")}</p>
            : cancelError instanceof APIError && cancelError.code === "WORKSPACE_BUSY"
              ? <p className="notice" role="alert">{t("retainedCleanupCancellationUnavailable")}</p>
              : <Notice error={cancelError}/>}</div>}
        </li>;
      })}
    </ul>}
  </section>;
}
