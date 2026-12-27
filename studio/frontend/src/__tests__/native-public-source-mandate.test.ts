import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const methods = [
  "PreviewPublicSourceNative", "ConfirmPublicSourceNative", "PreviewSignalMandateNative",
  "ConfirmSignalMandateNative", "ReadSignalMandateStatusNative",
] as const;
const raw = vi.hoisted(() => ({
  Health: vi.fn(), PreviewPublicSourceNative: vi.fn(), ConfirmPublicSourceNative: vi.fn(),
  PreviewSignalMandateNative: vi.fn(), ConfirmSignalMandateNative: vi.fn(),
  ReadSignalMandateStatusNative: vi.fn(), TickMandate: vi.fn(), StartRun: vi.fn(),
}));
vi.mock("../../bindings/github.com/fxbin/yifold/studio/backend/service.js", () => raw);
const win = window as unknown as {_wails?: unknown; __YIFOLD_HOST__?: string; __YIFOLD_BRIDGE__?: unknown};
const digest = (c: string) => "sha256:" + c.repeat(64);
const item = "item_123_" + "a".repeat(22), mandate = "mandate_123_" + "b".repeat(22);
const q = {url: "https://example.test/news", match: "原始文字", kind: "signal" as const, allow_public_read: true as const};
const confirm = {...q, base_digest: digest("a"), source_digest: digest("b"), review_digest: digest("c")};
const track = {base_digest: digest("a"), record_id: item, title: "追踪", match: q.match, every_minutes: 15, duration_hours: 1, checks: 1};
const reviewed = {...track, mandate_id: mandate, created_at: "2026-12-27T00:00:00.123456789Z",
  until: "2026-12-27T01:00:00.123456789Z", valid_until: "2026-12-27T00:05:00.123456789Z", review_digest: digest("c")};
const args = [q, confirm, track, reviewed, mandate];
function reset() {
  delete win._wails; delete win.__YIFOLD_HOST__; delete win.__YIFOLD_BRIDGE__; window.history.replaceState({}, "", "/");
}
describe("公开摘录与定期委托仅限原生显式操作", () => {
  beforeEach(() => { vi.resetModules(); vi.resetAllMocks(); reset(); });
  afterEach(reset);
  it("预览、确认、冷查逐次分离，失败不重试或执行其他动作", async () => {
    win.__YIFOLD_HOST__ = "wails";
    const { desktop } = await import("../desktop/client");
    expect(desktop.nativePublicSourceAvailable()).toBe(true);
    expect(desktop.nativeSignalMandateAvailable()).toBe(true);
    raw.PreviewPublicSourceNative.mockResolvedValue({status:"existing",record_id:item});
    expect(await desktop.previewPublicSourceNative(q)).toEqual({status:"existing",record_id:item});
    expect(raw.ConfirmPublicSourceNative).not.toHaveBeenCalled();
    raw.ConfirmPublicSourceNative.mockRejectedValue(new Error("来源变化"));
    await expect(desktop.confirmPublicSourceNative(confirm)).rejects.toThrow("来源变化");
    await desktop.previewSignalMandateNative(track);
    expect(raw.ConfirmSignalMandateNative).not.toHaveBeenCalled();
    await desktop.confirmSignalMandateNative(reviewed);
    expect(raw.ReadSignalMandateStatusNative).not.toHaveBeenCalled();
    await desktop.readSignalMandateStatusNative(mandate);
    for (const [i,name] of methods.entries()) {
      expect(raw[name]).toHaveBeenCalledTimes(1); expect(raw[name]).toHaveBeenCalledWith(args[i]);
    }
    expect(raw.TickMandate).not.toHaveBeenCalled(); expect(raw.StartRun).not.toHaveBeenCalled();
  });
  it.each(["http","demo","cached"])("%s 不可通过绑定或客户端抵达原生方法", async (mode) => {
    if (mode === "cached") win.__YIFOLD_HOST__ = "wails";
    if (mode === "demo") win.__YIFOLD_BRIDGE__ = raw;
    const { desktop } = await import("../desktop/client"); const { Bindings } = await import("../desktop/wails-api");
    const cached = methods.map(m => Bindings[m] as (arg: unknown) => Promise<unknown>);
    delete win.__YIFOLD_HOST__;
    expect(desktop.nativePublicSourceAvailable()).toBe(false); expect(desktop.nativeSignalMandateAvailable()).toBe(false);
    const client = [desktop.previewPublicSourceNative,desktop.confirmPublicSourceNative,desktop.previewSignalMandateNative,
      desktop.confirmSignalMandateNative,desktop.readSignalMandateStatusNative] as Array<(arg: unknown) => Promise<unknown>>;
    for (const [i,name] of methods.entries()) {
      await expect(cached[i](args[i])).rejects.toThrow(); await expect(client[i](args[i])).rejects.toThrow();
      expect(raw[name]).not.toHaveBeenCalled();
    }
  });
  it("精确字段、参数个数、不可见属性和访问器必须在转发之前拒绝", async () => {
    win.__YIFOLD_HOST__ = "wails";
    const { desktop } = await import("../desktop/client");
    const { Bindings } = await import("../desktop/wails-api");
    const client = [desktop.previewPublicSourceNative,desktop.confirmPublicSourceNative,desktop.previewSignalMandateNative,
      desktop.confirmSignalMandateNative,desktop.readSignalMandateStatusNative] as Array<(...a: unknown[]) => Promise<unknown>>;
    for (const [i,name] of methods.entries()) {
      const run = Bindings[name] as (...a: unknown[]) => Promise<unknown>; const dto = args[i];
      await expect(client[i](dto, "额外参数")).rejects.toThrow();
      await expect(run()).rejects.toThrow(); await expect(run(dto, 1)).rejects.toThrow();
      if (typeof dto === "object") {
        for (const key of Object.keys(dto)) {
          const missing = {...dto} as Record<string,unknown>; delete missing[key]; await expect(run(missing)).rejects.toThrow();
        }
        const getter = vi.fn(); const hidden = Object.defineProperty({...dto},"role",{get:getter});
        for (const bad of [Object.create(dto),{...dto,path:"/tmp"},{...dto,[Symbol()]:1},hidden]) await expect(run(bad)).rejects.toThrow();
        expect(getter).not.toHaveBeenCalled();
      }
      expect(raw[name]).not.toHaveBeenCalled();
    }
  });
  it("原始 URL、明确公网读取许可、字节上限与摘要拒绝模糊输入", async () => {
    win.__YIFOLD_HOST__ = "wails"; const { Bindings } = await import("../desktop/wails-api");
    const run = Bindings.PreviewPublicSourceNative as (a: unknown) => Promise<unknown>;
    for (const url of ["http://example.test","https://example.test:443","https://example.test:","https://u@example.test",
      "https://example.test/p?","https://example.test/p#","https://example.test/p q","https://example.test\\path","https://localhost/","https:///example.test","https://example.test/"+"一".repeat(165)]) {
      await expect(run({...q,url})).rejects.toThrow();
    }
    for (const bad of [{kind:"intent"},{allow_public_read:false},{allow_public_read:"true"},{match:"a\nb"},{match:" 中"},{match:"字".repeat(171)}])
      await expect(run({...q,...bad})).rejects.toThrow();
    for (const key of ["base_digest","source_digest","review_digest"]) await expect(Bindings.ConfirmPublicSourceNative({...confirm,[key]:"bad"})).rejects.toThrow();
    for (const review_digest of [confirm.base_digest,confirm.source_digest]) await expect(Bindings.ConfirmPublicSourceNative({...confirm,review_digest})).rejects.toThrow();
    expect(raw.PreviewPublicSourceNative).not.toHaveBeenCalled(); expect(raw.ConfirmPublicSourceNative).not.toHaveBeenCalled();
    for (const kind of ["case","counterexample","signal"]) await run({...q,kind,match:"字".repeat(170)+"ab"});
    expect(raw.PreviewPublicSourceNative).toHaveBeenCalledTimes(3);
  });
  it("信号标识、精确期限和预算范围；状态查询只接收委托标识", async () => {
    win.__YIFOLD_HOST__ = "wails"; const { Bindings } = await import("../desktop/wails-api");
    const run = Bindings.PreviewSignalMandateNative as (a: unknown) => Promise<unknown>;
    for (const bad of [{url:q.url},{role:"explorer"},{record_id:mandate},{base_digest:"bad"},{title:"字".repeat(86)},{match:""},
      {every_minutes:14},{every_minutes:43201},{duration_hours:0},{duration_hours:2161},{checks:1.1},{checks:513}])
      await expect(run({...track,...bad})).rejects.toThrow();
    for (const key of ["mandate_id","valid_until","until","created_at","review_digest"]) {
      await expect(Bindings.ConfirmSignalMandateNative({...reviewed,[key]:"bad"})).rejects.toThrow();
    }
    await expect(Bindings.ConfirmSignalMandateNative({...reviewed,review_digest:reviewed.base_digest})).rejects.toThrow();
    await expect(Bindings.ReadSignalMandateStatusNative(item)).rejects.toThrow();
    await run({...track,every_minutes:43200,duration_hours:2160,checks:512});
    expect(raw.PreviewSignalMandateNative).toHaveBeenCalledTimes(1); expect(raw.ConfirmSignalMandateNative).not.toHaveBeenCalled();
  });
});
