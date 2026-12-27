/**
 * [INPUT]: 原生 Studio 的 ACP 绑定。
 * [OUTPUT]: 仅表示外部 Agent 的可用性和单轮对话。
 * [POS]: 与内置 Run、任务审批和验收分离。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 */
export interface ACPAgent {
  id: string;
  name: string;
  cli: string;
  adapter: string;
  args: string[];
  executable: string;
  cli_installed: boolean;
  key_env: string;
  digest: string;
}

export interface ACPRequest {
  workspace: string;
  agent: string;
  digest: string;
  text: string;
  session: string;
  probe: boolean;
  network: boolean;
  use_key: boolean;
  previous: string;
}

export interface ACPView {
  id: string;
  agent: string;
  session: string;
  phase: string;
  stop_reason: string;
  answer: string;
  detail: string;
  tools: number;
  denied: number;
  capabilities: {load: boolean; resume: boolean; list: boolean};
  connected: boolean;
  running: boolean;
}
