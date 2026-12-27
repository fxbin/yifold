/** 现有用户级连接、合成探测与独立准入的最小交接；没有自动读取或发送。 */
import {useRef,useState} from "react";
import {desktop} from "../desktop/client";
import AssistantAdmissionProbePanel from "./AssistantAdmissionProbePanel";
import AssistantAdmissionDecisionPanel,{type AssistantAdmissionLocator} from "./AssistantAdmissionDecisionPanel";
type Owner="probe"|"admission";
export default function AssistantModelOnboardingPanel(){
  const [busy,setBusy]=useState<Owner>(),owner=useRef<Owner>(),serial=useRef(0);
  const [locator,setLocator]=useState<AssistantAdmissionLocator>();
  const showProbe=desktop.nativeAssistantProbeAvailable?.()===true;
  const showAdmission=desktop.nativeAssistantAdmissionAvailable?.()===true;
  const canStart=()=>owner.current===undefined;
  const onBusy=(who:Owner,value:boolean)=>{
    if(value){
      if(owner.current!==undefined&&owner.current!==who)return;
      owner.current=who;setBusy(who);
    }else if(owner.current===who){owner.current=undefined;setBusy(undefined);}
  };
  const locate=(probeId:string)=>{
    if(!canStart()||desktop.nativeAssistantProbeAvailable?.()!==true||desktop.nativeAssistantAdmissionAvailable?.()!==true||
      /^probe_[0-9a-f]{32}$/.exec(probeId)?.[0]!==probeId||serial.current>=Number.MAX_SAFE_INTEGER)return;
    setLocator({probeId,serial:++serial.current});
  };
  return <>
    {(showProbe||busy==="probe")&&<section className="wb-settings-section" aria-label="用户级助手连接诊断">
      <p className="wb-settings-footnote">此区域仅使用用户级助手连接，与下方当前工作区的模型设置相互独立。</p>
      <AssistantAdmissionProbePanel disabled={busy==="admission"} canStart={canStart} onBusyChange={v=>onBusy("probe",v)} onLocateAdmission={showProbe&&showAdmission?locate:undefined}/>
    </section>}
    {(showAdmission||busy==="admission")&&<section className="wb-settings-section" aria-label="用户级助手人工准入">
      <AssistantAdmissionDecisionPanel disabled={busy==="probe"} canStart={canStart} onBusyChange={v=>onBusy("admission",v)} locator={showProbe&&showAdmission?locator:undefined}/>
    </section>}
  </>;
}
