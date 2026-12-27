import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { NativeAssistantUserSetupRequest, NativeAssistantUserSetupConfirmRequest } from "../desktop/types";

// 实际生成 Wails ABI，仅替换宿主传输。无真实配置、凭据、探测或模型。
const byID = vi.hoisted(() => vi.fn<(...args: unknown[]) => Promise<unknown>>());
vi.mock("@wailsio/runtime", () => ({ Call: { ByID: byID }, CancellablePromise: Promise }));
const host = window as unknown as {
  __YIFOLD_HOST__?: string; __YIFOLD_BRIDGE__?: unknown; __YIFOLD_FORCE_DEMO__?: boolean;
  _wails?: unknown; wails?: unknown;
};
const servicePath = "../../bindings/github.com/fxbin/yifold/studio/backend/service.js";
function resetHost() {
  delete host.__YIFOLD_HOST__; delete host.__YIFOLD_BRIDGE__; delete host.__YIFOLD_FORCE_DEMO__;
  delete host._wails; delete host.wails;
  window.history.replaceState({}, "", "/");
}
const native = () => { host.__YIFOLD_HOST__ = "wails"; };
const sha = (c: string) => "sha256:" + c.repeat(64);
const q: NativeAssistantUserSetupRequest = {
  base_url: "https://Synthetic.example:443/v1", model: "synthetic-model", protocol: "openai-chat-completions",
  api_key_env: "YIFOLD_TEST_API_KEY", max_input_tokens: 16384, max_output_tokens: 4096, max_wall_seconds: 180,
  max_cost_usd: 1, input_usd_per_million: 2, output_usd_per_million: 5,
};
const proof = {
  config_digest: sha("a"), review_digest: sha("b"), reviewed_at: "2026-12-28T01:00:00.123456789Z",
  valid_until: "2026-12-28T01:05:00.123456789Z",
};
const preview = { status: "reviewable", ...proof, endpoint_origin: "https://Synthetic.example:443" };
const confirm: NativeAssistantUserSetupConfirmRequest = { ...q, ...proof, allow_local_setup: true };
const receipt = (status: string) => ({ status, config_digest: proof.config_digest });
const availableID = 624910452, previewID = 765670393, confirmID = 2024477429, readID = 3321426447;
function reply(value: unknown) { byID.mockResolvedValueOnce(true); byID.mockResolvedValueOnce(value); }

describe("初次本机用户级配置原生桥", () => {
  beforeEach(() => { resetHost(); vi.resetModules(); byID.mockReset(); byID.mockRejectedValue(new Error("意外 RPC")); });
  afterEach(() => { resetHost(); vi.doUnmock(servicePath); });

  it("明确预览/确认/按原摘要冷读，与探测、模型、准入独立", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    expect(desktop.nativeAssistantUserSetupAvailable()).toBe(true);
    expect(byID).not.toHaveBeenCalled();
    byID.mockResolvedValueOnce(true);
    expect(await desktop.assistantUserSetupAvailable()).toBe(true);
    reply(preview);
    expect(await desktop.previewAssistantUserSetupNative(q)).toEqual(preview);
    reply(receipt("created"));
    expect(await desktop.confirmAssistantUserSetupNative(confirm)).toEqual(receipt("created"));
    for (const status of ["matching", "other", "absent", "unconfirmed"]) {
      reply(receipt(status));
      expect(await desktop.readAssistantUserSetupStatusNative(proof.config_digest)).toEqual(receipt(status));
    }
    expect(byID.mock.calls).toEqual([[availableID], [availableID], [previewID, q], [availableID], [confirmID, confirm],
      ...Array.from({ length: 4 }, () => [[availableID], [readID, { config_digest: proof.config_digest }]]).flat()]);
  });

  it("允许四协议、原路径和字面回环，以及0美元无金额上限；不消耗或探测模型", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    const rows = [
      { ...q, base_url: "https://synthetic.example/v1/", protocol: "openai-responses", max_cost_usd: 0, input_usd_per_million: 0, output_usd_per_million: 0 },
      { ...q, base_url: "http://127.0.0.2:8080/v1", protocol: "anthropic-messages", max_input_tokens: 2, max_output_tokens: 2, max_wall_seconds: 1 },
      { ...q, base_url: "http://[::1]:8080", protocol: "gemini-generate-content", max_input_tokens: 1000000, max_output_tokens: 1000000, max_wall_seconds: 1800 },
      { ...q, base_url: "https://synthetic.example", max_cost_usd: 0.026624 }, // 8192*2e-6 + 2048*5e-6，精确预算边界
    ] as const;
    for (const row of rows) {
      const result = { ...preview, endpoint_origin: row.base_url.split("/").slice(0, 3).join("/") };
      reply(result);
      expect(await desktop.previewAssistantUserSetupNative(row)).toEqual(result);
      expect(byID.mock.calls[byID.mock.calls.length - 1]).toEqual([previewID, row]);
    }
    expect(byID).toHaveBeenCalledTimes(8);
  });

  it.each(["http", "demo", "cached"])("%s 禁止原生配置创建与冷读，不回退旧配置、探测或HTTP", async mode => {
    if (mode === "cached") native();
    const fake = {
      NativeAssistantUserSetupAvailable: vi.fn(), PreviewAssistantUserSetupNative: vi.fn(), ConfirmAssistantUserSetupNative: vi.fn(),
      ReadAssistantUserSetupStatusNative: vi.fn(), PreviewAssistantProbeNative: vi.fn(), ConfirmAssistantProbeNative: vi.fn(),
    };
    if (mode === "demo") host.__YIFOLD_BRIDGE__ = fake;
    const { desktop } = await import("../desktop/client");
    const { Bindings } = await import("../desktop/wails-api");
    delete host.__YIFOLD_HOST__;
    expect(desktop.nativeAssistantUserSetupAvailable()).toBe(false);
    expect(await desktop.assistantUserSetupAvailable()).toBe(false);
    await expect(desktop.previewAssistantUserSetupNative(q)).rejects.toThrow();
    await expect(desktop.confirmAssistantUserSetupNative(confirm)).rejects.toThrow();
    await expect(desktop.readAssistantUserSetupStatusNative(proof.config_digest)).rejects.toThrow();
    await expect(Bindings.PreviewAssistantUserSetupNative(q)).rejects.toThrow();
    expect(byID).not.toHaveBeenCalled();
    for (const fn of Object.values(fake)) expect(fn).not.toHaveBeenCalled();
  });

  it("预览确切10字段，拒绝附加路径、凭据、模型发送或访问器", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    const { Bindings } = await import("../desktop/wails-api");
    const call = desktop.previewAssistantUserSetupNative as (...args: unknown[]) => Promise<unknown>;
    const direct = Bindings.PreviewAssistantUserSetupNative as (...args: unknown[]) => Promise<unknown>;
    const access = vi.fn();
    await expect(call()).rejects.toThrow();
    await expect(direct(q, undefined)).rejects.toThrow();
    for (const value of [
      null, [], Object.create(q), Object.defineProperty({ ...q }, "model", { get: access }),
      { ...q, [Symbol("hidden")]: true }, { ...q, workspace: "/tmp/synthetic" }, { ...q, config_path: "/tmp/synthetic" },
      { ...q, api_key: "synthetic-value" }, { ...q, allow_model_send: true }, { ...q, protocol: "other" },
      { ...q, model: " bad" }, { ...q, model: "sk-" + "x".repeat(16) }, { ...q, model: "x".repeat(257) },
      { ...q, api_key_env: "1KEY" }, { ...q, api_key_env: "KEY=value" }, { ...q, api_key_env: "x".repeat(129) },
    ]) await expect(call(value)).rejects.toThrow();
    expect(access).not.toHaveBeenCalled();
    expect(byID).not.toHaveBeenCalled();
  });

  it("端点字面协议/地址/端口/路径严格限定，不接受明文远端、凭据或URL歧义", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    for (const url of [
      "http://synthetic.example/v1", "http://localhost/v1", "http://127.1/v1", "http://2130706433/v1",
      "http://127.0.0.1:0/v1", "http://127.0.0.1:65536/v1", "http://[::2]/v1",
      "https://user@synthetic.example/v1", "https://synthetic.example?", "https://synthetic.example/#",
      "https://synthetic.example/%2e", "https://synthetic.example/v1/../v2", "https://synthetic.example/./v1",
      "https://synthetic.example//v1", "https://synthetic.example/\\v1", "HTTPS://synthetic.example/v1",
      "https://synthetic.example/ v1", "https://synthetic.example./v1", "https://synthetic.example/sk-" + "x".repeat(16), "https://synthetic.example/v1\n", "https://-invalid.example/v1",
    ]) await expect(desktop.previewAssistantUserSetupNative({ ...q, base_url: url })).rejects.toThrow();
    expect(byID).not.toHaveBeenCalled();
  });

  it("限额数字精确有限且足以覆盖已配置探测两腿，拒绝隐性0/溢出与误差扩大", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    for (const patch of [
      { max_input_tokens: 1 }, { max_output_tokens: 1.5 }, { max_input_tokens: 1_000_001 },
      { max_output_tokens: Infinity }, { max_wall_seconds: 0 }, { max_wall_seconds: 1801 },
      { max_cost_usd: NaN }, { max_cost_usd: -1 }, { max_cost_usd: -0 }, { input_usd_per_million: -0 },
      { output_usd_per_million: Infinity }, { input_usd_per_million: Number.MIN_VALUE },
      { max_cost_usd: 0.02662399999999999 }, { input_usd_per_million: 0 }, { output_usd_per_million: 0 },
    ]) await expect(desktop.previewAssistantUserSetupNative({ ...q, ...patch })).rejects.toThrow();
    expect(byID).not.toHaveBeenCalled();
  });

  it("预览返回严格blocked2/reviewable6；不回显输入、路径、凭据或伪造准入", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    for (const reason of ["existing", "invalid", "unsupported"]) {
      const blocked = { status: "blocked", reason }; reply(blocked);
      expect(await desktop.previewAssistantUserSetupNative(q)).toEqual(blocked);
    }
    const access = vi.fn();
    for (const result of [
      null, {}, Object.create(preview), Object.defineProperty({ ...preview }, "endpoint_origin", { get: access }),
      { status: "blocked", reason: "missing_credential" }, { status: "blocked", reason: "existing", config_digest: proof.config_digest },
      { ...preview, endpoint_origin: q.base_url }, { ...preview, endpoint_origin: "https://other.example" },
      { ...preview, endpoint_origin: "https://Synthetic.example" }, { ...preview, config_digest: sha("0") },
      { ...preview, review_digest: proof.config_digest }, { ...preview, reviewed_at: "2026-02-30T01:00:00Z" },
      { ...preview, valid_until: "2026-12-28T01:05:00.123456788Z" },
      { ...preview, api_key_env: q.api_key_env }, { ...preview, admitted: true }, { ...preview, [Symbol("hidden")]: true },
    ]) {
      reply(result); await expect(desktop.previewAssistantUserSetupNative(q)).rejects.toThrow();
    }
    expect(access).not.toHaveBeenCalled();
    expect(byID.mock.calls.every(call => call[0] === availableID || call[0] === previewID)).toBe(true);
  });

  it("确认只收原十字段和五证明字段，精准5分钟UTC、原摘要、独立literal许可", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    const call = desktop.confirmAssistantUserSetupNative as (...args: unknown[]) => Promise<unknown>;
    for (const value of [
      q, null, { ...confirm, allow_local_setup: false }, { ...confirm, allow_local_setup: "true" },
      { ...confirm, allow_model_send: true }, { ...confirm, config_digest: sha("0") },
      { ...confirm, review_digest: confirm.config_digest }, { ...confirm, valid_until: "2026-12-28T01:05:00.123456790Z" },
      { ...confirm, reviewed_at: "2026-12-28T01:00:00.123456789+00:00" }, { ...confirm, base_url: "http://localhost/v1" },
    ]) await expect(call(value)).rejects.toThrow();
    await expect(call(confirm, undefined)).rejects.toThrow();
    expect(byID).not.toHaveBeenCalled();
  });

  it("创建未知和冷读未知不重发；拒绝其他配置摘要、额外成功声明或状态混淆", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    const { Bindings } = await import("../desktop/wails-api");
    reply(receipt("unconfirmed"));
    expect(await desktop.confirmAssistantUserSetupNative(confirm)).toEqual(receipt("unconfirmed"));
    expect(byID.mock.calls).toEqual([[availableID], [confirmID, confirm]]);
    const direct = Bindings.ReadAssistantUserSetupStatusNative as (...args: unknown[]) => Promise<unknown>;
    const read = desktop.readAssistantUserSetupStatusNative as (...args: unknown[]) => Promise<unknown>;
    await expect(read()).rejects.toThrow(); await expect(read(proof.config_digest, undefined)).rejects.toThrow();
    await expect(read(sha("0"))).rejects.toThrow(); await expect(read({ config_digest: proof.config_digest })).rejects.toThrow();
    await expect(direct({ config_digest: proof.config_digest, workspace: "/tmp/other" })).rejects.toThrow();
    expect(byID).toHaveBeenCalledTimes(2);
    for (const result of [receipt("matching"), { ...receipt("created"), config_digest: sha("c") }, { ...receipt("created"), endpoint_origin: preview.endpoint_origin }]) {
      reply(result); await expect(desktop.confirmAssistantUserSetupNative(confirm)).rejects.toThrow();
    }
    for (const result of [receipt("created"), { ...receipt("matching"), config_digest: sha("c") }, { ...receipt("other"), admitted: true }]) {
      reply(result); await expect(desktop.readAssistantUserSetupStatusNative(proof.config_digest)).rejects.toThrow();
    }
    expect(byID.mock.calls.filter(call => call[0] === readID)).toHaveLength(3);
    expect(byID.mock.calls.filter(call => call[0] === confirmID)).toHaveLength(4);
  });

  it("能力失败/丢失回执不自动请求其他RPC；等待能力时固定原请求、宿主变化则拒绝", async () => {
    native();
    const { desktop } = await import("../desktop/client");
    byID.mockResolvedValueOnce(false); expect(await desktop.assistantUserSetupAvailable()).toBe(false);
    byID.mockResolvedValueOnce("true"); await expect(desktop.assistantUserSetupAvailable()).rejects.toThrow();
    byID.mockResolvedValueOnce(false); await expect(desktop.confirmAssistantUserSetupNative(confirm)).rejects.toThrow();
    expect(byID.mock.calls).toEqual([[availableID], [availableID], [availableID]]);
    byID.mockResolvedValueOnce(true); byID.mockRejectedValueOnce(new Error("回执连接丢失"));
    await expect(desktop.confirmAssistantUserSetupNative(confirm)).rejects.toThrow("回执连接丢失");
    expect(byID.mock.calls.slice(3)).toEqual([[availableID], [confirmID, confirm]]);
    let resolve!: (value: unknown) => void;
    byID.mockImplementationOnce(() => new Promise(r => { resolve = r; }));
    const mutable = { ...confirm };
    byID.mockResolvedValueOnce(receipt("created"));
    const pending = desktop.confirmAssistantUserSetupNative(mutable);
    mutable.base_url = "https://other.synthetic.example";
    resolve(true); expect(await pending).toEqual(receipt("created"));
    expect(byID.mock.calls[byID.mock.calls.length - 1]).toEqual([confirmID, confirm]);
    byID.mockImplementationOnce(() => new Promise(r => { resolve = r; }));
    const stale = desktop.previewAssistantUserSetupNative(q); delete host.__YIFOLD_HOST__; resolve(true);
    await expect(stale).rejects.toThrow();
    expect(byID).toHaveBeenCalledTimes(8);
  });

  it.each(["Health", "NativeAssistantUserSetupAvailable", "PreviewAssistantUserSetupNative", "ConfirmAssistantUserSetupNative", "ReadAssistantUserSetupStatusNative"])("旧绑定缺少 %s 即关闭入口", async missing => {
    native();
    vi.doMock(servicePath, async () => ({ ...(await vi.importActual<Record<string, unknown>>(servicePath)), [missing]: undefined }));
    const { desktop } = await import("../desktop/client");
    expect(desktop.nativeAssistantUserSetupAvailable()).toBe(false);
    expect(await desktop.assistantUserSetupAvailable()).toBe(false);
    await expect(desktop.previewAssistantUserSetupNative(q)).rejects.toThrow();
    await expect(desktop.confirmAssistantUserSetupNative(confirm)).rejects.toThrow();
    await expect(desktop.readAssistantUserSetupStatusNative(proof.config_digest)).rejects.toThrow();
    expect(byID).not.toHaveBeenCalled();
  });
});
