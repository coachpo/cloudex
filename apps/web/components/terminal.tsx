"use client";

import { Translation, useT } from "@/components/i18n-provider";
import { useEffect, useEffectEvent, useRef, useState } from "react";
import { RotateCw, SquareTerminal } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Empty, Notice, Status } from "./shared";
import { wsPath } from "@/lib/api";

type TerminalUnavailableMessage = string | {error: Error; retry: () => void};

export function TerminalUnavailable({message}: {message: TerminalUnavailableMessage}) {
  const { t } = useT();
  return <section className="panel"><div className="section-head"><h2>{t("developmentTerminal")}</h2></div>
    {typeof message === "string" ? <Empty large icon={SquareTerminal}>{message}</Empty> :
      <Notice error={message.error} retry={message.retry}/>}</section>;
}

export function WorkspaceTerminal({id, canConnect, unavailableMessage}: {id: string; canConnect: boolean; unavailableMessage: TerminalUnavailableMessage}) {
  const { t } = useT();
  const terminalText = useEffectEvent(t);
  const mayDial = useEffectEvent(() => canConnect);
  const node = useRef<HTMLDivElement>(null);
  const reconnect = useRef<HTMLButtonElement>(null);
  const [attempt,setAttempt] = useState(0);
  const [startedAttempt,setStartedAttempt] = useState<number>();
  const [status,setStatus] = useState("connecting");

  // Admission can defer an unopened attempt. A socket that already dialed
  // owns its session until it closes, is replaced, or the view unmounts.
  const active = canConnect || startedAttempt === attempt;

  useEffect(() => {
    const target = node.current;
    if (!active || !target) return;
    let disposed = false;
    let cleanup = () => {};
    Promise.all([import("@xterm/xterm"),import("@xterm/addon-fit")]).then(([{Terminal},{FitAddon}])=>{
      if (disposed || !mayDial()) return;
      Terminal.strings.promptLabel = terminalText("terminalInput");
      Terminal.strings.tooMuchOutput = terminalText("terminalTooMuchOutput");
      const terminal = new Terminal({cursorBlink:true, fontSize:13, scrollback:1800,
        screenReaderMode: true, fontFamily:"\"JetBrains Mono Variable\", ui-monospace, SFMono-Regular, Menlo, monospace", theme:{background:"#141413",foreground:"#ecebe7",cursor:"#76a5f3",selectionBackground:"#2c3e63"}});
      const fit=new FitAddon();
      terminal.loadAddon(fit);
      terminal.open(target);
      terminal.attachCustomKeyEventHandler(e => {
        if(e.key==="Tab" && e.shiftKey) {
          if (e.type === "keydown") {
            e.preventDefault();
            reconnect.current?.focus();
          }
          return false;
        }
        return true;
      });
      const protocol = location.protocol==="https:" ? "wss:" : "ws:";
      const ws = new WebSocket(protocol+"//"+location.host+"/api/v1"+wsPath(id)+"/terminal");
      ws.binaryType="arraybuffer";
      setStartedAttempt(attempt);
      const sendSize=()=>{
        fit.fit();
        if(ws.readyState===WebSocket.OPEN) ws.send(JSON.stringify({type:"resize",cols:terminal.cols,rows:terminal.rows}));
      };
      const ro = new ResizeObserver(sendSize);
      ro.observe(target);
      ws.onopen=()=>{setStatus("connected");sendSize();};
      ws.onmessage=(e: MessageEvent<ArrayBuffer>)=>{terminal.write(new Uint8Array(e.data));};
      ws.onclose=()=>{if(!disposed){setStatus("offline");terminal.writeln("\r\n" + terminalText("shellDisconnected"));}};
      const encoder = new TextEncoder();
      // The API ends a terminal that receives a message over 64 KiB, so a large paste is sent in parts.
      const part = 32*1024;
      const send=(bytes: Uint8Array<ArrayBuffer>)=>{
        for(let i=0; i<bytes.length && ws.readyState===WebSocket.OPEN; i+=part) ws.send(bytes.subarray(i,i+part));
      };
      const input = terminal.onData(data=>send(encoder.encode(data)));
      const binary = terminal.onBinary(data=>send(Uint8Array.from(data,c=>c.charCodeAt(0))));
      cleanup=()=>{ro.disconnect();ws.onclose=null;ws.close();input.dispose();binary.dispose();terminal.dispose();};
    }).catch(()=>{
      if (!disposed && mayDial()) {
        setStartedAttempt(attempt);
        setStatus("offline");
      }
    });
    return ()=>{disposed=true;cleanup();};
  },[id,attempt,active]);

  if (!active) return <TerminalUnavailable message={unavailableMessage}/>;
  return <section className="terminal-frame" aria-labelledby="terminal-title">
    <div className="terminal-bar">
      <div className="min-w-0"><h2 id="terminal-title" className="text-[#ecebe7]">{t("developmentTerminal")}</h2>
        <p><Translation id="terminalHint" values={{ path: <code>/workspace/project</code> }}/></p></div>
      <div className="actions"><Status state={status} label={status==="offline"?t("disconnected"):undefined}/>
        <Button ref={reconnect} variant="outline" size="sm" aria-disabled={!canConnect}
          className="border-[#3b3b37] bg-transparent text-[#ecebe7] hover:bg-[#242422] hover:border-[#75746d] aria-disabled:opacity-50"
          onClick={() => {
            if (!canConnect) return;
            setStatus("connecting");
            setAttempt(attempt + 1);
          }}><RotateCw data-icon="inline-start"/>{t("reconnect")}</Button></div>
    </div>
    <div className="terminal-surface"><div ref={node}/></div>
  </section>;
}
