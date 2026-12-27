/**
 * [INPUT]: 当前工作区和原生 ACP 客户端。
 * [OUTPUT]: 五个启动项、协议检测、受控文本对话与停止。
 * [POS]: 独立于内置任务。离开时停止本面板发起的连接。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 */
import {useEffect, useRef, useState} from "react";
import type {ACPAgent, ACPView} from "../desktop/acp";
import {desktop} from "../desktop/client";
import "./acp.css";

const phases: Record<string, string> = {
  starting: "正在启动", initializing: "正在协商协议", opening: "正在连接会话",
  responding: "正在回复", ready: "握手通过", failed: "连接或请求失败",
  auth_required: "需要认证", finished: "本轮结束", cancelled: "已取消", unknown: "结果未确认，请先核对外部会话",
};
const reasons: Record<string, string> = {
  max_tokens: "达到输出上限", max_turn_requests: "达到请求上限", refusal: "Agent 拒绝了请求",
};

export default function ACPPanel({workspace}: {workspace: string}) {
  const [agents, setAgents] = useState<ACPAgent[]>([]);
  const [selected, setSelected] = useState("");
  const [text, setText] = useState("");
  const [session, setSession] = useState("");
  const [network, setNetwork] = useState(false);
  const [key, setKey] = useState(false);
  const [confirmed, setConfirmed] = useState(false);
  const [view, setView] = useState<ACPView>();
  const [probes, setProbes] = useState<Record<string, ACPView>>({});
  const [history, setHistory] = useState<{question:string; answer:string}[]>([]);
  const [question, setQuestion] = useState("");
  const [problem, setProblem] = useState("");
  const [busy, setBusy] = useState(false);
  const [stopping, setStopping] = useState(false);
  const current = useRef("");
  const pending = useRef(false);
  const lifetime = useRef(0);
  const chosen = agents.find(a => a.id === selected);
  const connected = Boolean(view?.connected);
  const locked = busy || connected || stopping;
  const count = agents.filter(a => a.digest).length;

  function choose(id: string) {
    setSelected(id); setView(undefined); setHistory([]); setQuestion(""); setSession("");
    setConfirmed(false); setNetwork(false); setKey(false); setProblem(""); current.current = "";
  }

  async function refresh() {
    if (pending.current || connected || stopping) return;
    const epoch = lifetime.current;
    pending.current = true; setBusy(true); setProblem("");
    try {
      const rows = await desktop.acpAgents(workspace);
      if (epoch !== lifetime.current) return;
      setAgents(rows); setProbes({});
      choose(rows.find(row => row.digest)?.id ?? rows[0]?.id ?? "");
    } catch {
      if (epoch === lifetime.current) {
        setAgents([]); setProblem("无法读取启动项。请检查工作区、命令策略及原生沙箱。");
      }
    } finally {
      if (epoch === lifetime.current) {pending.current = false; setBusy(false);}
    }
  }

  useEffect(() => {
    return () => {
      lifetime.current++;
      if (current.current) void desktop.acpStop(current.current).catch(() => undefined);
    };
  }, []);

  async function start(probe: boolean) {
    if (!chosen?.digest || stopping || pending.current || !confirmed || (!probe && !text.trim())) return;
    const epoch = lifetime.current;
    const previous = connected && view ? view.id : "";
    const q = {
      workspace, agent: chosen.id, digest: chosen.digest, previous,
      session: probe ? "" : previous && view ? view.session : session.trim(),
      network: !probe && network, use_key: !probe && network && key,
      probe, text: probe ? "" : text,
    };
    pending.current = true; setBusy(true); setProblem(""); setConfirmed(false);
    try {
      let next = await desktop.acpStart(q);
      const id = next.id;
      if (lifetime.current !== epoch) {await desktop.acpStop(id); return;}
      current.current = id;
      if (previous && view) setHistory(h => [...h, {question, answer: view.answer}].slice(-8));
      else setHistory([]);
      setQuestion(q.text);
      if (!probe) setText("");
      for (;;) {
        if (lifetime.current !== epoch) return;
        if (next.id !== id || next.agent !== q.agent) throw new Error();
        setView(next);
        if (!next.running) break;
        await new Promise(resolve => setTimeout(resolve, 200));
        if (lifetime.current !== epoch) return;
        next = await desktop.acpRead(id);
      }
      if (probe) setProbes(old => ({...old, [chosen.id]: next}));
    } catch {
      if (lifetime.current === epoch) {
        setProblem("请求结果未确认。先核对外部会话，不要重复发送。");
        if (current.current) void desktop.acpStop(current.current).catch(() => undefined);
      }
    } finally {
      if (lifetime.current === epoch) {pending.current = false; setBusy(false); setStopping(false);}
    }
  }

  useEffect(() => {
    if (!view?.connected || busy || view.running) return;
    const id = view.id;
    const timer = window.setInterval(() => {
      void desktop.acpRead(id).then(value => {
        if (!pending.current && current.current === id && value.id === id && !value.connected) {
          setView(value);
          setConfirmed(false);
        }
      }).catch(() => {
        if (!pending.current && current.current === id) setProblem("无法确认连接状态，请先断开。");
      });
    }, 5000);
    return () => window.clearInterval(timer);
  }, [view, busy]);

  async function stop() {
    const id = current.current;
    if (!id || stopping) return;
    setStopping(true); setConfirmed(false);
    try {
      await desktop.acpStop(id);
      const final = await desktop.acpRead(id);
      if (current.current === id && final.id === id && !final.running) setView(final);
    } catch {setProblem("停止结果未确认，请核对外部进程。");}
    finally {setStopping(false);}
  }

  return <details className="acp" onToggle={e => {
    if (e.currentTarget.open && !agents.length) void refresh();
  }}>
    <summary>外部 Agent <small>ACP · 只读会话</small>
      {busy && <small role="status">进行中</small>}
    </summary>
    <div className="acp-body">
      <header><span>找到 {count} 个 ACP 入口 · {workspace}</span>
        <button disabled={locked} onClick={refresh}>刷新</button>
      </header>
      <div className="acp-list">
        {agents.map(a => <button key={a.id} disabled={locked} aria-pressed={selected === a.id}
          onClick={() => choose(a.id)}>
          <strong>{a.name}</strong>
          <code>{[a.adapter, ...a.args].join(" ")}</code>
          <span>{!a.digest ? (a.cli_installed ? "缺少适配器" : "未找到入口") :
            probes[a.id]?.phase === "ready" ? "握手通过" : probes[a.id] ? "握手失败" : "待检测"}</span>
        </button>)}
      </div>
      {chosen && !chosen.digest && <p>需要 {chosen.adapter}{!chosen.cli_installed && chosen.cli !== chosen.adapter ? " 和 " + chosen.cli : ""}。请在安装后刷新。YiFold 不会自动下载软件。</p>}
      {chosen?.digest && <>
        <p><code>{chosen.executable}</code>{!chosen.cli_installed && <> · 未找到 {chosen.cli}，适配器可能需要额外依赖。</>}</p>
        <div className="acp-feed" aria-live="polite">
          {history.map((h,i) => <div key={i}><strong>{h.question}</strong><p>{h.answer}</p></div>)}
          {question && <strong>{question}</strong>}
          {view?.answer && <p>{view.answer}</p>}
          {view && <div className="acp-status">
            {phases[view.phase]} {reasons[view.stop_reason]} {view.detail}
            {view.session && <div>{view.connected ? "当前会话" : "已断开"} <code>{view.session}</code> · 工具 {view.tools} · 已拒绝授权 {view.denied}</div>}
            {view.phase === "ready" && <div>{view.capabilities.resume ? "可直接续接" : "不支持直接续接"} · {view.capabilities.load ? "可加载历史" : "不支持加载历史"} · 尚未验证模型</div>}
          </div>}
        </div>
        {!connected && <label>恢复会话（可选）
          <input disabled={busy} value={session} maxLength={256} placeholder="留空新建，或填写外部会话 ID"
            onChange={e => {setSession(e.target.value); setConfirmed(false);}} />
        </label>}
        <textarea aria-label="给外部 Agent 的消息" rows={3} disabled={busy} value={text}
          placeholder={connected ? "继续当前会话…" : "填写要发送的消息…"}
          onChange={e => {setText(e.target.value);setConfirmed(false);}} />
        <p>使用临时主目录，项目只读，拒绝工具授权。外部程序能读取本机文件，联网时可能发送数据。只运行可信程序。离开任务中心或空闲五分钟后断开。</p>
        <div className="acp-options">
          <label><input type="checkbox" disabled={locked} checked={network}
            onChange={e => {setNetwork(e.target.checked);setKey(false);setConfirmed(false);}} />允许联网</label>
          {network && <label><input type="checkbox" disabled={locked} checked={key}
            onChange={e => {setKey(e.target.checked);setConfirmed(false);}} />传入 {chosen.key_env}</label>}
          <label><input type="checkbox" disabled={busy} checked={confirmed}
            onChange={e => setConfirmed(e.target.checked)} />确认本次使用 {chosen.name}</label>
        </div>
        <footer>
          {!connected && <button disabled={busy || !confirmed} onClick={() => start(true)}>离线检测</button>}
          {(connected || busy && view?.running) && <button disabled={stopping} onClick={stop}>{busy ? "停止" : "断开"}</button>}
          <button className="acp-send" disabled={!confirmed || !text.trim() || busy || stopping} onClick={() => start(false)}>
            {connected ? "继续发送" : session.trim() ? "恢复并发送" : "新建并发送"}
          </button>
        </footer>
      </>}
      {problem && <p role="alert">{problem}</p>}
    </div>
  </details>;
}
