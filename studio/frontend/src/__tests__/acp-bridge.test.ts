import {afterEach,expect,it,vi} from "vitest";
const byID=vi.hoisted(()=>vi.fn());
vi.mock("@wailsio/runtime",()=>({Call:{ByID:byID},CancellablePromise:Promise}));
const host=window as unknown as {__YIFOLD_HOST__?:string;__YIFOLD_FORCE_DEMO__?:boolean};
afterEach(()=>{delete host.__YIFOLD_HOST__;delete host.__YIFOLD_FORCE_DEMO__;vi.clearAllMocks();});
it("HTTP 与演示桥不能访问 ACP，原生入口经生成绑定调用",async()=>{
  const {desktop}=await import("../desktop/client");
  expect(desktop.acpAvailable()).toBe(false);
  await expect(desktop.acpAgents("/repo")).rejects.toBeTruthy();
  host.__YIFOLD_FORCE_DEMO__=true;
  await expect(desktop.acpRead("id")).rejects.toBeTruthy();
  expect(byID).not.toHaveBeenCalled();
  delete host.__YIFOLD_FORCE_DEMO__;
  host.__YIFOLD_HOST__="wails";
  expect(desktop.acpAvailable()).toBe(true);
  byID.mockResolvedValue([]);
  await desktop.acpAgents("/repo");
  expect(byID).toHaveBeenCalledWith(911916563,"/repo");
});
