/** 原生探索资源观察的窄展示。未知不写作零，预算不等同实际用量或费用。 */
import type {DiscoveryNativeRunView} from "../desktop/types";
type Resources=NonNullable<DiscoveryNativeRunView["resources"]>;
const roles=["discovery-planner","discovery-reviewer"];
const labels=["提案角色","独立审查角色"];
const positive=(n:unknown):n is number=>typeof n==="number"&&Number.isSafeInteger(n)&&n>0;
const natural=(n:unknown):n is number=>typeof n==="number"&&Number.isSafeInteger(n)&&n>=0;
export function validDiscoveryNativeResources(v:unknown):v is Resources {
  if(!v||typeof v!=="object")return false;const r=v as Resources;
  if(!Array.isArray(r.stages)||r.stages.length!==2||!natural(r.verified_stage_count)||r.verified_stage_count>2||r.cost_status!=="unknown")return false;
  let verified=0,input=0,output=0,total=0;
  for(let i=0;i<2;i++){
    const s=r.stages[i];
    if(!s||s.role_id!==roles[i]||s.ordinal!==i+1||!positive(s.input_token_cap)||s.input_token_cap>24000||!positive(s.output_token_cap)||s.output_token_cap>4000)return false;
    if(s.usage_status==="unknown"){
      if(s.actual_input_tokens!==undefined||s.actual_output_tokens!==undefined||s.actual_total_tokens!==undefined||s.request_elapsed_ms!==undefined)return false;
    }else if(s.usage_status==="verified"){
      if(!positive(s.actual_input_tokens)||s.actual_input_tokens>s.input_token_cap||!positive(s.actual_output_tokens)||s.actual_output_tokens>s.output_token_cap||!positive(s.actual_total_tokens)||s.actual_input_tokens!==s.actual_total_tokens-s.actual_output_tokens||(s.request_elapsed_ms!==undefined&&!natural(s.request_elapsed_ms)))return false;
      verified++;input+=s.actual_input_tokens;output+=s.actual_output_tokens;total+=s.actual_total_tokens;
    }else return false;
  }
  if(r.verified_stage_count!==verified)return false;
  return verified===2?positive(r.total_input_tokens)&&r.total_input_tokens===input&&positive(r.total_output_tokens)&&r.total_output_tokens===output&&positive(r.total_tokens)&&r.total_tokens===total:r.total_input_tokens===undefined&&r.total_output_tokens===undefined&&r.total_tokens===undefined;
}
export default function DiscoveryNativeResources({resources}:{resources?:Resources}){
  return <section className="ah-signal-evidence" aria-label="原探索资源观察">
    <h4>原探索资源观察</h4>
    {!validDiscoveryNativeResources(resources)?<p>未取得可严格核验的原探索资源记录，不表示用量为零。不能据此推断是否发送或产生费用。</p>:<>
      <p>已核验用量的阶段：{resources.verified_stage_count} / 2。用量核验不代表业务结果通过。</p>
      {resources.stages.map((s,i)=><dl key={s.role_id}>
        <dt>{labels[i]}（第 {s.ordinal} 程）</dt><dd>输入 Token 预算（事后观察上限）：{s.input_token_cap}<small>单程实际请求输出上限：{s.output_token_cap} Token</small></dd>
        <dt>本机已核验观察用量</dt><dd>{s.usage_status==="verified"?<>输入 {s.actual_input_tokens} / 输出 {s.actual_output_tokens} / 合计 {s.actual_total_tokens} Token{s.request_elapsed_ms!==undefined&&<small>本机观测请求至完成时长：{s.request_elapsed_ms} 毫秒（并非纯模型延迟或计费时长）</small>}</>:"该阶段用量未知，不将其记为零。"}</dd>
      </dl>)}
      {resources.verified_stage_count===2?<p>两程已核验观察合计：输入 {resources.total_input_tokens} / 输出 {resources.total_output_tokens} / 合计 {resources.total_tokens} Token。</p>:<p>尚未核验全部两程，整体用量未知，不展示不完整合计。</p>}
    </>}
    <p>费用状态：未知，未核验实际账单，不据 Token 擅自估算。</p>
  </section>;
}
