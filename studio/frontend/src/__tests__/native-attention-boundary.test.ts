import {afterEach,beforeEach,describe,expect,it,vi} from "vitest";

// Actual generated service and proxy, only local transport replaced in the
// ABI cases. A separate incomplete-host fixture deliberately omits Health.
const byID=vi.hoisted(()=>vi.fn<(...args:unknown[])=>Promise<unknown>>());
vi.mock("@wailsio/runtime",()=>({Call:{ByID:byID},CancellablePromise:Promise}));
const servicePath="../../bindings/github.com/fxbin/yifold/studio/backend/service.js";
type Globals={_wails?:unknown;wails?:unknown;__YIFOLD_HOST__?:string;__YIFOLD_BRIDGE__?:unknown;__YIFOLD_FORCE_DEMO__?:boolean};
const host=window as unknown as Globals;
function reset(){delete host._wails;delete host.wails;delete host.__YIFOLD_HOST__;delete host.__YIFOLD_BRIDGE__;delete host.__YIFOLD_FORCE_DEMO__;window.history.replaceState({},"","/");}
const view={at:"2027-01-03T08:00:00+08:00",agenda:[],mandates:[],issues:[],opportunities:[],gaps:["待办未录入"]};
describe("已有 ReadAttention 原生零参读取边界",()=>{
  beforeEach(()=>{reset();vi.resetModules();vi.doUnmock(servicePath);byID.mockReset();byID.mockRejectedValue(new Error("unexpected RPC"));});
  afterEach(()=>{reset();vi.doUnmock(servicePath);});
  it("真实生成native ABI只读一次、原transport错误不重发",async()=>{
    host.__YIFOLD_HOST__="wails";const {desktop:d}=await import("../desktop/client");
    expect(byID).not.toHaveBeenCalled();byID.mockResolvedValueOnce(view);
    expect(await d.readAttention()).toEqual(view);
    expect(byID.mock.calls).toEqual([[2293341864]]);
    byID.mockRejectedValueOnce(new Error("本机只读暂失败"));
    await expect(d.readAttention()).rejects.toThrow("本机只读暂失败");
    expect(byID.mock.calls).toEqual([[2293341864],[2293341864]]);
  });
  it.each(["http","demo","cached"] as const)("%s 非原生客户端和缓存代理均零RPC/演示调用",async(mode)=>{
    const fake=vi.fn(async()=>view);
    if(mode==="cached")host.__YIFOLD_HOST__="wails";
    if(mode==="demo")host.__YIFOLD_BRIDGE__={ReadAttention:fake};
    const {desktop:d}=await import("../desktop/client");const {Bindings:b}=await import("../desktop/wails-api");
    const cached=b.ReadAttention;delete host.__YIFOLD_HOST__;
    // If captured while native, then the host disappeared, it must still
    // re-check the real host at invocation rather than using cached transport.
    await expect(d.readAttention()).rejects.toThrow();
    await expect(b.ReadAttention()).rejects.toThrow();
    await expect(cached()).rejects.toThrow();
    expect(byID).not.toHaveBeenCalled();expect(fake).not.toHaveBeenCalled();
  });
  it("旧宿主带wails标志但缺真实Health，不准降级到注入的演示结果",async()=>{
    const fake=vi.fn(async()=>view),broken=vi.fn(async()=>view);
    host.__YIFOLD_HOST__="wails";host.__YIFOLD_BRIDGE__={ReadAttention:fake};
    vi.doMock(servicePath,()=>({Health:undefined,ReadAttention:broken}));
    const {desktop:d}=await import("../desktop/client");const {Bindings:b}=await import("../desktop/wails-api");
    await expect(d.readAttention()).rejects.toThrow();await expect(b.ReadAttention()).rejects.toThrow();
    expect(fake).not.toHaveBeenCalled();expect(broken).not.toHaveBeenCalled();expect(byID).not.toHaveBeenCalled();
  });
  it("原速读不接受占位undefined/null、自定义资料/路径或额外参数",async()=>{
    host.__YIFOLD_HOST__="wails";const {desktop:d}=await import("../desktop/client");const {Bindings:b}=await import("../desktop/wails-api");
    const clients=[d.readAttention,b.ReadAttention] as Array<(...args:unknown[])=>Promise<unknown>>;
    for(const call of clients)for(const args of [[undefined],[null],[{path:"/tmp/example",role:"organizer"}],[{scope:"example"}],[{},{}]])await expect(call(...args)).rejects.toThrow();
    expect(byID).not.toHaveBeenCalled();
  });
});
