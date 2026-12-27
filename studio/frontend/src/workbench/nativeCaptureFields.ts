import { useEffect, useRef, useState } from "react";

export const digest = /^sha256:[0-9a-f]{64}$/;
export const itemID = /^item_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/;
export const mandateID = /^mandate_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/;
const control = /[\u0000-\u001f\u007f-\u009f\u061c\u200e\u200f\u202a-\u202e\u2066-\u2069]/u;
export const line = (s:unknown,max:number): s is string => typeof s==="string" && !!s && s.trim()===s && !control.test(s) && new TextEncoder().encode(s).length<=max;
export function publicURL(s:unknown):s is string {
  if(!line(s,512) || !/^https:\/\/[^/:@?#\\\s]+(?:\/[^?#\\\s]*)?$/.test(s)) return false;
  try {
    const host=new URL(s).hostname;
    if(!host.includes(".") || host.endsWith(".localhost") || host.endsWith(".local"))return false;
    if (/^\d+(?:\.\d+){3}$/.test(host)) {
      const [a,b,c]=host.split(".").map(Number);
      if(a===0||a===10||a===127||a>=224||a===169&&b===254||a===172&&b>=16&&b<=31||a===192&&b===168||a===100&&b>=64&&b<=127||a===192&&(b===0&&(c===0||c===2)||b===88&&c===99)||a===198&&(b===18||b===19||b===51&&c===100)||a===203&&b===0&&c===113)return false;
    }
    return true;
  } catch { return false; }
}
// 锁在第一个 await 前同步生效；卸载后丢弃迟到回执，不替用户再次调用。
export function usePanelOperation(){
  const generation=useRef(0), working=useRef(false);
  const [busy,setBusy]=useState(false);
  useEffect(()=>()=>{++generation.current;},[]);
  const start=()=>{if(working.current)return undefined; working.current=true;setBusy(true);return ++generation.current;};
  const current=(token:number)=>token===generation.current;
  const finish=(token:number)=>{if(current(token)){working.current=false;setBusy(false);}};
  return {busy,start,current,finish};
}
