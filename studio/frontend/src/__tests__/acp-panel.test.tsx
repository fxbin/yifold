/**
 * [INPUT]: 模拟的原生启动目录和既有会话。
 * [OUTPUT]: 覆盖显式授权、断网探测、续聊与离开时停止。
 * [POS]: 不启动外部 Agent。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 */
import {render,screen,fireEvent,waitFor} from "@testing-library/react";
import {beforeEach,it,vi,expect} from "vitest";
import ACPPanel from "../workbench/ACPPanel";

const api = vi.hoisted(() => ({acpAgents:vi.fn(),acpStart:vi.fn(),acpStop:vi.fn(),acpRead:vi.fn()}));
vi.mock("../desktop/client",()=>({desktop:api}));
const row = {id:"codex",name:"Codex",adapter:"codex-acp",cli:"codex",args:[],executable:"/bin/codex-acp",digest:"digest",key_env:"OPENAI_API_KEY",cli_installed:true};
const answer = {id:"one",agent:"codex",session:"s1",connected:true,running:false,phase:"finished",answer:"<script>data</script>",capabilities:{load:true,resume:false}};
beforeEach(()=>{
  vi.resetAllMocks();
  api.acpAgents.mockResolvedValue([row,{...row,id:"pi",name:"Pi Agent",adapter:"pi-acp",executable:"",digest:""}]);
  api.acpStop.mockResolvedValue(undefined);
});
async function open() {
  const page=render(<ACPPanel workspace="/repo"/>);
  expect(api.acpAgents).not.toHaveBeenCalled();
  fireEvent.click(screen.getByText("外部 Agent"));
  await screen.findByText("Codex");
  return page;
}
it("检测不会继承勾选的联网和凭据，也不发送草稿",async()=>{
  await open();
  fireEvent.click(screen.getByText("允许联网"));
  fireEvent.click(screen.getByText("传入 OPENAI_API_KEY"));
  fireEvent.change(screen.getByRole("textbox",{name:"给外部 Agent 的消息"}),{target:{value:"private draft"}});
  expect(screen.getByText("离线检测")).toBeDisabled();
  fireEvent.click(screen.getByText("确认本次使用 Codex"));
  api.acpStart.mockResolvedValue({...answer,connected:false,phase:"ready",session:"",answer:""});
  fireEvent.click(screen.getByText("离线检测"));
  await screen.findByText(/尚未验证模型/);
  expect(api.acpStart).toHaveBeenCalledWith({agent:"codex",digest:"digest",workspace:"/repo",session:"",previous:"",probe:true,network:false,use_key:false,text:""});
  expect(screen.getByText("新建并发送")).toBeDisabled();
  fireEvent.click(screen.getByText("Pi Agent"));
  expect(screen.getByText(/需要 pi-acp/)).toBeVisible();
  expect(screen.queryByText("新建并发送")).not.toBeInTheDocument();
});
it("按前轮编号续聊，回复仅用文本渲染，离开时停止当前回合",async()=>{
  const page=await open();
  const send=(label:string)=>{
    fireEvent.change(screen.getByLabelText("给外部 Agent 的消息"),{target:{value:"question"}});
    fireEvent.click(screen.getByText("确认本次使用 Codex"));
    fireEvent.click(screen.getByText(label));
  };
  api.acpStart.mockResolvedValueOnce(answer).mockResolvedValueOnce({...answer,id:"two",answer:"result"});
  send("新建并发送");
  expect(await screen.findByText("<script>data</script>")).toBeVisible();
  expect(screen.getByText("允许联网").querySelector("input")).toBeDisabled();
  send("继续发送");
  await screen.findByText("result");
  expect(api.acpStart).toHaveBeenLastCalledWith(expect.objectContaining({previous:"one",session:"s1",network:false}));
  page.unmount();
  await waitFor(()=>expect(api.acpStop).toHaveBeenCalledWith("two"));
});
