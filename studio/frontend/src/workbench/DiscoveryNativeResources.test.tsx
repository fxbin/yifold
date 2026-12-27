import {describe,expect,it} from "vitest";
import {render,screen} from "@testing-library/react";
import type {DiscoveryNativeRunView} from "../desktop/types";
import DiscoveryNativeResources,{validDiscoveryNativeResources} from "./DiscoveryNativeResources";
type R=NonNullable<DiscoveryNativeRunView["resources"]>;
function unknown():R{return {stages:[{role_id:"discovery-planner",ordinal:1,input_token_cap:24000,output_token_cap:3000,usage_status:"unknown"},{role_id:"discovery-reviewer",ordinal:2,input_token_cap:24000,output_token_cap:3000,usage_status:"unknown"}],verified_stage_count:0,cost_status:"unknown"};}
function partial():R{const r=unknown();r.stages[0]={...r.stages[0],usage_status:"verified",actual_input_tokens:240,actual_output_tokens:121,actual_total_tokens:361,request_elapsed_ms:0};r.verified_stage_count=1;return r;}
function complete():R{const r=partial();r.stages[1]={...r.stages[1],usage_status:"verified",actual_input_tokens:310,actual_output_tokens:101,actual_total_tokens:411,request_elapsed_ms:132};return {...r,verified_stage_count:2,total_input_tokens:550,total_output_tokens:222,total_tokens:772};}
describe("严格核验原探索资源观察",()=>{
  it("两阶段仅显示原核验用量、实际cap与本机时间，费用永远未知",()=>{
    const r=complete();expect(validDiscoveryNativeResources(r)).toBe(true);render(<DiscoveryNativeResources resources={r}/>);expect(screen.getByText(/已核验用量的阶段：2 \/ 2/)).toBeVisible();expect(screen.getAllByText(/输入 Token 预算（事后观察上限）：24000/)).toHaveLength(2);expect(screen.getAllByText(/单程实际请求输出上限：3000 Token/)).toHaveLength(2);expect(screen.getByText(/输入 240 \/ 输出 121 \/ 合计 361 Token/)).toBeVisible();expect(screen.getByText(/本机观测请求至完成时长：0 毫秒/)).toBeVisible();expect(screen.getByText(/两程已核验观察合计：输入 550 \/ 输出 222 \/ 合计 772 Token/)).toBeVisible();expect(screen.getByText(/费用状态：未知/)).toBeVisible();expect(screen.getByText(/用量核验不代表业务结果通过/)).toBeVisible();
  });
  it("未知阶段即使cap已知也不伪造实际0，部分观察不展示整体合计",()=>{
    const {rerender}=render(<DiscoveryNativeResources resources={partial()}/>);expect(screen.getByText(/已核验用量的阶段：1 \/ 2/)).toBeVisible();expect(screen.getByText(/该阶段用量未知，不将其记为零/)).toBeVisible();expect(screen.getByText(/整体用量未知/)).toBeVisible();expect(screen.queryByText(/两程已核验观察合计/)).toBeNull();
    rerender(<DiscoveryNativeResources resources={unknown()}/>);expect(screen.getByText(/已核验用量的阶段：0 \/ 2/)).toBeVisible();expect(screen.getAllByText(/该阶段用量未知/)).toHaveLength(2);expect(screen.queryByText(/输入 0 \/ 输出 0/)).toBeNull();rerender(<DiscoveryNativeResources/>);expect(screen.getByText(/未取得可严格核验/)).toBeVisible();
  });
  it("错角色/序号/未知有actual/过限额/算术矛盾/虚假费用和部分合计均不展示",()=>{
    const patch=(i:number,p:Partial<R["stages"][number]>,r=complete())=>{r.stages[i]={...r.stages[i],...p};return r;};
    const malformed=[patch(0,{role_id:"other"}),patch(1,{ordinal:1}),patch(1,{actual_input_tokens:0}),patch(0,{input_token_cap:24001}),patch(0,{output_token_cap:4001}),patch(0,{actual_total_tokens:362}),patch(1,{actual_output_tokens:3001,actual_total_tokens:3311}),patch(0,{request_elapsed_ms:-1}),patch(1,{usage_status:"unknown"}),patch(0,{actual_input_tokens:0},unknown()),patch(0,{request_elapsed_ms:0},unknown()),{...complete(),verified_stage_count:1},{...complete(),total_tokens:773},{...partial(),total_input_tokens:240},{...unknown(),cost_status:"estimated"}];
    const {rerender}=render(<DiscoveryNativeResources/>);for(const r of malformed){expect(validDiscoveryNativeResources(r)).toBe(false);rerender(<DiscoveryNativeResources resources={r as R}/>);expect(screen.getByText(/未取得可严格核验/)).toBeVisible();expect(screen.queryByText(/已核验用量的阶段/)).toBeNull();expect(screen.getByText(/费用状态：未知/)).toBeVisible();}
  });
});
